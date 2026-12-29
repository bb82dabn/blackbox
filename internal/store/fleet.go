package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/redact"
	"github.com/bb82dabn/blackbox/internal/secure"
)

// OutboxPublish describes a batch to queue for member-to-master sync inside
// the same transaction as the local commit. The store assigns the sequence
// number and marshals the batch so the stored payload is immutable and its
// embedded stream/seq match the outbox cursor.
type OutboxPublish struct {
	Stream   string
	Priority int
	Batch    model.Batch
}

// CommitLocal allocates a local sequence, ingests the batch idempotently and,
// when sharing is enabled, enqueues the filtered shared subset into the
// persistent outbox atomically with local commit where possible.
func (s *Store) CommitLocal(ctx context.Context, hostID string, batch model.Batch, sharingCats []string, sharingPaused bool) (IngestResult, error) {
	batch.Version = model.ProtocolVersion
	if batch.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return IngestResult{}, err
		}
		batch.ID = id
	}
	if batch.Stream == "" {
		batch.Stream = "local"
	}
	if batch.Seq == 0 {
		seq, err := s.nextSeq(ctx, "local")
		if err != nil {
			return IngestResult{}, err
		}
		batch.Seq = seq
	}
	batch.SentAt = s.NowMS()
	host, err := s.GetHost(ctx, hostID)
	if err != nil {
		return IngestResult{}, err
	}
	sourceID := "local:" + host.InstallationID
	req := IngestRequest{
		SourceID:        sourceID,
		HostID:          hostID,
		Batch:           batch,
		Kind:            "local",
		UpdateLiveness:  true,
		AllowHostCreate: false,
	}
	if len(sharingCats) > 0 && !sharingPaused {
		allowed := map[string]bool{}
		for _, c := range sharingCats {
			allowed[c] = true
		}
		shared := batch.FilterAllowed(allowed, hostID)
		shared.Host = nil
		shared.Heartbeat = nil
		if len(shared.ContentCategories()) > 0 {
			shared.ID = batch.ID
			req.Outbox = &OutboxPublish{Stream: "fleet", Batch: shared, Priority: 0}
		}
	}
	return s.Ingest(ctx, req)
}

func (s *Store) nextSeq(ctx context.Context, stream string) (int64, error) {
	var seq int64
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var cur int64
		err := tx.QueryRowContext(ctx, `SELECT last_seq FROM outbox_state WHERE stream = ?`, stream).Scan(&cur)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		cur++
		if _, err := tx.ExecContext(ctx, `INSERT INTO outbox_state(stream, last_seq) VALUES(?,?)
ON CONFLICT(stream) DO UPDATE SET last_seq = excluded.last_seq`, stream, cur); err != nil {
			return err
		}
		seq = cur
		return nil
	})
	return seq, err
}

// enqueueOutboxTx inserts an immutable outbox row with the next sequence.
func enqueueOutboxTx(ctx context.Context, tx *sql.Tx, p OutboxPublish, now int64) (int64, error) {
	if p.Stream == "" {
		return 0, fmt.Errorf("%w: invalid outbox stream", ErrValidation)
	}
	var seq int64
	err := tx.QueryRowContext(ctx, `SELECT last_seq FROM outbox_state WHERE stream = ?`, p.Stream).Scan(&seq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	seq++
	if _, err := tx.ExecContext(ctx, `INSERT INTO outbox_state(stream, last_seq) VALUES(?,?)
ON CONFLICT(stream) DO UPDATE SET last_seq = excluded.last_seq`, p.Stream, seq); err != nil {
		return 0, err
	}
	b := p.Batch
	b.Version = model.ProtocolVersion
	b.Stream = p.Stream
	b.Seq = seq
	if b.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return 0, err
		}
		b.ID = id
	}
	if b.SentAt == 0 {
		b.SentAt = now
	}
	payload, err := json.Marshal(b)
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sync_outbox(stream, seq, batch_id, payload, priority, status, bytes, created_at)
VALUES (?,?,?,?,?,'pending',?,?)`, p.Stream, seq, b.ID, payload, p.Priority, len(payload), now)
	return seq, err
}

// EnqueueOutbox adds a batch from outside the local ingest transaction (e.g.
// backfill).
func (s *Store) EnqueueOutbox(ctx context.Context, p OutboxPublish) (int64, error) {
	var seq int64
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		seq, err = enqueueOutboxTx(ctx, tx, p, s.NowMS())
		return err
	})
	return seq, err
}

// OutboxRow is one pending immutable payload.
type OutboxRow struct {
	Stream        string
	Seq           int64
	BatchID       string
	Payload       []byte
	Priority      int
	Attempts      int
	NextAttemptAt int64
	Bytes         int
	CreatedAt     int64
}

// NextOutbox returns the next ready batch, preferring current health over
// backfill via priority.
func (s *Store) NextOutbox(ctx context.Context, stream string, now int64) (*OutboxRow, error) {
	row := s.rdb.QueryRowContext(ctx, `SELECT stream, seq, batch_id, payload, priority, attempts, next_attempt_at, bytes, created_at
