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

// --- Alert rules ---

const alertRuleCols = `id, name, host_id, metric, operator, threshold, duration_sec, severity, category,
 title_template, enabled, cooldown_sec, created_by, created_at, updated_at`

func scanAlertRule(r rowScanner) (model.AlertRule, error) {
	var a model.AlertRule
	var enabled int
	err := r.Scan(&a.ID, &a.Name, &a.HostID, &a.Metric, &a.Operator, &a.Threshold, &a.DurationSec, &a.Severity,
		&a.Category, &a.TitleTemplate, &enabled, &a.CooldownSec, &a.CreatedBy, &a.CreatedAt, &a.UpdatedAt)
	a.Enabled = enabled != 0
	return a, err
}

func (s *Store) ListAlertRules(ctx context.Context) ([]model.AlertRule, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT `+alertRuleCols+` FROM alert_rules ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.AlertRule{}
	for rows.Next() {
		a, err := scanAlertRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAlertRule(ctx context.Context, id string) (model.AlertRule, error) {
	a, err := scanAlertRule(s.rdb.QueryRowContext(ctx, `SELECT `+alertRuleCols+` FROM alert_rules WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

func (s *Store) CreateAlertRule(ctx context.Context, a *model.AlertRule) error {
	if a.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		a.ID = id
	}
	if !model.ValidSeverity(a.Severity) {
		a.Severity = "warning"
	}
	if a.Category == "" {
		a.Category = "threshold"
	}
	if a.DurationSec <= 0 {
		a.DurationSec = 60
	}
	if a.CooldownSec <= 0 {
		a.CooldownSec = 3600
	}
	a.CreatedAt, a.UpdatedAt = s.NowMS(), s.NowMS()
	if a.Operator == "" {
		a.Operator = "<"
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO alert_rules
(id, name, host_id, metric, operator, threshold, duration_sec, severity, category, title_template, enabled, cooldown_sec, created_by, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.Name, a.HostID, a.Metric, a.Operator, a.Threshold, a.DurationSec,
			a.Severity, a.Category, a.TitleTemplate, boolInt(a.Enabled), a.CooldownSec, a.CreatedBy, a.CreatedAt, a.UpdatedAt)
		return err
	})
}

func (s *Store) UpdateAlertRule(ctx context.Context, a model.AlertRule) (model.AlertRule, error) {
	a.UpdatedAt = s.NowMS()
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE alert_rules SET name=?, host_id=?, metric=?, operator=?, threshold=?, duration_sec=?,
 severity=?, category=?, title_template=?, enabled=?, cooldown_sec=?, updated_at=? WHERE id=?`,
			a.Name, a.HostID, a.Metric, a.Operator, a.Threshold, a.DurationSec, a.Severity, a.Category, a.TitleTemplate,
			boolInt(a.Enabled), a.CooldownSec, a.UpdatedAt, a.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return a, err
	}
	return s.GetAlertRule(ctx, a.ID)
}

func (s *Store) DeleteAlertRule(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM alert_rules WHERE id=?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM alert_state WHERE rule_id=?`, id)
		return err
	})
}

// --- Notification channels ---

func (s *Store) ListChannels(ctx context.Context) ([]model.NotificationChannel, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, name, type, config_json, enabled, min_severity, created_at, updated_at FROM notification_channels ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.NotificationChannel{}
	for rows.Next() {
		var c model.NotificationChannel
		var cfg string
		var enabled int
		if err := rows.Scan(&c.ID, &c.Name, &c.Type, &cfg, &enabled, &c.MinSeverity, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, err
		}
		c.Enabled = enabled != 0
		_ = json.Unmarshal([]byte(cfg), &c.Config)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetChannel(ctx context.Context, id string) (model.NotificationChannel, error) {
	var c model.NotificationChannel
	var cfg string
	var enabled int
	err := s.rdb.QueryRowContext(ctx, `SELECT id, name, type, config_json, enabled, min_severity, created_at, updated_at FROM notification_channels WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &c.Type, &cfg, &enabled, &c.MinSeverity, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	if err != nil {
		return c, err
	}
	c.Enabled = enabled != 0
	_ = json.Unmarshal([]byte(cfg), &c.Config)
	return c, nil
}

func (s *Store) CreateChannel(ctx context.Context, c *model.NotificationChannel) error {
	if c.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		c.ID = id
	}
	if c.MinSeverity == "" {
		c.MinSeverity = "warning"
	}
	now := s.NowMS()
	c.CreatedAt, c.UpdatedAt = now, now
	cfg, _ := json.Marshal(c.Config)
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO notification_channels(id, name, type, config_json, enabled, min_severity, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?)`, c.ID, c.Name, c.Type, string(cfg), boolInt(c.Enabled), c.MinSeverity, now, now)
		return err
	})
}

func (s *Store) UpdateChannel(ctx context.Context, c model.NotificationChannel) (model.NotificationChannel, error) {
	cfg, _ := json.Marshal(c.Config)
	now := s.NowMS()
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE notification_channels SET name=?, type=?, config_json=?, enabled=?, min_severity=?, updated_at=? WHERE id=?`,
			c.Name, c.Type, string(cfg), boolInt(c.Enabled), c.MinSeverity, now, c.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return c, err
	}
	return s.GetChannel(ctx, c.ID)
}

func (s *Store) DeleteChannel(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM notification_channels WHERE id=?`, id)
		return err
	})
}

// --- Notifications ---

func (s *Store) EnqueueNotification(ctx context.Context, n *model.Notification) error {
	now := s.NowMS()
	if n.CreatedAt == 0 {
		n.CreatedAt = now
	}
	if n.Status == "" {
		n.Status = "pending"
	}
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM notifications WHERE status = 'sent' AND created_at < ?`, now-30*24*3600*1000); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO notifications(incident_id, channel_id, channel_name, status, error, title, body,
 created_at, dedupe_key, updated_at, severity, host_id)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, n.IncidentID, n.ChannelID, n.ChannelName, n.Status, n.Error, n.Title, n.Body,
			n.CreatedAt, n.DedupeKey, now, n.Severity, n.HostID)
		if err != nil {
			return err
		}
		n.ID, _ = res.LastInsertId()
		return nil
	})
}

