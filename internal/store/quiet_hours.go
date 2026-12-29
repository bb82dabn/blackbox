package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
)

// ListQuietHours returns configured quiet-hour schedules.
func (s *Store) ListQuietHours(ctx context.Context) ([]model.QuietHours, error) {
	rows, err := s.rdb.QueryContext(ctx, `SELECT id, user_id, start_minute, end_minute, timezone, enabled FROM quiet_hours ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.QuietHours{}
	for rows.Next() {
		var q model.QuietHours
		var en int
		if err := rows.Scan(&q.ID, &q.UserID, &q.StartMinute, &q.EndMinute, &q.Timezone, &en); err != nil {
			return nil, err
		}
		q.Enabled = en != 0
		out = append(out, q)
	}
	return out, rows.Err()
}

// CreateQuietHours validates and stores a quiet-hours schedule.
func (s *Store) CreateQuietHours(ctx context.Context, q *model.QuietHours) error {
	if q.StartMinute < 0 || q.StartMinute > 1439 || q.EndMinute < 0 || q.EndMinute > 1439 {
		return fmt.Errorf("%w: start/end minute must be 0-1439", ErrValidation)
	}
	tz := strings.TrimSpace(q.Timezone)
	if tz == "" {
		tz = "UTC"
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("%w: invalid timezone %q", ErrValidation, tz)
	}
	if q.ID == "" {
		id, err := secure.HexToken(12)
		if err != nil {
			return err
		}
		q.ID = id
	}
	q.Timezone = tz
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO quiet_hours(id, user_id, start_minute, end_minute, timezone, enabled) VALUES (?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET user_id=excluded.user_id, start_minute=excluded.start_minute, end_minute=excluded.end_minute,
 timezone=excluded.timezone, enabled=excluded.enabled`,
			q.ID, q.UserID, q.StartMinute, q.EndMinute, tz, boolInt(q.Enabled))
		return err
	})
}

// DeleteQuietHours removes a quiet-hours schedule.
func (s *Store) DeleteQuietHours(ctx context.Context, id string) error {
	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM quiet_hours WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
	return err
}

// InQuietHours reports whether any enabled quiet-hours schedule covers the
// given UTC instant, interpreted in the schedule's timezone. Overnight ranges
// (start > end) wrap across midnight.
func (s *Store) InQuietHours(ctx context.Context, ts int64) bool {
	rows, err := s.rdb.QueryContext(ctx, `SELECT start_minute, end_minute, timezone FROM quiet_hours WHERE enabled = 1`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var start, end int
		var tz string
		if err := rows.Scan(&start, &end, &tz); err != nil {
			continue
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			loc = time.UTC
		}
		t := time.UnixMilli(ts).In(loc)
		minute := t.Hour()*60 + t.Minute()
		if start == end {
			// Degenerate range: treat as full-day quiet period.
			return true
		}
		if start < end {
			if minute >= start && minute < end {
				return true
			}
		} else {
			if minute >= start || minute < end {
				return true
			}
		}
	}
	return false
}

// QuietHoursByID is a small helper for handlers.
func (s *Store) QuietHoursByID(ctx context.Context, id string) (model.QuietHours, error) {
	all, err := s.ListQuietHours(ctx)
	if err != nil {
		return model.QuietHours{}, err
	}
	for _, q := range all {
		if q.ID == id {
			return q, nil
		}
	}
	return model.QuietHours{}, ErrNotFound
}