FROM sync_outbox WHERE stream = ? AND status IN ('pending','failed') AND next_attempt_at <= ?
ORDER BY priority DESC, seq ASC LIMIT 1`, stream, now)
	var r OutboxRow
	err := row.Scan(&r.Stream, &r.Seq, &r.BatchID, &r.Payload, &r.Priority, &r.Attempts, &r.NextAttemptAt, &r.Bytes, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// CompleteOutbox removes a batch after a valid acknowledgement.
func (s *Store) CompleteOutbox(ctx context.Context, stream string, seq int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM sync_outbox WHERE stream = ? AND seq = ?`, stream, seq)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// FailOutbox records a transient failure and schedules a retry.
func (s *Store) FailOutbox(ctx context.Context, stream string, seq int64, errMsg string, nextAttemptAt int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE sync_outbox SET status='failed', attempts = attempts + 1, next_attempt_at = ?, last_error = ?
WHERE stream = ? AND seq = ?`, nextAttemptAt, errMsg, stream, seq)
		return err
	})
}

// OutboxStats summarizes pending outbox state.
type OutboxStats struct {
	Pending       int   `json:"pending"`
	OldestCreated int64 `json:"oldest_created"`
	TotalBytes    int64 `json:"total_bytes"`
	LastSeq       int64 `json:"last_seq"`
}

func (s *Store) OutboxStats(ctx context.Context, stream string) (OutboxStats, error) {
	var st OutboxStats
	err := s.rdb.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(MIN(created_at), 0), COALESCE(SUM(bytes), 0) FROM sync_outbox WHERE stream = ?`, stream).
		Scan(&st.Pending, &st.OldestCreated, &st.TotalBytes)
	if err != nil {
		return st, err
	}
	_ = s.rdb.QueryRowContext(ctx, `SELECT last_seq FROM outbox_state WHERE stream = ?`, stream).Scan(&st.LastSeq)
	return st, nil
}

// --- Invitations and enrollment ---