func (s *Store) ListNotifications(ctx context.Context, limit int) ([]model.Notification, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, incident_id, host_id, channel_id, channel_name, status, error, title, body,
 created_at, delivered_at, dedupe_key, attempts, next_attempt_at, severity FROM notifications ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Notification{}
	for rows.Next() {
		var n model.Notification
		var delivered sql.NullInt64
		if err := rows.Scan(&n.ID, &n.IncidentID, &n.HostID, &n.ChannelID, &n.ChannelName, &n.Status, &n.Error, &n.Title, &n.Body,
			&n.CreatedAt, &delivered, &n.DedupeKey, &n.Attempts, &n.NextAttemptAt, &n.Severity); err != nil {
			return nil, err
		}
		if delivered.Valid { n.DeliveredAt = delivered.Int64 }
		out = append(out, n)
	}
	return out, rows.Err()
}

// DueNotifications returns pending/failed notifications ready for delivery.
func (s *Store) DueNotifications(ctx context.Context, now int64, limit int) ([]model.Notification, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, incident_id, host_id, channel_id, channel_name, status, error, title, body,
 created_at, delivered_at, dedupe_key, attempts, next_attempt_at, severity
FROM notifications WHERE status IN ('pending','failed') AND next_attempt_at <= ? AND attempts < 6 ORDER BY created_at LIMIT ?`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Notification{}
	for rows.Next() {
		var n model.Notification
		var delivered sql.NullInt64
		if err := rows.Scan(&n.ID, &n.IncidentID, &n.HostID, &n.ChannelID, &n.ChannelName, &n.Status, &n.Error, &n.Title, &n.Body,
			&n.CreatedAt, &delivered, &n.DedupeKey, &n.Attempts, &n.NextAttemptAt, &n.Severity); err != nil {
			return nil, err
		}
		if delivered.Valid { n.DeliveredAt = delivered.Int64 }
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) MarkNotificationSent(ctx context.Context, id int64) error {
	now := s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE notifications SET status='sent', delivered_at=?, error='', updated_at=? WHERE id=?`, now, now, id)
		return err
	})
}

