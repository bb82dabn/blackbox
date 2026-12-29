package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
)

// RetentionPolicy controls automatic data expiry. Zero durations disable that
// category's expiry.
type RetentionPolicy struct {
	Raw             time.Duration
	OneMin          time.Duration
	FifteenMin      time.Duration
	Hourly          time.Duration
	Logs            time.Duration
	Processes       time.Duration
	Incidents       time.Duration
	Events          time.Duration
	Changes         time.Duration
	ServiceResults  time.Duration
	DirectoryUsage  time.Duration
	Receipts        time.Duration
	StorageCeiling  int64 // bytes; 0 = unlimited
}

// DefaultRetentionPolicy mirrors config defaults.
func DefaultRetentionPolicy() RetentionPolicy {
	return RetentionPolicy{
		Raw:            7 * 24 * time.Hour,
		OneMin:         30 * 24 * time.Hour,
		FifteenMin:     180 * 24 * time.Hour,
		Hourly:         365 * 24 * time.Hour,
		Logs:           7 * 24 * time.Hour,
		Processes:      7 * 24 * time.Hour,
		Incidents:      365 * 24 * time.Hour,
		Events:         90 * 24 * time.Hour,
		Changes:        90 * 24 * time.Hour,
		ServiceResults: 30 * 24 * time.Hour,
		DirectoryUsage: 30 * 24 * time.Hour,
		Receipts:       14 * 24 * time.Hour,
	}
}

type RetentionReport struct {
	Deleted map[string]int64 `json:"deleted"`
	BytesBefore int64        `json:"bytes_before"`
	BytesAfter  int64        `json:"bytes_after"`
	Emergency   bool         `json:"emergency,omitempty"`
}

