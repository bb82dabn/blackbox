package recorder

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
)

// Sink receives completed observation batches.
type Sink interface {
	CommitLocal(ctx context.Context, hostID string, batch model.Batch) error
}

// Env provides persisted configuration and checkpoints to the recorder.
type Env interface {
	ListServiceChecks(ctx context.Context, hostID string) ([]model.ServiceCheck, error)
	ListLogSources(ctx context.Context, hostID string) ([]model.LogSource, error)
	ListDirectoryConfigs(ctx context.Context, hostID string) ([]model.DirectoryConfig, error)
	GetLogCheckpoint(ctx context.Context, sourceID string) (offset, inode int64, fingerprint string, err error)
	SetLogCheckpoint(ctx context.Context, sourceID string, offset, inode int64, fingerprint string) error
}

// Options configures an Engine.
type Options struct {
	Root              string
	HostID            string
	Version           string
	SampleInterval    time.Duration
	ProcessInterval   time.Duration
	FSInterval        time.Duration
	ContainerInterval time.Duration
	FlushInterval     time.Duration
	ChangeInterval    time.Duration
	LogInterval       time.Duration
	CheckInterval     time.Duration
	DirectoryInterval time.Duration
	TopProcesses      int
	DockerSocket      string
	DockerEnabled     bool
	JournalEnabled    bool
	LogPaths          []string
	ChangePaths       []string
	SharingPaused     func() bool
}

func (o *Options) defaults() {
	if o.Root == "" {
		o.Root = "/"
	}
	if o.Version == "" {
		o.Version = "0.1.0"
	}
	if o.SampleInterval <= 0 {
		o.SampleInterval = 5 * time.Second
	}
	if o.ProcessInterval <= 0 {
		o.ProcessInterval = 15 * time.Second
	}
	if o.FSInterval <= 0 {
		o.FSInterval = 60 * time.Second
	}
	if o.ContainerInterval <= 0 {
		o.ContainerInterval = 10 * time.Second
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = 5 * time.Second
	}
	if o.ChangeInterval <= 0 {
		o.ChangeInterval = 30 * time.Second
	}
	if o.LogInterval <= 0 {
		o.LogInterval = 2 * time.Second
	}
	if o.CheckInterval <= 0 {
		o.CheckInterval = 5 * time.Second
	}
	if o.DirectoryInterval <= 0 {
		o.DirectoryInterval = 5 * time.Minute
	}
	if o.TopProcesses <= 0 {
		o.TopProcesses = 30
	}
	if o.DockerSocket == "" {
		o.DockerSocket = "/var/run/docker.sock"
	}
}

// Engine schedules collectors and delivers batches to a Sink.
type Engine struct {
	opts   Options
	sink   Sink
	env    Env
	log    *slog.Logger
	sys    *SystemCollector
	docker *DockerCollector
	logs   *LogTailer
	checks *ChecksRunner
	chg    *ChangeTracker

	mu         sync.Mutex
	pending    model.Batch
	pendingAt  int64
	lastSample int64
	lastCommit int64

	nextSample time.Time
	nextProc   time.Time
	nextFS     time.Time
	nextCont   time.Time
	nextFlush  time.Time
	nextChange time.Time
	nextLog    time.Time
	nextCheck  time.Time
	nextDir    time.Time

	eventCh chan ContainerEventMsg
}

type ContainerEventMsg struct {
	Event   model.ContainerEvent
	SysEvent *model.Event
}

// NewEngine constructs an Engine.
func NewEngine(opts Options, sink Sink, env Env, logger *slog.Logger) *Engine {
	opts.defaults()
	if logger == nil {
		logger = slog.Default()
	}
	e := &Engine{opts: opts, sink: sink, env: env, log: logger, eventCh: make(chan ContainerEventMsg, 256)}
	e.sys = NewSystemCollector(opts.Root)
	e.logs = NewLogTailer(opts.Root, opts.LogPaths, env, logger)
	e.checks = NewChecksRunner(opts, nil, env, logger)
	e.chg = NewChangeTracker(opts.Root, opts.ChangePaths, logger)
	if opts.DockerEnabled {
		if dc, err := NewDockerCollector(opts.DockerSocket); err == nil {
			e.docker = dc
			e.checks.docker = dc
		} else {
			e.log.Debug("docker integration unavailable", "error", err)
		}
	}
	return e
}