func (s *Store) MarkNotificationFailed(ctx context.Context, id int64, errMsg string, nextAttemptAt int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE notifications SET status='failed', attempts = attempts + 1, error=?, next_attempt_at=?, updated_at=? WHERE id=?`,
			errMsg, nextAttemptAt, s.NowMS(), id)
		return err
	})
}

// --- Maintenance windows ---

func (s *Store) ListMaintenanceWindows(ctx context.Context) ([]model.MaintenanceWindow, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, name, host_id, starts_at, ends_at, suppress_notifications, created_at FROM maintenance_windows ORDER BY starts_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.MaintenanceWindow{}
	for rows.Next() {
		var m model.MaintenanceWindow
		var sup int
		if err := rows.Scan(&m.ID, &m.Name, &m.HostID, &m.StartsAt, &m.EndsAt, &sup, &m.CreatedAt); err != nil {
			return nil, err
		}
		m.SuppressNotifications = sup != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) CreateMaintenanceWindow(ctx context.Context, m *model.MaintenanceWindow) error {
	if m.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		m.ID = id
	}
	m.CreatedAt = s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO maintenance_windows(id, name, host_id, starts_at, ends_at, suppress_notifications, created_at)
VALUES (?,?,?,?,?,?,?)`, m.ID, m.Name, m.HostID, m.StartsAt, m.EndsAt, boolInt(m.SuppressNotifications), m.CreatedAt)
		return err
	})
}

func (s *Store) DeleteMaintenanceWindow(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM maintenance_windows WHERE id=?`, id)
		return err
	})
}

// InMaintenanceWindow reports whether notifications should be suppressed for
// a host at time ts.
func (s *Store) InMaintenanceWindow(ctx context.Context, hostID string, ts int64) bool {
	var n int
	_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM maintenance_windows WHERE starts_at <= ? AND ends_at >= ? AND (host_id = '' OR host_id = ?) AND suppress_notifications = 1`,
		ts, ts, hostID).Scan(&n)
	return n > 0
}

// --- Alert state ---

type AlertState struct {
	RuleID         string
	HostID         string
	State          string
	FirstBreachAt  int64
	LastEvalAt     int64
	LastValue      float64
	IncidentID     string
	LastNotifiedAt int64
}

func (s *Store) GetAlertState(ctx context.Context, ruleID, hostID string) (AlertState, error) {
	var a AlertState
	err := s.rdb.QueryRowContext(ctx, `SELECT rule_id, host_id, state, first_breach_at, last_eval_at, last_value, incident_id, last_notified_at
FROM alert_state WHERE rule_id=? AND host_id=?`, ruleID, hostID).Scan(&a.RuleID, &a.HostID, &a.State, &a.FirstBreachAt,
		&a.LastEvalAt, &a.LastValue, &a.IncidentID, &a.LastNotifiedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return AlertState{RuleID: ruleID, HostID: hostID, State: "ok"}, nil
	}
	return a, err
}

