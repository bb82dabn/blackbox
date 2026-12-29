package store

import (
	"context"
	"database/sql"
	"fmt"
)

// withWriteTx runs fn in a single writer transaction. The writer pool has one
// connection and BEGIN IMMEDIATE prevents SQLITE_BUSY mid-transaction races.
func (s *Store) withWriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.wdb.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func nullInt64(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}
