package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
)

// Finding is the analyzer's proposed incident state change.
type Finding struct {
	HostID              string
	DedupeKey           string
	RuleID              string
	GroupID             string
	Title               string
	Category            string
	Description         string
	Severity            string
	Status              string // active, recovering, resolved
	StartTS             int64
	EndTS               int64
	DetectedTS          int64
	Confidence          int
	ConfidenceExpl      string
	Causes              []model.Cause
	Steps               []string
	AffectedContainers  []string
	AffectedServices    []string
	AffectedProcesses   []string
	Evidence            []model.Evidence
	Synthetic           bool
}

// ApplyFinding creates or updates an incident episode deterministically.
// Returns the incident id and whether it was newly created.
func (s *Store) ApplyFinding(ctx context.Context, f Finding) (string, bool, error) {
	if f.HostID == "" || f.DedupeKey == "" || f.Title == "" {
		return "", false, fmt.Errorf("%w: host, dedupe key and title required", ErrValidation)
	}
	if f.Severity == "" || !model.ValidSeverity(f.Severity) {
		f.Severity = "warning"
	}
	if f.DetectedTS == 0 {
		f.DetectedTS = s.NowMS()
	}
	now := s.NowMS()
	var id string
	created := false
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var existingID, status, causesJSON string
		var startTS int64
		err := tx.QueryRowContext(ctx, `SELECT id, status, start_ts, causes_json FROM incidents
WHERE host_id = ? AND dedupe_key = ? AND status IN ('detected','active','recovering') LIMIT 1`, f.HostID, f.DedupeKey).Scan(&existingID, &status, &startTS, &causesJSON)
		if errors.Is(err, sql.ErrNoRows) {
			if f.Status == "resolved" || f.Status == "recovering" {
				// Nothing active to resolve.
				return nil
			}
			newID, gerr := secure.HexToken(12)
			if gerr != nil {
				return gerr
			}
			id = newID
			created = true
			var hist int
			_ = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM incidents WHERE host_id = ? AND dedupe_key = ? AND status IN ('resolved','archived')`, f.HostID, f.DedupeKey).Scan(&hist)
			sev := f.Severity
			start := f.StartTS
			if start == 0 {
				start = f.DetectedTS
			}
			if err := insertIncidentTx(ctx, tx, incidentRow{
				ID: id, HostID: f.HostID, OriginHostID: f.HostID, Title: f.Title, Category: f.Category,
				Description: f.Description, Severity: sev, Status: "detected", StartTS: start,
				DetectedTS: f.DetectedTS, UpdatedTS: now, Confidence: f.Confidence,
				ConfidenceExpl: f.ConfidenceExpl, Causes: f.Causes, Steps: f.Steps,
				AffectedContainers: f.AffectedContainers, AffectedServices: f.AffectedServices,
				AffectedProcesses: f.AffectedProcesses, HistoricalCount: hist, RuleID: f.RuleID,
				GroupID: f.GroupID, DedupeKey: f.DedupeKey, Synthetic: f.Synthetic,
			}); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			id = existingID
			// Merge causes preserving operator feedback by label.
			oldCauses := []model.Cause{}
			_ = json.Unmarshal([]byte(causesJSON), &oldCauses)
			feedback := map[string]string{}
			for _, c := range oldCauses {
				if c.Feedback != "" {
					feedback[c.Label] = c.Feedback
				}
			}
			for i := range f.Causes {
				if fb, ok := feedback[f.Causes[i].Label]; ok {
					f.Causes[i].Feedback = fb
				}
			}
			causes, _ := json.Marshal(nonNilCauses(f.Causes))
			steps, _ := json.Marshal(nonNilStrings(f.Steps))
			cont, _ := json.Marshal(nonNilStrings(f.AffectedContainers))
			svc, _ := json.Marshal(nonNilStrings(f.AffectedServices))
			proc, _ := json.Marshal(nonNilStrings(f.AffectedProcesses))
			newStatus := status
			if newStatus == "detected" {
				newStatus = "active"
			}
			switch f.Status {
			case "resolved":
				newStatus = "resolved"
			case "recovering":
				if newStatus != "resolved" {
					newStatus = "recovering"
				}
			case "active":
				if newStatus == "recovering" {
					newStatus = "active"
				}
			}
			endTS := any(nil)
			if newStatus == "resolved" {
				if f.EndTS > 0 {
					endTS = f.EndTS
				} else if f.StartTS > 0 {
					endTS = f.StartTS
				} else {
					endTS = now
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET title=?, category=?, description=?, severity=?,
 status=?, end_ts=?, updated_ts=?, confidence=?, confidence_explanation=?, causes_json=?, steps_json=?,
 affected_containers_json=?, affected_services_json=?, affected_processes_json=?,
 rule_id=CASE WHEN ? != '' THEN ? ELSE rule_id END, group_id=CASE WHEN ? != '' THEN ? ELSE group_id END
WHERE id=?`,
				f.Title, f.Category, f.Description, f.Severity, newStatus, endTS, now, f.Confidence,
				f.ConfidenceExpl, string(causes), string(steps), string(cont), string(svc), string(proc),
				f.RuleID, f.RuleID, f.GroupID, f.GroupID, id); err != nil {
				return err
			}
		}
		// Insert evidence idempotently.
		for _, ev := range f.Evidence {
			key := fmt.Sprintf("%s|%d|%s", ev.Kind, ev.TS, ev.Label)
			relation := ev.Relation
			if relation == "" {
				relation = "confirmed"
			}
			_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incident_evidence
(incident_id, kind, ts, label, detail, ref_id, observed, relation, dedupe_key)
VALUES (?,?,?,?,?,?,?,?,?)`, id, ev.Kind, ev.TS, ev.Label, ev.Detail, ev.RefID, boolInt(ev.Observed), relation, key)
			if err != nil {
				return err
			}
		}
		return nil
	})
	return id, created, err
}

type incidentRow struct {
	ID                 string
	HostID             string
	OriginHostID       string
	Title              string
	Category           string
	Description        string
	Severity           string
	Status             string
	StartTS            int64
	EndTS              *int64
	DetectedTS         int64
	UpdatedTS          int64
	Confidence         int
	ConfidenceExpl     string
	Causes             []model.Cause
	Steps              []string
	AffectedContainers []string
	AffectedServices   []string
	AffectedProcesses  []string
	Notes              string
	ResolutionNotes    string
	AcknowledgedAt     *int64
	AcknowledgedBy     string
	ArchivedAt         *int64
	HistoricalCount    int
	RuleID             string
	GroupID            string
	DedupeKey          string
	Synthetic          bool
}

func insertIncidentTx(ctx context.Context, tx *sql.Tx, r incidentRow) error {
	causes, _ := json.Marshal(nonNilCauses(r.Causes))
	steps, _ := json.Marshal(nonNilStrings(r.Steps))
	cont, _ := json.Marshal(nonNilStrings(r.AffectedContainers))
	svc, _ := json.Marshal(nonNilStrings(r.AffectedServices))
	proc, _ := json.Marshal(nonNilStrings(r.AffectedProcesses))
	_, err := tx.ExecContext(ctx, `INSERT INTO incidents
(id, host_id, origin_host_id, title, category, description, severity, status, start_ts, end_ts,
 detected_ts, updated_ts, confidence, confidence_explanation, causes_json, steps_json,
 affected_containers_json, affected_services_json, affected_processes_json, notes, resolution_notes,
 acknowledged_at, acknowledged_by, archived_at, historical_count, rule_id, group_id, dedupe_key, synthetic, synced_updated_ts)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.HostID, r.OriginHostID, r.Title, r.Category, r.Description, r.Severity, r.Status, r.StartTS, r.EndTS,
		r.DetectedTS, r.UpdatedTS, r.Confidence, r.ConfidenceExpl, string(causes), string(steps),
		string(cont), string(svc), string(proc), r.Notes, r.ResolutionNotes, r.AcknowledgedAt, r.AcknowledgedBy,
		r.ArchivedAt, r.HistoricalCount, r.RuleID, r.GroupID, r.DedupeKey, boolInt(r.Synthetic), 0)
	return err
}

