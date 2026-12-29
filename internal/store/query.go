package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
)

// SeriesPoint is one aggregated time-series bucket.
type SeriesPoint struct {
	TS    int64   `json:"ts"`
	Avg   float64 `json:"avg"`
	Last  float64 `json:"last"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
	Count int64   `json:"count"`
}

// SeriesResult carries points plus the resolution used to aggregate them.
type SeriesResult struct {
	Metric           string        `json:"metric"`
	Entity           string        `json:"entity,omitempty"`
	ResolutionSec    int64         `json:"resolution_sec"`
	Points           []SeriesPoint `json:"points"`
	From             int64         `json:"from"`
	To               int64         `json:"to"`
}

func chooseResolution(from, to int64, requested int64) int64 {
	if requested > 0 {
		for _, r := range rollupResolutions {
			if r >= requested {
				return r
			}
		}
		return 3600
	}
	spanSec := (to - from) / 1000
	if spanSec <= 0 {
		return 5
	}
	const maxPoints = 1500
	for _, r := range rollupResolutions {
		if spanSec/r <= maxPoints {
			return r
		}
	}
	return 3600
}

// QuerySeries returns aggregated points for a metric/entity between from and
// to. Resolution is chosen automatically unless requested explicitly.
func (s *Store) QuerySeries(ctx context.Context, hostID, metric, entity string, from, to, requestedRes int64) (SeriesResult, error) {
	res := chooseResolution(from, to, requestedRes)
	rows, err := s.rdb.QueryContext(ctx, `
SELECT bucket_ts, sum / count, last, min, max, count
FROM metric_rollups
WHERE host_id = ? AND metric = ? AND resolution_sec = ? AND entity = ? AND bucket_ts >= ? AND bucket_ts <= ?
ORDER BY bucket_ts`, hostID, metric, res, entity, from, to)
	if err != nil {
		return SeriesResult{}, err
	}
	defer rows.Close()
	out := SeriesResult{Metric: metric, Entity: entity, ResolutionSec: res, From: from, To: to, Points: []SeriesPoint{}}
	for rows.Next() {
		var p SeriesPoint
		if err := rows.Scan(&p.TS, &p.Avg, &p.Last, &p.Min, &p.Max, &p.Count); err != nil {
			return out, err
		}
		out.Points = append(out.Points, p)
	}
	return out, rows.Err()
}

// QueryLatestSample returns the most recent host sample, or nil.
func (s *Store) QueryLatestSample(ctx context.Context, hostID string) (*model.HostSample, error) {
	return s.querySample(ctx, `SELECT ts, cpu_pct, cpu_user, cpu_system, cpu_iowait, cpu_steal, cpu_freq_mhz, core_pcts_json,
 load1, load5, load15, mem_total, mem_available, mem_used, mem_cached, mem_buffers, swap_total, swap_free,
 pressure_cpu, pressure_mem, pressure_io, proc_count, uptime_sec, temp_c, disk_read_bps, disk_write_bps,
 disk_iops, disk_latency_ms, net_rx_bps, net_tx_bps, disk_used_pct, disk_free_bytes, conntrack, boot_id, synthetic
 FROM host_samples WHERE host_id = ? ORDER BY ts DESC LIMIT 1`, hostID)
}

// QuerySampleAt returns the latest host sample at or before ts.
func (s *Store) QuerySampleAt(ctx context.Context, hostID string, ts int64) (*model.HostSample, error) {
	return s.querySample(ctx, `SELECT ts, cpu_pct, cpu_user, cpu_system, cpu_iowait, cpu_steal, cpu_freq_mhz, core_pcts_json,
 load1, load5, load15, mem_total, mem_available, mem_used, mem_cached, mem_buffers, swap_total, swap_free,
 pressure_cpu, pressure_mem, pressure_io, proc_count, uptime_sec, temp_c, disk_read_bps, disk_write_bps,
 disk_iops, disk_latency_ms, net_rx_bps, net_tx_bps, disk_used_pct, disk_free_bytes, conntrack, boot_id, synthetic
 FROM host_samples WHERE host_id = ? AND ts <= ? ORDER BY ts DESC LIMIT 1`, hostID, ts)
}

func (s *Store) querySample(ctx context.Context, q string, args ...any) (*model.HostSample, error) {
	row := s.rdb.QueryRowContext(ctx, q, args...)
	var sm model.HostSample
	var cores string
	var temp sql.NullFloat64
	var synthetic int
	err := row.Scan(&sm.TS, &sm.CPUPct, &sm.CPUUser, &sm.CPUSystem, &sm.CPUIOWait, &sm.CPUSteal, &sm.CPUFreqMHz, &cores,
		&sm.Load1, &sm.Load5, &sm.Load15, &sm.MemTotal, &sm.MemAvailable, &sm.MemUsed, &sm.MemCached, &sm.MemBuffers,
		&sm.SwapTotal, &sm.SwapFree, &sm.PressureCPU, &sm.PressureMem, &sm.PressureIO, &sm.ProcCount, &sm.UptimeSec,
		&temp, &sm.DiskReadBps, &sm.DiskWriteBps, &sm.DiskIOPS, &sm.DiskLatencyMs, &sm.NetRxBps, &sm.NetTxBps,
		&sm.DiskUsedPct, &sm.DiskFree, &sm.Conntrack, &sm.BootID, &synthetic)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if temp.Valid {
		v := temp.Float64
		sm.TempC = &v
	}
	_ = json.Unmarshal([]byte(cores), &sm.CorePcts)
	sm.Synthetic = synthetic != 0
	return &sm, nil
}

// QueryProcessesAt returns the latest process snapshot at or before ts.
func (s *Store) QueryProcessesAt(ctx context.Context, hostID string, ts int64, sortBy string, limit int) ([]model.ProcessSample, int64, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	var snapTS sql.NullInt64
	err := s.rdb.QueryRowContext(ctx, `SELECT MAX(ts) FROM process_samples WHERE host_id = ? AND ts <= ?`, hostID, ts).Scan(&snapTS)
	if err != nil || !snapTS.Valid {
		return []model.ProcessSample{}, 0, err
	}
	order := "rss_bytes DESC"
	switch sortBy {
	case "cpu":
		order = "cpu_pct DESC"
	case "name":
		order = "name ASC"
	case "pid":
		order = "pid ASC"
	}
	rows, err := s.rdb.QueryContext(ctx, `SELECT ts, boot_id, pid, ppid, start_ticks, name, state, cpu_pct, rss_bytes,
 io_read_bytes, io_write_bytes, container_id, service, synthetic
 FROM process_samples WHERE host_id = ? AND ts = ? ORDER BY `+order+` LIMIT ?`, hostID, snapTS.Int64, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.ProcessSample{}
	for rows.Next() {
		var p model.ProcessSample
		var st int64
		var syn int
		if err := rows.Scan(&p.TS, &p.BootID, &p.PID, &p.PPID, &st, &p.Name, &p.State, &p.CPUPct, &p.RSSBytes,
			&p.IOReadBytes, &p.IOWriteBytes, &p.ContainerID, &p.Service, &syn); err != nil {
			return nil, 0, err
		}
		if st > 0 {
			p.StartTicks = uint64(st)
		}
		p.HostID = hostID
		p.Synthetic = syn != 0
		out = append(out, p)
	}
	return out, snapTS.Int64, rows.Err()
}

// QueryContainersAt returns the latest snapshot per container at or before ts
// within lookbackMS. Containers not seen within lookback are omitted.
func (s *Store) QueryContainersAt(ctx context.Context, hostID string, ts int64, lookbackMS int64) ([]model.ContainerSnapshot, error) {
	if lookbackMS <= 0 {
		lookbackMS = 10 * 60 * 1000
	}
	minTS := ts - lookbackMS
	rows, err := s.rdb.QueryContext(ctx, `
SELECT c.host_id, c.ts, c.container_id, c.name, c.image, c.state, c.health, c.exit_code, c.restart_count,
 c.cpu_pct, c.mem_bytes, c.mem_limit, c.net_rx_bytes, c.net_tx_bytes, c.block_read_bytes, c.block_write_bytes,
 c.oom_killed, c.compose_project, c.ports, c.synthetic, c.image_id, c.cpu_limit, c.restart_policy
FROM container_snapshots c
JOIN (
  SELECT container_id, MAX(ts) AS mts FROM container_snapshots
  WHERE host_id = ? AND ts <= ? GROUP BY container_id
) latest ON latest.container_id = c.container_id AND latest.mts = c.ts
WHERE c.host_id = ? AND c.ts >= ?
ORDER BY c.name, c.container_id`, hostID, ts, hostID, minTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ContainerSnapshot{}
	for rows.Next() {
		c, err := scanContainer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func scanContainer(r rowScanner) (model.ContainerSnapshot, error) {
	var c model.ContainerSnapshot
	var oom, syn int
	err := r.Scan(&c.HostID, &c.TS, &c.ContainerID, &c.Name, &c.Image, &c.State, &c.Health, &c.ExitCode,
		&c.RestartCount, &c.CPUPct, &c.MemBytes, &c.MemLimit, &c.NetRxBytes, &c.NetTxBytes, &c.BlockRead,
		&c.BlockWrite, &oom, &c.ComposeProj, &c.Ports, &syn, &c.ImageID, &c.CPULimit, &c.RestartPolicy)
	if err != nil {
		return c, err
	}
	c.OOMKilled = oom != 0
	c.Synthetic = syn != 0
	return c, nil
}

// QueryContainerHistory returns snapshots and events for a container in range.
func (s *Store) QueryContainerHistory(ctx context.Context, hostID, containerID string, from, to int64) ([]model.ContainerSnapshot, []model.ContainerEvent, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT host_id, ts, container_id, name, image, state, health, exit_code, restart_count,
 cpu_pct, mem_bytes, mem_limit, net_rx_bytes, net_tx_bytes, block_read_bytes, block_write_bytes, oom_killed,
 compose_project, ports, synthetic, image_id, cpu_limit, restart_policy
FROM container_snapshots WHERE host_id = ? AND container_id = ? AND ts >= ? AND ts <= ? ORDER BY ts`, hostID, containerID, from, to)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var snaps []model.ContainerSnapshot
	for rows.Next() {
		c, err := scanContainer(rows)
		if err != nil {
			return nil, nil, err
		}
		snaps = append(snaps, c)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	erows, err := s.rdb.QueryContext(ctx, `SELECT host_id, ts, container_id, name, action, image, exit_code, severity, summary, synthetic
FROM container_events WHERE host_id = ? AND container_id = ? AND ts >= ? AND ts <= ? ORDER BY ts`, hostID, containerID, from, to)
	if err != nil {
		return snaps, nil, err
	}
	defer erows.Close()
	var events []model.ContainerEvent
	for erows.Next() {
		var e model.ContainerEvent
		var syn int
		if err := erows.Scan(&e.HostID, &e.TS, &e.ContainerID, &e.Name, &e.Action, &e.Image, &e.ExitCode, &e.Severity, &e.Summary, &syn); err != nil {
			return snaps, events, err
		}
		e.Synthetic = syn != 0
		events = append(events, e)
	}
	return snaps, events, erows.Err()
}