func (s *Store) CreateInvitation(ctx context.Context, createdBy string, expiresAt int64, note string) (model.FleetInvitation, error) {
	code, err := secure.Token(24)
	if err != nil {
		return model.FleetInvitation{}, err
	}
	id, err := secure.HexToken(12)
	if err != nil {
		return model.FleetInvitation{}, err
	}
	now := s.NowMS()
	phrase := secure.VerificationPhrase(code)
	inv := model.FleetInvitation{
		ID:                 id,
		Code:               "bbinv_" + code,
		CreatedBy:          createdBy,
		CreatedAt:          now,
		ExpiresAt:          expiresAt,
		VerificationPhrase: phrase,
		Note:               note,
	}
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO fleet_invitations(id, code_hash, created_by, created_at, expires_at, verification_phrase, note)
VALUES (?,?,?,?,?,?,?)`, inv.ID, secure.HashToken(inv.Code), createdBy, now, expiresAt, phrase, note)
		return err
	})
	if err != nil {
		return model.FleetInvitation{}, err
	}
	return inv, nil
}

func (s *Store) ListInvitations(ctx context.Context, limit int) ([]model.FleetInvitation, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, created_by, created_at, expires_at, used_at, verification_phrase, note
FROM fleet_invitations ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.FleetInvitation{}
	for rows.Next() {
		var inv model.FleetInvitation
		var used sql.NullInt64
		if err := rows.Scan(&inv.ID, &inv.CreatedBy, &inv.CreatedAt, &inv.ExpiresAt, &used, &inv.VerificationPhrase, &inv.Note); err != nil {
			return nil, err
		}
		inv.UsedAt = nullInt64(used)
		out = append(out, inv)
	}
	return out, rows.Err()
}

// EnrollmentBeginRequest is submitted by a member joining a master.
type EnrollmentBeginRequest struct {
	InvitationCode string
	InstallationID string
	HostID         string
	Hostname       string
	Name           string
	ProposedGroup  string
	Fingerprint    string
	PollSecretHash string
	CredentialHash string
	CredentialPrefix string
	MemberKind     string // full, recorder-only
	MemberVersion  string
	Host           *model.Host
}

// BeginEnrollment atomically consumes an invitation and creates a pending
// enrollment request. Telemetry is not accepted until approval.
func (s *Store) BeginEnrollment(ctx context.Context, req EnrollmentBeginRequest) (model.FleetEnrollment, error) {
	code := strings.TrimSpace(req.InvitationCode)
	if code == "" || req.InstallationID == "" || req.Fingerprint == "" || req.PollSecretHash == "" || req.CredentialHash == "" {
		return model.FleetEnrollment{}, fmt.Errorf("%w: missing enrollment fields", ErrValidation)
	}
	if req.MemberKind == "" {
		req.MemberKind = "full"
	}
	if req.HostID == "" {
		req.HostID = req.InstallationID
	}
	now := s.NowMS()
	var out model.FleetEnrollment
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var invID string
		var expires int64
		var used sql.NullInt64
		var phrase string
		err := tx.QueryRowContext(ctx, `SELECT id, expires_at, used_at, verification_phrase FROM fleet_invitations WHERE code_hash = ?`,
			secure.HashToken(code)).Scan(&invID, &expires, &used, &phrase)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: invalid invitation", ErrForbidden)
		}
		if err != nil {
			return err
		}
		if used.Valid {
			return fmt.Errorf("%w: invitation already used", ErrForbidden)
		}
		if expires <= now {
			return fmt.Errorf("%w: invitation expired", ErrForbidden)
		}
		// Reject duplicate pending/active enrollment by installation id.
		var existing int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM fleet_members WHERE installation_id = ? AND status = 'active'`, req.InstallationID).Scan(&existing); err != nil {
			return err
		}
		if existing > 0 {
			return fmt.Errorf("%w: installation already enrolled", ErrConflict)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE fleet_invitations SET used_at = ? WHERE id = ?`, now, invID); err != nil {
			return err
		}
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		// Derive a phrase both sides can compare; include fingerprint so a
		// replayed invitation paired with a different machine shows a mismatch.
		verPhrase := secure.VerificationPhrase(code + "|" + req.Fingerprint)
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = req.Hostname
		}
		if name == "" {
			name = "BlackBox Member"
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO fleet_enrollments
(id, invitation_id, installation_id, host_id, hostname, name, proposed_group, fingerprint, verification_phrase,
 poll_hash, credential_hash, status, created_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,'pending',?)`,
			id, invID, req.InstallationID, req.HostID, req.Hostname, name, req.ProposedGroup, req.Fingerprint, verPhrase,
			req.PollSecretHash, req.CredentialHash, now)
		if err != nil {
			return err
		}
		out = model.FleetEnrollment{
			ID: id, InvitationID: invID, InstallationID: req.InstallationID, HostID: req.HostID,
			Hostname: req.Hostname, Name: name, ProposedGroup: req.ProposedGroup, Fingerprint: req.Fingerprint,
			VerificationPhrase: verPhrase, Status: "pending", MemberKind: req.MemberKind, CreatedAt: now,
		}
		return nil
	})
	if err != nil {
		return model.FleetEnrollment{}, err
	}
	return out, nil
}

// GetEnrollmentByPoll resolves an enrollment using its poll secret hash.
func (s *Store) GetEnrollmentByPoll(ctx context.Context, enrollmentID, pollHash string) (model.FleetEnrollment, error) {
	row := s.rdb.QueryRowContext(ctx, `SELECT id, invitation_id, installation_id, host_id, hostname, name, proposed_group, fingerprint,
 verification_phrase, status, created_at, decided_at, decided_by, decided_note
FROM fleet_enrollments WHERE id = ? AND poll_hash = ?`, enrollmentID, pollHash)
	var e model.FleetEnrollment
	var dec sql.NullInt64
	err := row.Scan(&e.ID, &e.InvitationID, &e.InstallationID, &e.HostID, &e.Hostname, &e.Name, &e.ProposedGroup,
		&e.Fingerprint, &e.VerificationPhrase, &e.Status, &e.CreatedAt, &dec, &e.DecidedBy, &e.DecidedNote)
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	e.DecidedAt = nullInt64(dec)
	return e, err
}

