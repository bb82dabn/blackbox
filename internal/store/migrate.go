package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/bb82dabn/blackbox/migrations"
)

type MigrationReport struct {
	Applied []int `json:"applied"`
	Current int   `json:"current"`
}

// runMigrations creates schema_migrations if needed, validates checksums of
// applied migrations and applies each pending migration in its own
// BEGIN IMMEDIATE transaction. SQLite DDL is transactional so failures roll
// back completely.
func runMigrations(ctx context.Context, db *sql.DB) (MigrationReport, error) {
	var rep MigrationReport
	// Create tracking table outside the per-migration transaction. It is
	// idempotent and harmless if it already exists.
	if _, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  checksum TEXT NOT NULL,
  applied_at INTEGER NOT NULL
)`); err != nil {
		return rep, fmt.Errorf("create schema_migrations: %w", err)
	}
	migs, err := migrations.All()
	if err != nil {
		return rep, err
	}
	type applied struct {
		name, checksum string
	}
	existing := map[int]applied{}
	rows, err := db.QueryContext(ctx, `SELECT version, name, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var v int
		var a applied
		if err := rows.Scan(&v, &a.name, &a.checksum); err != nil {
			rows.Close()
			return rep, err
		}
		existing[v] = a
	}
	if err := rows.Close(); err != nil {
		return rep, err
	}
	for _, m := range migs {
		if a, ok := existing[m.Version]; ok {
			if a.checksum != m.Checksum {
				return rep, fmt.Errorf("migration %04d_%s checksum mismatch: database has a different already-applied file", m.Version, m.Name)
			}
			if m.Version > rep.Current {
				rep.Current = m.Version
			}
			continue
		}
		if err := applyMigration(ctx, db, m); err != nil {
			return rep, fmt.Errorf("migration %04d_%s failed: %w", m.Version, m.Name, err)
		}
		rep.Applied = append(rep.Applied, m.Version)
		rep.Current = m.Version
	}
	return rep, nil
}

func applyMigration(ctx context.Context, db *sql.DB, m migrations.Migration) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	rollback := func() {
		_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
	}
	if _, err := conn.ExecContext(ctx, m.SQL); err != nil {
		rollback()
		return err
	}
	if _, err := conn.ExecContext(ctx,
		`INSERT INTO schema_migrations(version, name, checksum, applied_at) VALUES(?,?,?,?)`,
		m.Version, m.Name, m.Checksum, time.Now().UTC().UnixMilli()); err != nil {
		rollback()
		return err
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		_ = err
		rollback()
		return err
	}
	return nil
}

// migrateInTxForTest applies a raw SQL migration inside a transaction using a
// caller-provided transaction helper. Exposed only to package tests.
func applyMigrationSQL(ctx context.Context, tx *sql.Tx, m migrations.Migration) error {
	if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
		return err
	}
	return nil
}

// placeholder to keep errors import used if refactored.
var _ = errors.New