// Run executes the recorder until ctx is cancelled, flushing a final bounded
// batch on shutdown.
func (e *Engine) Run(ctx context.Context) error {
	now := time.Now()
	e.nextSample = now
	e.nextProc = now
	e.nextFS = now
	e.nextCont = now
	e.nextFlush = now.Add(e.opts.FlushInterval)
	e.nextChange = now.Add(2 * time.Second)
	e.nextLog = now.Add(1 * time.Second)
	e.nextCheck = now
	e.nextDir = now.Add(5 * time.Second)

	if e.docker != nil {
		go e.docker.RunEvents(ctx, e.eventCh)
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			e.flush(ctx, true)
			return nil
		case <-ticker.C:
			e.tick(ctx, time.Now())
		}
	}
}

func (e *Engine) tick(ctx context.Context, t time.Time) {
	nowMS := t.UTC().UnixMilli()
	// Drain container lifecycle events.
	for {
		select {
		case msg := <-e.eventCh:
			e.mu.Lock()
			e.pending.ContainerEv = append(e.pending.ContainerEv, msg.Event)
			if msg.SysEvent != nil {
				e.pending.Events = append(e.pending.Events, *msg.SysEvent)
			}
			e.mu.Unlock()
		default:
			goto drained
		}
	}
drained:
	if !t.Before(e.nextSample) {
		// Gap detection when ticks were delayed or collection failed.
		if e.lastSample > 0 {
			expected := e.lastSample + e.opts.SampleInterval.Milliseconds()
			if nowMS-expected > 2*e.opts.SampleInterval.Milliseconds() {
				e.addGap(expected, nowMS, "recorder", "collection delayed or interrupted", e.opts.SampleInterval)
			}
		}
		sm, ready, events := e.sys.HostSample(nowMS)
		if ready {
			e.mu.Lock()
			e.pending.Samples = append(e.pending.Samples, sm)
			e.pending.Events = append(e.pending.Events, events...)
			e.mu.Unlock()
			e.lastSample = nowMS
		}
		e.nextSample = t.Add(e.opts.SampleInterval)
	}
	if !t.Before(e.nextProc) {
		procs := e.sys.Processes(nowMS, e.opts.TopProcesses)
		if len(procs) > 0 {
			e.mu.Lock()
			e.pending.Processes = append(e.pending.Processes, procs...)
			e.mu.Unlock()
		}
		e.nextProc = t.Add(e.opts.ProcessInterval)
	}
	if !t.Before(e.nextFS) {
		if fss, err := e.sys.Filesystems(nowMS); err == nil {
			e.mu.Lock()
			e.pending.Filesystems = append(e.pending.Filesystems, fss...)
			e.mu.Unlock()
		}
		e.nextFS = t.Add(e.opts.FSInterval)
	}
	if e.docker != nil && !t.Before(e.nextCont) {
		snaps, events, sysEvents := e.docker.CollectStats(ctx, nowMS)
		e.mu.Lock()
		e.pending.Containers = append(e.pending.Containers, snaps...)
		e.pending.ContainerEv = append(e.pending.ContainerEv, events...)
		e.pending.Events = append(e.pending.Events, sysEvents...)
		e.mu.Unlock()
		e.nextCont = t.Add(e.opts.ContainerInterval)
	}
	// Network samples every sample interval.
	if e.lastSample == nowMS {
		ns := e.sys.Networks(nowMS)
		if len(ns) > 0 {
			e.mu.Lock()
			e.pending.Networks = append(e.pending.Networks, ns...)
			e.mu.Unlock()
		}
	}
	if !t.Before(e.nextLog) {
		entries := e.logs.Tick(ctx, nowMS, e.opts.HostID)
		if len(entries) > 0 {
			e.mu.Lock()
			e.pending.Logs = append(e.pending.Logs, entries...)
			e.mu.Unlock()
		}
		e.nextLog = t.Add(e.opts.LogInterval)
	}
	if !t.Before(e.nextChange) {
		changes, events := e.chg.Tick(nowMS)
		if len(changes) > 0 || len(events) > 0 {
			e.mu.Lock()
			e.pending.Changes = append(e.pending.Changes, changes...)
			e.pending.Events = append(e.pending.Events, events...)
			e.mu.Unlock()
		}
		e.nextChange = t.Add(e.opts.ChangeInterval)
	}
	if !t.Before(e.nextCheck) {
		results := e.checks.Tick(ctx, nowMS, e.opts.HostID)
		if len(results) > 0 {
			e.mu.Lock()
			e.pending.ServiceResults = append(e.pending.ServiceResults, results...)
			e.mu.Unlock()
		}
		e.nextCheck = t.Add(e.opts.CheckInterval)
	}
	if !t.Before(e.nextDir) {
		usage := e.scanDirectories(ctx, nowMS)
		if len(usage) > 0 {
			e.mu.Lock()
			e.pending.DirectoryUsage = append(e.pending.DirectoryUsage, usage...)
			e.mu.Unlock()
		}
		e.nextDir = t.Add(e.opts.DirectoryInterval)
	}
	if !t.Before(e.nextFlush) {
		e.flush(ctx, false)
		e.nextFlush = t.Add(e.opts.FlushInterval)
	}
}