func (s *Store) ListEnrollments(ctx context.Context, status string) ([]model.FleetEnrollment, error) {
	q := `SELECT id, invitation_id, installation_id, host_id, hostname, name, proposed_group, fingerprint,
 verification_phrase, status, created_at, decided_at, decided_by, decided_note FROM fleet_enrollments`
	var args []any
	if status != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT 200`
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.FleetEnrollment{}
	for rows.Next() {
		var e model.FleetEnrollment
		var dec sql.NullInt64
		if err := rows.Scan(&e.ID, &e.InvitationID, &e.InstallationID, &e.HostID, &e.Hostname, &e.Name, &e.ProposedGroup,
			&e.Fingerprint, &e.VerificationPhrase, &e.Status, &e.CreatedAt, &dec, &e.DecidedBy, &e.DecidedNote); err != nil {
			return nil, err
		}
		e.DecidedAt = nullInt64(dec)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ApproveEnrollment creates the fleet member and host mapping, preserving any
// existing host history under the supplied identity. It rejects cloned
// identities unless the old member was revoked.
func (s *Store) ApproveEnrollment(ctx context.Context, enrollmentID, actor, name, group string, categories []string) (model.FleetMember, error) {
	if len(categories) == 0 {
		categories = model.DefaultSharedCategories
	}
	normCats, err := model.NormalizeCategories(categories)
	if err != nil {
		return model.FleetMember{}, err
	}
	now := s.NowMS()
	var out model.FleetMember
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var instID, hostID, hostname, status, credHash, credPrefix, kind, proposedGroup, verPhrase string
		err := tx.QueryRowContext(ctx, `SELECT installation_id, host_id, hostname, status, credential_hash, '', 'full', proposed_group, verification_phrase
FROM fleet_enrollments WHERE id = ?`, enrollmentID).Scan(&instID, &hostID, &hostname, &status, &credHash, &credPrefix, &kind, &proposedGroup, &verPhrase)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "pending" {
			return fmt.Errorf("%w: enrollment is %s", ErrConflict, status)
		}
		// Cloned identity: an active member with the same installation or a
		// host with the same installation id already exists.
		var active int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM fleet_members WHERE (installation_id = ? OR host_id = ?) AND status = 'active'`, instID, hostID).Scan(&active); err != nil {
			return err
		}
		if active > 0 {
			return fmt.Errorf("%w: installation already enrolled (cloned identity?)", ErrConflict)
		}
		if name == "" {
			name = hostname
		}
		if name == "" {
			name = "BlackBox Member"
		}
		if group == "" {
			group = proposedGroup
		}
		// Create or reactivate host record.
		var existingHost string
		err = tx.QueryRowContext(ctx, `SELECT id FROM hosts WHERE installation_id = ?`, instID).Scan(&existingHost)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if existingHost != "" && existingHost != hostID {
			// Migrate existing host id references transactionally.
			if err := s.migrateHostIDTx(ctx, tx, existingHost, hostID); err != nil {
				return err
			}
		}
		host := model.Host{
			ID: hostID, InstallationID: instID, Hostname: hostname, DisplayName: name, GroupName: group,
			SourceKind: memberSourceKind(kind), Role: "member", CreatedAt: now, UpdatedAt: now,
		}
		if err := upsertHostTx(ctx, tx, &host); err != nil {
			return err
		}
		memberID, _ := secure.HexToken(12)
		catsJSON, _ := json.Marshal(normCats)
		memberKind := "full"
		if kind == "recorder-only" {
			memberKind = "recorder-only"
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO fleet_members
(id, installation_id, host_id, enrollment_id, name, group_name, credential_hash, credential_prefix, status, paused,
 shared_categories_json, protocol_version, approved_at, created_at, member_kind)
VALUES (?,?,?,?,?,?,?,?,'active',0,?,?,?,?,?)`,
			memberID, instID, hostID, enrollmentID, name, group, credHash, credPrefix, string(catsJSON),
			model.ProtocolVersion, now, now, memberKind)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET role='member', source_kind=?, display_name=?, group_name=?, updated_at=? WHERE id=?`,
			memberSourceKind(kind), name, group, now, hostID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE fleet_enrollments SET status='approved', decided_at=?, decided_by=?, decided_note='' WHERE id=?`,
			now, actor, enrollmentID); err != nil {
			return err
		}
		var offset int64
		_ = tx.QueryRowContext(ctx, `SELECT clock_offset_ms FROM hosts WHERE id = ?`, hostID).Scan(&offset)
		out = model.FleetMember{
			ID: memberID, InstallationID: instID, HostID: hostID, EnrollmentID: enrollmentID, Name: name,
			GroupName: group, CredentialPrefix: credPrefix, Status: "active", MemberKind: memberKind,
			SharedCategories: normCats, ProtocolVersion: model.ProtocolVersion, ApprovedAt: now, CreatedAt: now,
			HostName: hostname,
		}
		return nil
	})
	if err != nil {
		return model.FleetMember{}, err
	}
	return out, nil
}

func memberSourceKind(kind string) string {
	if kind == "recorder-only" {
		return "recorder-only"
	}
	return "fleet-member"
}

// RejectEnrollment marks a pending enrollment rejected.
func (s *Store) RejectEnrollment(ctx context.Context, enrollmentID, actor, note string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE fleet_enrollments SET status='rejected', decided_at=?, decided_by=?, decided_note=?
WHERE id = ? AND status = 'pending'`, s.NowMS(), actor, note, enrollmentID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// migrateHostIDTx renames host references across every table holding host_id.
func (s *Store) migrateHostIDTx(ctx context.Context, tx *sql.Tx, oldID, newID string) error {
	if oldID == newID || oldID == "" {
		return nil
	}
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM hosts WHERE id = ?`, newID).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		// Merge old rows only where key does not collide is complex; for a
		// cloned identity we keep explicit existing rows under newID and
		// remap aliases. Reject automatic merge to avoid silent loss.
		return fmt.Errorf("%w: target host id already exists", ErrConflict)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE hosts SET id = ? WHERE id = ?`, newID, oldID); err != nil {
		return err
	}
	tables := []string{"host_samples", "fs_samples", "net_samples", "process_samples", "container_snapshots", "container_events",
		"events", "gaps", "log_entries", "changes", "incidents", "annotations", "metric_rollups", "service_check_results",
		"directory_usage", "sync_exclusions", "recorder_sources", "user_host_scopes"}
	for _, t := range tables {
		if _, err := tx.ExecContext(ctx, `UPDATE `+t+` SET host_id = ? WHERE host_id = ?`, newID, oldID); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO host_identity_aliases(old_host_id, new_host_id, migrated_at) VALUES (?,?,?)`,
		oldID, newID, s.NowMS())
	return err
}

// FindFleetMemberByCredential authenticates a member bearer token.
func (s *Store) FindFleetMemberByCredential(ctx context.Context, token string) (model.FleetMember, error) {
	hash := secure.HashToken(token)
	row := s.rdb.QueryRowContext(ctx, `SELECT m.id, m.installation_id, m.host_id, m.enrollment_id, m.name, m.group_name,
 m.credential_prefix, m.status, m.paused, m.shared_categories_json, m.protocol_version, m.member_version,
 m.approved_at, m.first_sync_at, m.last_batch_at, m.last_seen_at, m.clock_offset_ms, m.created_at, m.revoked_at,
 m.member_kind, COALESCE(h.display_name, h.hostname, '')
FROM fleet_members m LEFT JOIN hosts h ON h.id = m.host_id WHERE m.credential_hash = ? AND m.status = 'active'`, hash)
	var m model.FleetMember
	var paused int
	var catsJSON string
	var revoked sql.NullInt64
	err := row.Scan(&m.ID, &m.InstallationID, &m.HostID, &m.EnrollmentID, &m.Name, &m.GroupName, &m.CredentialPrefix,
		&m.Status, &paused, &catsJSON, &m.ProtocolVersion, &m.MemberVersion, &m.ApprovedAt, &m.FirstSyncAt,
		&m.LastBatchAt, &m.LastSeenAt, &m.ClockOffsetMs, &m.CreatedAt, &revoked, &m.MemberKind, &m.HostName)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrForbidden
	}
	if err != nil {
		return m, err
	}
	m.Paused = paused != 0
	m.RevokedAt = nullInt64(revoked)
	_ = json.Unmarshal([]byte(catsJSON), &m.SharedCategories)
	return m, nil
}

// FindRecorderSourceByToken authenticates a local/independent recorder token.
func (s *Store) FindRecorderSourceByToken(ctx context.Context, token string) (hostID, sourceID, kind string, err error) {
	err = s.rdb.QueryRowContext(ctx, `SELECT host_id, id, kind FROM recorder_sources WHERE token_hash = ? AND revoked = 0`,
		secure.HashToken(token)).Scan(&hostID, &sourceID, &kind)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrForbidden
	}
	return
}

// CreateRecorderSource provisions a recorder token for a host.
func (s *Store) CreateRecorderSource(ctx context.Context, hostID, name, kind string) (id, token string, err error) {
	token, err = secure.Token(32)
	if err != nil {
		return "", "", err
	}
	id, err = secure.HexToken(12)
	if err != nil {
		return "", "", err
	}
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO recorder_sources(id, host_id, name, token_hash, token_prefix, kind, created_at)
VALUES (?,?,?,?,?,?,?)`, id, hostID, name, secure.HashToken(token), secure.Prefix(token), kind, s.NowMS())
		return err
	})
	if err != nil {
		return "", "", err
	}
	return id, token, nil
}

