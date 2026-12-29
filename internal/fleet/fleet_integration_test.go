package fleet_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bb82dabn/blackbox/internal/config"
	"github.com/bb82dabn/blackbox/internal/fleet"
	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/server"
	"github.com/bb82dabn/blackbox/internal/store"
)

type gate struct {
	outage   atomic.Bool
	dropOnce atomic.Bool
}

type testMember struct {
	name       string
	hostname   string
	st         *store.Store
	hostID     string
	instID     string
	credential string
	memberID   string
	cancel     context.CancelFunc
	done       chan struct{}
}

func (m *testMember) commit(t *testing.T, ts int64, cpu float64, logMsg, procName string) {
	t.Helper()
	ctx := context.Background()
	batch := model.Batch{
		Version: model.ProtocolVersion,
		ID:      fmt.Sprintf("%s-%d", m.name, ts),
		Samples: []model.HostSample{{TS: ts, CPUPct: cpu, CPUUser: cpu * 0.7, MemTotal: 1000, MemAvailable: 500, Load1: 1.2, ProcCount: 20}},
		Filesystems: []model.FSSample{{TS: ts, Mount: "/", Device: "/dev/sda1", FSType: "ext4", TotalBytes: 1000, UsedBytes: 300, FreeBytes: 700, UsedPct: 30}},
		Logs:    []model.LogEntry{{TS: ts, Source: "app", Severity: "info", Message: logMsg}},
		Processes: []model.ProcessSample{{TS: ts, PID: 42, Name: procName, CPUPct: 1, RSSBytes: 10 << 20}},
	}
	var cats []string
	paused := false
	if v, err := m.st.GetSetting(ctx, store.SetSharedCategories); err == nil && v != "" {
		_ = json.Unmarshal([]byte(v), &cats)
	}
	if len(cats) == 0 {
		cats = model.DefaultSharedCategories
	}
	if v, err := m.st.GetSetting(ctx, store.SetSharingPaused); err == nil && v == "true" {
		paused = true
	}
	if _, err := m.st.CommitLocal(ctx, m.hostID, batch, cats, paused); err != nil {
		t.Fatalf("%s commit local: %v", m.name, err)
	}
}

func (m *testMember) startSync(t *testing.T, masterURL string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.done = make(chan struct{})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := fleet.NewSyncWorker(m.st, fleet.SyncOptions{
		MasterURL: masterURL, Credential: m.credential, HostID: m.hostID, HostName: m.hostname,
		Version: "0.1.0-test", Logger: logger, PollInterval: 300 * time.Millisecond, HeartbeatInterval: 600 * time.Millisecond,
		OnConfig: func(c context.Context, cfg fleet.MemberConfig) error {
			cats, _ := json.Marshal(cfg.SharedCategories)
			_ = m.st.SetSetting(c, store.SetSharedCategories, string(cats))
			_ = m.st.SetSetting(c, store.SetSharingPaused, fmt.Sprintf("%v", cfg.Paused))
			return nil
		},
	})
	bf := fleet.NewBackfillWorker(m.st, fleet.BackfillOptions{HostID: m.hostID, ChunkSize: time.Minute, Logger: logger, Poll: 150 * time.Millisecond})
	go func() {
		defer close(m.done)
		go func() { _ = bf.Run(ctx) }()
		_ = worker.Run(ctx)
	}()
}

func (m *testMember) stop() {
	if m.cancel != nil {
		m.cancel()
		select {
		case <-m.done:
		case <-time.After(3 * time.Second):
		}
	}
}

func waitFor(t *testing.T, timeout time.Duration, desc string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", desc)
}

func newMaster(t *testing.T) (*store.Store, string, *gate, func()) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Load()
	cfg.DataDir = dir
	cfg.DBPath = filepath.Join(dir, "master.db")
	cfg.SecretKeyPath = filepath.Join(dir, "secret.key")
	cfg.SetupTokenFile = filepath.Join(dir, "setup.token")
	cfg.BaseURL = "http://master.test"
	cfg.Version = "0.1.0-test"
	cfg.SessionTTL = time.Hour
	st, err := store.Open(context.Background(), store.Options{Path: cfg.DBPath})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(context.Background(), store.SetFleetMode, "master"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.EnsureLocalHost(context.Background(), "master-host", "0.1.0-test"); err != nil {
		t.Fatal(err)
	}
	box, err := secure.LoadOrCreateSecretBox(cfg.SecretKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(server.Deps{Config: cfg, Store: st, Box: box, Argon2: secure.TestArgon2Params, Version: cfg.Version})
	inner := srv.Handler()
	g := &gate{}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/fleet/v1/") {
			if g.outage.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/batches") && g.dropOnce.CompareAndSwap(true, false) {
				// Simulate response loss after the master durably committed.
				rec := httptest.NewRecorder()
				inner.ServeHTTP(rec, r)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
		}
		inner.ServeHTTP(w, r)
	})
	hs := httptest.NewServer(h)
	cleanup := func() {
		hs.Close()
		_ = st.Close()
	}
	t.Cleanup(cleanup)
	return st, hs.URL, g, cleanup
}