const incidentColumns = `i.id, i.host_id, i.origin_host_id, i.title, i.category, i.description, i.severity, i.status,
 i.start_ts, i.end_ts, i.detected_ts, i.updated_ts, i.confidence, i.confidence_explanation, i.causes_json,
 i.steps_json, i.affected_containers_json, i.affected_services_json, i.affected_processes_json, i.notes,
 i.resolution_notes, i.acknowledged_at, i.acknowledged_by, i.archived_at, i.historical_count, i.rule_id,
 i.group_id, i.dedupe_key, i.synthetic, COALESCE(h.display_name, h.hostname, '')`

func scanIncident(r rowScanner) (model.Incident, error) {
	var inc model.Incident
	var causes, steps, cont, svc, proc string
	var ackAt, archivedAt sql.NullInt64
	var syn int
	err := r.Scan(&inc.ID, &inc.HostID, &inc.OriginHostID, &inc.Title, &inc.Category, &inc.Description,
		&inc.Severity, &inc.Status, &inc.StartTS, &inc.EndTS, &inc.DetectedTS, &inc.UpdatedTS,
		&inc.Confidence, &inc.ConfidenceExpl, &causes, &steps, &cont, &svc, &proc, &inc.Notes,
		&inc.ResolutionNotes, &ackAt, &inc.AcknowledgedBy, &archivedAt, &inc.HistoricalCount,
		&inc.RuleID, &inc.GroupID, &inc.DedupeKey, &syn, &inc.HostName)
	if err != nil {
		return inc, err
	}
	_ = json.Unmarshal([]byte(causes), &inc.Causes)
	_ = json.Unmarshal([]byte(steps), &inc.Steps)
	_ = json.Unmarshal([]byte(cont), &inc.AffectedContainers)
	_ = json.Unmarshal([]byte(svc), &inc.AffectedServices)
	_ = json.Unmarshal([]byte(proc), &inc.AffectedProcesses)
	inc.AcknowledgedAt = nullInt64(ackAt)
	inc.ArchivedAt = nullInt64(archivedAt)
	inc.Synthetic = syn != 0
	if inc.EndTS != nil {
		inc.DurationMs = *inc.EndTS - inc.StartTS
	} else {
		inc.DurationMs = 0
	}
	return inc, nil
}