// RunRetention deletes expired rows in bounded chunks. Incident summaries and
// evidence are preserved longer than raw data.
func (s *Store) RunRetention(ctx context.Context, p RetentionPolicy) (RetentionReport, error) {
	now := s.NowMS()
	rep := RetentionReport{Deleted: map[string]int64{}}
	rep.BytesBefore = s.StorageBytes()
	ms := func(d time.Duration) int64 {
		if d <= 0 {
			return 0
		}
		return d.Milliseconds()
	}
	cut := func(d time.Duration) int64 {
		if d <= 0 {
			return 0
		}
		return now - ms(d)
	}
	del := func(name, query string, args ...any) error {
		var total int64
		for {
			var n int64
			err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
				res, err := tx.ExecContext(ctx, query, args...)
				if err != nil {
					return err
				}
				n, _ = res.RowsAffected()
				return nil
			})
			if err != nil {
				return err
			}
			total += n
			if n == 0 || n < 5000 {
				break
			}
		}
		if total > 0 {
			rep.Deleted[name] += total
		}
		return nil
	}
	// Chunked deletes use a subquery limit to avoid long write locks.
	delChunk := func(name, table, where string, args ...any) error {
		q := `DELETE FROM ` + table + ` WHERE rowid IN (SELECT rowid FROM ` + table + ` WHERE ` + where + ` LIMIT 5000)`
		// WITHOUT ROWID tables need direct delete with LIMIT via key.
		return del(name, q, args...)
	}
	if c := cut(p.Raw); c > 0 {
		if err := del("host_samples", `DELETE FROM host_samples WHERE (host_id, ts) IN (SELECT host_id, ts FROM host_samples WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
		if err := del("fs_samples", `DELETE FROM fs_samples WHERE (host_id, ts, mount) IN (SELECT host_id, ts, mount FROM fs_samples WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
		if err := del("net_samples", `DELETE FROM net_samples WHERE (host_id, ts, interface) IN (SELECT host_id, ts, interface FROM net_samples WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
		if err := del("container_snapshots", `DELETE FROM container_snapshots WHERE (host_id, ts, container_id) IN (SELECT host_id, ts, container_id FROM container_snapshots WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
		if err := del("container_events", `DELETE FROM container_events WHERE (host_id, ts, container_id, action) IN (SELECT host_id, ts, container_id, action FROM container_events WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
		if err := del("rollups_5s", `DELETE FROM metric_rollups WHERE (host_id, metric, resolution_sec, entity, bucket_ts) IN (SELECT host_id, metric, resolution_sec, entity, bucket_ts FROM metric_rollups WHERE resolution_sec = 5 AND bucket_ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
		_ = delChunk
	}
	if c := cut(p.OneMin); c > 0 {
		if err := del("rollups_1m", `DELETE FROM metric_rollups WHERE (host_id, metric, resolution_sec, entity, bucket_ts) IN (SELECT host_id, metric, resolution_sec, entity, bucket_ts FROM metric_rollups WHERE resolution_sec = 60 AND bucket_ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.FifteenMin); c > 0 {
		if err := del("rollups_15m", `DELETE FROM metric_rollups WHERE (host_id, metric, resolution_sec, entity, bucket_ts) IN (SELECT host_id, metric, resolution_sec, entity, bucket_ts FROM metric_rollups WHERE resolution_sec = 900 AND bucket_ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.Hourly); c > 0 {
		if err := del("rollups_1h", `DELETE FROM metric_rollups WHERE (host_id, metric, resolution_sec, entity, bucket_ts) IN (SELECT host_id, metric, resolution_sec, entity, bucket_ts FROM metric_rollups WHERE resolution_sec = 3600 AND bucket_ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.Logs); c > 0 {
		if err := del("logs", `DELETE FROM log_entries WHERE id IN (SELECT id FROM log_entries WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.Processes); c > 0 {
		if err := del("processes", `DELETE FROM process_samples WHERE (host_id, ts, pid, start_ticks) IN (SELECT host_id, ts, pid, start_ticks FROM process_samples WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.Incidents); c > 0 {
		// Preserve active incidents; only expire old terminal ones.
		if err := del("incidents", `DELETE FROM incidents WHERE id IN (SELECT id FROM incidents WHERE status IN ('resolved','archived') AND COALESCE(end_ts, updated_ts) < ? LIMIT 1000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.Events); c > 0 {
		if err := del("events", `DELETE FROM events WHERE id IN (SELECT id FROM events WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.Changes); c > 0 {
		if err := del("changes", `DELETE FROM changes WHERE id IN (SELECT id FROM changes WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.ServiceResults); c > 0 {
		if err := del("service_check_results", `DELETE FROM service_check_results WHERE id IN (SELECT id FROM service_check_results WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.DirectoryUsage); c > 0 {
		if err := del("directory_usage", `DELETE FROM directory_usage WHERE (host_id, ts, path) IN (SELECT host_id, ts, path FROM directory_usage WHERE ts < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	if c := cut(p.Receipts); c > 0 {
		if err := del("ingest_receipts", `DELETE FROM ingest_receipts WHERE (source_id, stream, seq) IN (SELECT source_id, stream, seq FROM ingest_receipts WHERE received_at < ? LIMIT 5000)`, c); err != nil {
			return rep, err
		}
	}
	// Orphan evidence/notifications after incident expiry.
	_ = del("orphan_evidence", `DELETE FROM incident_evidence WHERE incident_id NOT IN (SELECT id FROM incidents)`)
	// Expired sessions.
	_, _ = s.PruneExpiredSessions(ctx)
	rep.BytesAfter = s.StorageBytes()
	return rep, nil
}

// StorageBytes approximates on-disk database usage including WAL/SHM.
func (s *Store) StorageBytes() int64 {
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(s.path + suffix); err == nil {
			total += fi.Size()
		}
	}
	return total
}

// StorageUsage summarizes database size and row counts.
type StorageUsage struct {
	DBPath        string           `json:"db_path"`
	DBBytes       int64            `json:"db_bytes"`
	WALBytes      int64            `json:"wal_bytes"`
	TotalBytes    int64            `json:"total_bytes"`
	RowCounts     map[string]int64 `json:"row_counts"`
	CeilingBytes  int64            `json:"ceiling_bytes,omitempty"`
	OverCeiling   bool             `json:"over_ceiling,omitempty"`
	RetentionDays map[string]int   `json:"retention_days"`
}

func (s *Store) StorageUsage(ctx context.Context, ceiling int64) (StorageUsage, error) {
	u := StorageUsage{DBPath: s.path, RowCounts: map[string]int64{}, CeilingBytes: ceiling, RetentionDays: map[string]int{}}
	for _, suf := range []string{"", "-wal", "-shm"} {
		if fi, err := os.Stat(s.path + suf); err == nil {
			if suf == "" {
				u.DBBytes = fi.Size()
			} else if suf == "-wal" {
				u.WALBytes = fi.Size()
			}
			u.TotalBytes += fi.Size()
		}
	}
	u.OverCeiling = ceiling > 0 && u.TotalBytes > ceiling
	tables := []string{"hosts", "host_samples", "fs_samples", "net_samples", "process_samples", "container_snapshots",
		"container_events", "events", "log_entries", "changes", "gaps", "incidents", "incident_evidence", "metric_rollups",
		"annotations", "notifications", "users", "fleet_members", "sync_outbox"}
	for _, t := range tables {
		var n int64
		if err := s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM `+t).Scan(&n); err == nil {
			u.RowCounts[t] = n
		}
	}
	return u, nil
}

// ApplyStorageEmergency frees lower-priority data when the configured storage
// ceiling is exceeded. Incident summaries and configuration are preserved.
func (s *Store) ApplyStorageEmergency(ctx context.Context, p RetentionPolicy) (bool, error) {
	if p.StorageCeiling <= 0 || s.StorageBytes() <= p.StorageCeiling {
		return false, nil
	}
	now := s.NowMS()
	// Step 1: drop logs older than 24h, process snapshots older than 24h.
	_ = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM log_entries WHERE id IN (SELECT id FROM log_entries WHERE ts < ? LIMIT 20000)`,
			`DELETE FROM process_samples WHERE (host_id, ts, pid, start_ticks) IN (SELECT host_id, ts, pid, start_ticks FROM process_samples WHERE ts < ? LIMIT 20000)`,
		} {
			if _, err := tx.ExecContext(ctx, q, now-24*3600*1000); err != nil {
				return err
			}
		}
		return nil
	})
	if s.StorageBytes() <= p.StorageCeiling {
		return true, nil
	}
	// Step 2: shrink raw metric retention to 24h and 1m rollups to 7d.
	emergency := p
	emergency.Raw = 24 * time.Hour
	emergency.OneMin = 7 * 24 * time.Hour
	emergency.Logs = 24 * time.Hour
	emergency.Processes = 24 * time.Hour
	_, err := s.RunRetention(ctx, emergency)
	if s.StorageBytes() <= p.StorageCeiling {
		return true, err
	}
	// Step 3: aggressive raw drop with full rollups intact.
	_ = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM host_samples WHERE (host_id, ts) IN (SELECT host_id, ts FROM host_samples WHERE ts < ? LIMIT 100000)`, now-6*3600*1000)
		return err
	})
	return true, err
}

// BackupTo creates a consistent SQLite backup using VACUUM INTO and records
// metadata + checksum.
func (s *Store) BackupTo(ctx context.Context, dest string) (BackupInfo, error) {
	if dest == "" {
		return BackupInfo{}, ErrValidation
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return BackupInfo{}, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return BackupInfo{}, err
	}
	if _, err := os.Stat(abs); err == nil {
		return BackupInfo{}, ErrConflict
	}
	// VACUUM INTO requires a literal path parameter is accepted.
	if _, err := s.wdb.ExecContext(ctx, `VACUUM INTO ?`, abs); err != nil {
		return BackupInfo{}, err
	}
	_ = os.Chmod(abs, 0o640)
	info, err := FileChecksum(abs)
	if err != nil {
		return BackupInfo{}, err
	}
	now := s.NowMS()
	info.TS = now
	info.Path = abs
	err = s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO backup_metadata(ts, path, size_bytes, sha256, note) VALUES (?,?,?,?,?)`,
			now, abs, info.SizeBytes, info.SHA256, "")
		return err
	})
	return info, err
}

type BackupInfo struct {
	TS        int64  `json:"ts"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

func FileChecksum(path string) (BackupInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return BackupInfo{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return BackupInfo{}, err
	}
	return BackupInfo{SizeBytes: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// ValidateBackup checks a backup file is a readable SQLite database.
func ValidateBackup(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Size() < 100 {
		return ErrValidation
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	hdr := make([]byte, 16)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return err
	}
	if string(hdr) != "SQLite format 3\x00" {
		return ErrValidation
	}
	return nil
}

// ListBackups returns recorded backups that still exist.
func (s *Store) ListBackups(ctx context.Context) ([]BackupInfo, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT ts, path, size_bytes, sha256 FROM backup_metadata ORDER BY ts DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BackupInfo{}
	for rows.Next() {
		var b BackupInfo
		if err := rows.Scan(&b.TS, &b.Path, &b.SizeBytes, &b.SHA256); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// RetentionPreview counts what would be deleted by the policy without deleting.
func (s *Store) RetentionPreview(ctx context.Context, p RetentionPolicy) (map[string]int64, error) {
	now := s.NowMS()
	out := map[string]int64{}
	type check struct {
		name string
		q    string
		ts   int64
	}
	cut := func(d time.Duration) int64 {
		if d <= 0 {
			return 0
		}
		return now - d.Milliseconds()
	}
	checks := []check{
		{"host_samples", `SELECT COUNT(1) FROM host_samples WHERE ts < ?`, cut(p.Raw)},
		{"process_samples", `SELECT COUNT(1) FROM process_samples WHERE ts < ?`, cut(p.Processes)},
		{"log_entries", `SELECT COUNT(1) FROM log_entries WHERE ts < ?`, cut(p.Logs)},
		{"rollups_1m", `SELECT COUNT(1) FROM metric_rollups WHERE resolution_sec=60 AND bucket_ts < ?`, cut(p.OneMin)},
		{"rollups_15m", `SELECT COUNT(1) FROM metric_rollups WHERE resolution_sec=900 AND bucket_ts < ?`, cut(p.FifteenMin)},
		{"rollups_1h", `SELECT COUNT(1) FROM metric_rollups WHERE resolution_sec=3600 AND bucket_ts < ?`, cut(p.Hourly)},
		{"incidents", `SELECT COUNT(1) FROM incidents WHERE status IN ('resolved','archived') AND COALESCE(end_ts, updated_ts) < ?`, cut(p.Incidents)},
	}
	for _, c := range checks {
		if c.ts <= 0 {
			continue
		}
		var n int64
		if err := s.rdb.QueryRowContext(ctx, c.q, c.ts).Scan(&n); err != nil {
			return nil, err
		}
		out[c.name] = n
	}
	return out, nil
}

// HostExists is a helper for authorization checks.
func (s *Store) HostExists(ctx context.Context, hostID string) bool {
	var n int
	_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM hosts WHERE id=?`, hostID).Scan(&n)
	return n > 0
}

// Ensure directory_usage helper has method for recorder to store directly.
func (s *Store) UpsertDirectoryUsage(ctx context.Context, hostID string, u model.DirectoryUsage) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		dirs, _ := json.Marshal(u.Dirs)
		_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO directory_usage(host_id, ts, path, bytes, file_count, dirs_json) VALUES (?,?,?,?,?,?)`,
			hostID, u.TS, u.Path, u.Bytes, u.FileCount, string(dirs))
		return err
	})
}
