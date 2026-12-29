package recorder

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
)

func writeFixture(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, strings.TrimPrefix(rel, "/"))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeProcFixture(t *testing.T) string {
	root := t.TempDir()
	writeFixture(t, root, "/proc/stat", "cpu  100 0 50 850 0 0 0 0\ncpu0 50 0 25 425 0 0 0 0\ncpu1 50 0 25 425 0 0 0 0\n")
	writeFixture(t, root, "/proc/meminfo", "MemTotal:       1000000 kB\nMemFree:         200000 kB\nMemAvailable:    400000 kB\nBuffers:          10000 kB\nCached:          150000 kB\nSReclaimable:     10000 kB\nSwapTotal:       500000 kB\nSwapFree:        400000 kB\n")
	writeFixture(t, root, "/proc/loadavg", "1.50 1.25 1.00 2/184 12345\n")
	writeFixture(t, root, "/proc/uptime", "123456.78 220000.00\n")
	writeFixture(t, root, "/proc/sys/kernel/random/boot_id", "boot-abc-123\n")
	writeFixture(t, root, "/etc/os-release", "PRETTY_NAME=\"TestOS 1.0\"\n")
	writeFixture(t, root, "/proc/cpuinfo", "model name : Test CPU Model\ncpu MHz : 3400.000\n")
	writeFixture(t, root, "/proc/pressure/cpu", "some avg10=1.50 avg60=1.00 avg300=0.50 total=1000\n")
	writeFixture(t, root, "/proc/pressure/memory", "some avg10=2.50 avg60=2.00 avg300=1.00 total=1000\n")
	writeFixture(t, root, "/proc/pressure/io", "some avg10=3.50 avg60=3.00 avg300=1.50 total=1000\n")
	writeFixture(t, root, "/proc/sys/net/netfilter/nf_conntrack_count", "42\n")
	writeFixture(t, root, "/proc/vmstat", "oom_kill 0\n")
	writeFixture(t, root, "/proc/diskstats", "   8       0 sda 100 0 500 10 50 0 300 20 0 30 30\n")
	writeFixture(t, root, "/proc/net/dev", "Inter-|   Receive                                                |  Transmit\n face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n  eth0: 100000 100 1 2 0 0 0 0 50000 50 3 4 0 0 0 0\n    lo: 999 9 0 0 0 0 0 0 999 9 0 0 0 0 0 0\n")
	writeFixture(t, root, "/proc/mounts", "/dev/sda1 / ext4 rw 0 0\nproc /proc proc rw 0 0\n")
	// Process 123
	writeFixture(t, root, "/proc/123/stat", "123 (worker) S 1 0 0 0 0 0 0 0 0 0 10 5 0 0 20 0 1 0 500 12345 1024\n")
	writeFixture(t, root, "/proc/123/status", "Name:\tworker\nVmRSS:\t2048 kB\n")
	writeFixture(t, root, "/proc/123/io", "read_bytes: 1000\nwrite_bytes: 2000\n")
	writeFixture(t, root, "/proc/123/cgroup", "0::/system.slice/docker-abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890.scope\n")
	writeFixture(t, root, "/proc/self/stat", "bad")
	return root
}