func (s *Store) SaveAlertState(ctx context.Context, a AlertState) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO alert_state(rule_id, host_id, state, first_breach_at, last_eval_at, last_value, incident_id, last_notified_at)
VALUES (?,?,?,?,?,?,?,?)
ON CONFLICT(rule_id, host_id) DO UPDATE SET state=excluded.state, first_breach_at=excluded.first_breach_at,
 last_eval_at=excluded.last_eval_at, last_value=excluded.last_value, incident_id=excluded.incident_id, last_notified_at=excluded.last_notified_at`,
			a.RuleID, a.HostID, a.State, a.FirstBreachAt, a.LastEvalAt, a.LastValue, a.IncidentID, a.LastNotifiedAt)
		return err
	})
}

// --- Service checks ---

const serviceCheckCols = `id, host_id, name, kind, target, interval_sec, timeout_ms, expected_status, response_threshold_ms,
 retries, enabled, maintenance_window_id, created_at, updated_at`

func scanServiceCheck(r rowScanner) (model.ServiceCheck, error) {
	var c model.ServiceCheck
	var enabled int
	err := r.Scan(&c.ID, &c.HostID, &c.Name, &c.Kind, &c.Target, &c.IntervalSec, &c.TimeoutMs, &c.ExpectedStatus,
		&c.ResponseThresholdMs, &c.Retries, &enabled, &c.MaintenanceWindowID, &c.CreatedAt, &c.UpdatedAt)
	c.Enabled = enabled != 0
	return c, err
}

func (s *Store) ListServiceChecks(ctx context.Context, hostID string) ([]model.ServiceCheck, error) {
	q := `SELECT ` + serviceCheckCols + ` FROM service_checks`
	var args []any
	if hostID != "" {
		q += ` WHERE host_id = '' OR host_id = ?`
		args = append(args, hostID)
	}
	q += ` ORDER BY name`
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ServiceCheck{}
	for rows.Next() {
		c, err := scanServiceCheck(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CreateServiceCheck(ctx context.Context, c *model.ServiceCheck) error {
	if c.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		c.ID = id
	}
	if c.IntervalSec <= 0 {
		c.IntervalSec = 30
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = 5000
	}
	if c.ExpectedStatus == 0 {
		c.ExpectedStatus = 200
	}
	if c.Retries <= 0 {
		c.Retries = 1
	}
	now := s.NowMS()
	c.CreatedAt, c.UpdatedAt = now, now
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO service_checks
(id, host_id, name, kind, target, interval_sec, timeout_ms, expected_status, response_threshold_ms, retries, enabled, maintenance_window_id, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, c.ID, c.HostID, c.Name, c.Kind, c.Target, c.IntervalSec, c.TimeoutMs,
			c.ExpectedStatus, c.ResponseThresholdMs, c.Retries, boolInt(c.Enabled), c.MaintenanceWindowID, now, now)
		return err
	})
}

func (s *Store) UpdateServiceCheck(ctx context.Context, c model.ServiceCheck) (model.ServiceCheck, error) {
	now := s.NowMS()
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE service_checks SET host_id=?, name=?, kind=?, target=?, interval_sec=?, timeout_ms=?,
 expected_status=?, response_threshold_ms=?, retries=?, enabled=?, maintenance_window_id=?, updated_at=? WHERE id=?`,
			c.HostID, c.Name, c.Kind, c.Target, c.IntervalSec, c.TimeoutMs, c.ExpectedStatus, c.ResponseThresholdMs,
			c.Retries, boolInt(c.Enabled), c.MaintenanceWindowID, now, c.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return c, err
	}
	cs, err := s.ListServiceChecks(ctx, "")
	if err != nil {
		return c, err
	}
	for _, x := range cs {
		if x.ID == c.ID {
			return x, nil
		}
	}
	return c, ErrNotFound
}

func (s *Store) DeleteServiceCheck(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM service_checks WHERE id=?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM service_check_results WHERE check_id=?`, id)
		return err
	})
}

func (s *Store) InsertServiceResult(ctx context.Context, r *model.ServiceCheckResult) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO service_check_results(check_id, host_id, ts, ok, latency_ms, status_code, error, cert_expiry_ts)
VALUES (?,?,?,?,?,?,?,?)`, r.CheckID, r.HostID, r.TS, boolInt(r.OK), r.LatencyMs, r.StatusCode, r.Error, r.CertExpiryTS)
		return err
	})
}

