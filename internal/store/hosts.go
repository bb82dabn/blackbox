package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
)

// EnsureLocalHost returns the persistent local host identity, creating it on
// first use. installation_id and host id are persisted in app_state so they
// survive upgrades and restarts.
func (s *Store) EnsureLocalHost(ctx context.Context, hostname, version string) (model.Host, error) {
	instID, err := s.GetState(ctx, "installation_id")
	if errors.Is(err, ErrNotFound) {
		instID, err = secure.HexToken(16)
		if err != nil {
			return model.Host{}, err
		}
		if err := s.SetState(ctx, "installation_id", instID); err != nil {
			return model.Host{}, err
		}
	} else if err != nil {
		return model.Host{}, err
	}
	hostID, err := s.GetState(ctx, "local_host_id")
	if errors.Is(err, ErrNotFound) {
		hostID, err = secure.HexToken(12)
		if err != nil {
			return model.Host{}, err
		}
		if err := s.SetState(ctx, "local_host_id", hostID); err != nil {
			return model.Host{}, err
		}
	} else if err != nil {
		return model.Host{}, err
	}
	now := s.NowMS()
	h, err := s.GetHost(ctx, hostID)
	if errors.Is(err, ErrNotFound) {
		h = model.Host{
			ID:              hostID,
			InstallationID:  instID,
			Hostname:        hostname,
			DisplayName:     hostname,
			SourceKind:      "local",
			Role:            "local",
			IsSelf:          true,
			RecorderVersion: version,
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		if h.Hostname == "" {
			h.Hostname = "blackbox"
			h.DisplayName = "BlackBox Server"
		}
		if err := s.UpsertHost(ctx, &h); err != nil {
			return model.Host{}, err
		}
		return h, nil
	}
	return h, err
}

// LocalHostID returns the persisted local host id, or empty string.
func (s *Store) LocalHostID(ctx context.Context) string {
	id, err := s.GetState(ctx, "local_host_id")
	if err != nil {
		return ""
	}
	return id
}

// InstallationID returns the persistent installation id, or empty string.
func (s *Store) InstallationID(ctx context.Context) string {
	id, err := s.GetState(ctx, "installation_id")
	if err != nil {
		return ""
	}
	return id
}

// UpsertHost inserts or merges a host record. Caller-supplied fields that the
// master owns (sharing_paused, role) are not clobbered by ingest updates.
func (s *Store) UpsertHost(ctx context.Context, h *model.Host) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error { return upsertHostTx(ctx, tx, h) })
}