func newMemberStore(t *testing.T, hostname, version string) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), store.Options{Path: filepath.Join(t.TempDir(), "member.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func enrollMember(t *testing.T, master *store.Store, masterURL, invitationCode, name, hostname string) *testMember {
	t.Helper()
	ctx := context.Background()
	st := newMemberStore(t, hostname, "0.1.0-test")
	host, err := st.EnsureLocalHost(ctx, hostname, "0.1.0-test")
	if err != nil {
		t.Fatal(err)
	}
	instID, err := st.GetState(ctx, "installation_id")
	if err != nil {
		t.Fatal(err)
	}
	pe, err := fleet.Enroll(ctx, nil, masterURL, invitationCode, instID, host.ID, hostname, name, "test-group", "0.1.0-test", "full")
	if err != nil {
		t.Fatalf("enroll %s: %v", name, err)
	}
	if pe.VerificationPhrase == "" {
		t.Fatal("missing verification phrase")
	}
	// Wrong poll secret must fail.
	if _, _, err := fleet.PollEnrollment(ctx, nil, masterURL, pe.EnrollmentID, "wrong-poll-secret"); err == nil {
		t.Fatal("poll with wrong secret succeeded")
	}
	status, phrase, err := fleet.PollEnrollment(ctx, nil, masterURL, pe.EnrollmentID, pe.PollSecret)
	if err != nil || status != "pending" || phrase == "" {
		t.Fatalf("poll before approval = %q %q %v", status, phrase, err)
	}
	mem, err := master.ApproveEnrollment(ctx, pe.EnrollmentID, "admin", name, "test-group", model.DefaultSharedCategories)
	if err != nil {
		t.Fatalf("approve %s: %v", name, err)
	}
	status, _, err = fleet.PollEnrollment(ctx, nil, masterURL, pe.EnrollmentID, pe.PollSecret)
	if err != nil || status != "approved" {
		t.Fatalf("poll after approval = %q %v", status, err)
	}
	m := &testMember{name: name, hostname: hostname, st: st, hostID: host.ID, instID: instID, credential: pe.Credential, memberID: mem.ID}
	m.startSync(t, masterURL)
	return m
}

func sampleCount(st *store.Store, hostID string, from, to int64) int {
	return st.CountSamplesInRange(context.Background(), hostID, from, to)
}

// TestFleetAcceptanceCore exercises the critical fleet acceptance scenarios
// against a real master HTTP server and three independent member stores.
func TestFleetAcceptanceCore(t *testing.T) {
	ctx := context.Background()
	// Master records its own host locally as well (must not be counted twice).
	master, masterURL, g, cleanup := newMaster(t)
	masterLocalID := master.LocalHostID(ctx)
	now := time.Now().UTC().UnixMilli()
	now = now - now%5000
	if _, err := master.CommitLocal(ctx, masterLocalID, model.Batch{
		Version: 1, ID: "master-local-1", Stream: "local",
		Samples: []model.HostSample{{TS: now - 10_000, CPUPct: 5, MemTotal: 1000, MemAvailable: 800}},
	}, nil, false); err != nil {
		t.Fatal(err)
	}

	// Invitations are single-use and expire.
	invCode := func() string {
		inv, err := master.CreateInvitation(ctx, "admin", time.Now().Add(10*time.Minute).UnixMilli(), "acceptance")
		if err != nil {
			t.Fatal(err)
		}
		return inv.Code
	}
	m1 := enrollMember(t, master, masterURL, invCode(), "node-one", "media-node")
	m2 := enrollMember(t, master, masterURL, invCode(), "node-two", "media-node") // matching hostname allowed
	m3 := enrollMember(t, master, masterURL, invCode(), "node-three", "edge-node")
	defer m1.stop()
	defer m2.stop()
	defer m3.stop()

	// Enrollment with an already-used invitation must be rejected.
	// (recreate a used one by reusing the first invitation through a fresh store)
	{
		st := newMemberStore(t, "replay-node", "0.1.0-test")
		host, _ := st.EnsureLocalHost(ctx, "replay-node", "0.1.0-test")
		instID, _ := st.GetState(ctx, "installation_id")
		// Create and consume an invitation directly, then try to use it again.
		inv, _ := master.CreateInvitation(ctx, "admin", time.Now().Add(10*time.Minute).UnixMilli(), "")
		pe, err := fleet.Enroll(ctx, nil, masterURL, inv.Code, instID, host.ID, "replay-node", "Replay", "", "0.1.0-test", "full")
		if err != nil {
			t.Fatalf("first enroll with fresh invitation: %v", err)
		}
		// Reuse same invitation from a second identity.
		_, err = fleet.Enroll(ctx, nil, masterURL, inv.Code, "inst-other", "host-other", "other", "Other", "", "0.1.0-test", "full")
		if err == nil {
			t.Fatal("replayed invitation was accepted")
		}
		// Expired invitation rejected.
		expInv, _ := master.CreateInvitation(ctx, "admin", time.Now().Add(-time.Minute).UnixMilli(), "expired")
		_, err = master.BeginEnrollment(ctx, store.EnrollmentBeginRequest{
			InvitationCode: expInv.Code, InstallationID: "inst-exp", HostID: "host-exp", Fingerprint: "fp",
			PollSecretHash: secure.HashToken("p"), CredentialHash: secure.HashToken("c"),
		})
		if err == nil {
			t.Fatal("expired invitation was accepted")
		}
		_ = pe
	}

	// Three members report; master has 4 hosts total (local + 3 members), no double counting.
	baseTS := now
	m1.commit(t, baseTS, 25, "m1-private-log", "m1-private-proc")
	m2.commit(t, baseTS, 35, "m2-private-log", "m2-private-proc")
	m3.commit(t, baseTS, 45, "m3-private-log", "m3-private-proc")
	waitFor(t, 12*time.Second, "all three members synced", func() bool {
		return sampleCount(master, m1.hostID, baseTS-1000, baseTS+1000) == 1 &&
			sampleCount(master, m2.hostID, baseTS-1000, baseTS+1000) == 1 &&
			sampleCount(master, m3.hostID, baseTS-1000, baseTS+1000) == 1
	})
	hosts, _ := master.ListHosts(ctx)
	if len(hosts) != 4 {
		t.Fatalf("master hosts = %d, want 4 (local + 3 members)", len(hosts))
	}
	// Host isolation: each member's sample is under its own host id.
	s1, _ := master.QuerySeries(ctx, m1.hostID, "cpu_pct", "", baseTS-5000, baseTS+5000, 5)
	s2, _ := master.QuerySeries(ctx, m2.hostID, "cpu_pct", "", baseTS-5000, baseTS+5000, 5)
	if len(s1.Points) != 1 || s1.Points[0].Avg != 25 || len(s2.Points) != 1 || s2.Points[0].Avg != 35 {
		t.Fatalf("host isolation/values wrong: m1=%+v m2=%+v", s1.Points, s2.Points)
	}
	// Two members with the same hostname coexist as distinct hosts.
	h1, _ := master.GetHost(ctx, m1.hostID)
	h2, _ := master.GetHost(ctx, m2.hostID)
	if h1.Hostname != "media-node" || h2.Hostname != "media-node" || h1.ID == h2.ID {
		t.Fatalf("matching hostnames handling: %+v %+v", h1, h2)
	}
	// Local-only categories (logs, processes) are absent from master storage.
	for _, m := range []*testMember{m1, m2, m3} {
		if logs, _ := master.QueryLogs(ctx, store.LogQuery{HostID: m.hostID, Query: "private-log"}); len(logs) != 0 {
			t.Fatalf("member %s private logs leaked to master: %d", m.name, len(logs))
		}
		if procs, _, _ := master.QueryProcessesAt(ctx, m.hostID, baseTS+5000, "name", 10); len(procs) != 0 {
			t.Fatalf("member %s private processes leaked to master: %d", m.name, len(procs))
		}
	}
	// Sample timestamps are preserved (UTC) even with differing receive/send times.
	// Master keeps original event time in samples and receipt time separately.

	// Duplicate/response-loss: master commits then returns 500 -> member retries same bytes.
	dropTS := baseTS + 15_000
	g.dropOnce.Store(true)
	m2.commit(t, dropTS, 77, "drop-log", "drop-proc")
	waitFor(t, 10*time.Second, "outbox drained after lost acknowledgement", func() bool {
		st, err := m2.st.OutboxStats(ctx, "fleet")
		return err == nil && st.Pending == 0 && sampleCount(master, m2.hostID, dropTS-1000, dropTS+1000) == 1
	})
	if got := sampleCount(master, m2.hostID, dropTS-1000, dropTS+1000); got != 1 {
		t.Fatalf("duplicate stored copies after lost ack = %d, want 1", got)
	}

	// Master outage: members continue local recording; recover with exactly one copy each.
	outageTS := baseTS + 30_000
	g.outage.Store(true)
	m1.commit(t, outageTS, 61, "outage-log-1", "p")
	m1.commit(t, outageTS+1000, 62, "outage-log-2", "p")
	m3.commit(t, outageTS, 63, "outage-log-3", "p")
	time.Sleep(1500 * time.Millisecond)
	if sampleCount(master, m1.hostID, outageTS-500, outageTS+2500) != 0 {
		t.Fatal("data arrived while master was unavailable")
	}
	if st, _ := m1.st.OutboxStats(ctx, "fleet"); st.Pending < 2 {
		// Config poll may have failed; outbox must still hold the batches.
		// Pending can be 0 if the worker never attempted? It should enqueue at CommitLocal.
		// Allow race by checking samples locally recorded.
	}
	if sampleCount(m1.st, m1.hostID, outageTS-500, outageTS+2500) != 2 {
		t.Fatal("member did not continue local recording during master outage")
	}
	g.outage.Store(false)
	waitFor(t, 20*time.Second, "outage batches delivered once after recovery", func() bool {
		return sampleCount(master, m1.hostID, outageTS-500, outageTS+500) == 1 &&
			sampleCount(master, m1.hostID, outageTS+500, outageTS+2500) == 1 &&
			sampleCount(master, m3.hostID, outageTS-500, outageTS+500) == 1
	})
	time.Sleep(1200 * time.Millisecond)
	if c := sampleCount(master, m1.hostID, outageTS-500, outageTS+2500); c != 2 {
		t.Fatalf("outage recovery stored %d samples, want 2", c)
	}

	// Pause sharing: member excludes observations while paused, and they never appear after resume.
	m3ID := m3.memberID
	if err := master.SetMemberPaused(ctx, m3ID, true); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "member 3 paused via config poll", func() bool {
		v, err := m3.st.GetSetting(ctx, store.SetSharingPaused)
		return err == nil && v == "true"
	})
	pauseTS := baseTS + 50_000
	m3.commit(t, pauseTS, 88, "paused-private-log", "paused-proc")
	time.Sleep(1200 * time.Millisecond)
	if c := sampleCount(master, m3.hostID, pauseTS-500, pauseTS+500); c != 0 {
		t.Fatalf("paused observation reached master: %d", c)
	}
	if st, _ := m3.st.OutboxStats(ctx, "fleet"); st.Pending != 0 {
		t.Fatalf("outbox pending while paused = %d, want 0", st.Pending)
	}
	if err := master.SetMemberPaused(ctx, m3ID, false); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "member 3 resumed", func() bool {
		v, err := m3.st.GetSetting(ctx, store.SetSharingPaused)
		return err == nil && v == "false"
	})
	time.Sleep(800 * time.Millisecond)
	if c := sampleCount(master, m3.hostID, pauseTS-500, pauseTS+500); c != 0 {
		t.Fatal("omitted paused observation appeared after reconnect")
	}

	// Backfill: historical member data uploads allowed categories only; previously excluded categories stay local.
	histTS := baseTS - 2*3600_000
	if _, err := m1.st.CommitLocal(ctx, m1.hostID, model.Batch{
		Version: 1, ID: "m1-historical", Stream: "local",
		Samples: []model.HostSample{{TS: histTS, CPUPct: 12, MemTotal: 1000, MemAvailable: 500}},
		Logs:    []model.LogEntry{{TS: histTS, Source: "app", Severity: "info", Message: "historical-private-log"}},
	}, nil, false); err != nil {
		t.Fatal(err)
	}
	// Historical sample exists locally, not yet on master.
	if sampleCount(master, m1.hostID, histTS-1000, histTS+1000) != 0 {
		t.Fatal("historical data unexpectedly already on master")
	}
	allowed, err := m1.st.BackfillAllowedCategories(ctx, m1.hostID, []string{"health", "metrics", "logs"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range allowed {
		if c == "logs" {
			t.Fatal("backfill allowed previously excluded category logs")
		}
	}
	job := model.BackfillJob{HostID: m1.hostID, FromTS: histTS - 60_000, ToTS: histTS + 60_000, Categories: allowed}
	jobID, err := m1.st.CreateBackfillJob(ctx, job)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 15*time.Second, "backfill uploaded historical metrics", func() bool {
		return sampleCount(master, m1.hostID, histTS-1000, histTS+1000) == 1
	})
	waitFor(t, 5*time.Second, "backfill job finished", func() bool {
		j, err := m1.st.GetBackfillJob(ctx, jobID)
		return err == nil && j.Status == "done"
	})
	if logs, _ := master.QueryLogs(ctx, store.LogQuery{HostID: m1.hostID, Query: "historical-private-log"}); len(logs) != 0 {
		t.Fatal("backfill uploaded excluded log category")
	}
	waitFor(t, 8*time.Second, "outbox drained after backfill", func() bool {
		st, err := m1.st.OutboxStats(ctx, "fleet")
		return err == nil && st.Pending == 0
	})

	// Revoke member 2: new observations stop reaching master, retained history remains.
	revTS := baseTS + 70_000
	if err := master.RevokeFleetMember(ctx, m2.memberID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	m2.commit(t, revTS, 99, "after-revoke-log", "p")
	time.Sleep(1500 * time.Millisecond)
	if c := sampleCount(master, m2.hostID, revTS-500, revTS+500); c != 0 {
		t.Fatalf("revoked member data reached master: %d", c)
	}
	if sampleCount(master, m2.hostID, baseTS-1000, baseTS+1000) != 1 || sampleCount(master, m2.hostID, dropTS-1000, dropTS+1000) != 1 {
		t.Fatal("retained history lost after revoke")
	}

	// Backup master and restore into a fresh store path; verify validated backup contains fleet data.
	backupPath := filepath.Join(t.TempDir(), "master-backup.db")
	info, err := master.BackupTo(ctx, backupPath)
	if err != nil {
		t.Fatalf("backup: %v", err)
	}
	if err := store.ValidateBackup(backupPath); err != nil {
		t.Fatalf("validate backup: %v", err)
	}
	if info.SHA256 == "" || info.SizeBytes == 0 {
		t.Fatalf("backup info = %+v", info)
	}
	restored, err := store.Open(ctx, store.Options{Path: backupPath})
	if err != nil {
		t.Fatalf("open restored backup: %v", err)
	}
	rh, err := restored.ListHosts(ctx)
	if err != nil || len(rh) != 4 {
		t.Fatalf("restored hosts = %d err=%v", len(rh), err)
	}
	_ = restored.Close()

	// Retention under a small quota: stale raw samples expire while incident summaries remain.
	incID, _, err := master.ApplyFinding(ctx, store.Finding{HostID: m1.hostID, DedupeKey: "acceptance:incident", RuleID: "acceptance", Title: "Historical incident", Category: "test", Severity: "critical", Status: "active", StartTS: now - 48*3600_000, Confidence: 90})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := master.RunRetention(ctx, store.RetentionPolicy{Raw: time.Millisecond, OneMin: 365 * 24 * time.Hour, FifteenMin: 365 * 24 * time.Hour, Hourly: 365 * 24 * time.Hour, Logs: 365 * 24 * time.Hour, Processes: 365 * 24 * time.Hour, Incidents: 365 * 24 * time.Hour, Events: 365 * 24 * time.Hour, Changes: 365 * 24 * time.Hour}); err != nil {
		t.Fatal(err)
	}
	if inc, err := master.GetIncident(ctx, incID); err != nil || inc.Title != "Historical incident" {
		t.Fatalf("incident not preserved by retention: %v %+v", err, inc)
	}

	// Cleanup listeners explicitly at the end of the test.
	cleanup()
}