// LatestServiceStates returns each check's latest result at or before ts.
func (s *Store) LatestServiceStates(ctx context.Context, hostID string, ts int64) ([]ServiceState, error) {
	checks, err := s.ListServiceChecks(ctx, hostID)
	if err != nil {
		return nil, err
	}
	out := make([]ServiceState, 0, len(checks))
	for _, c := range checks {
		st := ServiceState{Check: c}
		var ok, status int
		var resTS int64
		var latency float64
		var errMsg string
		var certExpiry int64
		err := s.rdb.QueryRowContext(ctx, `SELECT ts, ok, latency_ms, status_code, error, cert_expiry_ts FROM service_check_results
WHERE check_id = ? AND ts <= ? ORDER BY ts DESC LIMIT 1`, c.ID, ts).Scan(&resTS, &ok, &latency, &status, &errMsg, &certExpiry)
		if err == nil {
			st.HasResult = true
			st.LastTS = resTS
			st.OK = ok != 0
			st.LatencyMs = latency
			st.StatusCode = status
			st.Error = errMsg
			st.CertExpiryTS = certExpiry
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		// Availability over last 24h.
		var total, okCount int
		_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(SUM(ok),0) FROM service_check_results WHERE check_id=? AND ts >= ? AND ts <= ?`,
			c.ID, ts-24*3600*1000, ts).Scan(&total, &okCount)
		st.Samples24h = total
		if total > 0 {
			st.Uptime24h = 100 * float64(okCount) / float64(total)
		}
		out = append(out, st)
	}
	return out, nil
}

type ServiceState struct {
	Check         model.ServiceCheck `json:"check"`
	HasResult     bool               `json:"has_result"`
	LastTS        int64              `json:"last_ts,omitempty"`
	OK            bool               `json:"ok"`
	LatencyMs     float64            `json:"latency_ms,omitempty"`
	StatusCode    int                `json:"status_code,omitempty"`
	Error         string             `json:"error,omitempty"`
	CertExpiryTS  int64              `json:"cert_expiry_ts,omitempty"`
	Samples24h    int                `json:"samples_24h"`
	Uptime24h     float64            `json:"uptime_24h"`
}

func (s *Store) QueryServiceResults(ctx context.Context, checkID string, from, to int64, limit int) ([]model.ServiceCheckResult, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, check_id, host_id, ts, ok, latency_ms, status_code, error, cert_expiry_ts
FROM service_check_results WHERE check_id=? AND ts>=? AND ts<=? ORDER BY ts DESC LIMIT ?`, checkID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ServiceCheckResult{}
	for rows.Next() {
		var r model.ServiceCheckResult
		var ok int
		if err := rows.Scan(&r.ID, &r.CheckID, &r.HostID, &r.TS, &ok, &r.LatencyMs, &r.StatusCode, &r.Error, &r.CertExpiryTS); err != nil {
			return nil, err
		}
		r.OK = ok != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// Service dependencies.
func (s *Store) ListServiceDependencies(ctx context.Context) ([]model.ServiceDependency, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, source_service, target_service, source_host_id, target_host_id, description, created_at FROM service_dependencies ORDER BY source_service`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ServiceDependency{}
	for rows.Next() {
		var d model.ServiceDependency
		if err := rows.Scan(&d.ID, &d.SourceService, &d.TargetService, &d.SourceHostID, &d.TargetHostID, &d.Description, &d.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) CreateServiceDependency(ctx context.Context, d *model.ServiceDependency) error {
	if d.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		d.ID = id
	}
	d.CreatedAt = s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO service_dependencies(id, source_service, target_service, source_host_id, target_host_id, description, created_at)
VALUES (?,?,?,?,?,?,?)`, d.ID, d.SourceService, d.TargetService, d.SourceHostID, d.TargetHostID, d.Description, d.CreatedAt)
		return err
	})
}

func (s *Store) DeleteServiceDependency(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM service_dependencies WHERE id=?`, id)
		return err
	})
}

// --- Directory monitoring ---

func (s *Store) ListDirectoryConfigs(ctx context.Context, hostID string) ([]model.DirectoryConfig, error) {
	q := `SELECT id, host_id, path, max_depth, interval_sec, enabled, created_at FROM directory_configs`
	var args []any
	if hostID != "" {
		q += ` WHERE host_id='' OR host_id=?`
		args = append(args, hostID)
	}
	q += ` ORDER BY path`
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.DirectoryConfig{}
	for rows.Next() {
		var d model.DirectoryConfig
		var en int
		if err := rows.Scan(&d.ID, &d.HostID, &d.Path, &d.MaxDepth, &d.IntervalSec, &en, &d.CreatedAt); err != nil {
			return nil, err
		}
		d.Enabled = en != 0
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) CreateDirectoryConfig(ctx context.Context, d *model.DirectoryConfig) error {
	if d.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		d.ID = id
	}
	if d.MaxDepth <= 0 {
		d.MaxDepth = 2
	}
	if d.IntervalSec <= 0 {
		d.IntervalSec = 900
	}
	d.CreatedAt = s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO directory_configs(id, host_id, path, max_depth, interval_sec, enabled, created_at) VALUES (?,?,?,?,?,?,?)`,
			d.ID, d.HostID, d.Path, d.MaxDepth, d.IntervalSec, boolInt(d.Enabled), d.CreatedAt)
		return err
	})
}

