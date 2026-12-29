package store

import (
	"context"
	"database/sql"

	"github.com/bb82dabn/blackbox/internal/secure"
)

// UpdateFleetMemberClock stores an approximate one-way clock offset estimate.
func (s *Store) UpdateFleetMemberClock(ctx context.Context, memberID, hostID string, offsetMS int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE fleet_members SET clock_offset_ms = ? WHERE id = ?`, offsetMS, memberID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE hosts SET clock_offset_ms = ?, updated_at = ? WHERE id = ?`, offsetMS, s.NowMS(), hostID)
		return err
	})
}

// TouchMemberSeen updates liveness without marking a batch received.
func (s *Store) TouchMemberSeen(ctx context.Context, memberID string, now int64) error {
	return s.withWriteTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE fleet_members SET last_seen_at = ?,
 first_sync_at = CASE WHEN first_sync_at = 0 THEN ? ELSE first_sync_at END WHERE id = ?`, now, now, memberID)
		return err
	})
}

// MemberTokenState reports whether a bearer token belongs to a revoked member.
func (s *Store) MemberTokenState(ctx context.Context, token string) (found, revoked bool) {
	var status string
	err := s.rdb.QueryRowContext(ctx, `SELECT status FROM fleet_members WHERE credential_hash = ?`, secure.HashToken(token)).Scan(&status)
	if err != nil {
		return false, false
	}
	return true, status != "active"
}
