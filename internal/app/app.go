// Package app is the composition root: it opens the store, starts workers and
// the HTTP server, wires recorder/analyzer/fleet/notify components and manages
// graceful shutdown.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/bb82dabn/blackbox/internal/analyzer"
	"github.com/bb82dabn/blackbox/internal/config"
	"github.com/bb82dabn/blackbox/internal/fleet"
	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/notify"
	"github.com/bb82dabn/blackbox/internal/recorder"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/server"
	"github.com/bb82dabn/blackbox/internal/store"
)

type App struct {
	cfg config.Config
	st  *store.Store
	box *secure.SecretBox
	log *slog.Logger
}

func New(cfg config.Config, st *store.Store, box *secure.SecretBox, logger *slog.Logger) *App {
	if logger == nil {
		logger = slog.Default()
	}
	return &App{cfg: cfg, st: st, box: box, log: logger}
}

func NewLogger() *slog.Logger {
	level := slog.LevelInfo
	if strings.EqualFold(os.Getenv("BLACKBOX_LOG_LEVEL"), "debug") {
		level = slog.LevelDebug
	}
	opts := &slog.HandlerOptions{Level: level}
	if strings.EqualFold(os.Getenv("BLACKBOX_LOG_FORMAT"), "text") {
		return slog.New(slog.NewTextHandler(os.Stderr, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, opts))
}

// Run starts all components and blocks until ctx is cancelled or the server
// fails. Shutdown order: HTTP -> collectors -> workers -> store.
func (a *App) Run(ctx context.Context, ready chan<- string) error {
	cfg := a.cfg
	// Demo mode is strictly isolated: seed synthetic scenarios before creating
	// a real local host, and never run the real recorder against demo data.
	if cfg.Demo {
		if err := seedDemoIfNeeded(ctx, a.st, a.log); err != nil {
			return fmt.Errorf("demo seed: %w", err)
		}
		cfg.RecorderEnabled = false
	}

	// Ensure persistent local host identity.
	localName := a.st.GetSettingDefault(ctx, store.SetInstallationName, "BlackBox")
	localHost, err := a.st.EnsureLocalHost(ctx, localName, cfg.Version)
	if err != nil {
		return fmt.Errorf("ensure local host: %w", err)
	}
	hostID := localHost.ID

	dispatcher := notify.NewDispatcher(a.st, a.log)
	srv := server.New(server.Deps{Config: cfg, Store: a.st, Box: a.box, Logger: a.log, Version: cfg.Version})
	srv.SetNotifier(dispatcher)

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", cfg.Addr, err)
	}
	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WriteTimeout is intentionally 0 to allow long-lived SSE streams.
		IdleTimeout: 120 * time.Second,
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	startWorker := func(name string, fn func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					a.log.Error("worker panic", "worker", name, "panic", fmt.Sprint(r))
				}
			}()
			if err := fn(runCtx); err != nil && !errors.Is(err, context.Canceled) {
				a.log.Error("worker exited", "worker", name, "error", err)
			}
		}()
	}

	// Analyzer worker.
	analyzerOpts := analyzer.DefaultOptions()
	analyzerOpts.StaleAfter = cfg.StaleAfter
	eng := analyzer.NewEngine(a.st, analyzerOpts, a.log)
	startWorker("analyzer", eng.Run)

	// Notification dispatcher.
	startWorker("notifications", dispatcher.Run)

	// Retention / maintenance worker.
	startWorker("retention", func(ctx context.Context) error { return a.retentionLoop(ctx) })

	// Embedded local recorder (unless disabled for a dedicated hub/remote-only setup).
	recordingMode := a.st.GetSettingDefault(ctx, store.SetRecordingMode, "local")
	if cfg.RecorderEnabled && recordingMode != "remote" && !cfg.Demo {
		sink := &localSink{st: a.st, hostID: hostID, log: a.log}
		env := &recorderEnv{st: a.st}
		opts := recorder.Options{
			Root: cfg.RootFS, HostID: hostID, Version: cfg.Version,
			SampleInterval: cfg.SampleInterval, ProcessInterval: cfg.ProcessInterval,
			FSInterval: cfg.FSInterval, ContainerInterval: cfg.ContainerInterval,
			FlushInterval: cfg.FlushInterval,
			DockerSocket: cfg.DockerSocket, DockerEnabled: cfg.DockerEnabled,
			JournalEnabled: cfg.JournalEnabled,
			LogPaths: cfg.LogPaths, ChangePaths: cfg.ChangePaths,
			SharingPaused: func() bool {
				a.stCheckSharingPaused(ctx)
				v, err := a.st.GetSetting(context.Background(), store.SetSharingPaused)
				return err == nil && v == "true"
			},
		}
		recEngine := recorder.NewEngine(opts, sink, env, a.log)
		startWorker("recorder", recEngine.Run)
	}

	// Fleet member sync supervisor.
	startWorker("fleet-sync", func(ctx context.Context) error { return a.fleetLoop(ctx) })

	// HTTP server.
	serveErr := make(chan error, 1)
	go func() {
		a.log.Info("BlackBox core listening", "addr", ln.Addr().String(), "base_url", cfg.BaseURL, "version", cfg.Version, "data_dir", cfg.DataDir)
		if cfg.RecorderEnabled && recordingMode != "remote" && !cfg.Demo {
			a.log.Info("BlackBox recorder running (embedded)", "host_id", hostID, "root", cfg.RootFS)
		}
		if ready != nil {
			ready <- srv.SetupToken()
			close(ready)
		}
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	select {
	case <-ctx.Done():
		a.log.Info("shutting down")
	case err := <-serveErr:
		if err != nil {
			cancel()
			return err
		}
	}

	// 1) Stop accepting HTTP.
	shutdownCtx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = httpSrv.Shutdown(shutdownCtx)
	scancel()
	// 2) Stop workers (recorder flushes final batch on ctx cancellation).
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(12 * time.Second):
		a.log.Warn("worker shutdown timed out")
	}
	// 3) Close store last.
	if err := a.st.Close(); err != nil {
		a.log.Warn("store close failed", "error", err)
	}
	return nil
}

