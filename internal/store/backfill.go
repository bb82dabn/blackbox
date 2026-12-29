package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/bb82dabn/blackbox/internal/model"
)

func scanBackfillJob(r rowScanner) (model.BackfillJob, error) {
	var j model.BackfillJob
	var cats string
	err := r.Scan(&j.ID, &j.HostID, &j.FromTS, &j.ToTS, &cats, &j.Status, &j.EstimatedBytes,
		&j.TransferredBytes, &j.TotalBatches, &j.SentBatches, &j.Error, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return j, err
	}
	_ = json.Unmarshal([]byte(cats), &j.Categories)
	return j, nil
}

const backfillCols = `id, host_id, from_ts, to_ts, categories_json, status, estimated_bytes, transferred_bytes,
 total_batches, sent_batches, error, created_at, updated_at`

func (s *Store) ListBackfillJobs(ctx context.Context, hostID string) ([]model.BackfillJob, error) {
	q := `SELECT ` + backfillCols + ` FROM backfill_jobs`
	var args []any
	if hostID != "" {
		q += ` WHERE host_id = ?`
		args = append(args, hostID)
	}
	q += ` ORDER BY created_at DESC LIMIT 100`
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.BackfillJob{}
	for rows.Next() {
		j, err := scanBackfillJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

func (s *Store) GetBackfillJob(ctx context.Context, id string) (model.BackfillJob, error) {
	j, err := scanBackfillJob(s.rdb.QueryRowContext(ctx, `SELECT `+backfillCols+` FROM backfill_jobs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return j, ErrNotFound
	}
	return j, err
}

func (s *Store) UpdateBackfillJob(ctx context.Context, j model.BackfillJob) error {
	j.UpdatedAt = s.NowMS()
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE backfill_jobs SET status=?, estimated_bytes=?, transferred_bytes=?, total_batches=?,
 sent_batches=?, error=?, updated_at=? WHERE id=?`, j.Status, j.EstimatedBytes, j.TransferredBytes, j.TotalBatches,
			j.SentBatches, j.Error, j.UpdatedAt, j.ID)
		return err
	})
}

func (s *Store) NextBackfillJob(ctx context.Context) (*model.BackfillJob, error) {
	j, err := scanBackfillJob(s.rdb.QueryRowContext(ctx, `SELECT `+backfillCols+` FROM backfill_jobs WHERE status = 'pending' ORDER BY created_at LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (s *Store) CancelBackfillJob(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE backfill_jobs SET status='cancelled', updated_at=? WHERE id=? AND status IN ('pending','running')`, s.NowMS(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// EstimateBackfillBytes returns a rough transfer estimate for the selected
// categories and time range.
func (s *Store) EstimateBackfillBytes(ctx context.Context, hostID string, from, to int64, cats []string) int64 {
	var total int64
	has := func(c string) bool {
		for _, x := range cats {
			if x == c {
				return true
			}
		}
		return false
	}
	if has(model.CatMetrics) {
		var n int64
		_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM host_samples WHERE host_id=? AND ts>=? AND ts<=?`, hostID, from, to).Scan(&n)
		total += n * 220
		_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM fs_samples WHERE host_id=? AND ts>=? AND ts<=?`, hostID, from, to).Scan(&n)
		total += n * 180
	}
	if has(model.CatLogs) {
		var n int64
		_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM log_entries WHERE host_id=? AND ts>=? AND ts<=?`, hostID, from, to).Scan(&n)
		total += n * 140
	}
	if has(model.CatProcesses) {
		var n int64
		_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM process_samples WHERE host_id=? AND ts>=? AND ts<=?`, hostID, from, to).Scan(&n)
		total += n * 120
	}
	if has(model.CatContainers) {
		var n int64
		_ = s.rdb.QueryRowContext(ctx, `SELECT COUNT(1) FROM container_snapshots WHERE host_id=? AND ts>=? AND ts<=?`, hostID, from, to).Scan(&n)
		total += n * 200
	}
	return total
}

// BackfillAllowedCategories intersects requested categories with the current
// sharing policy and all historical policy snapshots so previously excluded
// categories are never uploaded automatically.
func (s *Store) BackfillAllowedCategories(ctx context.Context, hostID string, requested []string) ([]string, error) {
	norm, err := model.NormalizeCategories(requested)
	if err != nil {
		return nil, err
	}
	// Current policy from settings (member-side) and/or fleet member record.
	current := map[string]bool{}
	if v, err := s.GetSetting(ctx, SetSharedCategories); err == nil && v != "" {
		var cats []string
		if json.Unmarshal([]byte(v), &cats) == nil {
			for _, c := range cats {
				current[c] = true
			}
		}
	}
	if len(current) == 0 {
		if m, err := s.ListFleetMembers(ctx); err == nil {
			for _, mem := range m {
				if mem.HostID == hostID || mem.ID == hostID {
					for _, c := range mem.SharedCategories {
						current[c] = true
					}
				}
			}
		}
	}
	if len(current) == 0 {
		for _, c := range model.DefaultSharedCategories {
			current[c] = true
		}
	}
	// Intersect with every historical policy snapshot, if any.
	rows, err := s.rdb.QueryContext(ctx, `SELECT categories_json FROM sync_policy_history`)
	if err == nil {
		defer rows.Close()
		var snapshots [][]string
		for rows.Next() {
			var cj string
			if err := rows.Scan(&cj); err == nil {
				var cats []string
				if json.Unmarshal([]byte(cj), &cats) == nil {
					snapshots = append(snapshots, cats)
				}
			}
		}
		for _, snap := range snapshots {
			set := map[string]bool{}
			for _, c := range snap {
				set[c] = true
			}
			for c := range current {
				if !set[c] {
					delete(current, c)
				}
			}
		}
	}
	var out []string
	for _, c := range norm {
		if current[c] {
			out = append(out, c)
		}
	}
	return out, nil
}

// PausedIntervals returns pause exclusion intervals overlapping a range.
func (s *Store) PausedIntervals(ctx context.Context, hostID string, from, to int64) ([]struct{ Start, End int64 }, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT start_ts, end_ts FROM sync_exclusions WHERE host_id=? AND reason='paused' AND end_ts >= ? AND start_ts <= ? ORDER BY start_ts`, hostID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []struct{ Start, End int64 }
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			return nil, err
		}
		out = append(out, struct{ Start, End int64 }{a, b})
	}
	return out, rows.Err()
}
