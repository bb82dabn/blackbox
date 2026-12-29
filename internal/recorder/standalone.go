package recorder

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bb82dabn/blackbox/internal/model"
)

// Buffer is a bounded, persistent local queue for standalone recorders. It
// retries the exact immutable batch bytes until the server acknowledges them.
type Buffer struct {
	db       *sql.DB
	mu       sync.Mutex
	maxBytes int64
	maxRows  int
	stream   string
	now      func() time.Time
	dropped  int64
}

type BufferOptions struct {
	Path     string
	MaxBytes int64
	MaxRows  int
	Stream   string
	Now      func() time.Time
}

func OpenBuffer(o BufferOptions) (*Buffer, error) {
	if o.Path == "" {
		return nil, errors.New("buffer path required")
	}
	if o.Stream == "" {
		o.Stream = "recorder"
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 64 << 20
	}
	if o.MaxRows <= 0 {
		o.MaxRows = 5000
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if err := os.MkdirAll(filepath.Dir(o.Path), 0o750); err != nil {
		return nil, err
	}
	dsn := "file:" + o.Path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS outbox (
  stream TEXT NOT NULL,
  seq INTEGER NOT NULL,
  batch_id TEXT NOT NULL UNIQUE,
  payload BLOB NOT NULL,
  bytes INTEGER NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  PRIMARY KEY(stream, seq)
) WITHOUT ROWID`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS outbox_state (stream TEXT PRIMARY KEY, last_seq INTEGER NOT NULL DEFAULT 0)`); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS dropped (id INTEGER PRIMARY KEY AUTOINCREMENT, ts INTEGER, count INTEGER, reason TEXT)`); err != nil {
		db.Close()
		return nil, err
	}
	return &Buffer{db: db, maxBytes: o.MaxBytes, maxRows: o.MaxRows, stream: o.Stream, now: o.Now}, nil
}

func (b *Buffer) Close() error { return b.db.Close() }

// CommitLocal implements Sink by persisting the batch in the local queue.
func (b *Buffer) CommitLocal(ctx context.Context, hostID string, batch model.Batch) error {
	batch.Version = model.ProtocolVersion
	batch.Stream = b.stream
	now := b.now().UTC().UnixMilli()
	b.mu.Lock()
	defer b.mu.Unlock()
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var seq int64
	err = tx.QueryRowContext(ctx, `SELECT last_seq FROM outbox_state WHERE stream = ?`, b.stream).Scan(&seq)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	seq++
	if _, err := tx.ExecContext(ctx, `INSERT INTO outbox_state(stream, last_seq) VALUES(?,?) ON CONFLICT(stream) DO UPDATE SET last_seq=excluded.last_seq`, b.stream, seq); err != nil {
		return err
	}
	batch.Seq = seq
	if batch.ID == "" {
		batch.ID = fmt.Sprintf("rec-%s-%d", b.stream, seq)
	}
	payload, err := json.Marshal(batch)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO outbox(stream, seq, batch_id, payload, bytes, created_at) VALUES (?,?,?,?,?,?)`,
		b.stream, seq, batch.ID, payload, len(payload), now); err != nil {
		return err
	}
	// Enforce bounded buffer, dropping oldest payloads and recording a gap
	// marker so the server can display the interruption honestly.
	var rows int
	var total int64
	_ = tx.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(SUM(bytes),0) FROM outbox WHERE stream = ?`, b.stream).Scan(&rows, &total)
	for rows > b.maxRows || total > b.maxBytes {
		var dseq int64
		var dbytes int64
		var dbatch string
		if err := tx.QueryRowContext(ctx, `SELECT seq, bytes, batch_id FROM outbox WHERE stream=? ORDER BY seq ASC LIMIT 1`, b.stream).Scan(&dseq, &dbytes, &dbatch); err != nil {
			break
		}
		if dbatch == batch.ID {
			// Never drop the batch just produced; keep it even over budget.
			break
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM outbox WHERE stream=? AND seq=?`, b.stream, dseq); err != nil {
			return err
		}
		rows--
		total -= dbytes
		if _, err := tx.ExecContext(ctx, `INSERT INTO dropped(ts, count, reason) VALUES (?,?,?)`, now, 1, "buffer overflow"); err != nil {
			return err
		}
		b.dropped++
	}
	return tx.Commit()
}

type bufferedRow struct {
	Stream   string
	Seq      int64
	BatchID  string
	Payload  []byte
	Attempts int
}