// QueryFilesystemsAt returns the latest filesystem usage per mount at or before ts.
func (s *Store) QueryFilesystemsAt(ctx context.Context, hostID string, ts int64) ([]model.FSSample, error) {
	rows, err := s.rdb.QueryContext(ctx, `
SELECT f.host_id, f.ts, f.mount, f.device, f.fs_type, f.total_bytes, f.used_bytes, f.free_bytes, f.used_pct,
 f.inode_total, f.inode_used, f.read_only, f.synthetic
FROM fs_samples f
JOIN (SELECT mount, MAX(ts) AS mts FROM fs_samples WHERE host_id = ? AND ts <= ? GROUP BY mount) l
 ON l.mount = f.mount AND l.mts = f.ts
WHERE f.host_id = ? AND f.ts >= ?
ORDER BY f.mount`, hostID, ts, hostID, ts-10*60*1000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.FSSample{}
	for rows.Next() {
		var f model.FSSample
		var ro, syn int
		if err := rows.Scan(&f.HostID, &f.TS, &f.Mount, &f.Device, &f.FSType, &f.TotalBytes, &f.UsedBytes, &f.FreeBytes,
			&f.UsedPct, &f.InodeTotal, &f.InodeUsed, &ro, &syn); err != nil {
			return nil, err
		}
		f.ReadOnly = ro != 0
		f.Synthetic = syn != 0
		out = append(out, f)
	}
	return out, rows.Err()
}

// QueryNetworksAt returns latest network interface samples at or before ts.
func (s *Store) QueryNetworksAt(ctx context.Context, hostID string, ts int64) ([]model.NetSample, error) {
	rows, err := s.rdb.QueryContext(ctx, `
SELECT n.host_id, n.ts, n.interface, n.rx_bps, n.tx_bps, n.rx_packets, n.tx_packets, n.rx_errors, n.tx_errors,
 n.rx_dropped, n.tx_dropped, n.up
FROM net_samples n
JOIN (SELECT interface, MAX(ts) AS mts FROM net_samples WHERE host_id = ? AND ts <= ? GROUP BY interface) l
 ON l.interface = n.interface AND l.mts = n.ts
WHERE n.host_id = ? AND n.ts >= ?
ORDER BY n.interface`, hostID, ts, hostID, ts-10*60*1000)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.NetSample{}
	for rows.Next() {
		var n model.NetSample
		var up int
		if err := rows.Scan(&n.HostID, &n.TS, &n.Interface, &n.RxBps, &n.TxBps, &n.RxPackets, &n.TxPackets,
			&n.RxErrors, &n.TxErrors, &n.RxDropped, &n.TxDropped, &up); err != nil {
			return nil, err
		}
		n.Up = up != 0
		out = append(out, n)
	}
	return out, rows.Err()
}

// QueryEvents returns events for a host in a time range, newest first.
func (s *Store) QueryEvents(ctx context.Context, hostID string, from, to int64, limit int) ([]model.Event, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := `SELECT id, host_id, ts, received_at, kind, severity, source, entity, title, summary, data_json, incident_id, synthetic
FROM events WHERE ts >= ? AND ts <= ?`
	args := []any{from, to}
	if hostID != "" {
		q += ` AND host_id = ?`
		args = append(args, hostID)
	}
	q += ` ORDER BY ts DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Event{}
	for rows.Next() {
		var e model.Event
		var data string
		var syn int
		if err := rows.Scan(&e.ID, &e.HostID, &e.TS, &e.ReceivedAt, &e.Kind, &e.Severity, &e.Source, &e.Entity,
			&e.Title, &e.Summary, &data, &e.IncidentID, &syn); err != nil {
			return nil, err
		}
		e.Synthetic = syn != 0
		if data != "" && data != "{}" {
			_ = json.Unmarshal([]byte(data), &e.Data)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// QueryChanges returns configuration/system changes in a range.
func (s *Store) QueryChanges(ctx context.Context, hostID string, from, to int64, kind string, limit int) ([]model.Change, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	q := `SELECT id, host_id, ts, kind, entity, summary, before_text, after_text, severity, source, entity_id
FROM changes WHERE ts >= ? AND ts <= ?`
	args := []any{from, to}
	if hostID != "" {
		q += ` AND host_id = ?`
		args = append(args, hostID)
	}
	if kind != "" {
		q += ` AND kind = ?`
		args = append(args, kind)
	}
	q += ` ORDER BY ts DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Change{}
	for rows.Next() {
		var c model.Change
		if err := rows.Scan(&c.ID, &c.HostID, &c.TS, &c.Kind, &c.Entity, &c.Summary, &c.Before, &c.After, &c.Severity, &c.Source, new(string)); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// QueryGaps returns recording gaps in a range.
func (s *Store) QueryGaps(ctx context.Context, hostID string, from, to int64) ([]model.Gap, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, host_id, start_ts, end_ts, source, reason, expected_samples, observed_samples
FROM gaps WHERE host_id = ? AND end_ts >= ? AND start_ts <= ? ORDER BY start_ts`, hostID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Gap{}
	for rows.Next() {
		var g model.Gap
		if err := rows.Scan(&g.ID, &g.HostID, &g.StartTS, &g.EndTS, &g.Source, &g.Reason, &g.Expected, &g.Observed); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// QueryContainerEvents returns lifecycle events in a range.
func (s *Store) QueryContainerEvents(ctx context.Context, hostID string, from, to int64, limit int) ([]model.ContainerEvent, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := s.rdb.QueryContext(ctx, `SELECT host_id, ts, container_id, name, action, image, exit_code, severity, summary, synthetic
FROM container_events WHERE host_id = ? AND ts >= ? AND ts <= ? ORDER BY ts DESC LIMIT ?`, hostID, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ContainerEvent{}
	for rows.Next() {
		var e model.ContainerEvent
		var syn int
		if err := rows.Scan(&e.HostID, &e.TS, &e.ContainerID, &e.Name, &e.Action, &e.Image, &e.ExitCode, &e.Severity, &e.Summary, &syn); err != nil {
			return nil, err
		}
		e.Synthetic = syn != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// Annotation CRUD.
func (s *Store) ListAnnotations(ctx context.Context, hostID string, from, to int64) ([]model.Annotation, error) {
	q := `SELECT id, host_id, ts, label, note, created_by, created_at, kind FROM annotations WHERE ts >= ? AND ts <= ?`
	args := []any{from, to}
	if hostID != "" {
		q += ` AND host_id = ?`
		args = append(args, hostID)
	}
	q += ` ORDER BY ts`
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Annotation{}
	for rows.Next() {
		var a model.Annotation
		if err := rows.Scan(&a.ID, &a.HostID, &a.TS, &a.Label, &a.Note, &a.CreatedBy, &a.CreatedAt, &a.Kind); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) CreateAnnotation(ctx context.Context, a *model.Annotation) error {
	if a.Kind == "" {
		a.Kind = "annotation"
	}
	a.CreatedAt = s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO annotations(host_id, ts, label, note, created_by, created_at, kind) VALUES(?,?,?,?,?,?,?)`,
			a.HostID, a.TS, a.Label, a.Note, a.CreatedBy, a.CreatedAt, a.Kind)
		if err != nil {
			return err
		}
		a.ID, _ = res.LastInsertId()
		return nil
	})
}