// IncidentFilter filters incident listing.
type IncidentFilter struct {
	HostID   string
	Status   string
	Severity string
	From, To int64
	Limit    int
}

func (s *Store) ListIncidents(ctx context.Context, f IncidentFilter) ([]model.Incident, error) {
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	q := `SELECT ` + incidentColumns + ` FROM incidents i LEFT JOIN hosts h ON h.id = i.host_id WHERE 1=1`
	var args []any
	if f.HostID != "" {
		q += ` AND i.host_id = ?`
		args = append(args, f.HostID)
	}
	if f.Status != "" {
		if f.Status == "active" {
			q += ` AND i.status IN ('detected','active','recovering')`
		} else {
			q += ` AND i.status = ?`
			args = append(args, f.Status)
		}
	}
	if f.Severity != "" {
		q += ` AND i.severity = ?`
		args = append(args, f.Severity)
	}
	if f.From > 0 {
		q += ` AND (i.end_ts IS NULL OR i.end_ts >= ?)`
		args = append(args, f.From)
	}
	if f.To > 0 {
		q += ` AND i.start_ts <= ?`
		args = append(args, f.To)
	}
	q += ` ORDER BY i.start_ts DESC LIMIT ?`
	args = append(args, f.Limit)
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Incident{}
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

// GetIncident loads an incident with evidence.
func (s *Store) GetIncident(ctx context.Context, id string) (model.Incident, error) {
	row := s.rdb.QueryRowContext(ctx, `SELECT `+incidentColumns+` FROM incidents i LEFT JOIN hosts h ON h.id = i.host_id WHERE i.id = ?`, id)
	inc, err := scanIncident(row)
	if errors.Is(err, sql.ErrNoRows) {
		return inc, ErrNotFound
	}
	if err != nil {
		return inc, err
	}
	evRows, err := s.rdb.QueryContext(ctx, `SELECT id, kind, ts, label, detail, ref_id, observed, relation
FROM incident_evidence WHERE incident_id = ? ORDER BY ts`, id)
	if err != nil {
		return inc, err
	}
	defer evRows.Close()
	for evRows.Next() {
		var ev model.Evidence
		var obs int
		if err := evRows.Scan(&ev.ID, &ev.Kind, &ev.TS, &ev.Label, &ev.Detail, &ev.RefID, &obs, &ev.Relation); err != nil {
			return inc, err
		}
		ev.Observed = obs != 0
		inc.Evidence = append(inc.Evidence, ev)
	}
	return inc, evRows.Err()
}

// ActiveIncidentsAt returns incidents overlapping a timestamp.
func (s *Store) ActiveIncidentsAt(ctx context.Context, hostIDs []string, ts int64) ([]model.Incident, error) {
	q := `SELECT ` + incidentColumns + ` FROM incidents i LEFT JOIN hosts h ON h.id = i.host_id
WHERE i.start_ts <= ? AND (i.end_ts IS NULL OR i.end_ts >= ?) AND i.status != 'archived'`
	args := []any{ts, ts}
	if len(hostIDs) > 0 {
		q += ` AND i.host_id IN (` + placeholders(len(hostIDs)) + `)`
		for _, h := range hostIDs {
			args = append(args, h)
		}
	}
	q += ` ORDER BY i.severity DESC, i.start_ts`
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Incident{}
	for rows.Next() {
		inc, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inc)
	}
	return out, rows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("?,", n-1) + "?"
}