func (b *Buffer) next(ctx context.Context, now int64) (*bufferedRow, error) {
	row := b.db.QueryRowContext(ctx, `SELECT stream, seq, batch_id, payload, attempts FROM outbox
WHERE stream = ? AND next_attempt_at <= ? ORDER BY seq ASC LIMIT 1`, b.stream, now)
	var r bufferedRow
	err := row.Scan(&r.Stream, &r.Seq, &r.BatchID, &r.Payload, &r.Attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (b *Buffer) delete(ctx context.Context, stream string, seq int64) error {
	_, err := b.db.ExecContext(ctx, `DELETE FROM outbox WHERE stream=? AND seq=?`, stream, seq)
	return err
}

func (b *Buffer) fail(ctx context.Context, stream string, seq int64, next int64) error {
	_, err := b.db.ExecContext(ctx, `UPDATE outbox SET attempts = attempts + 1, next_attempt_at = ? WHERE stream=? AND seq=?`, next, stream, seq)
	return err
}

func (b *Buffer) Stats(ctx context.Context) (rows int, total int64) {
	_ = b.db.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(SUM(bytes),0) FROM outbox WHERE stream=?`, b.stream).Scan(&rows, &total)
	return
}

// Uploader delivers buffered batches to the core with exponential backoff and
// jitter. Acknowledged batches are deleted only after durable server storage.
type Uploader struct {
	URL       string
	Path      string
	Token     string
	Buffer    *Buffer
	Client    *http.Client
	Logger    *slog.Logger
	Protocol  int
	BatchSize int
}

func NewUploader(baseURL, token string, buf *Buffer, logger *slog.Logger) *Uploader {
	if logger == nil {
		logger = slog.Default()
	}
	return &Uploader{
		URL:      strings.TrimRight(baseURL, "/"),
		Path:     "/api/recorder/v1/batches",
		Token:    token,
		Buffer:   buf,
		Client:   &http.Client{Timeout: 15 * time.Second},
		Logger:   logger,
		Protocol: model.ProtocolVersion,
	}
}

// Run uploads until ctx is cancelled.
func (u *Uploader) Run(ctx context.Context) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			for {
				if ctx.Err() != nil {
					return nil
				}
				row, err := u.Buffer.next(ctx, time.Now().UTC().UnixMilli())
				if err != nil {
					u.Logger.Error("outbox read failed", "error", err)
					break
				}
				if row == nil {
					break
				}
				ok, permanent := u.send(ctx, row)
				if ok {
					_ = u.Buffer.delete(ctx, row.Stream, row.Seq)
					continue
				}
				if permanent {
					u.Logger.Error("dropping permanently rejected batch", "seq", row.Seq, "batch", row.BatchID)
					_ = u.Buffer.delete(ctx, row.Stream, row.Seq)
					continue
				}
				backoff := time.Duration(1<<minInt(int(row.Attempts), 8)) * time.Second
				jitter := time.Duration(rand.Int63n(int64(backoff/2) + 1))
				next := time.Now().Add(backoff + jitter).UTC().UnixMilli()
				_ = u.Buffer.fail(ctx, row.Stream, row.Seq, next)
				u.Logger.Warn("batch upload failed, retrying", "seq", row.Seq, "attempt", row.Attempts+1, "retry_in_ms", next-time.Now().UnixMilli())
				break
			}
		}
	}
}

func (u *Uploader) send(ctx context.Context, row *bufferedRow) (ok bool, permanent bool) {
	path := u.Path
	if path == "" {
		path = "/api/recorder/v1/batches"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.URL+path, bytes.NewReader(row.Payload))
	if err != nil {
		return false, true
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+u.Token)
	req.Header.Set("X-BlackBox-Protocol", fmt.Sprintf("%d", u.Protocol))
	resp, err := u.Client.Do(req)
	if err != nil {
		return false, false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var ack model.BatchAck
		_ = json.Unmarshal(body, &ack)
		if ack.Error != "" {
			u.Logger.Error("server rejected batch", "error", ack.Error)
			return false, true
		}
		return true, false
	}
	switch resp.StatusCode {
	case http.StatusConflict:
		// Same sequence with different content is an integrity error that
		// retrying cannot fix.
		return false, true
	case http.StatusUnauthorized, http.StatusForbidden:
		// Credential issue: keep queued, retry slowly after backoff.
		return false, false
	case http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return false, false
	default:
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			u.Logger.Error("server rejected batch", "status", resp.StatusCode, "body", string(body))
			return false, true
		}
		return false, false
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