func (e *Engine) addGap(start, end int64, source, reason string, interval time.Duration) {
	if end <= start {
		return
	}
	expected := int(interval.Milliseconds())
	if expected <= 0 {
		expected = 1
	}
	exp := int((end - start) / interval.Milliseconds())
	e.mu.Lock()
	e.pending.Gaps = append(e.pending.Gaps, model.Gap{
		StartTS: start, EndTS: end, Source: source, Reason: reason, Expected: exp, Observed: 0,
	})
	e.mu.Unlock()
}

func (e *Engine) batchEmpty(b *model.Batch) bool {
	return len(b.Samples) == 0 && len(b.Filesystems) == 0 && len(b.Networks) == 0 && len(b.Processes) == 0 &&
		len(b.Containers) == 0 && len(b.ContainerEv) == 0 && len(b.Events) == 0 && len(b.Logs) == 0 &&
		len(b.Changes) == 0 && len(b.Gaps) == 0 && len(b.ServiceResults) == 0 && len(b.DirectoryUsage) == 0
}

func (e *Engine) flush(ctx context.Context, final bool) {
	e.mu.Lock()
	b := e.pending
	e.pending = model.Batch{}
	e.mu.Unlock()
	now := time.Now().UTC().UnixMilli()
	if e.batchEmpty(&b) {
		return
	}
	id, err := secure.HexToken(12)
	if err != nil {
		e.log.Error("generate batch id", "error", err)
		return
	}
	host := e.sys.HostInfo(now)
	host.ID = e.opts.HostID
	b.Version = model.ProtocolVersion
	b.ID = id
	b.SentAt = now
	b.Host = &host
	b.Heartbeat = &model.Heartbeat{SentAt: now, Version: e.opts.Version, Hostname: host.Hostname}
	if e.opts.SharingPaused != nil && e.opts.SharingPaused() {
		b.Heartbeat.Sharing = "paused"
	} else {
		b.Heartbeat.Sharing = "active"
	}
	if err := e.sink.CommitLocal(ctx, e.opts.HostID, b); err != nil {
		e.log.Error("commit batch failed", "error", err)
		// Merge back into pending to retry without loss, bounded.
		e.mu.Lock()
		e.pending = mergeBatches(b, e.pending)
		e.mu.Unlock()
		e.addGap(now, now+1000, "recorder", "delivery failed: "+err.Error(), time.Second)
		return
	}
	e.lastCommit = now
	_ = final
}