func (s *Store) TouchRecorderSource(ctx context.Context, sourceID string) {
	_ = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE recorder_sources SET last_seen_at=? WHERE id=?`, s.NowMS(), sourceID)
		return err
	})
}

// Member listing/management.
func (s *Store) ListFleetMembers(ctx context.Context) ([]model.FleetMember, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT m.id, m.installation_id, m.host_id, m.enrollment_id, m.name, m.group_name,
 m.credential_prefix, m.status, m.paused, m.shared_categories_json, m.protocol_version, m.member_version,
 m.approved_at, m.first_sync_at, m.last_batch_at, m.last_seen_at, m.clock_offset_ms, m.created_at, m.revoked_at,
 m.member_kind, COALESCE(h.display_name, h.hostname, ''), h.last_heartbeat, h.last_observation
FROM fleet_members m LEFT JOIN hosts h ON h.id = m.host_id ORDER BY m.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.FleetMember{}
	for rows.Next() {
		var m model.FleetMember
		var paused int
		var catsJSON, hostName string
		var revoked sql.NullInt64
		var lastHB, lastObs int64
		if err := rows.Scan(&m.ID, &m.InstallationID, &m.HostID, &m.EnrollmentID, &m.Name, &m.GroupName, &m.CredentialPrefix,
			&m.Status, &paused, &catsJSON, &m.ProtocolVersion, &m.MemberVersion, &m.ApprovedAt, &m.FirstSyncAt,
			&m.LastBatchAt, &m.LastSeenAt, &m.ClockOffsetMs, &m.CreatedAt, &revoked, &m.MemberKind, &hostName,
			&lastHB, &lastObs); err != nil {
			return nil, err
		}
		m.Paused = paused != 0
		m.RevokedAt = nullInt64(revoked)
		m.HostName = hostName
		m.Connectivity = connectivityFor(s.NowMS(), maxI64(lastHB, lastObs))
		_ = json.Unmarshal([]byte(catsJSON), &m.SharedCategories)
		out = append(out, m)
	}
	return out, rows.Err()
}

func maxI64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func connectivityFor(now, last int64) string {
	if last == 0 {
		return "pending"
	}
	age := now - last
	switch {
	case age <= 45_000:
		return "reporting"
	case age <= 90_000:
		return "stale"
	default:
		return "unreachable"
	}
}

func (s *Store) GetFleetMember(ctx context.Context, id string) (model.FleetMember, error) {
	ms, err := s.ListFleetMembers(ctx)
	if err != nil {
		return model.FleetMember{}, err
	}
	for _, m := range ms {
		if m.ID == id || m.HostID == id {
			return m, nil
		}
	}
	return model.FleetMember{}, ErrNotFound
}

// SetMemberPaused toggles sharing and updates hosts.sharing_paused.
func (s *Store) SetMemberPaused(ctx context.Context, memberID string, paused bool) error {
	now := s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var hostID string
		if err := tx.QueryRowContext(ctx, `SELECT host_id FROM fleet_members WHERE id = ?`, memberID).Scan(&hostID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE fleet_members SET paused = ? WHERE id = ?`, boolInt(paused), memberID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET sharing_paused = ?, updated_at = ? WHERE id = ?`, boolInt(paused), now, hostID); err != nil {
			return err
		}
		// Record exclusion interval boundary for replay exclusion.
		if _, err := tx.ExecContext(ctx, `INSERT INTO sync_exclusions(host_id, start_ts, end_ts, reason, created_at) VALUES (?,?,?,?,?)`,
			hostID, now, now, "paused", now); err != nil {
			return err
		}
		return nil
	})
}

// UpdateMemberPolicy updates shared categories.
func (s *Store) UpdateMemberPolicy(ctx context.Context, memberID string, categories []string) error {
	norm, err := model.NormalizeCategories(categories)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(norm)
	now := s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE fleet_members SET shared_categories_json = ? WHERE id = ?`, string(b), memberID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO sync_policy_history(categories_json, paused, changed_at) VALUES (?,?,?)`, string(b), 0, now)
		return err
	})
}

// RotateMemberCredential replaces a member's credential and returns the new
// token once.
func (s *Store) RotateMemberCredential(ctx context.Context, memberID string) (string, error) {
	token, err := secure.Token(32)
	if err != nil {
		return "", err
	}
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE fleet_members SET credential_hash = ?, credential_prefix = ? WHERE id = ? AND status = 'active'`,
			secure.HashToken(token), secure.Prefix(token), memberID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) RevokeFleetMember(ctx context.Context, memberID string) error {
	now := s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE fleet_members SET status='revoked', revoked_at=? WHERE id=?`, now, memberID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// TouchMemberSync updates last seen/batch and first sync.
func (s *Store) TouchMemberSync(ctx context.Context, memberID string, now int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE fleet_members SET last_seen_at = ?, last_batch_at = ?,
 first_sync_at = CASE WHEN first_sync_at = 0 THEN ? ELSE first_sync_at END WHERE id = ?`, now, now, now, memberID)
		return err
	})
}