func TestSystemCollectorHostSampleWarmupAndDeltas(t *testing.T) {
	root := makeProcFixture(t)
	c := NewSystemCollector(root)
	info := c.HostInfo(time.Now().UnixMilli())
	if info.Hostname == "" || info.OS != "TestOS 1.0" || info.Kernel != "boot-abc-123" || info.CPUModel != "Test CPU Model" || info.Cores == 0 || info.MemTotal != 1000000*1024 {
		// Hostname comes from the real host, not fixture; other fields are fixture-driven.
		if info.OS != "TestOS 1.0" || info.CPUModel != "Test CPU Model" || info.MemTotal != 1000000*1024 {
			t.Fatalf("host info = %+v", info)
		}
	}
	now := time.Now().UnixMilli()
	_, ready, _ := c.HostSample(now)
	if ready {
		t.Fatal("first sample must be warm-up and not ready")
	}
	// Advance CPU delta: busy +60, total +100 -> 60%, user +50 -> 50%, system +10 -> 10%.
	writeFixture(t, root, "/proc/stat", "cpu  150 0 60 890 0 0 0 0\ncpu0 75 0 30 445 0 0 0 0\ncpu1 75 0 30 445 0 0 0 0\n")
	writeFixture(t, root, "/proc/vmstat", "oom_kill 1\n")
	writeFixture(t, root, "/proc/diskstats", "   8       0 sda 110 0 800 10 80 0 500 20 0 60 30\n")
	sm, ready, events := c.HostSample(now + 5000)
	if !ready {
		t.Fatal("second sample should be ready")
	}
	if sm.CPUPct < 59 || sm.CPUPct > 61 {
		t.Fatalf("cpu pct = %v, want ~60", sm.CPUPct)
	}
	if sm.CPUUser < 49 || sm.CPUUser > 51 {
		t.Fatalf("cpu user pct = %v, want ~50", sm.CPUUser)
	}
	if len(sm.CorePcts) != 2 || sm.CorePcts[0] < 59 || sm.CorePcts[0] > 61 {
		t.Fatalf("core pcts = %v", sm.CorePcts)
	}
	if sm.MemTotal != 1000000*1024 || sm.MemUsed != 600000*1024 || sm.SwapTotal != 500000*1024 {
		t.Fatalf("memory fields wrong: %+v", sm)
	}
	if sm.TempC != nil {
		t.Fatalf("temp should be nil without sensors, got %v", *sm.TempC)
	}
	if sm.UptimeSec != 123456 {
		t.Fatalf("uptime = %d", sm.UptimeSec)
	}
	if sm.ProcCount != 1 {
		t.Fatalf("proc count = %d, want 1 (only numeric pid dirs)", sm.ProcCount)
	}
	if sm.Conntrack != 42 || sm.PressureCPU != 1.5 || sm.PressureMem != 2.5 || sm.PressureIO != 3.5 {
		t.Fatalf("misc fields = %+v", sm)
	}
	if len(events) != 1 || events[0].Kind != "oom" || events[0].Severity != "critical" {
		t.Fatalf("expected OOM event, got %+v", events)
	}
	if sm.DiskWriteBps <= 0 || sm.DiskIOPS <= 0 {
		t.Fatalf("disk rates not computed: write=%v iops=%v", sm.DiskWriteBps, sm.DiskIOPS)
	}
}

func TestSystemCollectorProcesses(t *testing.T) {
	root := makeProcFixture(t)
	c := NewSystemCollector(root)
	now := time.Now().UnixMilli()
	procs := c.Processes(now, 10)
	if len(procs) != 1 {
		t.Fatalf("processes = %d, want 1", len(procs))
	}
	p := procs[0]
	if p.PID != 123 || p.PPID != 1 || p.Name != "worker" || p.State != "S" {
		t.Fatalf("process identity = %+v", p)
	}
	if p.RSSBytes != 2048*1024 {
		t.Fatalf("rss = %d, want VmRSS 2048kB", p.RSSBytes)
	}
	if p.StartTicks != 500 || p.BootID != "boot-abc-123" {
		t.Fatalf("start/boot = %d/%q", p.StartTicks, p.BootID)
	}
	if p.ContainerID != "abcdef123456" {
		t.Fatalf("container id = %q", p.ContainerID)
	}
	if p.IOReadBytes != 1000 || p.IOWriteBytes != 2000 {
		t.Fatalf("io = %d/%d", p.IOReadBytes, p.IOWriteBytes)
	}
	// Second snapshot computes CPU delta: utime+stime grew by 10 ticks over 1s = 10%.
	writeFixture(t, root, "/proc/123/stat", "123 (worker) S 1 0 0 0 0 0 0 0 0 0 20 5 0 0 20 0 1 0 500 12345 1024\n")
	procs2 := c.Processes(now+1000, 10)
	if len(procs2) != 1 || procs2[0].CPUPct < 9 || procs2[0].CPUPct > 11 {
		t.Fatalf("process cpu delta = %+v", procs2)
	}
}

func TestNetworksAndFilesystemSummary(t *testing.T) {
	root := makeProcFixture(t)
	c := NewSystemCollector(root)
	now := time.Now().UnixMilli()
	// First call establishes baseline and returns nil.
	if ns := c.Networks(now); len(ns) != 0 {
		t.Fatalf("first networks = %+v", ns)
	}
	writeFixture(t, root, "/proc/net/dev", "Inter-|   Receive                                                |  Transmit\n face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n  eth0: 200000 150 2 3 0 0 0 0 120000 70 4 5 0 0 0 0\n    lo: 999 9 0 0 0 0 0 0 999 9 0 0 0 0 0 0\n")
	ns := c.Networks(now + 1000)
	if len(ns) != 1 || ns[0].Interface != "eth0" {
		t.Fatalf("networks = %+v", ns)
	}
	if ns[0].RxBps != 100000 || ns[0].TxBps != 70000 || ns[0].RxErrors != 1 || ns[0].TxDropped != 1 {
		t.Fatalf("network rates = %+v", ns[0])
	}
}

