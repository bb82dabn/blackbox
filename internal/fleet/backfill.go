package fleet

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

// BackfillOptions configures the member-side history backfill worker.
type BackfillOptions struct {
	HostID     string
	ChunkSize  time.Duration
	MaxSamples int
	Logger     *slog.Logger
	Poll       time.Duration
}

// BackfillWorker processes queued backfill_jobs by reading local history in
// bounded chunks and enqueueing them into the same durable outbox as live
// batches (with lower priority so current health is sent first).
type BackfillWorker struct {
	st   *store.Store
	opts BackfillOptions
}

func NewBackfillWorker(st *store.Store, opts BackfillOptions) *BackfillWorker {
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = 5 * time.Minute
	}
	if opts.MaxSamples <= 0 {
		opts.MaxSamples = 2000
	}
	if opts.Poll <= 0 {
		opts.Poll = 2 * time.Second
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &BackfillWorker{st: st, opts: opts}
}

func (b *BackfillWorker) Run(ctx context.Context) error {
	t := time.NewTicker(b.opts.Poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			job, err := b.st.NextBackfillJob(ctx)
			if err != nil {
				b.opts.Logger.Warn("backfill job poll failed", "error", err)
				continue
			}
			if job == nil {
				continue
			}
			if err := b.runJob(ctx, job); err != nil {
				b.opts.Logger.Warn("backfill job failed", "job", job.ID, "error", err)
				job.Status = "failed"
				job.Error = err.Error()
				_ = b.st.UpdateBackfillJob(ctx, *job)
			}
		}
	}
}

func (b *BackfillWorker) runJob(ctx context.Context, job *model.BackfillJob) error {
	hostID := job.HostID
	if hostID == "" {
		hostID = b.opts.HostID
	}
	allowed, err := b.st.BackfillAllowedCategories(ctx, hostID, job.Categories)
	if err != nil {
		return err
	}
	if len(allowed) == 0 {
		return fmt.Errorf("no categories are permitted for backfill")
	}
	job.Status = "running"
	job.Error = ""
	_ = b.st.UpdateBackfillJob(ctx, *job)

	paused, _ := b.st.PausedIntervals(ctx, hostID, job.FromTS, job.ToTS)
	chunkMS := b.opts.ChunkSize.Milliseconds()
	if chunkMS <= 0 {
		chunkMS = 5 * 60 * 1000
	}
	totalChunks := int((job.ToTS - job.FromTS + chunkMS - 1) / chunkMS)
	if totalChunks < 1 {
		totalChunks = 1
	}
	job.TotalBatches = totalChunks

	for from := job.FromTS; from < job.ToTS; from += chunkMS {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Check for cancellation.
		if cur, err := b.st.GetBackfillJob(ctx, job.ID); err == nil && cur.Status == "cancelled" {
			job.Status = "cancelled"
			job.UpdatedAt = time.Now().UTC().UnixMilli()
			return b.st.UpdateBackfillJob(ctx, *job)
		}
		to := from + chunkMS
		if to > job.ToTS {
			to = job.ToTS
		}
		if overlapsPaused(paused, from, to) {
			job.SentBatches++
			_ = b.st.UpdateBackfillJob(ctx, *job)
			continue
		}
		// Never include categories outside the backfill cache.
		batch, err := b.st.BuildBackfillBatch(ctx, hostID, from, to, allowed, b.opts.MaxSamples)
		if err != nil {
			return err
		}
		if len(batch.ContentCategories()) == 0 {
			job.SentBatches++
			_ = b.st.UpdateBackfillJob(ctx, *job)
			continue
		}
		batch.Version = model.ProtocolVersion
		batch.SentAt = time.Now().UTC().UnixMilli()
		if batch.ID == "" {
			batch.ID = fmt.Sprintf("backfill-%s-%d", job.ID, from)
		}
		raw, _ := json.Marshal(batch)
		if _, err := b.st.EnqueueOutbox(ctx, store.OutboxPublish{
			Stream: "fleet", Priority: -10, Batch: batch,
		}); err != nil {
			return err
		}
		job.TransferredBytes += int64(len(raw))
		job.SentBatches++
		job.Status = "running"
		if err := b.st.UpdateBackfillJob(ctx, *job); err != nil {
			return err
		}
	}
	job.Status = "done"
	return b.st.UpdateBackfillJob(ctx, *job)
}

func overlapsPaused(paused []struct{ Start, End int64 }, from, to int64) bool {
	for _, p := range paused {
		if p.Start < to && p.End > from {
			return true
		}
	}
	return false
}