// IncidentWorkflowUpdate contains operator-owned mutations.
type IncidentWorkflowUpdate struct {
	Status          *string
	Notes           *string
	ResolutionNotes *string
	Ack             *bool
	Archived        *bool
	Actor           string
	CauseLabel      string
	CauseFeedback   string // confirmed, rejected, ""
}

// UpdateIncidentWorkflow applies audited operator changes.
func (s *Store) UpdateIncidentWorkflow(ctx context.Context, id string, u IncidentWorkflowUpdate) (model.Incident, error) {
	now := s.NowMS()
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		var status string
		var ackBy string
		var causesJSON string
		err := tx.QueryRowContext(ctx, `SELECT status, acknowledged_by, causes_json FROM incidents WHERE id = ?`, id).Scan(&status, &ackBy, &causesJSON)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if u.Status != nil {
			valid := map[string]bool{"detected": true, "active": true, "recovering": true, "resolved": true, "archived": true}
			if !valid[*u.Status] {
				return fmt.Errorf("%w: invalid status", ErrValidation)
			}
			status = *u.Status
		}
		if u.Ack != nil {
			if *u.Ack {
				if _, err := tx.ExecContext(ctx, `UPDATE incidents SET acknowledged_at = ?, acknowledged_by = ? WHERE id = ?`, now, u.Actor, id); err != nil {
					return err
				}
				ackBy = u.Actor
			} else {
				if _, err := tx.ExecContext(ctx, `UPDATE incidents SET acknowledged_at = NULL, acknowledged_by = '' WHERE id = ?`, id); err != nil {
					return err
				}
				ackBy = ""
			}
		}
		if u.Archived != nil {
			if *u.Archived {
				if _, err := tx.ExecContext(ctx, `UPDATE incidents SET archived_at = ?, status = 'archived' WHERE id = ?`, now, id); err != nil {
					return err
				}
				status = "archived"
			} else {
				if _, err := tx.ExecContext(ctx, `UPDATE incidents SET archived_at = NULL, status = CASE WHEN status = 'archived' THEN 'resolved' ELSE status END WHERE id = ?`, id); err != nil {
					return err
				}
				if status == "archived" {
					status = "resolved"
				}
			}
		}
		if u.CauseLabel != "" {
			causes := []model.Cause{}
			_ = json.Unmarshal([]byte(causesJSON), &causes)
			for i := range causes {
				if causes[i].Label == u.CauseLabel {
					causes[i].Feedback = u.CauseFeedback
				}
			}
			b, _ := json.Marshal(causes)
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET causes_json = ? WHERE id = ?`, string(b), id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE incidents SET status = ?, updated_ts = ? WHERE id = ?`, status, now, id); err != nil {
			return err
		}
		if u.Notes != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET notes = ? WHERE id = ?`, *u.Notes, id); err != nil {
				return err
			}
		}
		if u.ResolutionNotes != nil {
			if _, err := tx.ExecContext(ctx, `UPDATE incidents SET resolution_notes = ? WHERE id = ?`, *u.ResolutionNotes, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return model.Incident{}, err
	}
	return s.GetIncident(ctx, id)
}

// IncidentForNotification is minimal data needed to enqueue notifications.
type IncidentNotification struct {
	IncidentID string
	HostID     string
	Title      string
	Severity   string
	Category   string
	Status     string
	StartTS    int64
}