func (s *Store) DeleteAnnotation(ctx context.Context, id int64, hostID string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM annotations WHERE id = ? AND host_id = ?`, id, hostID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// LogQuery filters log searches.
type LogQuery struct {
	HostID      string
	From, To    int64
	Query       string
	Severity    string
	Source      string
	ContainerID string
	Limit       int
	BeforeID    int64
	AfterID     int64
	Ascending   bool
}

// QueryLogs performs full-text search (when Query is set) with filters.
func (s *Store) QueryLogs(ctx context.Context, q LogQuery) ([]model.LogEntry, error) {
	if q.Limit <= 0 || q.Limit > 1000 {
		q.Limit = 200
	}
	var sb strings.Builder
	args := []any{}
	if q.Query != "" {
		sb.WriteString(`SELECT l.id, l.host_id, l.ts, l.source, l.container_id, l.severity, l.message, l.redacted
FROM log_entries l JOIN log_fts f ON f.rowid = l.id WHERE log_fts MATCH ?`)
		args = append(args, sanitizeFTS(q.Query))
	} else {
		sb.WriteString(`SELECT l.id, l.host_id, l.ts, l.source, l.container_id, l.severity, l.message, l.redacted FROM log_entries l WHERE 1=1`)
	}
	if q.HostID != "" {
		sb.WriteString(` AND l.host_id = ?`)
		args = append(args, q.HostID)
	}
	if q.From > 0 {
		sb.WriteString(` AND l.ts >= ?`)
		args = append(args, q.From)
	}
	if q.To > 0 {
		sb.WriteString(` AND l.ts <= ?`)
		args = append(args, q.To)
	}
	if q.Severity != "" {
		sb.WriteString(` AND l.severity = ?`)
		args = append(args, q.Severity)
	}
	if q.Source != "" {
		sb.WriteString(` AND l.source = ?`)
		args = append(args, q.Source)
	}
	if q.ContainerID != "" {
		sb.WriteString(` AND l.container_id = ?`)
		args = append(args, q.ContainerID)
	}
	if q.BeforeID > 0 {
		sb.WriteString(` AND l.id < ?`)
		args = append(args, q.BeforeID)
	}
	if q.AfterID > 0 {
		sb.WriteString(` AND l.id > ?`)
		args = append(args, q.AfterID)
	}
	if q.Ascending {
		sb.WriteString(` ORDER BY l.ts ASC, l.id ASC LIMIT ?`)
	} else {
		sb.WriteString(` ORDER BY l.ts DESC, l.id DESC LIMIT ?`)
	}
	args = append(args, q.Limit)
	rows, err := s.rdb.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.LogEntry{}
	for rows.Next() {
		var l model.LogEntry
		var red int
		if err := rows.Scan(&l.ID, &l.HostID, &l.TS, &l.Source, &l.ContainerID, &l.Severity, &l.Message, &red); err != nil {
			return nil, err
		}
		l.Redacted = red != 0
		out = append(out, l)
	}
	return out, rows.Err()
}

func sanitizeFTS(q string) string {
	// Wrap plain terms safely; allow FTS operators already quoted.
	q = strings.TrimSpace(q)
	if q == "" {
		return `""`
	}
	if strings.ContainsAny(q, `"`) {
		return q
	}
	// Quote each token to avoid FTS syntax errors from punctuation.
	parts := strings.Fields(q)
	for i, p := range parts {
		p = strings.ReplaceAll(p, `"`, "")
		if p == "AND" || p == "OR" || p == "NOT" || strings.HasPrefix(p, "(") || strings.HasSuffix(p, ")") {
			continue
		}
		parts[i] = `"` + p + `"*`
	}
	return strings.Join(parts, " ")
}