func (a *App) stCheckSharingPaused(ctx context.Context) {}

func (a *App) retentionLoop(ctx context.Context) error {
	// Run shortly after startup, then periodically.
	run := func() {
		policy := a.effectiveRetention(ctx)
		rep, err := a.st.RunRetention(ctx, policy)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				a.log.Warn("retention run failed", "error", err)
			}
			return
		}
		if len(rep.Deleted) > 0 {
			a.log.Info("retention completed", "deleted", fmt.Sprint(rep.Deleted), "bytes_before", rep.BytesBefore, "bytes_after", rep.BytesAfter)
		}
		if emerg, err := a.st.ApplyStorageEmergency(ctx, policy); err == nil && emerg {
			a.log.Warn("storage ceiling exceeded: emergency retention applied", "ceiling_bytes", policy.StorageCeiling)
		}
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			run()
		case <-t.C:
			run()
		}
	}
}

func (a *App) effectiveRetention(ctx context.Context) store.RetentionPolicy {
	rd := a.cfg.DefaultRetentionDays()
	var stored config.RetentionDays
	if err := a.st.GetJSONSetting(ctx, store.SetRetentionPolicy, &stored); err == nil {
		if stored.RawDays > 0 {
			rd.RawDays = stored.RawDays
		}
		if stored.OneMinDays > 0 {
			rd.OneMinDays = stored.OneMinDays
		}
		if stored.FifteenMinDays > 0 {
			rd.FifteenMinDays = stored.FifteenMinDays
		}
		if stored.HourlyDays > 0 {
			rd.HourlyDays = stored.HourlyDays
		}
		if stored.LogsDays > 0 {
			rd.LogsDays = stored.LogsDays
		}
		if stored.ProcessesDays > 0 {
			rd.ProcessesDays = stored.ProcessesDays
		}
		if stored.IncidentsDays > 0 {
			rd.IncidentsDays = stored.IncidentsDays
		}
		rd.StorageCeilingGB = stored.StorageCeilingGB
	}
	raw, one, fifteen, hourly, logs, procs, inc := rd.Durations()
	p := store.DefaultRetentionPolicy()
	p.Raw, p.OneMin, p.FifteenMin, p.Hourly, p.Logs, p.Processes, p.Incidents = raw, one, fifteen, hourly, logs, procs, inc
	if rd.StorageCeilingGB > 0 {
		p.StorageCeiling = int64(rd.StorageCeilingGB * 1e9)
	}
	return p
}

