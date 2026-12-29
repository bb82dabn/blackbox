package store

import (
	"context"
	"database/sql"
	"errors"
)

type RecorderSource struct {
	ID          string `json:"id"`
	HostID      string `json:"host_id"`
	Name        string `json:"name"`
	TokenPrefix string `json:"token_prefix"`
	Kind        string `json:"kind"`
	Revoked     bool   `json:"revoked"`
	CreatedAt   int64  `json:"created_at"`
	LastSeenAt  int64  `json:"last_seen_at"`
}

func (s *Store) ListRecorderSources(ctx context.Context, hostID string) ([]RecorderSource, error) {
	q := `SELECT id, host_id, name, token_prefix, kind, revoked, created_at, last_seen_at FROM recorder_sources`
	var args []any
	if hostID != "" {
		q += ` WHERE host_id = ?`
		args = append(args, hostID)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := s.rdb.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecorderSource{}
	for rows.Next() {
		var r RecorderSource
		var rev int
		if err := rows.Scan(&r.ID, &r.HostID, &r.Name, &r.TokenPrefix, &r.Kind, &rev, &r.CreatedAt, &r.LastSeenAt); err != nil {
			return nil, err
		}
		r.Revoked = rev != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) RevokeRecorderSource(ctx context.Context, id string) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE recorder_sources SET revoked = 1 WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

var _ = errors.New