func (s *Store) DeleteDirectoryConfig(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM directory_configs WHERE id=?`, id)
		return err
	})
}

func (s *Store) QueryDirectoryUsage(ctx context.Context, hostID, path string, from, to int64, limit int) ([]model.DirectoryUsage, error) {
	if limit <= 0 {
		limit = 100
	}
	q := `SELECT host_id, ts, path, bytes, file_count, dirs_json FROM directory_usage WHERE host_id=? AND ts>=? AND ts<=?`
	args := []any{hostID, from, to}
	if path != "" {
		q += ` AND path=?`
		args = append(args, path)
	}
	q += ` ORDER BY ts DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.DirectoryUsage{}
	for rows.Next() {
		var d model.DirectoryUsage
		var dirs string
		if err := rows.Scan(&d.HostID, &d.TS, &d.Path, &d.Bytes, &d.FileCount, &dirs); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(dirs), &d.Dirs)
		out = append(out, d)
	}
	return out, rows.Err()
}

// --- Log sources ---

func (s *Store) ListLogSources(ctx context.Context, hostID string) ([]model.LogSource, error) {
	q := `SELECT id, host_id, name, kind, path, container_id, enabled, redaction_profile, created_at, updated_at FROM log_sources`
	var args []any
	if hostID != "" {
		q += ` WHERE host_id='' OR host_id=?`
		args = append(args, hostID)
	}
	q += ` ORDER BY name`
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.LogSource{}
	for rows.Next() {
		var l model.LogSource
		var en int
		if err := rows.Scan(&l.ID, &l.HostID, &l.Name, &l.Kind, &l.Path, &l.ContainerID, &en, &l.RedactionProfile, &l.CreatedAt, &l.UpdatedAt); err != nil {
			return nil, err
		}
		l.Enabled = en != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) CreateLogSource(ctx context.Context, l *model.LogSource) error {
	if l.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		l.ID = id
	}
	if l.RedactionProfile == "" {
		l.RedactionProfile = "default"
	}
	now := s.NowMS()
	l.CreatedAt, l.UpdatedAt = now, now
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO log_sources(id, host_id, name, kind, path, container_id, enabled, redaction_profile, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?)`, l.ID, l.HostID, l.Name, l.Kind, l.Path, l.ContainerID, boolInt(l.Enabled), l.RedactionProfile, now, now)
		return err
	})
}

func (s *Store) DeleteLogSource(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM log_sources WHERE id=?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM log_checkpoints WHERE source_id=?`, id)
		return err
	})
}