// Backfill jobs.
func (s *Store) CreateBackfillJob(ctx context.Context, j model.BackfillJob) (string, error) {
	if j.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return "", err
		}
		j.ID = id
	}
	now := s.NowMS()
	cats, _ := json.Marshal(nonNilStrings(j.Categories))
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO backfill_jobs(id, host_id, from_ts, to_ts, categories_json, status, estimated_bytes, created_at, updated_at)
VALUES (?,?,?,?,?,'pending',?,?,?)`, j.ID, j.HostID, j.FromTS, j.ToTS, string(cats), j.EstimatedBytes, now, now)
		return err
	})
	return j.ID, err
}

// BuildBackfillBatch constructs a redacted shared batch from local history for
// a time range. It uploads nothing itself.
func (s *Store) BuildBackfillBatch(ctx context.Context, hostID string, from, to int64, categories []string, limit int) (model.Batch, error) {
	if limit <= 0 {
		limit = 500
	}
	allowed := map[string]bool{}
	for _, c := range categories {
		allowed[c] = true
	}
	b := model.Batch{Version: model.ProtocolVersion, Stream: "fleet-backfill", Host: nil}
	if allowed[model.CatHealth] {
		if h, err := s.GetHost(ctx, hostID); err == nil {
			hc := h
			b.Host = &hc
		}
	}
	if allowed[model.CatMetrics] {
		samples, err := s.querySamplesRange(ctx, hostID, from, to, limit)
		if err != nil {
			return b, err
		}
		b.Samples = samples
		if fss, err := s.queryFSRange(ctx, hostID, from, to, limit); err == nil {
			b.Filesystems = fss
		}
		if ns, err := s.queryNetRange(ctx, hostID, from, to, limit); err == nil {
			b.Networks = ns
		}
	}
	if allowed[model.CatContainers] {
		if cs, err := s.queryContainerEventsRange(ctx, hostID, from, to, limit); err == nil {
			b.ContainerEv = cs
		}
	}
	if allowed[model.CatIncidents] {
		if incs, err := s.ListIncidents(ctx, IncidentFilter{HostID: hostID, From: from, To: to, Limit: limit}); err == nil {
			b.Incidents = incs
		}
	}
	if allowed[model.CatGaps] {
		if gaps, err := s.QueryGaps(ctx, hostID, from, to); err == nil {
			b.Gaps = gaps
		}
	}
	if allowed[model.CatLogs] {
		if logs, err := s.QueryLogs(ctx, LogQuery{HostID: hostID, From: from, To: to, Limit: limit, Ascending: true}); err == nil {
			red := redact.NewDefault()
			for i := range logs {
				out, changed := red.RedactText(logs[i].Message)
				logs[i].Message = out
				if changed {
					logs[i].Redacted = true
				}
			}
			b.Logs = logs
		}
	}
	if allowed[model.CatChanges] {
		if ch, err := s.QueryChanges(ctx, hostID, from, to, "", limit); err == nil {
			b.Changes = ch
		}
	}
	return b, nil
}

// helper range queries for backfill (kept here to avoid exposing internals).
func (s *Store) querySamplesRange(ctx context.Context, hostID string, from, to int64, limit int) ([]model.HostSample, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT ts, cpu_pct, cpu_user, cpu_system, cpu_iowait, cpu_steal, cpu_freq_mhz, core_pcts_json,
 load1, load5, load15, mem_total, mem_available, mem_used, mem_cached, mem_buffers, swap_total, swap_free,
 pressure_cpu, pressure_mem, pressure_io, proc_count, uptime_sec, temp_c, disk_read_bps, disk_write_bps,
 disk_iops, disk_latency_ms, net_rx_bps, net_tx_bps, disk_used_pct, disk_free_bytes, conntrack, boot_id, synthetic
FROM host_samples WHERE host_id=? AND ts>=? AND ts<=? ORDER BY ts LIMIT ?`, hostID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.HostSample
	for rows.Next() {
		var sm model.HostSample
		var cores string
		var temp sql.NullFloat64
		var syn int
		if err := rows.Scan(&sm.TS, &sm.CPUPct, &sm.CPUUser, &sm.CPUSystem, &sm.CPUIOWait, &sm.CPUSteal, &sm.CPUFreqMHz,
			&cores, &sm.Load1, &sm.Load5, &sm.Load15, &sm.MemTotal, &sm.MemAvailable, &sm.MemUsed, &sm.MemCached,
			&sm.MemBuffers, &sm.SwapTotal, &sm.SwapFree, &sm.PressureCPU, &sm.PressureMem, &sm.PressureIO,
			&sm.ProcCount, &sm.UptimeSec, &temp, &sm.DiskReadBps, &sm.DiskWriteBps, &sm.DiskIOPS, &sm.DiskLatencyMs,
			&sm.NetRxBps, &sm.NetTxBps, &sm.DiskUsedPct, &sm.DiskFree, &sm.Conntrack, &sm.BootID, &syn); err != nil {
			return nil, err
		}
		sm.HostID = hostID
		sm.Synthetic = syn != 0
		if temp.Valid {
			v := temp.Float64
			sm.TempC = &v
		}
		_ = json.Unmarshal([]byte(cores), &sm.CorePcts)
		out = append(out, sm)
	}
	return out, rows.Err()
}

