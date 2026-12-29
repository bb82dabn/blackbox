// Package store owns all SQLite access for BlackBox. It exposes focused
// methods per domain and never leaks raw *sql.Tx to callers.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
	"golang.org/x/sys/unix"

	"github.com/bb82dabn/blackbox/migrations"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrConflict   = errors.New("conflict")
	ErrForbidden  = errors.New("forbidden")
	ErrValidation = errors.New("validation")
)

type Options struct {
	Path string
	Now  func() time.Time
}

type Store struct {
	path     string
	wdb      *sql.DB
	rdb      *sql.DB
	now      func() time.Time
	lockFile *os.File
	mu       sync.Mutex
	closed   bool
}

// NowMS returns the current UTC Unix millisecond timestamp.
func (s *Store) NowMS() int64 { return s.now().UTC().UnixMilli() }

// Path returns the database file path.
func (s *Store) Path() string { return s.path }

// Open opens (creating if needed) the SQLite database, acquires an exclusive
// process lock on the data directory, applies pragmas and runs migrations.
func Open(ctx context.Context, o Options) (*Store, error) {
	if o.Path == "" {
		return nil, errors.New("database path required")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	dir := filepath.Dir(o.Path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	// Restrict data directory permissions.
	if err := os.Chmod(dir, 0o750); err != nil {
		return nil, fmt.Errorf("chmod data dir: %w", err)
	}

	lockPath := o.Path + ".lock"
	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := unix.Flock(int(lf.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lf.Close()
		return nil, fmt.Errorf("data directory is in use by another BlackBox process: %w", err)
	}

	dsn := "file:" + o.Path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=foreign_keys(ON)&_pragma=temp_store(memory)&_txlock=immediate"
	wdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		unix.Flock(int(lf.Fd()), unix.LOCK_UN)
		lf.Close()
		return nil, err
	}
	wdb.SetMaxOpenConns(1)
	wdb.SetMaxIdleConns(1)
	wdb.SetConnMaxLifetime(0)
	if err := wdb.PingContext(ctx); err != nil {
		wdb.Close()
		unix.Flock(int(lf.Fd()), unix.LOCK_UN)
		lf.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}
	// Ensure DB file permissions are not world-readable.
	_ = os.Chmod(o.Path, 0o640)

	s := &Store{path: o.Path, wdb: wdb, now: o.Now, lockFile: lf}
	if _, err := s.Migrate(ctx); err != nil {
		s.closeInternal()
		return nil, err
	}

	rdb, err := sql.Open("sqlite", "file:"+o.Path+"?_pragma=busy_timeout(5000)&_pragma=query_only(ON)&_pragma=temp_store(memory)")
	if err != nil {
		s.closeInternal()
		return nil, err
	}
	rdb.SetMaxOpenConns(4)
	rdb.SetMaxIdleConns(4)
	if err := rdb.PingContext(ctx); err != nil {
		rdb.Close()
		s.closeInternal()
		return nil, fmt.Errorf("open reader pool: %w", err)
	}
	s.rdb = rdb
	return s, nil
}

// Close closes the database handles and releases the process lock.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.closeInternal()
}

func (s *Store) closeInternal() error {
	var firstErr error
	if s.rdb != nil {
		if err := s.rdb.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.rdb = nil
	}
	if s.wdb != nil {
		// Best-effort WAL checkpoint before closing.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = s.wdb.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
		cancel()
		if err := s.wdb.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		s.wdb = nil
	}
	if s.lockFile != nil {
		_ = unix.Flock(int(s.lockFile.Fd()), unix.LOCK_UN)
		_ = s.lockFile.Close()
		s.lockFile = nil
	}
	return firstErr
}

// Migrate applies embedded migrations idempotently.
func (s *Store) Migrate(ctx context.Context) (MigrationReport, error) {
	return runMigrations(ctx, s.wdb)
}

// DBFilePath returns the path to the main database file.
func (s *Store) DBFilePath() string { return s.path }

// SchemaVersion returns the highest applied migration version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v sql.NullInt64
	err := s.rdb.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&v)
	if err != nil {
		return 0, err
	}
	if !v.Valid {
		return 0, nil
	}
	return int(v.Int64), nil
}

// Ensure the embedded migration list is valid at init time.
func init() {
	if _, err := migrations.All(); err != nil {
		panic("invalid embedded migrations: " + err.Error())
	}
}