func upsertHostTx(ctx context.Context, tx *sql.Tx, h *model.Host) error {
	if h.InstallationID == "" {
		h.InstallationID = h.ID
	}
	now := h.UpdatedAt
	if now == 0 {
		now = h.CreatedAt
	}
	if h.CreatedAt == 0 {
		h.CreatedAt = now
	}
	tags, _ := json.Marshal(nonNilStrings(h.Tags))
	_, err := tx.ExecContext(ctx, `
INSERT INTO hosts (id, installation_id, hostname, display_name, description, group_name, location, tags_json,
  os, kernel, arch, cpu_model, cores, mem_total, boot_id, recorder_version, source_kind, role, is_self,
  sharing_paused, clock_offset_ms, software_version, created_at, updated_at, last_heartbeat, last_observation)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
  hostname = CASE WHEN excluded.hostname != '' THEN excluded.hostname ELSE hosts.hostname END,
  display_name = CASE WHEN hosts.display_name = '' OR hosts.display_name = hosts.hostname THEN excluded.display_name ELSE hosts.display_name END,
  description = CASE WHEN excluded.description != '' THEN excluded.description ELSE hosts.description END,
  group_name = CASE WHEN excluded.group_name != '' THEN excluded.group_name ELSE hosts.group_name END,
  location = CASE WHEN excluded.location != '' THEN excluded.location ELSE hosts.location END,
  tags_json = CASE WHEN excluded.tags_json != '[]' THEN excluded.tags_json ELSE hosts.tags_json END,
  os = CASE WHEN excluded.os != '' THEN excluded.os ELSE hosts.os END,
  kernel = CASE WHEN excluded.kernel != '' THEN excluded.kernel ELSE hosts.kernel END,
  arch = CASE WHEN excluded.arch != '' THEN excluded.arch ELSE hosts.arch END,
  cpu_model = CASE WHEN excluded.cpu_model != '' THEN excluded.cpu_model ELSE hosts.cpu_model END,
  cores = CASE WHEN excluded.cores > 0 THEN excluded.cores ELSE hosts.cores END,
  mem_total = CASE WHEN excluded.mem_total > 0 THEN excluded.mem_total ELSE hosts.mem_total END,
  boot_id = CASE WHEN excluded.boot_id != '' THEN excluded.boot_id ELSE hosts.boot_id END,
  recorder_version = CASE WHEN excluded.recorder_version != '' THEN excluded.recorder_version ELSE hosts.recorder_version END,
  source_kind = CASE WHEN hosts.source_kind = '' THEN excluded.source_kind ELSE hosts.source_kind END,
  role = CASE WHEN hosts.role = '' THEN excluded.role ELSE hosts.role END,
  is_self = CASE WHEN excluded.is_self THEN 1 ELSE hosts.is_self END,
  software_version = CASE WHEN excluded.software_version != '' THEN excluded.software_version ELSE hosts.software_version END,
  clock_offset_ms = CASE WHEN excluded.clock_offset_ms != 0 THEN excluded.clock_offset_ms ELSE hosts.clock_offset_ms END,
  updated_at = excluded.updated_at
`,
		h.ID, h.InstallationID, h.Hostname, h.DisplayName, h.Description, h.GroupName, h.Location, string(tags),
		h.OS, h.Kernel, h.Arch, h.CPUModel, h.Cores, h.MemTotal, h.BootID, h.RecorderVersion, h.SourceKind, h.Role, boolInt(h.IsSelf),
		boolInt(h.SharingPaused), h.ClockOffsetMs, h.SoftwareVersion, h.CreatedAt, h.UpdatedAt, h.LastHeartbeat, h.LastObservation)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (s *Store) GetHost(ctx context.Context, id string) (model.Host, error) {
	row := s.rdb.QueryRowContext(ctx, `SELECT id, installation_id, hostname, display_name, description, group_name, location, tags_json,
  os, kernel, arch, cpu_model, cores, mem_total, boot_id, recorder_version, source_kind, role, is_self,
  sharing_paused, clock_offset_ms, software_version, created_at, updated_at, last_heartbeat, last_observation
  FROM hosts WHERE id = ?`, id)
	h, err := scanHost(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Host{}, ErrNotFound
	}
	if err != nil {
		return model.Host{}, err
	}
	s.decorateConnectivity(ctx, &h)
	return h, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanHost(r rowScanner) (model.Host, error) {
	var h model.Host
	var tags string
	var isSelf, paused int
	err := r.Scan(&h.ID, &h.InstallationID, &h.Hostname, &h.DisplayName, &h.Description, &h.GroupName, &h.Location,
		&tags, &h.OS, &h.Kernel, &h.Arch, &h.CPUModel, &h.Cores, &h.MemTotal, &h.BootID, &h.RecorderVersion,
		&h.SourceKind, &h.Role, &isSelf, &paused, &h.ClockOffsetMs, &h.SoftwareVersion, &h.CreatedAt, &h.UpdatedAt,
		&h.LastHeartbeat, &h.LastObservation)
	if err != nil {
		return h, err
	}
	_ = json.Unmarshal([]byte(tags), &h.Tags)
	h.IsSelf = isSelf != 0
	h.SharingPaused = paused != 0
	return h, nil
}

// ListHosts returns all known hosts with computed connectivity.
func (s *Store) ListHosts(ctx context.Context) ([]model.Host, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, installation_id, hostname, display_name, description, group_name, location, tags_json,
  os, kernel, arch, cpu_model, cores, mem_total, boot_id, recorder_version, source_kind, role, is_self,
  sharing_paused, clock_offset_ms, software_version, created_at, updated_at, last_heartbeat, last_observation
  FROM hosts ORDER BY is_self DESC, display_name, hostname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		s.decorateConnectivity(ctx, &out[i])
	}
	return out, nil
}

func (s *Store) staleThresholds() (int64, int64) {
	stale := int64(45)
	unreach := int64(90)
	if v, err := s.GetSetting(ctxBg, SetStaleAfterSec); err == nil {
		if n := parseI64(v); n > 0 {
			stale = n
		}
	}
	if v, err := s.GetSetting(ctxBg, SetUnreachableAfterSec); err == nil {
		if n := parseI64(v); n > 0 {
			unreach = n
		}
	}
	return stale * 1000, unreach * 1000
}

var ctxBg = context.Background()

func parseI64(s string) int64 {
	var n int64
	neg := false
	for i, c := range s {
		if i == 0 && c == '-' {
			neg = true
			continue
		}
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		return -n
	}
	return n
}

// Connectivity states: reporting, stale, unreachable, pending.
func (s *Store) decorateConnectivity(ctx context.Context, h *model.Host) {
	now := s.NowMS()
	last := h.LastHeartbeat
	if h.LastObservation > last {
		last = h.LastObservation
	}
	if last == 0 {
		h.Connectivity = "pending"
		return
	}
	stale, unreach := s.staleThresholds()
	age := now - last
	switch {
	case age <= stale:
		h.Connectivity = "reporting"
	case age <= unreach:
		h.Connectivity = "stale"
	default:
		h.Connectivity = "unreachable"
	}
}

// UpdateHostMetadata lets an administrator edit display fields.
func (s *Store) UpdateHostMetadata(ctx context.Context, id string, upd func(*model.Host)) (model.Host, error) {
	h, err := s.GetHost(ctx, id)
	if err != nil {
		return h, err
	}
	upd(&h)
	h.UpdatedAt = s.NowMS()
	tags, _ := json.Marshal(nonNilStrings(h.Tags))
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE hosts SET display_name=?, description=?, group_name=?, location=?, tags_json=?, sharing_paused=?, updated_at=? WHERE id=?`,
			h.DisplayName, h.Description, h.GroupName, h.Location, string(tags), boolInt(h.SharingPaused), h.UpdatedAt, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return h, err
	}
	return s.GetHost(ctx, id)
}

// HostIDForInstallation resolves an installation id to its host id.
func (s *Store) HostIDForInstallation(ctx context.Context, instID string) (string, error) {
	var id string
	err := s.rdb.QueryRowContext(ctx, `SELECT id FROM hosts WHERE installation_id = ?`, instID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// TouchHeartbeat updates liveness timestamps for a host.
func (s *Store) TouchHeartbeat(ctx context.Context, hostID string, ts int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET last_heartbeat = CASE WHEN last_heartbeat < ? THEN ? ELSE last_heartbeat END, updated_at = CASE WHEN updated_at < ? THEN ? ELSE updated_at END WHERE id = ?`, ts, ts, ts, ts, hostID)
		return err
	})
}

// SetHostPaused updates the master-side sharing state for a member host.
func (s *Store) SetHostPaused(ctx context.Context, hostID string, paused bool) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET sharing_paused = ?, updated_at = ? WHERE id = ?`, boolInt(paused), s.NowMS(), hostID)
		return err
	})
}

// NormalizeHostKey keeps strings trimmed for lookups.
func NormalizeHostKey(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