func (s *Store) queryFSRange(ctx context.Context, hostID string, from, to int64, limit int) ([]model.FSSample, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT ts, mount, device, fs_type, total_bytes, used_bytes, free_bytes, used_pct,
 inode_total, inode_used, read_only, synthetic FROM fs_samples WHERE host_id=? AND ts>=? AND ts<=? ORDER BY ts LIMIT ?`,
		hostID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.FSSample
	for rows.Next() {
		var f model.FSSample
		var ro, syn int
		if err := rows.Scan(&f.TS, &f.Mount, &f.Device, &f.FSType, &f.TotalBytes, &f.UsedBytes, &f.FreeBytes, &f.UsedPct,
			&f.InodeTotal, &f.InodeUsed, &ro, &syn); err != nil {
			return nil, err
		}
		f.HostID = hostID
		f.ReadOnly = ro != 0
		f.Synthetic = syn != 0
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) queryNetRange(ctx context.Context, hostID string, from, to int64, limit int) ([]model.NetSample, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT ts, interface, rx_bps, tx_bps, rx_packets, tx_packets, rx_errors, tx_errors,
 rx_dropped, tx_dropped, up FROM net_samples WHERE host_id=? AND ts>=? AND ts<=? ORDER BY ts LIMIT ?`,
		hostID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.NetSample
	for rows.Next() {
		var n model.NetSample
		var up int
		if err := rows.Scan(&n.TS, &n.Interface, &n.RxBps, &n.TxBps, &n.RxPackets, &n.TxPackets, &n.RxErrors, &n.TxErrors,
			&n.RxDropped, &n.TxDropped, &up); err != nil {
			return nil, err
		}
		n.HostID = hostID
		n.Up = up != 0
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) queryContainerEventsRange(ctx context.Context, hostID string, from, to int64, limit int) ([]model.ContainerEvent, error) {
	return s.QueryContainerEvents(ctx, hostID, from, to, limit)
}