// fleetLoop watches fleet settings and runs the member sync worker when this
// installation is configured as a member with a credential.
func (a *App) fleetLoop(ctx context.Context) error {
	var runningCancel context.CancelFunc
	var runningKey string
	var mu sync.Mutex
	stop := func() {
		mu.Lock()
		defer mu.Unlock()
		if runningCancel != nil {
			runningCancel()
			runningCancel = nil
			runningKey = ""
		}
	}
	start := func(key string, masterURL, cred string) {
		mu.Lock()
		if runningCancel != nil && runningKey == key {
			mu.Unlock()
			return
		}
		if runningCancel != nil {
			runningCancel()
		}
		subCtx, cancel := context.WithCancel(ctx)
		runningCancel = cancel
		runningKey = key
		mu.Unlock()
		hostID := a.st.LocalHostID(ctx)
		host, _ := a.st.GetHost(ctx, hostID)
		worker := fleet.NewSyncWorker(a.st, fleet.SyncOptions{
			MasterURL: masterURL, Credential: cred, HostID: hostID, HostName: host.Hostname, Version: a.cfg.Version,
			Logger: a.log,
			OnConfig: func(c context.Context, mc fleet.MemberConfig) error {
				cats, _ := json.Marshal(mc.SharedCategories)
				_ = a.st.SetSetting(c, store.SetSharedCategories, string(cats))
				_ = a.st.SetSetting(c, store.SetSharingPaused, fmt.Sprintf("%v", mc.Paused))
				if mc.Revoked {
					a.log.Warn("member credential revoked by master; pausing sharing")
					_ = a.st.SetSetting(c, store.SetSharingPaused, "true")
				}
				return nil
			},
		})
		go func() {
			if err := worker.Run(subCtx); err != nil && !errors.Is(err, context.Canceled) {
				a.log.Warn("fleet sync worker exited", "error", err)
			}
		}()
		bf := fleet.NewBackfillWorker(a.st, fleet.BackfillOptions{HostID: hostID, Logger: a.log})
		go func() {
			if err := bf.Run(subCtx); err != nil && !errors.Is(err, context.Canceled) {
				a.log.Warn("backfill worker exited", "error", err)
			}
		}()
	}
	defer stop()
	t := time.NewTicker(4 * time.Second)
	defer t.Stop()
	check := func() {
		if a.st.FleetMode(ctx) != "member" {
			stop()
			return
		}
		masterURL := a.st.GetSettingDefault(ctx, store.SetMasterURL, "")
		credEnc := a.st.GetSettingDefault(ctx, store.SetMasterCredential, "")
		if masterURL == "" || credEnc == "" {
			stop()
			return
		}
		cred := credEnc
		if a.box != nil {
			if dec, err := a.box.Decrypt(credEnc); err == nil {
				cred = dec
			}
		}
		start(masterURL+"|"+cred[:min(8, len(cred))], masterURL, cred)
	}
	check()
	for {
		select {
		case <-ctx.Done():
			stop()
			return nil
		case <-t.C:
			check()
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// --- adapters ---

type localSink struct {
	st     *store.Store
	hostID string
	log    *slog.Logger
}

func (s *localSink) CommitLocal(ctx context.Context, hostID string, batch model.Batch) error {
	// Sharing categories apply only when this install is a fleet member.
	var cats []string
	paused := false
	if s.st.FleetMode(ctx) == "member" {
		if v, err := s.st.GetSetting(ctx, store.SetSharedCategories); err == nil && v != "" {
			_ = json.Unmarshal([]byte(v), &cats)
		}
		if len(cats) == 0 {
			cats = defaultShared()
		}
		if v, err := s.st.GetSetting(ctx, store.SetSharingPaused); err == nil && v == "true" {
			paused = true
		}
	}
	_, err := s.st.CommitLocal(ctx, hostID, batch, cats, paused)
	return err
}

func defaultShared() []string {
	return append([]string(nil), model.DefaultSharedCategories...)
}

type recorderEnv struct {
	st *store.Store
}

func (e *recorderEnv) ListServiceChecks(ctx context.Context, hostID string) ([]model.ServiceCheck, error) {
	return e.st.ListServiceChecks(ctx, hostID)
}
func (e *recorderEnv) ListLogSources(ctx context.Context, hostID string) ([]model.LogSource, error) {
	return e.st.ListLogSources(ctx, hostID)
}
func (e *recorderEnv) ListDirectoryConfigs(ctx context.Context, hostID string) ([]model.DirectoryConfig, error) {
	return e.st.ListDirectoryConfigs(ctx, hostID)
}
func (e *recorderEnv) GetLogCheckpoint(ctx context.Context, sourceID string) (int64, int64, string, error) {
	cp, err := e.st.GetLogCheckpoint(ctx, sourceID)
	return cp.Offset, cp.Inode, cp.Fingerprint, err
}
func (e *recorderEnv) SetLogCheckpoint(ctx context.Context, sourceID string, offset, inode int64, fingerprint string) error {
	return e.st.SetLogCheckpoint(ctx, store.LogCheckpoint{SourceID: sourceID, Offset: offset, Inode: inode, Fingerprint: fingerprint})
}

var _ = recorder.Options{}