// QueryLogContext returns entries around a given log id.
func (s *Store) QueryLogContext(ctx context.Context, hostID string, id int64, before, after int) ([]model.LogEntry, error) {
	if before <= 0 {
		before = 20
	}
	if after <= 0 {
		after = 20
	}
	var ts int64
	if err := s.rdb.QueryRowContext(ctx, `SELECT ts FROM log_entries WHERE id = ? AND host_id = ?`, id, hostID).Scan(&ts); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, host_id, ts, source, container_id, severity, message, redacted FROM (
 SELECT id, host_id, ts, source, container_id, severity, message, redacted FROM log_entries
 WHERE host_id = ? AND ts <= ? ORDER BY ts DESC, id DESC LIMIT ?
) ORDER BY ts ASC, id ASC`, hostID, ts, before+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.LogEntry
	for rows.Next() {
		var l model.LogEntry
		var red int
		if err := rows.Scan(&l.ID, &l.HostID, &l.TS, &l.Source, &l.ContainerID, &l.Severity, &l.Message, &red); err != nil {
			return nil, err
		}
		l.Redacted = red != 0
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows2, err := s.rdb.QueryContext(ctx, `SELECT id, host_id, ts, source, container_id, severity, message, redacted FROM log_entries
WHERE host_id = ? AND (ts > ? OR (ts = ? AND id > ?)) ORDER BY ts ASC, id ASC LIMIT ?`, hostID, ts, ts, id, after)
	if err != nil {
		return nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		var l model.LogEntry
		var red int
		if err := rows2.Scan(&l.ID, &l.HostID, &l.TS, &l.Source, &l.ContainerID, &l.Severity, &l.Message, &red); err != nil {
			return nil, err
		}
		l.Redacted = red != 0
		out = append(out, l)
	}
	return out, rows2.Err()
}