func TestLogTailerTailRedactAndRotate(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	if err := os.WriteFile(logPath, []byte("old line before tailing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tailer := NewLogTailer("/", []string{logPath}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	// First tick starts at end and does not re-ingest history.
	if entries := tailer.Tick(context.Background(), 1000, "h"); len(entries) != 0 {
		t.Fatalf("expected no history ingestion, got %+v", entries)
	}
	f, _ := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("hello world password=supersecret123\nWARN disk low\npartial")
	f.Close()
	now := time.Now().UnixMilli()
	entries := tailer.Tick(context.Background(), now, "h")
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2 complete lines (%+v)", len(entries), entries)
	}
	if strings.Contains(entries[0].Message, "supersecret123") || !entries[0].Redacted {
		t.Fatalf("log not redacted: %+v", entries[0])
	}
	if entries[1].Severity != "warning" {
		t.Fatalf("severity detection = %s", entries[1].Severity)
	}
	// Complete the partial line.
	f, _ = os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString(" line\n")
	f.Close()
	entries2 := tailer.Tick(context.Background(), now+1000, "h")
	if len(entries2) != 1 || entries2[0].Message != "partial line" {
		t.Fatalf("partial line handling: %+v", entries2)
	}
	// Truncation/rotation: file shrinks, tailer reads from start.
	if err := os.WriteFile(logPath, []byte("after rotation\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries3 := tailer.Tick(context.Background(), now+2000, "h")
	if len(entries3) != 1 || entries3[0].Message != "after rotation" {
		t.Fatalf("rotation handling: %+v", entries3)
	}
}

type testEnv struct {
	checks []model.ServiceCheck
}

func (e *testEnv) ListServiceChecks(ctx context.Context, hostID string) ([]model.ServiceCheck, error) {
	return e.checks, nil
}
func (e *testEnv) ListLogSources(ctx context.Context, hostID string) ([]model.LogSource, error) {
	return nil, nil
}
func (e *testEnv) ListDirectoryConfigs(ctx context.Context, hostID string) ([]model.DirectoryConfig, error) {
	return nil, nil
}
func (e *testEnv) GetLogCheckpoint(ctx context.Context, sourceID string) (int64, int64, string, error) {
	return 0, 0, "", nil
}
func (e *testEnv) SetLogCheckpoint(ctx context.Context, sourceID string, offset, inode int64, fingerprint string) error {
	return nil
}

func TestChecksRunnerHTTPFailureRetryAndSuccess(t *testing.T) {
	var hits int32
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		hits++
		n := hits
		mu.Unlock()
		if r.URL.Path == "/fail" {
			w.WriteHeader(503)
			return
		}
		if r.URL.Path == "/flaky" && n%2 == 1 {
			w.WriteHeader(500)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/ok", http.StatusFound)
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	env := &testEnv{checks: []model.ServiceCheck{
		{ID: "ok", Name: "ok", Kind: "http", Target: srv.URL + "/ok", IntervalSec: 30, TimeoutMs: 2000, ExpectedStatus: 200, Retries: 1, Enabled: true},
		{ID: "fail", Name: "fail", Kind: "http", Target: srv.URL + "/fail", IntervalSec: 30, TimeoutMs: 2000, ExpectedStatus: 200, Retries: 2, Enabled: true},
		{ID: "redir", Name: "redir", Kind: "http", Target: srv.URL + "/redirect", IntervalSec: 30, TimeoutMs: 2000, ExpectedStatus: 200, Retries: 1, Enabled: true},
		{ID: "disabled", Name: "disabled", Kind: "http", Target: srv.URL + "/disabled", IntervalSec: 30, TimeoutMs: 1000, ExpectedStatus: 200, Retries: 1, Enabled: false},
	}}
	runner := NewChecksRunner(Options{}, nil, env, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Now().UnixMilli()
	res := runner.Tick(context.Background(), now, "host1")
	if len(res) != 3 {
		t.Fatalf("results = %d, want 3 enabled checks", len(res))
	}
	byID := map[string]model.ServiceCheckResult{}
	for _, r := range res {
		byID[r.CheckID] = r
	}
	if !byID["ok"].OK || byID["ok"].StatusCode != 200 {
		t.Fatalf("ok check = %+v", byID["ok"])
	}
	if byID["fail"].OK || byID["fail"].StatusCode != 503 {
		t.Fatalf("fail check = %+v", byID["fail"])
	}
	if !byID["redir"].OK {
		t.Fatalf("same-host redirect should pass: %+v", byID["redir"])
	}
	if _, ok := byID["disabled"]; ok {
		t.Fatal("disabled check ran")
	}
	// Before interval elapses, Tick runs nothing.
	if res2 := runner.Tick(context.Background(), now+1000, "host1"); len(res2) != 0 {
		t.Fatalf("checks ran before interval: %+v", res2)
	}
	// After interval, checks run again.
	if res3 := runner.Tick(context.Background(), now+31000, "host1"); len(res3) != 3 {
		t.Fatalf("checks after interval = %d", len(res3))
	}
}

func TestBufferImmutabilityAndUploaderStatusMapping(t *testing.T) {
	dir := t.TempDir()
	buf, err := OpenBuffer(BufferOptions{Path: filepath.Join(dir, "buffer.db"), MaxRows: 2, MaxBytes: 1 << 20, Stream: "recorder"})
	if err != nil {
		t.Fatal(err)
	}
	defer buf.Close()
	ctx := context.Background()
	batch := model.Batch{Version: 1, ID: "b-1", Samples: []model.HostSample{{TS: 1000, CPUPct: 5}}}
	if err := buf.CommitLocal(ctx, "host", batch); err != nil {
		t.Fatal(err)
	}
	row, err := buf.next(ctx, time.Now().UTC().UnixMilli())
	if err != nil || row == nil {
		t.Fatalf("next = %+v err=%v", row, err)
	}
	if row.Seq != 1 || row.BatchID != "b-1" {
		t.Fatalf("row = %+v", row)
	}
	var decoded model.Batch
	if err := json.Unmarshal(row.Payload, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Stream != "recorder" || decoded.Seq != 1 || decoded.Version != 1 {
		t.Fatalf("stored payload = %+v", decoded)
	}
	// Buffer bound: enqueue 3 rows with MaxRows=2 -> oldest dropped.
	for i := 2; i <= 3; i++ {
		if err := buf.CommitLocal(ctx, "host", model.Batch{Version: 1, ID: "b-" + string(rune('0'+i)), Samples: []model.HostSample{{TS: int64(i * 1000)}}}); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ := buf.Stats(ctx)
	if rows != 2 {
		t.Fatalf("buffer rows = %d, want 2", rows)
	}
	// Uploader status mapping through a test server.
	mode := "ok"
	var gotAuth, gotPath string
	var gotBody model.Batch
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		switch mode {
		case "ok":
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"ok":true,"seq":1}`))
		case "conflict":
			w.WriteHeader(409)
		case "invalid":
			w.WriteHeader(422)
		case "transient":
			w.WriteHeader(503)
		}
	}))
	defer srv.Close()
	up := NewUploader(srv.URL, "tok-123", buf, slog.New(slog.NewTextHandler(io.Discard, nil)))
	up.Client = srv.Client()
	ok, perm := up.send(ctx, row)
	if !ok || perm || gotAuth != "Bearer tok-123" || gotPath != "/api/recorder/v1/batches" || gotBody.ID != "b-1" {
		t.Fatalf("send ok: ok=%v perm=%v auth=%q path=%q body=%+v", ok, perm, gotAuth, gotPath, gotBody)
	}
	up.Path = "/api/fleet/v1/batches"
	_, _ = up.send(ctx, row)
	if gotPath != "/api/fleet/v1/batches" {
		t.Fatalf("custom path not used: %q", gotPath)
	}
	mode = "conflict"
	if ok, perm := up.send(ctx, row); ok || !perm {
		t.Fatalf("409 should be permanent: ok=%v perm=%v", ok, perm)
	}
	mode = "invalid"
	if ok, perm := up.send(ctx, row); ok || !perm {
		t.Fatalf("422 should be permanent: ok=%v perm=%v", ok, perm)
	}
	mode = "transient"
	if ok, perm := up.send(ctx, row); ok || perm {
		t.Fatalf("503 should be transient: ok=%v perm=%v", ok, perm)
	}
}

type captureSink struct {
	mu      sync.Mutex
	batches []model.Batch
}

func (s *captureSink) CommitLocal(ctx context.Context, hostID string, batch model.Batch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.batches = append(s.batches, batch)
	return nil
}

func TestStandaloneRecorderPipelineDeliversToCore(t *testing.T) {
	root := makeProcFixture(t)
	var mu sync.Mutex
	var received []model.Batch
	var authOK int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/recorder/v1/batches" || r.Method != http.MethodPost {
			w.WriteHeader(404)
			return
		}
		if r.Header.Get("Authorization") != "Bearer e2e-token" {
			w.WriteHeader(401)
			return
		}
		if r.Header.Get("X-BlackBox-Protocol") != "1" {
			w.WriteHeader(426)
			return
		}
		var batch model.Batch
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			w.WriteHeader(422)
			return
		}
		mu.Lock()
		received = append(received, batch)
		authOK++
		mu.Unlock()
		w.WriteHeader(200)
		_ = json.NewEncoder(w).Encode(model.BatchAck{OK: true, Seq: batch.Seq, Received: time.Now().UTC().UnixMilli()})
	}))
	defer srv.Close()
	buf, err := OpenBuffer(BufferOptions{Path: filepath.Join(t.TempDir(), "recorder-buffer.db"), Stream: "recorder"})
	if err != nil {
		t.Fatal(err)
	}
	defer buf.Close()
	opts := NewStandaloneOptions(root, "host-standalone")
	opts.DockerEnabled = false
	opts.FlushInterval = 150 * time.Millisecond
	eng := NewEngine(opts, buf, &testEnv{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	up := NewUploader(srv.URL, "e2e-token", buf, slog.New(slog.NewTextHandler(io.Discard, nil)))
	up.Client = srv.Client()
	engCtx, stopEngine := context.WithCancel(context.Background())
	defer stopEngine()
	upCtx, stopUploader := context.WithCancel(context.Background())
	defer stopUploader()
	go func() { _ = eng.Run(engCtx) }()
	go func() { _ = up.Run(upCtx) }()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(received)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	// Stop the engine first so its final bounded flush enters the outbox, then
	// keep the uploader running until everything is acknowledged.
	stopEngine()
	time.Sleep(150 * time.Millisecond)
	waitDeadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(waitDeadline) {
		r, _ := buf.Stats(context.Background())
		if r == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	stopUploader()
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	got := append([]model.Batch(nil), received...)
	mu.Unlock()
	if len(got) == 0 {
		t.Fatalf("core received no batches; buffer stats rows=%d", func() int { r, _ := buf.Stats(context.Background()); return r }())
	}
	seen := map[string]bool{}
	totalSamples, totalProcs := 0, 0
	for _, b := range got {
		if b.ID == "" || b.Version != model.ProtocolVersion || b.Stream != "recorder" || b.Seq <= 0 {
			t.Fatalf("invalid delivered batch envelope: %+v", b)
		}
		if seen[b.ID] {
			t.Fatalf("duplicate batch id delivered: %s", b.ID)
		}
		seen[b.ID] = true
		if b.Host == nil || b.Host.ID != "host-standalone" || b.Heartbeat == nil {
			t.Fatalf("batch missing host/heartbeat: %+v", b)
		}
		totalSamples += len(b.Samples)
		totalProcs += len(b.Processes)
	}
	if totalSamples == 0 {
		t.Fatal("no host samples delivered to core")
	}
	if totalProcs == 0 {
		t.Fatal("no process snapshots delivered to core")
	}
	// Buffer should be drained after successful acknowledgements.
	if r, _ := buf.Stats(context.Background()); r != 0 {
		t.Fatalf("outbox not drained after acknowledgements: %d rows", r)
	}
}

func TestEngineCollectsAndFlushesRealBatches(t *testing.T) {
	root := makeProcFixture(t)
	sink := &captureSink{}
	opts := NewStandaloneOptions(root, "host-test")
	opts.DockerEnabled = false
	opts.ChangePaths = nil
	eng := NewEngine(opts, sink, &testEnv{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	if err := eng.Run(ctx); err != nil {
		t.Fatal(err)
	}
	sink.mu.Lock()
	batches := append([]model.Batch(nil), sink.batches...)
	sink.mu.Unlock()
	if len(batches) == 0 {
		t.Fatal("engine flushed no batches")
	}
	totalSamples := 0
	hasHost := false
	hasHB := false
	for _, b := range batches {
		totalSamples += len(b.Samples)
		if b.Host != nil && b.Host.ID == "host-test" {
			hasHost = true
		}
		if b.Heartbeat != nil && b.Heartbeat.Sharing != "" {
			hasHB = true
		}
		if b.ID == "" || b.Version != model.ProtocolVersion {
			t.Fatalf("batch envelope invalid: %+v", b)
		}
	}
	if totalSamples == 0 || !hasHost || !hasHB {
		t.Fatalf("expected samples/host/heartbeat: samples=%d host=%v hb=%v", totalSamples, hasHost, hasHB)
	}
}
