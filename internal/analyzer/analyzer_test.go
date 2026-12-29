package analyzer

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

func testEngine(t *testing.T) (*store.Store, *Engine, *int64, model.Host) {
	t.Helper()
	now := time.Date(2026, 3, 1, 3, 45, 0, 0, time.UTC).UnixMilli()
	now = now - now%5000
	clock := &now
	st, err := store.Open(context.Background(), store.Options{
		Path: filepath.Join(t.TempDir(), "bb.db"),
		Now:  func() time.Time { return time.UnixMilli(*clock).UTC() },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	host, err := st.EnsureLocalHost(context.Background(), "test-server", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	opts := DefaultOptions()
	opts.CPUHigh = 80
	opts.CPUDuration = 10 * time.Second
	opts.MemHigh = 80
	opts.MemDuration = 10 * time.Second
	opts.DiskHigh = 90
	opts.DiskDuration = 10 * time.Second
	opts.SwapDuration = 10 * time.Second
	opts.IODuration = 10 * time.Second
	opts.TempDuration = 10 * time.Second
	eng := NewEngine(st, opts, nil)
	eng.now = func() time.Time { return time.UnixMilli(*clock).UTC() }
	return st, eng, clock, host
}

func ingest(t *testing.T, st *store.Store, hostID, id string, seq int64, batch model.Batch) {
	t.Helper()
	batch.Version = model.ProtocolVersion
	batch.ID = id
	batch.Stream = "test"
	batch.Seq = seq
	if _, err := st.Ingest(context.Background(), store.IngestRequest{SourceID: "src-test", HostID: hostID, Batch: batch, Kind: "local"}); err != nil {
		t.Fatalf("ingest %s: %v", id, err)
	}
}

func TestCPUSaturationLifecycleWithProcessCause(t *testing.T) {
	ctx := context.Background()
	st, eng, clock, host := testEngine(t)
	now := *clock
	var seq int64
	for i := -2; i <= 0; i++ {
		ts := now + int64(i)*5000
		seq++
		ingest(t, st, host.ID, "cpu-"+time.UnixMilli(ts).String(), seq, model.Batch{
			Samples:   []model.HostSample{{TS: ts, CPUPct: 95, CPUUser: 90, Load1: 8, MemTotal: 1000, MemAvailable: 500, ProcCount: 50}},
			Processes: []model.ProcessSample{{TS: ts, PID: 1234, Name: "ffmpeg", CPUPct: 88, RSSBytes: 100 << 20}},
		})
	}
	if err := eng.EvaluateHost(ctx, host, now); err != nil {
		t.Fatal(err)
	}
	incs, _ := st.ListIncidents(ctx, store.IncidentFilter{HostID: host.ID, Status: "active"})
	var cpuInc *model.Incident
	for i := range incs {
		if incs[i].RuleID == "cpu_saturation" {
			cpuInc = &incs[i]
		}
	}
	if cpuInc == nil {
		t.Fatalf("expected cpu incident, got %+v", incs)
	}
	if cpuInc.Severity != "critical" {
		t.Fatalf("severity = %s", cpuInc.Severity)
	}
	full, err := st.GetIncident(ctx, cpuInc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Evidence) == 0 {
		t.Fatal("expected evidence")
	}
	foundProc := false
	for _, c := range full.Causes {
		if strings.Contains(c.Label, "ffmpeg") {
			foundProc = true
		}
	}
	if !foundProc {
		t.Fatalf("expected ffmpeg cause, got %+v", full.Causes)
	}
	if !strings.Contains(full.ConfidenceExpl, "Deterministic rule") {
		t.Fatalf("confidence explanation missing: %q", full.ConfidenceExpl)
	}

	// Now normal samples for 20s; incident should resolve.
	for i := 1; i <= 4; i++ {
		ts := now + int64(i)*5000
		seq++
		ingest(t, st, host.ID, "cpu-ok-"+time.UnixMilli(ts).String(), seq, model.Batch{
			Samples: []model.HostSample{{TS: ts, CPUPct: 10, MemTotal: 1000, MemAvailable: 800}},
		})
	}
	*clock = now + 20000
	if err := eng.EvaluateHost(ctx, host, *clock); err != nil {
		t.Fatal(err)
	}
			// Note: TestIngest has updateLiveness false; host connectivity doesn't matter here because IsSelf.
	got, err := st.GetIncident(ctx, cpuInc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "resolved" {
		t.Fatalf("incident status = %s, want resolved", got.Status)
	}
}

func TestDiskSpaceCorrelatesBackupLog(t *testing.T) {
	ctx := context.Background()
	st, eng, clock, host := testEngine(t)
	now := *clock
	var seq int64
	for i := -2; i <= 0; i++ {
		ts := now + int64(i)*5000
		seq++
		ingest(t, st, host.ID, "disk-"+time.UnixMilli(ts).String(), seq, model.Batch{
			Samples: []model.HostSample{{TS: ts, DiskUsedPct: 96, MemTotal: 1000, MemAvailable: 500}},
			Filesystems: []model.FSSample{{TS: ts, Mount: "/", Device: "/dev/sda1", FSType: "ext4",
				TotalBytes: 1000, UsedBytes: 960, FreeBytes: 40, UsedPct: 96}},
			Logs:      []model.LogEntry{{TS: ts, Source: "cron", Severity: "info", Message: "scheduled backup started"}},
			Processes: []model.ProcessSample{{TS: ts, PID: 55, Name: "restic", IOWriteBytes: 900 << 20, RSSBytes: 50 << 20}},
		})
	}
	if err := eng.EvaluateHost(ctx, host, now); err != nil {
		t.Fatal(err)
	}
	incs, _ := st.ListIncidents(ctx, store.IncidentFilter{HostID: host.ID, Status: "active"})
	var inc *model.Incident
	for i := range incs {
		if incs[i].RuleID == "disk_space" {
			inc = &incs[i]
		}
	}
	if inc == nil {
		t.Fatalf("expected disk incident, got %+v", incs)
	}
	full, _ := st.GetIncident(ctx, inc.ID)
	foundBackup := false
	for _, c := range full.Causes {
		if strings.Contains(c.Label, "backup") || strings.Contains(c.Label, "restic") {
			foundBackup = true
			if c.Relation != "possible" && c.Relation != "likely" {
				t.Fatalf("correlation should not be confirmed causation: %+v", c)
			}
		}
	}
	if !foundBackup {
		t.Fatalf("expected backup/restic cause, got %+v", full.Causes)
	}
}

func TestContainerRestartLoopAndOOM(t *testing.T) {
	ctx := context.Background()
	st, eng, clock, host := testEngine(t)
	now := *clock
	var seq int64
	for i := 0; i < 4; i++ {
		ts := now - int64(4-i)*60_000
		seq++
		ingest(t, st, host.ID, "cont-"+time.UnixMilli(ts).String(), seq, model.Batch{
			Samples: []model.HostSample{{TS: now, MemTotal: 1000, MemAvailable: 500}},
			ContainerEv: []model.ContainerEvent{
				{TS: ts, ContainerID: "abc123def456", Name: "worker", Action: "restart", Image: "app:1", Severity: "warning", Summary: "Container worker restarted"},
			},
			Changes: []model.Change{{TS: now - 10*60_000, Kind: "container_image", Entity: "worker", Summary: "Docker image changed for worker to app:2", Severity: "notice"}},
			Containers: []model.ContainerSnapshot{{TS: now, ContainerID: "abc123def456", Name: "worker", Image: "app:2", State: "running", Health: "unhealthy", RestartCount: 4}},
		})
	}
	if err := eng.EvaluateHost(ctx, host, now); err != nil {
		t.Fatal(err)
	}
	incs, _ := st.ListIncidents(ctx, store.IncidentFilter{HostID: host.ID, Status: "active"})
	var loop *model.Incident
	var unhealthy *model.Incident
	for i := range incs {
		switch incs[i].RuleID {
		case "container_restart":
			loop = &incs[i]
		case "container_unhealthy":
			unhealthy = &incs[i]
		}
	}
	if loop == nil {
		t.Fatalf("expected container restart loop incident, got %+v", incs)
	}
	if unhealthy == nil {
		t.Fatal("expected unhealthy container incident")
	}
	full, _ := st.GetIncident(ctx, loop.ID)
	foundImage := false
	for _, c := range full.Causes {
		if strings.Contains(c.Label, "image") {
			foundImage = true
		}
	}
	if !foundImage {
		t.Fatalf("expected image change cause, got %+v", full.Causes)
	}
}

func TestAlertRuleSustainedAndResolution(t *testing.T) {
	ctx := context.Background()
	st, eng, clock, host := testEngine(t)
	now := *clock
	rule := model.AlertRule{Name: "High CPU", HostID: host.ID, Metric: "cpu_pct", Operator: ">=", Threshold: 80,
		DurationSec: 5, Severity: "warning", Category: "cpu_saturation", Enabled: true, CooldownSec: 60}
	if err := st.CreateAlertRule(ctx, &rule); err != nil {
		t.Fatal(err)
	}
	// t0: breach begins (pending)
	ingest(t, st, host.ID, "alert-1", 1, model.Batch{Samples: []model.HostSample{{TS: now, CPUPct: 95, MemTotal: 1000, MemAvailable: 500}}})
	if err := eng.evaluateAlertRules(ctx, []model.Host{host}, now); err != nil {
		t.Fatal(err)
	}
	ins, _ := st.ListIncidents(ctx, store.IncidentFilter{HostID: host.ID})
	if len(ins) != 0 {
		t.Fatalf("incident created before duration elapsed: %+v", ins)
	}
	stt, _ := st.GetAlertState(ctx, rule.ID, host.ID)
	if stt.State != "pending" {
		t.Fatalf("state = %s", stt.State)
	}
	// t0+6s: still breaching -> incident opened.
	*clock = now + 6000
	ingest(t, st, host.ID, "alert-2", 2, model.Batch{Samples: []model.HostSample{{TS: *clock, CPUPct: 96, MemTotal: 1000, MemAvailable: 500}}})
	if err := eng.evaluateAlertRules(ctx, []model.Host{host}, *clock); err != nil {
		t.Fatal(err)
	}
	ins, _ = st.ListIncidents(ctx, store.IncidentFilter{HostID: host.ID, Status: "active"})
	if len(ins) != 1 || ins[0].RuleID != rule.ID {
		t.Fatalf("expected alert incident, got %+v", ins)
	}
	if ins[0].Severity != "warning" {
		t.Fatalf("severity = %s", ins[0].Severity)
	}
	// Recovered sample -> resolve.
	*clock = now + 12000
	ingest(t, st, host.ID, "alert-3", 3, model.Batch{Samples: []model.HostSample{{TS: *clock, CPUPct: 10, MemTotal: 1000, MemAvailable: 500}}})
	if err := eng.evaluateAlertRules(ctx, []model.Host{host}, *clock); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetIncident(ctx, ins[0].ID)
	if got.Status != "resolved" {
		t.Fatalf("alert incident status = %s", got.Status)
	}
}

func TestServiceOutageDependencyCorrelation(t *testing.T) {
	ctx := context.Background()
	st, eng, clock, host := testEngine(t)
	now := *clock
	db := model.ServiceCheck{HostID: host.ID, Name: "postgres", Kind: "tcp", Target: "127.0.0.1:5432", Enabled: true}
	app := model.ServiceCheck{HostID: host.ID, Name: "web", Kind: "http", Target: "http://127.0.0.1:8080", Enabled: true}
	if err := st.CreateServiceCheck(ctx, &db); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateServiceCheck(ctx, &app); err != nil {
		t.Fatal(err)
	}
	dep := model.ServiceDependency{SourceService: "web", TargetService: "postgres", SourceHostID: host.ID, TargetHostID: host.ID}
	if err := st.CreateServiceDependency(ctx, &dep); err != nil {
		t.Fatal(err)
	}
	ingest(t, st, host.ID, "svc-1", 1, model.Batch{
		Samples: []model.HostSample{{TS: now, MemTotal: 1000, MemAvailable: 500}},
		ServiceResults: []model.ServiceCheckResult{
			{CheckID: db.ID, TS: now, OK: false, Error: "connection refused"},
			{CheckID: app.ID, TS: now + 1000, OK: false, Error: "HTTP 502"},
		},
	})
	if err := eng.EvaluateHost(ctx, host, now+1000); err != nil {
		t.Fatal(err)
	}
	incs, _ := st.ListIncidents(ctx, store.IncidentFilter{HostID: host.ID, Status: "active"})
	var web *model.Incident
	for i := range incs {
		if strings.Contains(incs[i].Title, "web") {
			web = &incs[i]
		}
	}
	if web == nil {
		t.Fatalf("expected web outage incident, got %+v", incs)
	}
	full, _ := st.GetIncident(ctx, web.ID)
	found := false
	for _, c := range full.Causes {
		if strings.Contains(c.Label, "postgres") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected dependency cause, got %+v", full.Causes)
	}
}

func TestQuietHoursSuppressNonCriticalNotifications(t *testing.T) {
	ctx := context.Background()
	st, eng, clock, host := testEngine(t)
	now := *clock // 03:45 UTC
	ch := model.NotificationChannel{Name: "test", Type: "inapp", Enabled: true, MinSeverity: "info"}
	if err := st.CreateChannel(ctx, &ch); err != nil {
		t.Fatal(err)
	}
	q := model.QuietHours{StartMinute: 0, EndMinute: 1439, Timezone: "UTC", Enabled: true}
	if err := st.CreateQuietHours(ctx, &q); err != nil {
		t.Fatal(err)
	}
	// Warning severity should be suppressed during quiet hours.
	eng.notify(ctx, &model.Incident{ID: "inc-warn", HostID: host.ID, Title: "Warning incident", Severity: "warning"}, "opened", 0)
	if list, _ := st.ListNotifications(ctx, 10); len(list) != 0 {
		t.Fatalf("warning notification sent during quiet hours: %+v", list)
	}
	// Critical and emergency incidents are still delivered.
	eng.notify(ctx, &model.Incident{ID: "inc-crit", HostID: host.ID, Title: "Critical incident", Severity: "critical"}, "opened", 0)
	eng.notify(ctx, &model.Incident{ID: "inc-emerg", HostID: host.ID, Title: "Emergency incident", Severity: "emergency"}, "opened", 0)
	list, _ := st.ListNotifications(ctx, 10)
	if len(list) != 2 {
		t.Fatalf("critical/emergency notifications = %d, want 2", len(list))
	}
	// Outside the quiet window warning notifications resume.
	q = model.QuietHours{ID: q.ID, StartMinute: 60, EndMinute: 120, Timezone: "UTC", Enabled: true}
	if err := st.CreateQuietHours(ctx, &q); err != nil {
		t.Fatal(err)
	}
	eng.notify(ctx, &model.Incident{ID: "inc-warn-2", HostID: host.ID, Title: "Warning after quiet hours", Severity: "warning"}, "opened", 0)
	list, _ = st.ListNotifications(ctx, 10)
	if len(list) != 3 {
		t.Fatalf("warning outside quiet hours not delivered: total=%d", len(list))
	}
	_ = now
}