func mergeBatches(a, b model.Batch) model.Batch {
	out := a
	out.Samples = append(out.Samples, b.Samples...)
	out.Filesystems = append(out.Filesystems, b.Filesystems...)
	out.Networks = append(out.Networks, b.Networks...)
	out.Processes = append(out.Processes, b.Processes...)
	out.Containers = append(out.Containers, b.Containers...)
	out.ContainerEv = append(out.ContainerEv, b.ContainerEv...)
	out.Events = append(out.Events, b.Events...)
	out.Logs = append(out.Logs, b.Logs...)
	out.Changes = append(out.Changes, b.Changes...)
	out.Gaps = append(out.Gaps, b.Gaps...)
	out.ServiceResults = append(out.ServiceResults, b.ServiceResults...)
	out.DirectoryUsage = append(out.DirectoryUsage, b.DirectoryUsage...)
	// Bound memory: keep the newest samples/logs.
	if len(out.Samples) > 5000 {
		out.Samples = out.Samples[len(out.Samples)-5000:]
	}
	if len(out.Logs) > 5000 {
		out.Logs = out.Logs[len(out.Logs)-5000:]
	}
	if len(out.Processes) > 10000 {
		out.Processes = out.Processes[len(out.Processes)-10000:]
	}
	return out
}

// scanDirectories walks administrator-authorized directories with bounded
// depth and reports sizes for the path and its immediate children.
func (e *Engine) scanDirectories(ctx context.Context, nowMS int64) []model.DirectoryUsage {
	if e.env == nil {
		return nil
	}
	cfgs, err := e.env.ListDirectoryConfigs(ctx, e.opts.HostID)
	if err != nil {
		return nil
	}
	var out []model.DirectoryUsage
	for _, cfg := range cfgs {
		if !cfg.Enabled {
			continue
		}
		root := cfg.Path
		if e.opts.Root != "/" {
			root = filepath.Join(e.opts.Root, root)
		}
		u := model.DirectoryUsage{TS: nowMS, Path: cfg.Path}
		dirSizes := map[string]int64{}
		walkDepth(root, cfg.Path, cfg.MaxDepth+1, &u.Bytes, &u.FileCount, dirSizes)
		for p, b := range dirSizes {
			if p != cfg.Path {
				u.Dirs = append(u.Dirs, model.DirectoryStat{Path: p, Bytes: b})
			}
		}
		out = append(out, u)
	}
	return out
}

func walkDepth(dir, relBase string, depth int, totalBytes, fileCount *int64, dirs map[string]int64) {
	if depth <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		info, err := ent.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(dir, ent.Name())
		if ent.IsDir() {
			// Do not follow symlinks.
			if ent.Type()&os.ModeSymlink != 0 {
				continue
			}
			childRel := strings.TrimSuffix(relBase, "/") + "/" + ent.Name()
			walkDepth(full, childRel, depth-1, totalBytes, fileCount, dirs)
		} else if ent.Type().IsRegular() {
			sz := info.Size()
			*totalBytes += sz
			(*fileCount)++
			if len(dirs) < 64 {
				dirs[relBase] += sz
			}
		}
	}
}

var ErrNotSupported = errors.New("not supported")

// NewStandaloneOptions builds options from an interval set for tests.
func NewStandaloneOptions(root, hostID string) Options {
	return Options{Root: root, HostID: hostID, SampleInterval: 100 * time.Millisecond, ProcessInterval: 100 * time.Millisecond,
		FSInterval: 100 * time.Millisecond, FlushInterval: 100 * time.Millisecond, LogInterval: 100 * time.Millisecond,
		ChangeInterval: 100 * time.Millisecond, CheckInterval: 100 * time.Millisecond, DirectoryInterval: 100 * time.Millisecond}
}

var _ = fmt.Sprintf