type LogCheckpoint struct {
	SourceID    string
	Offset      int64
	Inode       int64
	Fingerprint string
}

func (s *Store) GetLogCheckpoint(ctx context.Context, sourceID string) (LogCheckpoint, error) {
	lp := LogCheckpoint{SourceID: sourceID}
	err := s.rdb.QueryRowContext(ctx, `SELECT offset, inode, fingerprint FROM log_checkpoints WHERE source_id=?`, sourceID).Scan(&lp.Offset, &lp.Inode, &lp.Fingerprint)
	if errors.Is(err, sql.ErrNoRows) {
		return lp, nil
	}
	return lp, err
}

func (s *Store) SetLogCheckpoint(ctx context.Context, lp LogCheckpoint) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO log_checkpoints(source_id, offset, inode, fingerprint, updated_at) VALUES (?,?,?,?,?)
ON CONFLICT(source_id) DO UPDATE SET offset=excluded.offset, inode=excluded.inode, fingerprint=excluded.fingerprint, updated_at=excluded.updated_at`,
			lp.SourceID, lp.Offset, lp.Inode, lp.Fingerprint, s.NowMS())
		return err
	})
}

// --- Fleet outbox drain helpers used by sync workers tests ---

func (s *Store) CountOutbox(ctx context.Context, stream string) (int, error) {
	var n int
	err := s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM sync_outbox WHERE stream=? AND status IN ('pending','failed')`, stream).Scan(&n)
	return n, err
}

// --- Host-level misc ---

// LatestObservationTS returns newest observation ts for a host across metrics.
func (s *Store) LatestObservationTS(ctx context.Context, hostID string) int64 {
	var ts sql.NullInt64
	_ = s.rdb.QueryRowContext(ctx, `SELECT MAX(ts) FROM host_samples WHERE host_id=?`, hostID).Scan(&ts)
	return ts.Int64
}

// QueryContainerLogs returns logs tagged with a container id.
func (s *Store) QueryContainerLogs(ctx context.Context, hostID, containerID string, from, to int64, limit int) ([]model.LogEntry, error) {
	return s.QueryLogs(ctx, LogQuery{HostID: hostID, ContainerID: containerID, From: from, To: to, Limit: limit})
}

func normalizeKind(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// CountLogsBetween counts logs for a host in a time window.
func (s *Store) CountLogsBetween(ctx context.Context, hostID string, from, to int64) (int64, error) {
	var n int64
	err := s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM log_entries WHERE host_id=? AND ts>=? AND ts<=?`, hostID, from, to).Scan(&n)
	return n, err
}

// HasNotificationDedupe reports whether a notification with this dedupe key exists.
func (s *Store) HasNotificationDedupe(ctx context.Context, key string) bool {
	if key == "" {
		return false
	}
	var n int
	_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM notifications WHERE dedupe_key = ?`, key).Scan(&n)
	return n > 0
}

// UpdateMemberClockOffset stores an estimated clock offset for a member host.
func (s *Store) UpdateMemberClockOffset(ctx context.Context, hostID string, offsetMS int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET clock_offset_ms = ?, updated_at = ? WHERE id = ?`, offsetMS, s.NowMS(), hostID)
		return err
	})
}

// QueryProcessSnapshotTS returns the latest process snapshot timestamp at/before ts.
func (s *Store) QueryProcessSnapshotTS(ctx context.Context, hostID string, ts int64) int64 {
	var v sql.NullInt64
	_ = s.rdb.QueryRowContext(ctx, `SELECT MAX(ts) FROM process_samples WHERE host_id=? AND ts<=?`, hostID, ts).Scan(&v)
	return v.Int64
}

// CountSamplesInRange counts host samples in a range for coverage calculations.
func (s *Store) CountSamplesInRange(ctx context.Context, hostID string, from, to int64) int {
	var n int
	_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM host_samples WHERE host_id=? AND ts>=? AND ts<=?`, hostID, from, to).Scan(&n)
	return n
}
