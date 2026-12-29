package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
)

const demoHostID = "demo-server"

// SeedDemo is the CLI entrypoint for seeding an isolated demo database.
func SeedDemo(ctx context.Context, st *store.Store, log *slog.Logger) error {
	return seedDemoIfNeeded(ctx, st, log)
}

// seedDemoIfNeeded populates an explicitly dedicated demo database with
// clearly labeled synthetic scenarios. It refuses to touch a database that
// already contains real hosts. Every record is marked synthetic in the
// database and the host is named "DEMO — ...".
func seedDemoIfNeeded(ctx context.Context, st *store.Store, log *slog.Logger) error {
	if v, err := st.GetState(ctx, "demo_seeded"); err == nil && v != "" {
		return nil
	}
	hosts, err := st.ListHosts(ctx)
	if err != nil {
		return err
	}
	for _, h := range hosts {
		if h.ID != demoHostID {
			return errors.New("refusing to seed demo data: database already contains a non-demo host; use a separate demo data directory/volume")
		}
	}
	// Ensure a pre-existing demo host is referenced by app_state.
	if err := st.SetState(ctx, "installation_id", "demo-installation"); err != nil {
		return err
	}
	if err := st.SetState(ctx, "local_host_id", demoHostID); err != nil {
		return err
	}
	if err := st.SetSetting(ctx, store.SetInstallationName, "DEMO — BlackBox Flight Recorder"); err != nil {
		return err
	}
	if err := st.SetSetting(ctx, store.SetSetupComplete, "true"); err != nil {
		return err
	}
	// A dedicated demo administrator lets the isolated demo environment open
	// without the first-run wizard. This account exists only in demo databases.
	if admins, _ := st.CountAdmins(ctx); admins == 0 {
		pw := strings.TrimSpace(os.Getenv("BLACKBOX_DEMO_PASSWORD"))
		if pw == "" {
			pw = "demo-blackbox-123"
		}
		if hash, err := secure.HashPassword(pw, secure.DefaultArgon2Params); err == nil {
			if _, err := st.CreateUser(ctx, model.User{Username: "demo", DisplayName: "Demo Administrator", Role: "admin"}, hash); err == nil {
				log.Info("DEMO administrator account ready (isolated demo only)", "username", "demo", "password", pw)
			}
		}
	}
	if err := st.SetSetting(ctx, store.SetRecordingMode, "local"); err != nil {
		return err
	}
	// Only seed if the demo host does not already have samples.
	if st.CountSamplesInRange(ctx, demoHostID, 0, time.Now().UTC().UnixMilli()+86400000) > 0 {
		_ = st.SetState(ctx, "demo_seeded", "v1")
		return nil
	}

	now := time.Now().UTC().UnixMilli()
	now = now - now%30000 // align buckets
	start := now - 6*3600*1000

	host := model.Host{
		ID: demoHostID, InstallationID: "demo-installation",
		Hostname: "demo-media-server", DisplayName: "DEMO — Media Server (synthetic)",
		Description: "Synthetic demonstration host — all metrics, logs and incidents are generated for replay and never mixed with production data.",
		GroupName: "demo", Location: "Demo Lab", Tags: []string{"demo", "synthetic"},
		OS: "Debian GNU/Linux 12 (bookworm)", Kernel: "6.1.0-28-amd64", Arch: "amd64",
		CPUModel: "AMD Ryzen 7 5800X 8-Core Processor", Cores: 8, MemTotal: 16 << 30,
		BootID: "demo-boot-0001", RecorderVersion: "demo", SourceKind: "demo", Role: "local", IsSelf: true,
		CreatedAt: start, UpdatedAt: now, LastHeartbeat: now, LastObservation: now,
	}

	// Scenario anchor points (relative to now).
	type win struct{ start, end int64 }
	mk := func(agoMin, durMin int) win {
		s := now - int64(agoMin)*60*1000
		return win{start: s, end: s + int64(durMin)*60*1000}
	}
	wCrash := mk(330, 25)     // overnight Docker crash loop
	wDisk := mk(270, 35)      // disk filled by scheduled backup
	wMemo := mk(210, 20)      // memory exhaustion
	wWeb := mk(170, 15)       // web service outage
	wDeploy := mk(130, 8)     // failed deployment
	wCPU := mk(90, 15)        // sudden CPU saturation
	wNet := mk(60, 10)        // high network utilization
	wTherm := mk(40, 10)      // thermal warning
	wGap := mk(25, 3)         // recorder interruption
	// Recovery is represented as resolved incidents plus a recovery event near now-8m.

	var samples []model.HostSample
	var fss []model.FSSample
	var nets []model.NetSample
	var procs []model.ProcessSample
	var conts []model.ContainerSnapshot
	var cevs []model.ContainerEvent
	var events []model.Event
	var logs []model.LogEntry
	var changes []model.Change
	var svcResults []model.ServiceCheckResult
	var dirUsage []model.DirectoryUsage

	fsPct := 78.0
	memBase := 0.42
	cpuBase := 14.0
	tempBase := 44.0
	netBase := 2.5e6
	fsUsedBase := int64(760 << 30)
	fsTotal := int64(1000 << 30)

	containers := []struct {
		id, name, image, compose string
	}{
		{"a1b2c3d4e501", "media-worker", "ghcr.io/demo/media-worker:2.3.1", "media"},
		{"b2c3d4e5f602", "web", "ghcr.io/demo/web:2.4.0", "media"},
		{"c3d4e5f60703", "postgres", "postgres:16.2", "media"},
		{"d4e5f6071804", "backup-runner", "ghcr.io/demo/backup:1.4.0", "ops"},
	}

	for ts := start; ts <= now; ts += 30000 {
		in := func(w win) bool { return ts >= w.start && ts <= w.end }
		cpu := cpuBase
		memFrac := memBase
		temp := tempBase
		diskWrite := 1.2e6
		netRx := netBase
		diskPct := fsPct
		procCount := 184
		var pressureIO, pressureCPU, pressureMem float64
		if in(wCrash) {
			cpu += 8
		}
		if in(wDisk) {
			diskWrite = 24e6
			pressureIO = 22
		}
		if in(wMemo) {
			memFrac = 0.955
			pressureMem = 28
		}
		if in(wCPU) {
			cpu = 96.5
			pressureCPU = 35
		}
		if in(wTherm) {
			temp = 91.5
			cpu += 20
		}
		if in(wNet) {
			netRx = 85e6
		}
		if in(wDeploy) {
			cpu += 6
		}
		// Small deterministic wobble.
		wob := float64((ts/30000)%7) - 3
		cpu = clamp(cpu+wob*0.6, 2, 99.5)
		memFrac = clamp(memFrac+wob*0.002, 0.2, 0.985)
		temp = clamp(temp+wob*0.2, 30, 99)
		// Filesystem grows during backup window and stays high afterwards.
		if ts >= wDisk.start {
			if ts <= wDisk.end {
				progress := float64(ts-wDisk.start) / float64(wDisk.end-wDisk.start)
				fsPct = 80 + progress*17.5
			} else {
				fsPct = 97.5 - 0.002*float64((ts-wDisk.end)/(60*1000))
				if fsPct < 86 {
					fsPct = 86
				}
			}
		}
		usedBytes := int64(float64(fsTotal) * fsPct / 100)
		_ = fsUsedBase
		_ = diskPct
		memTotal := int64(16 << 30)
		memAvail := int64(float64(memTotal) * (1 - memFrac))
		memUsed := memTotal - memAvail
		sm := model.HostSample{
			TS: ts, CPUPct: cpu, CPUUser: cpu * 0.72, CPUSystem: cpu * 0.2, CPUIOWait: pressureIO * 0.1, CPUSteal: 0.2,
			Load1: cpu/100*8 + wob*0.1, Load5: cpu/100*6, Load15: cpu/100*4,
			MemTotal: memTotal, MemAvailable: memAvail, MemUsed: memUsed, MemCached: memTotal / 5, MemBuffers: 200 << 20,
			SwapTotal: 2 << 30, SwapFree: 2 << 30,
			PressureCPU: pressureCPU, PressureMem: pressureMem, PressureIO: pressureIO,
			ProcCount: procCount, UptimeSec: 86400*3 + (ts-start)/1000,
			DiskReadBps: 1.8e6, DiskWriteBps: diskWrite, DiskIOPS: 180, DiskLatencyMs: 0.8 + pressureIO*0.05,
			NetRxBps: netRx, NetTxBps: netRx * 0.62, DiskUsedPct: fsPct, DiskFree: fsTotal - usedBytes,
			Conntrack: 420, BootID: "demo-boot-0001", Synthetic: true,
		}
		sm.TempC = &temp
		samples = append(samples, sm)

		if (ts-start)%60000 == 0 {
			fss = append(fss, model.FSSample{TS: ts, Mount: "/", Device: "/dev/nvme0n1p2", FSType: "ext4",
				TotalBytes: fsTotal, UsedBytes: usedBytes, FreeBytes: fsTotal - usedBytes, UsedPct: fsPct,
				InodeTotal: 4_000_000, InodeUsed: 1_240_000, Synthetic: true})
			fss = append(fss, model.FSSample{TS: ts, Mount: "/srv/media", Device: "/dev/md0", FSType: "ext4",
				TotalBytes: 8 << 40, UsedBytes: 6 << 40, FreeBytes: 2 << 40, UsedPct: 75,
				InodeTotal: 10_000_000, InodeUsed: 2_000_000, Synthetic: true})
		}
		if (ts-start)%30000 == 0 {
			nets = append(nets, model.NetSample{TS: ts, Interface: "eth0", RxBps: netRx, TxBps: netRx * 0.62,
				RxPackets: netRx / 1200, TxPackets: netRx / 1500, Up: !in(wGap), Synthetic: true})
		}
		if (ts-start)%60000 == 0 {
			procs = append(procs, model.ProcessSample{TS: ts, BootID: "demo-boot-0001", PID: 1001, PPID: 1, StartTicks: 1200,
				Name: "systemd", State: "S", CPUPct: 0.4, RSSBytes: 28 << 20, Synthetic: true})
			procs = append(procs, model.ProcessSample{TS: ts, BootID: "demo-boot-0001", PID: 1002, PPID: 1, StartTicks: 1250,
				Name: "postgres", State: "S", CPUPct: 2.1, RSSBytes: 420 << 20, IOReadBytes: 38 << 30, IOWriteBytes: 12 << 30,
				ContainerID: "c3d4e5f60703", Synthetic: true})
			gib := func(g float64) int64 { return int64(g * float64(1<<30)) }
			javaRSS := gib(1.4)
			ffmpegCPU := 2.0
			if in(wMemo) {
				javaRSS = gib(7.9)
			}
			if in(wCPU) {
				ffmpegCPU = 640
			}
			procs = append(procs, model.ProcessSample{TS: ts, BootID: "demo-boot-0001", PID: 2100, PPID: 1500, StartTicks: 9000,
				Name: "java", State: "S", CPUPct: 18, RSSBytes: javaRSS, Synthetic: true})
			procs = append(procs, model.ProcessSample{TS: ts, BootID: "demo-boot-0001", PID: 3100, PPID: 1500, StartTicks: 9100,
				Name: "ffmpeg", State: "R", CPUPct: ffmpegCPU, RSSBytes: 620 << 20, ContainerID: "a1b2c3d4e501", Synthetic: true})
			procs = append(procs, model.ProcessSample{TS: ts, BootID: "demo-boot-0001", PID: 4100, PPID: 1500, StartTicks: 9200,
				Name: "restic", State: "R", CPUPct: 9, RSSBytes: 180 << 20, IOWriteBytes: 71 << 30,
				ContainerID: "d4e5f6071804", Synthetic: true})
			procs = append(procs, model.ProcessSample{TS: ts, BootID: "demo-boot-0001", PID: 5100, PPID: 1, StartTicks: 9300,
				Name: "nginx", State: "S", CPUPct: 1.2, RSSBytes: 64 << 20, Synthetic: true})
		}
	}

	// Container snapshots at 60s.
	for ts := start; ts <= now; ts += 60000 {
		for ci, c := range containers {
			snap := model.ContainerSnapshot{
				TS: ts, ContainerID: c.id, Name: c.name, Image: c.image, State: "running", Health: "healthy",
				RestartCount: 0, CPUPct: 2.5 + float64(ci)*0.4, MemBytes: int64(180+ci*140) << 20, MemLimit: 2 << 30,
				NetRxBytes: 120 << 20, NetTxBytes: 80 << 20, ComposeProj: c.compose, Synthetic: true,
				RestartPolicy: "unless-stopped",
			}
			switch c.name {
			case "media-worker":
				if ts >= wCrash.start && ts <= wCrash.end {
					restarts := int((ts - wCrash.start) / (90 * 1000))
					snap.RestartCount = restarts
					if (ts/60000)%2 == 0 {
						snap.State = "restarting"
						snap.CPUPct = 0.1
					}
					snap.Health = ""
				}
			case "web":
				if ts >= wWeb.start && ts <= wWeb.end {
					snap.State = "running"
					snap.Health = "unhealthy"
				}
				if ts >= wDeploy.start && ts <= wDeploy.end {
					snap.Image = "ghcr.io/demo/web:2.4.1-broken"
					snap.RestartCount = int((ts - wDeploy.start) / (60 * 1000))
					if ts <= wDeploy.start+90*1000 {
						snap.State = "exited"
						snap.ExitCode = 1
						snap.Health = ""
					}
				}
				if ts > wDeploy.end {
					snap.Image = "ghcr.io/demo/web:2.4.0"
				}
			case "postgres":
				if ts >= wDisk.end-2*60*1000 && ts <= wDisk.end+4*60*1000 {
					snap.Health = "unhealthy"
				}
			case "backup-runner":
				if ts >= wDisk.start && ts <= wDisk.end {
					snap.CPUPct = 28
					snap.BlockWrite = 70 << 30
				}
			}
			if ts >= wGap.start && ts <= wGap.end && c.name == "media-worker" {
				// no new observations during the synthetic recorder gap
				continue
			}
			conts = append(conts, snap)
		}
	}

	// Container lifecycle events.
	addCE := func(ts int64, cid, name, action, image string, exit int, sev, summary string) {
		cevs = append(cevs, model.ContainerEvent{TS: ts, ContainerID: cid, Name: name, Action: action, Image: image, ExitCode: exit, Severity: sev, Summary: summary, Synthetic: true})
	}
	for i := 0; i < 10; i++ {
		ts := wCrash.start + int64(i)*95*1000
		addCE(ts, "a1b2c3d4e501", "media-worker", "die", "ghcr.io/demo/media-worker:2.3.1", 137, "warning", "Container media-worker stopped (exit 137, OOM suspected)")
		addCE(ts+4000, "a1b2c3d4e501", "media-worker", "start", "ghcr.io/demo/media-worker:2.3.1", 0, "notice", "Container media-worker started")
		cevs = append(cevs, model.ContainerEvent{})
		cevs = cevs[:len(cevs)-1]
		events = append(events, model.Event{ID: fmt.Sprintf("demo-ev-crash-%d", i), TS: ts, Kind: "container", Severity: "warning", Source: "docker",
			Entity: "media-worker", Title: fmt.Sprintf("Container media-worker restarted (%d/10)", i+1),
			Summary: "Restart loop during overnight media processing.", Synthetic: true})
	}
	addCE(wDeploy.start+30*1000, "b2c3d4e5f602", "web", "die", "ghcr.io/demo/web:2.4.1-broken", 1, "critical", "Container web failed to start (exit 1)")
	addCE(wDeploy.start+90*1000, "b2c3d4e5f602", "web", "restart", "ghcr.io/demo/web:2.4.1-broken", 0, "warning", "Container web restart attempt")
	addCE(wDeploy.end+5*60*1000, "b2c3d4e5f602", "web", "start", "ghcr.io/demo/web:2.4.0", 0, "notice", "Container web started with rolled-back image")
	addCE(wDisk.start, "d4e5f6071804", "backup-runner", "start", "ghcr.io/demo/backup:1.4.0", 0, "notice", "Container backup-runner started scheduled backup")

	// System events.
	events = append(events,
		model.Event{ID: "demo-ev-backup-start", TS: wDisk.start, Kind: "job", Severity: "notice", Source: "scheduler", Entity: "backup",
			Title: "Scheduled backup started", Summary: "restic backup of /srv/media to external archive", Synthetic: true},
		model.Event{ID: "demo-ev-disk-low", TS: wDisk.start + 22*60*1000, Kind: "storage", Severity: "warning", Source: "recorder", Entity: "/",
			Title: "Storage warning: available space below 5%", Summary: "Filesystem / reached 95% usage", Synthetic: true},
		model.Event{ID: "demo-ev-pg-write", TS: wDisk.end - 60*1000, Kind: "application", Severity: "critical", Source: "postgres", Entity: "postgres",
			Title: "PostgreSQL reported write failures", Summary: "could not extend file: no space left on device", Synthetic: true},
		model.Event{ID: "demo-ev-deploy", TS: wDeploy.start - 2*60*1000, Kind: "change", Severity: "notice", Source: "deploy", Entity: "web",
			Title: "Deployment started: web 2.4.0 -> 2.4.1", Summary: "Automated deployment marker", Synthetic: true},
		model.Event{ID: "demo-ev-oom", TS: wMemo.start + 10*60*1000, Kind: "oom", Severity: "critical", Source: "kernel", Entity: "java",
			Title: "Memory pressure critical", Summary: "java RSS approached 8 GiB; system under severe memory pressure", Synthetic: true},
		model.Event{ID: "demo-ev-thermal", TS: wTherm.start + 3*60*1000, Kind: "system", Severity: "warning", Source: "recorder", Entity: "cpu",
			Title: "CPU temperature exceeded 90°C", Summary: "Thermal sensor package id 0", Synthetic: true},
		model.Event{ID: "demo-ev-recovery", TS: now - 8*60*1000, Kind: "system", Severity: "notice", Source: "observer", Entity: "host",
			Title: "Successful recovery: all synthetic scenarios completed", Summary: "Deployment rolled back, backup cleaned up, services healthy", Synthetic: true},
	)

	// Changes.
	changes = append(changes,
		model.Change{TS: wDisk.start - 60*1000, Kind: "config_modified", Entity: "/etc/restic/backup.conf", Summary: "Configuration path modified: /etc/restic/backup.conf", Severity: "notice", Source: "recorder", Synthetic: true},
		model.Change{TS: wDeploy.start - 2*60*1000, Kind: "container_image", Entity: "web", Summary: "Docker image changed for web: 2.4.0 -> 2.4.1", Severity: "warning", Source: "deploy", Synthetic: true},
		model.Change{TS: wDeploy.end + 5*60*1000, Kind: "container_image", Entity: "web", Summary: "Docker image rolled back for web: 2.4.1 -> 2.4.0", Severity: "notice", Source: "deploy", Synthetic: true},
		model.Change{TS: start + 20*60*1000, Kind: "reboot", Entity: "host", Summary: "System reboot detected", Severity: "warning", Source: "recorder", Synthetic: true},
	)

	// Logs (redacted; synthetic).
	logLines := []struct {
		ts  int64
		src, sev, msg string
	}{
		{wDisk.start, "cron", "info", "scheduled backup started: restic backup /srv/media"},
		{wDisk.start + 2*60*1000, "backup", "info", "backup: scanning /srv/media (1.2 TiB)"},
		{wDisk.end - 45*1000, "backup", "warning", "backup: write failed: no space left on device"},
		{wDisk.end - 20*1000, "postgres", "critical", "postgres: FATAL: could not write to file: No space left on device"},
		{wDisk.end + 60*1000, "backup", "warning", "backup aborted due to disk full; cleanup started"},
		{wWeb.start, "nginx", "warning", "upstream web failed: connection refused"},
		{wWeb.start + 20*1000, "healthcheck", "critical", "health check failed: HTTP 502 for /healthz"},
		{wWeb.end - 10*1000, "web", "critical", "web: panic: database connection timeout"},
		{wDeploy.start + 25*1000, "web", "emergency", "web: FATAL: unknown config option MAX_UPLOAD_BYTES_V2; exiting"},
		{wDeploy.end + 4*60*1000, "deploy", "notice", "rollback complete: web restored to 2.4.0"},
		{wMemo.start + 60*1000, "kernel", "warning", "Java heap nearing limit: available memory 400 MiB"},
		{wCPU.start + 30*1000, "media-worker", "warning", "ffmpeg: transcoder saturation detected"},
		{wGap.start, "recorder", "warning", "recorder connection interrupted; buffering locally"},
		{wGap.end, "recorder", "notice", "recorder connection restored; gap recorded"},
		{now - 8*60*1000, "observer", "notice", "recovery verification complete: all services healthy"},
	}
	for _, l := range logLines {
		logs = append(logs, model.LogEntry{TS: l.ts, Source: l.src, Severity: l.sev, Message: l.msg, Synthetic: true})
	}

	// Service check configuration + results (web outage, db slow during disk full, recovery).
	if err := st.CreateServiceCheck(ctx, &model.ServiceCheck{ID: "demo-svc-web", HostID: demoHostID, Name: "Web Frontend", Kind: "http",
		Target: "https://demo.local/healthz", IntervalSec: 30, TimeoutMs: 5000, ExpectedStatus: 200, Retries: 2, Enabled: true}); err != nil {
		log.Warn("demo service check", "error", err)
	}
	if err := st.CreateServiceCheck(ctx, &model.ServiceCheck{ID: "demo-svc-db", HostID: demoHostID, Name: "PostgreSQL", Kind: "tcp",
		Target: "127.0.0.1:5432", IntervalSec: 30, TimeoutMs: 3000, ExpectedStatus: 0, Retries: 1, Enabled: true}); err != nil {
		log.Warn("demo service check", "error", err)
	}
	if err := st.CreateServiceCheck(ctx, &model.ServiceCheck{ID: "demo-svc-tls", HostID: demoHostID, Name: "Web TLS certificate", Kind: "tls_expiry",
		Target: "demo.local", IntervalSec: 300, TimeoutMs: 5000, Retries: 1, Enabled: true}); err != nil {
		log.Warn("demo service check", "error", err)
	}
	for ts := start; ts <= now; ts += 30000 {
		webOK := true
		webErr := ""
		latency := 42.0
		if ts >= wWeb.start && ts <= wWeb.end {
			webOK = false
			webErr = "HTTP 502 Bad Gateway"
			latency = 5000
		}
		if ts >= wDeploy.start && ts <= wDeploy.end {
			webOK = false
			webErr = "connection refused"
			latency = 5000
		}
		svcResults = append(svcResults, model.ServiceCheckResult{CheckID: "demo-svc-web", TS: ts, OK: webOK, LatencyMs: latency, StatusCode: boolToStatus(webOK), Error: webErr, Synthetic: true})
		dbOK := true
		dbErr := ""
		dbLat := 3.2
		if ts >= wDisk.end-3*60*1000 && ts <= wDisk.end+5*60*1000 {
			dbOK = false
			dbErr = "connection reset (write failure)"
			dbLat = 3000
		}
		svcResults = append(svcResults, model.ServiceCheckResult{CheckID: "demo-svc-db", TS: ts, OK: dbOK, LatencyMs: dbLat, Error: dbErr, Synthetic: true})
		if ts == start {
			svcResults = append(svcResults, model.ServiceCheckResult{CheckID: "demo-svc-tls", TS: ts, OK: true, LatencyMs: 30, CertExpiryTS: now + 39*24*3600*1000, Synthetic: true})
		}
	}

	// Directory usage for treemap.
	for ts := start; ts <= now; ts += 15 * 60 * 1000 {
		diskGrow := int64(0)
		if ts >= wDisk.start {
			diskGrow = int64(float64(ts-wDisk.start) / float64(wDisk.end-wDisk.start) * 170e9)
			if diskGrow > 180e9 {
				diskGrow = 180e9
			}
		}
		dirUsage = append(dirUsage, model.DirectoryUsage{TS: ts, Path: "/srv/media",
			Bytes: 1_240_000_000_000 + diskGrow, FileCount: 184000 + int64(ts-start)/60000,
			Dirs: []model.DirectoryStat{
				{Path: "/srv/media/movies", Bytes: 720_000_000_000 + diskGrow/2},
				{Path: "/srv/media/shows", Bytes: 380_000_000_000 + diskGrow/3},
				{Path: "/srv/media/backups", Bytes: 140_000_000_000 + diskGrow},
				{Path: "/srv/media/temp", Bytes: 12_000_000_000},
			}})
	}

	batch := model.Batch{
		Version: model.ProtocolVersion, ID: "demo-seed-batch-1", Stream: "demo", Seq: 1, SentAt: now,
		Host: &host, Samples: samples, Filesystems: fss, Networks: nets, Processes: procs,
		Containers: conts, ContainerEv: cevs, Events: events, Logs: logs, Changes: changes,
		ServiceResults: svcResults, DirectoryUsage: dirUsage,
	}
	if _, err := st.Ingest(ctx, store.IngestRequest{SourceID: "demo", HostID: demoHostID, Batch: batch, Kind: "demo", UpdateLiveness: true, AllowHostCreate: true}); err != nil {
		return fmt.Errorf("demo ingest: %w", err)
	}
	// Recorder gap during the interrupted connection.
	if _, err := st.Ingest(ctx, store.IngestRequest{SourceID: "demo", HostID: demoHostID, Batch: model.Batch{
		Version: model.ProtocolVersion, ID: "demo-seed-batch-2", Stream: "demo", Seq: 2, SentAt: now,
		Gaps: []model.Gap{{StartTS: wGap.start, EndTS: wGap.end, Source: "recorder", Reason: "connection interrupted; local buffering", Expected: 36, Observed: 0}},
	}, Kind: "demo"}); err != nil {
		return fmt.Errorf("demo gap ingest: %w", err)
	}

	// Synthetic incidents seeded explicitly with evidence and causes.
	seedInc := func(ruleID, dedupe, title, category, severity, desc string, w win, severityEnd string, confidence int, causes []model.Cause, steps []string, ev []model.Evidence, extra func(*store.Finding)) {
		f := store.Finding{
			HostID: demoHostID, DedupeKey: dedupe, RuleID: ruleID, Title: title, Category: category,
			Description: desc, Severity: severity, Status: "active", StartTS: w.start, EndTS: w.end,
			DetectedTS: w.start + 20*1000, Confidence: confidence, Causes: causes, Steps: steps, Evidence: ev, Synthetic: true,
		}
		if severityEnd != "" {
			// status progresses via final resolve; severity stays as highest.
			_ = severityEnd
		}
		if extra != nil {
			extra(&f)
		}
		id, _, err := st.ApplyFinding(ctx, f)
		if err != nil {
			log.Warn("demo incident", "title", title, "error", err)
			return
		}
		_, _, _ = st.ApplyFinding(ctx, store.Finding{
			HostID: demoHostID, DedupeKey: dedupe, RuleID: ruleID, Title: title, Category: category,
			Description: desc, Severity: severity, Status: "resolved", StartTS: w.start, EndTS: w.end,
			DetectedTS: w.start + 20*1000, Confidence: confidence, Causes: causes, Steps: steps, Synthetic: true,
			Evidence: []model.Evidence{{Kind: "recovery", TS: w.end, Label: "Condition cleared", Detail: "Synthetic demo scenario recovered.", Observed: true, Relation: "confirmed"}},
		})
		_ = id
	}

	seedInc("container_restart", "demo:crash-loop", "Container media-worker is restarting repeatedly", "docker_restart_loop", "critical",
		"Container media-worker restarted 10 times overnight while processing a media queue; exits were 137 (OOM suspected).", wCrash, "", 90,
		[]model.Cause{
			{Label: "Memory limit reached", Relation: "likely", Confidence: 72, Explanation: "media-worker RSS approached its container memory limit before each restart."},
			{Label: "Overnight media batch", Relation: "possible", Confidence: 45, Explanation: "A large media processing job ran in the same window; correlation only."},
		},
		[]string{"Inspect media-worker logs and exit code", "Raise or tune container memory limit", "Reduce FFmpeg concurrency during overnight batch"},
		[]model.Evidence{
			{Kind: "container_event", TS: wCrash.start + 95*1000, Label: "Container media-worker stopped (exit 137)", Detail: "action=die exit=137", Observed: true, Relation: "confirmed"},
			{Kind: "container", TS: wCrash.end, Label: "Restart count reached 10", Detail: "container=media-worker", Observed: true, Relation: "confirmed"},
		}, func(f *store.Finding) { f.AffectedContainers = []string{"media-worker"} })

	seedInc("disk_space", "disk_space:demo:/", "Filesystem / nearly full", "disk_space_exhaustion", "critical",
		"Filesystem / reached 97.5% usage shortly after a scheduled backup began. PostgreSQL reported write failures, followed by health-check failures and container restarts.", wDisk, "", 95,
		[]model.Cause{
			{Label: "Scheduled backup activity", Relation: "likely", Confidence: 78, Explanation: "The backup started at the same time as sustained disk writes; available space fell below 5% during the backup. Temporal correlation is strong but not proof of intent.", Factors: []string{"backup log precedes incident", "disk write spike", "disk growth during backup window"}},
			{Label: "PostgreSQL write failures", Relation: "likely", Confidence: 70, Explanation: "PostgreSQL reported 'no space left on device' after the volume filled; this is a consequence of the full disk, not an independent cause.", Factors: []string{"error message cites no space left on device"}},
		},
		[]string{"Free space immediately (remove old backups/temp files)", "Review backup retention and destination", "Add disk-space guardrails before scheduled backups"},
		[]model.Evidence{
			{Kind: "log", TS: wDisk.start, Label: "Scheduled backup started", Detail: "scheduled backup started: restic backup /srv/media", Observed: true, Relation: "confirmed"},
			{Kind: "metric", TS: wDisk.start + 15*60*1000, Label: "Disk write throughput 24 MB/s", Detail: "sustained write activity during backup", Observed: true, Relation: "confirmed"},
			{Kind: "metric", TS: wDisk.end, Label: "Filesystem / 97.5% full", Detail: "free space below 5%", Observed: true, Relation: "confirmed"},
			{Kind: "log", TS: wDisk.end - 20*1000, Label: "PostgreSQL write failure", Detail: "could not write to file: No space left on device", Observed: true, Relation: "confirmed"},
			{Kind: "service", TS: wDisk.end + 2*60*1000, Label: "Web health check failed", Detail: "HTTP 502", Observed: true, Relation: "confirmed"},
			{Kind: "container_event", TS: wDisk.end + 4*60*1000, Label: "Container restarts began", Detail: "web restarts after disk full", Observed: true, Relation: "possible"},
		}, func(f *store.Finding) { f.AffectedContainers = []string{"web", "postgres", "media-worker"}; f.AffectedServices = []string{"Web Frontend", "PostgreSQL"} })

	seedInc("memory_exhaustion", "memory_exhaustion:demo", "Memory exhaustion", "memory_exhaustion", "critical",
		"Memory utilization reached 95.5% for an extended period; the java process held roughly 7.9 GiB resident memory.", wMemo, "", 90,
		[]model.Cause{{Label: "Process java (PID 2100) memory usage", Relation: "likely", Confidence: 76, Explanation: "java was the top memory consumer at the incident time, holding 7.9 GiB RSS."}},
		[]string{"Inspect the Java heap and GC settings", "Check for a leak or queue backlog", "Review container memory limits"},
		[]model.Evidence{
			{Kind: "metric", TS: wMemo.start + 10*60*1000, Label: "Memory 95.5% used", Detail: "memory pressure high", Observed: true, Relation: "confirmed"},
			{Kind: "process", TS: wMemo.start + 10*60*1000, Label: "Top process java (PID 2100)", Detail: "RSS 7.9 GiB", Observed: true, Relation: "likely"},
		}, func(f *store.Finding) { f.AffectedProcesses = []string{"java"} })

	seedInc("service_outage", "service_outage:demo:demo-svc-web", "Service Web Frontend is unavailable", "service_outage", "warning",
		"Web Frontend health checks returned HTTP 502 for 15 minutes after the database connection timeout.", wWeb, "", 92,
		[]model.Cause{
			{Label: "Dependency unavailable: PostgreSQL", Relation: "possible", Confidence: 40, Explanation: "The database connection timed out shortly before health checks failed; logs support a connection timeout."},
		},
		[]string{"Check the application logs around the outage", "Verify database connectivity and connection pool", "Confirm the service recovered"},
		[]model.Evidence{
			{Kind: "service", TS: wWeb.start, Label: "Web Frontend unavailable", Detail: "HTTP 502 Bad Gateway", Observed: true, Relation: "confirmed"},
			{Kind: "log", TS: wWeb.end - 10*1000, Label: "Database connection timeout", Detail: "web: panic: database connection timeout", Observed: true, Relation: "confirmed"},
		}, func(f *store.Finding) { f.AffectedServices = []string{"Web Frontend"} })

	seedInc("container_termination", "container_termination:demo:web", "Container web terminated unexpectedly (exit 1)", "unexpected_container_termination", "critical",
		"Deployment web 2.4.1 failed to start: the container exited with code 1 due to an unknown configuration option, then was rolled back to 2.4.0.", wDeploy, "", 90,
		[]model.Cause{
			{Label: "Recent change: Docker image changed for web: 2.4.0 -> 2.4.1", Relation: "likely", Confidence: 82, Explanation: "A deployment changed the web image minutes before the container failed with a configuration error.", Factors: []string{"image change precedes failure", "fatal error cites new config option"}},
		},
		[]string{"Verify the 2.4.1 configuration contract", "Confirm rollback to 2.4.0 completed", "Add startup validation to the deployment pipeline"},
		[]model.Evidence{
			{Kind: "change", TS: wDeploy.start - 2*60*1000, Label: "Docker image changed for web: 2.4.0 -> 2.4.1", Detail: "kind=container_image", Observed: true, Relation: "confirmed"},
			{Kind: "container_event", TS: wDeploy.start + 30*1000, Label: "Container web failed to start (exit 1)", Detail: "exit_code=1", Observed: true, Relation: "confirmed"},
			{Kind: "log", TS: wDeploy.start + 25*1000, Label: "Fatal config error", Detail: "unknown config option MAX_UPLOAD_BYTES_V2; exiting", Observed: true, Relation: "confirmed"},
		}, func(f *store.Finding) { f.AffectedContainers = []string{"web"}; f.AffectedServices = []string{"Web Frontend"} })

	seedInc("cpu_saturation", "cpu_saturation:demo", "CPU saturation", "cpu_saturation", "critical",
		"CPU utilization was 96.5% for 15 minutes; the ffmpeg process consumed roughly 640% CPU.", wCPU, "", 92,
		[]model.Cause{{Label: "Process ffmpeg (PID 3100) CPU usage", Relation: "likely", Confidence: 78, Explanation: "ffmpeg was the top CPU consumer during the spike."}},
		[]string{"Inspect media-worker transcoding concurrency", "Limit CPU usage or nice the batch job", "Review container CPU limits"},
		[]model.Evidence{
			{Kind: "metric", TS: wCPU.start + 5*60*1000, Label: "CPU 96.5%", Detail: "CPU utilization sustained above 90%", Observed: true, Relation: "confirmed"},
			{Kind: "process", TS: wCPU.start + 5*60*1000, Label: "Top CPU process ffmpeg (PID 3100)", Detail: "CPU 640%", Observed: true, Relation: "likely"},
		}, func(f *store.Finding) { f.AffectedProcesses = []string{"ffmpeg"}; f.AffectedContainers = []string{"media-worker"} })

	seedInc("network_utilization", "network_utilization:demo", "Abnormal network utilization", "abnormal_network_utilization", "warning",
		"Network receive throughput reached 85 MB/s for 10 minutes, far above the normal 2.5 MB/s baseline.", wNet, "", 80,
		[]model.Cause{{Label: "Large media transfer", Relation: "possible", Confidence: 50, Explanation: "High receive throughput coincided with media processing activity; correlation only."}},
		[]string{"Identify the remote peer and transfer job", "Verify expected traffic patterns"},
		[]model.Evidence{{Kind: "metric", TS: wNet.start + 3*60*1000, Label: "Network RX 85 MB/s", Detail: "eth0 throughput spike", Observed: true, Relation: "confirmed"}}, nil)

	seedInc("thermal", "thermal:demo", "Thermal warning", "thermal_warning", "warning",
		"CPU temperature reached 91.5°C for 10 minutes during sustained transcoding.", wTherm, "", 88,
		[]model.Cause{{Label: "Process ffmpeg (PID 3100) CPU usage", Relation: "possible", Confidence: 55, Explanation: "High CPU load coincided with elevated temperature."}},
		[]string{"Check cooling and airflow", "Reduce sustained CPU load"},
		[]model.Evidence{{Kind: "metric", TS: wTherm.start + 3*60*1000, Label: "Temperature 91.5°C", Detail: "package id 0 sensor", Observed: true, Relation: "confirmed"}}, nil)

	seedInc("recorder_gap", "recorder_gap:demo", "Recording interruption", "recorder_interruption", "warning",
		"Recorder missed data for 3 minutes while its connection was interrupted; local buffering prevented loss in production configurations.", wGap, "", 100,
		[]model.Cause{{Label: "Recorder could not collect data", Relation: "confirmed", Confidence: 100, Explanation: "A recorded gap interval exists with expected but missing samples."}},
		[]string{"Check recorder connectivity and buffering", "Review host resource pressure during the gap"},
		[]model.Evidence{{Kind: "gap", TS: wGap.end, Label: "Recording gap 180s", Detail: "expected=36 observed=0", Observed: true, Relation: "confirmed"}}, nil)

	// Mark a couple of incidents acknowledged for realistic workflow.
	incs, _ := st.ListIncidents(ctx, store.IncidentFilter{HostID: demoHostID, Limit: 100})
	for _, inc := range incs {
		if inc.RuleID == "disk_space" {
			ack := true
			_, _ = st.UpdateIncidentWorkflow(ctx, inc.ID, store.IncidentWorkflowUpdate{Ack: &ack, Actor: "demo-admin",
				Notes: ptr("Notified infrastructure team; backup cleaned up.")})
		}
	}

	// Bookmark annotations for the timeline.
	_ = st.CreateAnnotation(ctx, &model.Annotation{HostID: demoHostID, TS: wDisk.start, Label: "Backup window", Note: "Scheduled restic backup began", Kind: "annotation", CreatedBy: "demo"})
	_ = st.CreateAnnotation(ctx, &model.Annotation{HostID: demoHostID, TS: wDeploy.start, Label: "Failed deployment", Note: "web 2.4.1 rollout", Kind: "bookmark", CreatedBy: "demo"})
	_ = st.CreateAnnotation(ctx, &model.Annotation{HostID: demoHostID, TS: now - 8*60*1000, Label: "Recovery verified", Note: "All demo services healthy", Kind: "annotation", CreatedBy: "demo"})

	// Demo alert rules (enabled but notifications are not delivered for
	// synthetic historical data since analyzer time windows only consider
	// current observations; demo has no fresh samples after seeding).
	_ = st.CreateAlertRule(ctx, &model.AlertRule{Name: "High CPU (demo)", HostID: demoHostID, Metric: "cpu_pct", Operator: ">=",
		Threshold: 90, DurationSec: 60, Severity: "warning", Category: "cpu_saturation", Enabled: true, CooldownSec: 3600, CreatedBy: "demo"})

	if err := st.SetState(ctx, "demo_seeded", "v1"); err != nil {
		return err
	}
	log.Info("demo data seeded", "host", host.DisplayNameOr(), "samples", len(samples), "incidents", len(incs))
	return nil
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func boolToStatus(ok bool) int {
	if ok {
		return 200
	}
	return 502
}

func ptr[T any](v T) *T { return &v }

var _ = strings.TrimSpace
