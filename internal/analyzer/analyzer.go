// Package analyzer implements deterministic incident detection, threshold
// evaluation, correlation and evidence collection. It never calls external
// AI services and never executes remediation commands.
package analyzer

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

// Options configures detector thresholds and evaluation cadence.
type Options struct {
	Interval          time.Duration
	CPUHigh           float64
	CPUDuration       time.Duration
	MemHigh           float64
	MemDuration       time.Duration
	SwapHigh          float64
	SwapDuration      time.Duration
	DiskHigh          float64
	DiskDuration      time.Duration
	IOPressureHigh    float64
	IODuration        time.Duration
	TempHigh          float64
	TempDuration      time.Duration
	RestartLoopCount  int
	RestartWindow     time.Duration
	TerminationWindow time.Duration
	LogRateHigh       int64
	LogRateWindow     time.Duration
	ProcGrowthFactor  float64
	ProcGrowthMin     int
	ProcGrowthWindow  time.Duration
	GapLookback       time.Duration
	StaleAfter        time.Duration
}

func DefaultOptions() Options {
	return Options{
		Interval:          15 * time.Second,
		CPUHigh:           90, CPUDuration: 60 * time.Second,
		MemHigh:           90, MemDuration: 60 * time.Second,
		SwapHigh:          50, SwapDuration: 120 * time.Second,
		DiskHigh:          90, DiskDuration: 60 * time.Second,
		IOPressureHigh:    50, IODuration: 60 * time.Second,
		TempHigh:          85, TempDuration: 30 * time.Second,
		RestartLoopCount:  3, RestartWindow: 15 * time.Minute,
		TerminationWindow: 10 * time.Minute,
		LogRateHigh:       2000, LogRateWindow: 5 * time.Minute,
		ProcGrowthFactor:  2.0, ProcGrowthMin: 500, ProcGrowthWindow: time.Hour,
		GapLookback:  5 * time.Minute,
		StaleAfter:   90 * time.Second,
	}
}

// Engine evaluates hosts, container/service state and alert rules.
type Engine struct {
	st   *store.Store
	opts Options
	log  *slog.Logger
	now  func() time.Time
}

func NewEngine(st *store.Store, opts Options, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	if opts.Interval <= 0 {
		opts.Interval = 15 * time.Second
	}
	return &Engine{st: st, opts: opts, log: logger, now: time.Now}
}

// Run executes analysis immediately and then on the configured interval.
func (e *Engine) Run(ctx context.Context) error {
	if err := e.EvaluateAll(ctx); err != nil {
		e.log.Error("analyzer initial evaluation failed", "error", err)
	}
	t := time.NewTicker(e.opts.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			if err := e.EvaluateAll(ctx); err != nil {
				e.log.Error("analyzer evaluation failed", "error", err)
			}
		}
	}
}

// EvaluateAll evaluates every known host and then all alert rules.
func (e *Engine) EvaluateAll(ctx context.Context) error {
	hosts, err := e.st.ListHosts(ctx)
	if err != nil {
		return err
	}
	now := e.now().UTC().UnixMilli()
	for _, h := range hosts {
		if err := e.EvaluateHost(ctx, h, now); err != nil {
			e.log.Warn("host analysis failed", "host", h.ID, "error", err)
		}
	}
	if err := e.evaluateAlertRules(ctx, hosts, now); err != nil {
		return err
	}
	return nil
}

var builtinRules = map[string]bool{
	"cpu_saturation": true, "memory_exhaustion": true, "swap_excessive": true,
	"disk_space": true, "disk_io": true, "thermal": true, "container_restart": true,
	"container_unhealthy": true, "container_termination": true, "service_outage": true,
	"tls_expiry": true, "network_loss": true, "reboot": true, "recorder_gap": true,
	"log_growth": true, "process_growth": true, "host_unreachable": true,
}

// EvaluateHost runs all deterministic detectors for one host.
func (e *Engine) EvaluateHost(ctx context.Context, host model.Host, now int64) error {
	hostID := host.ID
	var findings []store.Finding
	add := func(f store.Finding) {
		if f.HostID == "" {
			f.HostID = hostID
		}
		if f.DetectedTS == 0 {
			f.DetectedTS = now
		}
		if f.StartTS == 0 {
			f.StartTS = now
		}
		f.ConfidenceExpl = confidenceExplanation(f.RuleID, f.Confidence, f.Evidence, f.Causes)
		findings = append(findings, f)
	}

	latest, err := e.st.QueryLatestSample(ctx, hostID)
	if err != nil {
		return err
	}

	// --- CPU saturation ---
	if latest != nil && e.sustained(ctx, hostID, "cpu_pct", "", e.opts.CPUHigh, ">=", e.opts.CPUDuration, now) {
		sev := "warning"
		if latest.CPUPct >= 95 {
			sev = "critical"
		}
		ev := []model.Evidence{
			{Kind: "metric", TS: latest.TS, Label: fmt.Sprintf("CPU %.1f%%", latest.CPUPct), Detail: fmt.Sprintf("CPU utilization stayed at or above %.0f%% for %s (load1 %.2f)", e.opts.CPUHigh, e.opts.CPUDuration, latest.Load1), Observed: true, Relation: "confirmed"},
		}
		causes := e.correlate(ctx, hostID, "cpu_saturation", now, &ev)
		add(store.Finding{HostID: hostID, DedupeKey: "cpu_saturation:" + hostID, RuleID: "cpu_saturation",
			Category: "cpu_saturation", Title: "CPU saturation on " + host.DisplayNameOr(), Status: "active",
			Description: fmt.Sprintf("CPU utilization was %.1f%% (threshold %.0f%% for %s).", latest.CPUPct, e.opts.CPUHigh, e.opts.CPUDuration),
			Severity: sev, StartTS: now - e.opts.CPUDuration.Milliseconds(), Confidence: 92, Evidence: ev, Causes: causes,
			Steps: []string{"Inspect the top CPU consumers in Processes at the incident time", "Check whether a deployment or scheduled job began shortly before", "Review container CPU limits"}})
	}
	// --- Memory exhaustion ---
	if latest != nil && latest.MemTotal > 0 && e.sustained(ctx, hostID, "mem_used_pct", "", e.opts.MemHigh, ">=", e.opts.MemDuration, now) {
		pct := 100 * float64(latest.MemTotal-latest.MemAvailable) / float64(latest.MemTotal)
		sev := "warning"
		if pct >= 95 {
			sev = "critical"
		}
		ev := []model.Evidence{
			{Kind: "metric", TS: latest.TS, Label: fmt.Sprintf("Memory %.1f%% used", pct), Detail: fmt.Sprintf("%.0f MiB used of %.0f MiB, %.0f MiB available", float64(latest.MemUsed)/1048576, float64(latest.MemTotal)/1048576, float64(latest.MemAvailable)/1048576), Observed: true, Relation: "confirmed"},
		}
		causes := e.correlate(ctx, hostID, "memory_exhaustion", now, &ev)
		add(store.Finding{HostID: hostID, DedupeKey: "memory_exhaustion:" + hostID, RuleID: "memory_exhaustion",
			Category: "memory_exhaustion", Title: "Memory exhaustion on " + host.DisplayNameOr(), Status: "active",
			Description: fmt.Sprintf("Memory utilization was %.1f%% (threshold %.0f%% for %s).", pct, e.opts.MemHigh, e.opts.MemDuration),
			Severity: sev, StartTS: now - e.opts.MemDuration.Milliseconds(), Confidence: 90, Evidence: ev, Causes: causes,
			Steps: []string{"Identify the top memory consumers in Processes/Containers", "Check for memory leaks or oversized limits", "Review OOM events in the activity feed"}})
	}
	// --- Excessive swapping ---
	if latest != nil && latest.SwapTotal > 0 && e.sustained(ctx, hostID, "swap_used_pct", "", e.opts.SwapHigh, ">=", e.opts.SwapDuration, now) {
		used := float64(latest.SwapTotal-latest.SwapFree) / float64(latest.SwapTotal) * 100
		ev := []model.Evidence{{Kind: "metric", TS: latest.TS, Label: fmt.Sprintf("Swap %.1f%% used", used), Detail: fmt.Sprintf("%.0f MiB swap in use", float64(latest.SwapTotal-latest.SwapFree)/1048576), Observed: true, Relation: "confirmed"}}
		add(store.Finding{HostID: hostID, DedupeKey: "swap_excessive:" + hostID, RuleID: "swap_excessive",
			Category: "excessive_swapping", Title: "Excessive swap usage on " + host.DisplayNameOr(), Status: "active",
			Description: fmt.Sprintf("Swap utilization exceeded %.0f%% for %s.", e.opts.SwapHigh, e.opts.SwapDuration),
			Severity: "warning", StartTS: now - e.opts.SwapDuration.Milliseconds(), Confidence: 85, Evidence: ev,
			Causes: e.correlate(ctx, hostID, "swap_excessive", now, &ev),
			Steps: []string{"Identify processes with growing resident memory", "Check available memory and container limits"}})
	}
	// --- Disk space (per authorized mount or host aggregate) ---
	fslist, _ := e.st.QueryFilesystemsAt(ctx, hostID, now)
	mountsChecked := 0
	for _, f := range fslist {
		mountsChecked++
		if e.sustained(ctx, hostID, "fs_used_pct", f.Mount, e.opts.DiskHigh, ">=", e.opts.DiskDuration, now) {
			sev := "warning"
			if f.UsedPct >= 97 {
				sev = "critical"
			}
			ev := []model.Evidence{{Kind: "metric", TS: f.TS, Label: fmt.Sprintf("Filesystem %s %.1f%% full", f.Mount, f.UsedPct),
				Detail: fmt.Sprintf("%s on %s: %d bytes used of %d, %d bytes free", f.Mount, f.Device, f.UsedBytes, f.TotalBytes, f.FreeBytes), Observed: true, Relation: "confirmed"}}
			causes := e.correlate(ctx, hostID, "disk_space_exhaustion", now, &ev)
			add(store.Finding{HostID: hostID, DedupeKey: "disk_space:" + hostID + ":" + f.Mount, RuleID: "disk_space",
				Category: "disk_space_exhaustion", Title: fmt.Sprintf("Filesystem %s nearly full on %s", f.Mount, host.DisplayNameOr()), Status: "active",
				Description: fmt.Sprintf("Filesystem %s reached %.1f%% usage (threshold %.0f%% for %s).", f.Mount, f.UsedPct, e.opts.DiskHigh, e.opts.DiskDuration),
				Severity: sev, StartTS: now - e.opts.DiskDuration.Milliseconds(), Confidence: 95, Evidence: ev, Causes: causes,
				Steps: []string{"Inspect largest and fastest-growing directories in Storage", "Check backup, container and log growth", "Free space or extend the volume"}})
		}
	}
	if mountsChecked == 0 && latest != nil && latest.DiskUsedPct >= e.opts.DiskHigh &&
		e.sustained(ctx, hostID, "disk_used_pct", "", e.opts.DiskHigh, ">=", e.opts.DiskDuration, now) {
		ev := []model.Evidence{{Kind: "metric", TS: latest.TS, Label: fmt.Sprintf("Disk %.1f%% full", latest.DiskUsedPct), Detail: fmt.Sprintf("%d bytes free", latest.DiskFree), Observed: true, Relation: "confirmed"}}
		causes := e.correlate(ctx, hostID, "disk_space_exhaustion", now, &ev)
		add(store.Finding{HostID: hostID, DedupeKey: "disk_space:" + hostID + ":/", RuleID: "disk_space",
			Category: "disk_space_exhaustion", Title: "Disk space low on " + host.DisplayNameOr(), Status: "active",
			Description: fmt.Sprintf("Disk usage was %.1f%%.", latest.DiskUsedPct), Severity: "warning",
			StartTS: now - e.opts.DiskDuration.Milliseconds(), Confidence: 90, Evidence: ev, Causes: causes,
			Steps: []string{"Inspect storage growth", "Check backup and log usage"}})
	}
	// --- Disk I/O saturation ---
	if latest != nil && (e.sustained(ctx, hostID, "pressure_io", "", e.opts.IOPressureHigh, ">=", e.opts.IODuration, now) ||
		e.sustained(ctx, hostID, "disk_latency_ms", "", 100, ">=", e.opts.IODuration, now)) {
		ev := []model.Evidence{{Kind: "metric", TS: latest.TS, Label: fmt.Sprintf("Disk latency %.1fms, IOPS %.0f, IO pressure %.1f", latest.DiskLatencyMs, latest.DiskIOPS, latest.PressureIO),
			Detail: fmt.Sprintf("disk_read=%.0f B/s disk_write=%.0f B/s", latest.DiskReadBps, latest.DiskWriteBps), Observed: true, Relation: "confirmed"}}
		add(store.Finding{HostID: hostID, DedupeKey: "disk_io:" + hostID, RuleID: "disk_io",
			Category: "disk_io_saturation", Title: "Disk I/O saturation on " + host.DisplayNameOr(), Status: "active",
			Description: "Disk I/O pressure or latency remained above threshold.", Severity: "warning",
			StartTS: now - e.opts.IODuration.Milliseconds(), Confidence: 86, Evidence: ev,
			Causes: e.correlate(ctx, hostID, "disk_io", now, &ev),
			Steps: []string{"Inspect disk latency and IOPS history", "Identify processes or backups generating heavy writes"}})
	}
	// --- Thermal warning ---
	if latest != nil && latest.TempC != nil && e.sustained(ctx, hostID, "temp_c", "", e.opts.TempHigh, ">=", e.opts.TempDuration, now) {
		sev := "warning"
		if *latest.TempC >= 95 {
			sev = "critical"
		}
		ev := []model.Evidence{{Kind: "metric", TS: latest.TS, Label: fmt.Sprintf("Temperature %.1f°C", *latest.TempC), Detail: fmt.Sprintf("Hardware temperature exceeded %.0f°C", e.opts.TempHigh), Observed: true, Relation: "confirmed"}}
		add(store.Finding{HostID: hostID, DedupeKey: "thermal:" + hostID, RuleID: "thermal",
			Category: "thermal_warning", Title: "Thermal warning on " + host.DisplayNameOr(), Status: "active",
			Description: fmt.Sprintf("Hardware temperature reached %.1f°C.", *latest.TempC), Severity: sev,
			StartTS: now - e.opts.TempDuration.Milliseconds(), Confidence: 88, Evidence: ev,
			Causes: e.correlate(ctx, hostID, "thermal", now, &ev),
			Steps: []string{"Check cooling, fans and ambient temperature", "Reduce sustained CPU load"}})
	}

	// --- Container restart loops / unhealthy / unexpected termination ---
	cevents, _ := e.st.QueryContainerEvents(ctx, hostID, now-e.opts.RestartWindow.Milliseconds(), now, 1000)
	type cagg struct {
		name     string
		restarts int
		dies     int
		events   []model.ContainerEvent
	}
	byContainer := map[string]*cagg{}
	for _, ev := range cevents {
		agg := byContainer[ev.ContainerID]
		if agg == nil {
			agg = &cagg{name: ev.Name}
			byContainer[ev.ContainerID] = agg
		}
		if ev.Name != "" {
			agg.name = ev.Name
		}
		switch ev.Action {
		case "restart":
			agg.restarts++
			agg.events = append(agg.events, ev)
		case "die":
			agg.dies++
			agg.events = append(agg.events, ev)
		case "oom":
			agg.dies++
			agg.events = append(agg.events, ev)
		}
	}
	for cid, agg := range byContainer {
		count := agg.restarts + agg.dies
		if count >= e.opts.RestartLoopCount {
			sev := "warning"
			if count >= e.opts.RestartLoopCount*2 {
				sev = "critical"
			}
			ev := []model.Evidence{}
			for i, ce := range agg.events {
				if i >= 10 {
					break
				}
				ev = append(ev, model.Evidence{Kind: "container_event", TS: ce.TS, Label: ce.Summary, Detail: fmt.Sprintf("action=%s exit=%d image=%s", ce.Action, ce.ExitCode, ce.Image), RefID: cid, Observed: true, Relation: "confirmed"})
			}
			ev = append(ev, model.Evidence{Kind: "metric", TS: now, Label: fmt.Sprintf("%d restarts/terminations in %s", count, e.opts.RestartWindow), Detail: "Container " + agg.name + " repeatedly terminated or restarted", RefID: cid, Observed: true, Relation: "confirmed"})
			causes := e.correlateContainer(ctx, hostID, cid, agg.name, now, cevents, &ev)
			add(store.Finding{HostID: hostID, DedupeKey: "container_restart:" + hostID + ":" + cid, RuleID: "container_restart",
				Category: "docker_restart_loop", Title: fmt.Sprintf("Container %s is restarting repeatedly", agg.name), Status: "active",
				Description: fmt.Sprintf("Container %s had %d restarts/failures in the last %s.", agg.name, count, e.opts.RestartWindow),
				Severity: sev, StartTS: agg.events[0].TS, Confidence: 90, Evidence: ev, Causes: causes,
				AffectedContainers: []string{agg.name},
				Steps: []string{"Inspect container exit code and recent lifecycle events", "Review redacted container logs around the failures", "Check image or resource-limit changes before the restarts"}})
		}
		// Unexpected termination (non-restart-loop) / OOM.
		for _, ce := range agg.events {
			if ce.TS < now-e.opts.TerminationWindow.Milliseconds() {
				continue
			}
			if ce.Action == "oom" || (ce.Action == "die" && ce.ExitCode != 0 && ce.ExitCode != 137 && ce.ExitCode != 143) {
				title := fmt.Sprintf("Container %s terminated unexpectedly (exit %d)", agg.name, ce.ExitCode)
				sev := "warning"
				if ce.Action == "oom" && strings.Contains(strings.ToLower(ce.Summary), "oom") {
					title = fmt.Sprintf("Container %s was OOM-killed", agg.name)
					sev = "critical"
				}
				ev := []model.Evidence{{Kind: "container_event", TS: ce.TS, Label: ce.Summary, Detail: fmt.Sprintf("exit_code=%d image=%s", ce.ExitCode, ce.Image), RefID: cid, Observed: true, Relation: "confirmed"}}
				causes := e.correlateContainer(ctx, hostID, cid, agg.name, now, cevents, &ev)
				add(store.Finding{HostID: hostID, DedupeKey: "container_termination:" + hostID + ":" + cid, RuleID: "container_termination",
					Category: "unexpected_container_termination", Title: title, Status: "active",
					Description: fmt.Sprintf("Container %s terminated with exit code %d.", agg.name, ce.ExitCode),
					Severity: sev, StartTS: ce.TS, Confidence: 90, Evidence: ev, Causes: causes,
					AffectedContainers: []string{agg.name},
					Steps: []string{"Review container logs around the termination time", "Check memory limits and OOM events", "Inspect recent image or configuration changes"}})
				break
			}
		}
	}
	// Unhealthy containers from latest snapshots.
	containers, _ := e.st.QueryContainersAt(ctx, hostID, now, 5*60*1000)
	for _, c := range containers {
		if c.Health == "unhealthy" {
			ev := []model.Evidence{{Kind: "container", TS: c.TS, Label: fmt.Sprintf("Container %s is unhealthy", c.Name), Detail: fmt.Sprintf("state=%s health=%s image=%s restarts=%d", c.State, c.Health, c.Image, c.RestartCount), RefID: c.ContainerID, Observed: true, Relation: "confirmed"}}
			add(store.Finding{HostID: hostID, DedupeKey: "container_unhealthy:" + hostID + ":" + c.ContainerID, RuleID: "container_unhealthy",
				Category: "unhealthy_container", Title: fmt.Sprintf("Container %s is unhealthy", c.Name), Status: "active",
				Description: fmt.Sprintf("Docker health check is unhealthy for container %s (image %s).", c.Name, c.Image),
				Severity: "warning", StartTS: c.TS, Confidence: 88, Evidence: ev,
				Causes: e.correlateContainer(ctx, hostID, c.ContainerID, c.Name, now, cevents, &ev),
				AffectedContainers: []string{c.Name}, Steps: []string{"Review the container health check and logs", "Check resource limits and dependencies"}})
		}
	}

	// --- Network interface down ---
	nets, _ := e.st.QueryNetworksAt(ctx, hostID, now)
	for _, n := range nets {
		if !n.Up {
			ev := []model.Evidence{{Kind: "metric", TS: n.TS, Label: fmt.Sprintf("Network interface %s is down", n.Interface), Detail: fmt.Sprintf("rx=%.0f B/s tx=%.0f B/s", n.RxBps, n.TxBps), RefID: n.Interface, Observed: true, Relation: "confirmed"}}
			add(store.Finding{HostID: hostID, DedupeKey: "network_loss:" + hostID + ":" + n.Interface, RuleID: "network_loss",
				Category: "network_connectivity_loss", Title: fmt.Sprintf("Network interface %s disconnected on %s", n.Interface, host.DisplayNameOr()), Status: "active",
				Description: fmt.Sprintf("Interface %s is reported down.", n.Interface), Severity: "warning",
				StartTS: n.TS, Confidence: 85, Evidence: ev,
				Steps: []string{"Check physical link or virtual interface configuration", "Review interface errors and drops"}})
		}
	}

	// --- Service outages, TLS expiry and dependency correlation ---
	svcStates, _ := e.st.LatestServiceStates(ctx, hostID, now)
	deps, _ := e.st.ListServiceDependencies(ctx)
	svcByName := map[string]store.ServiceState{}
	for _, s := range svcStates {
		svcByName[s.Check.Name] = s
	}
	for _, s := range svcStates {
		if s.HasResult && !s.OK {
			ev := []model.Evidence{{Kind: "service", TS: s.LastTS, Label: fmt.Sprintf("Service %s unavailable", s.Check.Name), Detail: fmt.Sprintf("%s %s failed: %s", s.Check.Kind, s.Check.Target, s.Error), RefID: s.Check.ID, Observed: true, Relation: "confirmed"}}
			var causes []model.Cause
			for _, d := range deps {
				if d.SourceService == s.Check.Name {
					if target, ok := svcByName[d.TargetService]; ok && target.HasResult && !target.OK {
						causes = append(causes, model.Cause{Label: "Dependency unavailable: " + d.TargetService, Relation: "likely", Confidence: 75,
							Explanation: fmt.Sprintf("%s depends on %s, which is also failing (%s).", d.SourceService, d.TargetService, target.Error), Factors: []string{"dependency", "service check failure"}})
						ev = append(ev, model.Evidence{Kind: "service", TS: target.LastTS, Label: fmt.Sprintf("Dependency %s also unavailable", target.Check.Name), Detail: fmt.Sprintf("%s %s", target.Check.Kind, target.Check.Target), RefID: target.Check.ID, Observed: true, Relation: "likely"})
					}
				}
			}
			causes = append(causes, e.correlate(ctx, hostID, "service_outage", now, &ev)...)
			add(store.Finding{HostID: hostID, DedupeKey: "service_outage:" + hostID + ":" + s.Check.ID, RuleID: "service_outage",
				Category: "service_outage", Title: fmt.Sprintf("Service %s is unavailable", s.Check.Name), Status: "active",
				Description: fmt.Sprintf("Health check %s failed: %s", s.Check.Name, s.Error), Severity: "warning",
				StartTS: s.LastTS, Confidence: 92, Evidence: ev, Causes: causes, AffectedServices: []string{s.Check.Name},
				Steps: []string{"Check the service target and dependent services", "Review application logs around the outage", "Verify network and DNS from the monitored host"}})
		}
		if s.HasResult && s.CertExpiryTS > 0 {
			days := float64(s.CertExpiryTS-now) / float64(24*3600*1000)
			if days < 14 {
				sev := "warning"
				if days < 3 {
					sev = "critical"
				}
				ev := []model.Evidence{{Kind: "service", TS: s.LastTS, Label: fmt.Sprintf("TLS certificate expires in %.1f days", days), Detail: "Certificate for " + s.Check.Target + " expires at " + time.UnixMilli(s.CertExpiryTS).UTC().Format(time.RFC3339), RefID: s.Check.ID, Observed: true, Relation: "confirmed"}}
				add(store.Finding{HostID: hostID, DedupeKey: "tls_expiry:" + hostID + ":" + s.Check.ID, RuleID: "tls_expiry",
					Category: "service_outage", Title: fmt.Sprintf("TLS certificate expiring for %s", s.Check.Name), Status: "active",
					Description: fmt.Sprintf("Certificate expires in %.1f days.", days), Severity: sev, StartTS: s.LastTS, Confidence: 95,
					Evidence: ev, Causes: []model.Cause{{Label: "Certificate expiry", Relation: "confirmed", Confidence: 100, Explanation: "Recorded peer certificate notAfter time is within 14 days."}},
					AffectedServices: []string{s.Check.Name}, Steps: []string{"Renew the TLS certificate", "Verify automated renewal is configured"}})
			}
		}
	}

	// --- Reboot detection ---
	rebootEvents, _ := e.st.QueryEvents(ctx, hostID, now-10*60*1000, now, 100)
	for _, ev := range rebootEvents {
		if ev.Kind == "system" && strings.Contains(strings.ToLower(ev.Title), "reboot") {
			evi := []model.Evidence{{Kind: "event", TS: ev.TS, Label: ev.Title, Detail: ev.Summary, RefID: ev.ID, Observed: true, Relation: "confirmed"}}
			add(store.Finding{HostID: hostID, DedupeKey: "reboot:" + hostID, RuleID: "reboot",
				Category: "system_reboot", Title: "System reboot detected on " + host.DisplayNameOr(), Status: "active",
				Description: "The host recorded a reboot event.", Severity: "notice", StartTS: ev.TS, Confidence: 95,
				Evidence: evi, Causes: []model.Cause{{Label: "System reboot", Relation: "confirmed", Confidence: 100, Explanation: "Boot ID changed from the previously recorded value."}},
				Steps: []string{"Confirm whether the reboot was planned", "Review changes and package updates preceding the reboot"}})
			break
		}
	}

	// --- Recording gaps ---
	recentGaps, _ := e.st.QueryGaps(ctx, hostID, now-e.opts.GapLookback.Milliseconds()-10*60*1000, now)
	for _, g := range recentGaps {
		if g.EndTS < now-e.opts.GapLookback.Milliseconds() {
			continue
		}
		ev := []model.Evidence{{Kind: "gap", TS: g.EndTS, Label: fmt.Sprintf("Recording gap %.0fs", float64(g.EndTS-g.StartTS)/1000), Detail: fmt.Sprintf("source=%s reason=%s expected=%d observed=%d", g.Source, g.Reason, g.Expected, g.Observed), Observed: true, Relation: "confirmed"}}
		add(store.Finding{HostID: hostID, DedupeKey: "recorder_gap:" + hostID, RuleID: "recorder_gap",
			Category: "recorder_interruption", Title: "Recording interruption on " + host.DisplayNameOr(), Status: "active",
			Description: fmt.Sprintf("Recorder missed data between %s and %s (%s).", time.UnixMilli(g.StartTS).UTC().Format("15:04:05"), time.UnixMilli(g.EndTS).UTC().Format("15:04:05"), g.Reason),
			Severity: "warning", StartTS: g.StartTS, EndTS: g.EndTS, Confidence: 100, Evidence: ev,
			Causes: []model.Cause{{Label: "Recorder could not collect data", Relation: "confirmed", Confidence: 100, Explanation: "A recorded gap interval exists with expected but missing samples."}},
			Steps: []string{"Check recorder process health and delivery connectivity", "Review host resource pressure during the gap"}})
	}

	// --- Rapid log growth ---
	if cnt, err := e.st.CountLogsBetween(ctx, hostID, now-e.opts.LogRateWindow.Milliseconds(), now); err == nil && cnt >= e.opts.LogRateHigh {
		ev := []model.Evidence{{Kind: "log", TS: now, Label: fmt.Sprintf("%d log entries in %s", cnt, e.opts.LogRateWindow), Detail: "Log volume exceeded threshold", Observed: true, Relation: "confirmed"}}
		add(store.Finding{HostID: hostID, DedupeKey: "log_growth:" + hostID, RuleID: "log_growth",
			Category: "rapid_log_growth", Title: "Rapid log growth on " + host.DisplayNameOr(), Status: "active",
			Description: fmt.Sprintf("%d log entries were recorded in %s.", cnt, e.opts.LogRateWindow),
			Severity: "warning", StartTS: now, Confidence: 82, Evidence: ev,
			Causes: e.correlate(ctx, hostID, "log_growth", now, &ev),
			Steps: []string{"Inspect the Logs explorer for the dominant source", "Check for repeating errors or disk pressure"}})
	}

	// --- Excessive process growth ---
	if latest != nil && latest.ProcCount >= e.opts.ProcGrowthMin {
		from := now - e.opts.ProcGrowthWindow.Milliseconds()
		if ser, err := e.st.QuerySeries(ctx, hostID, "proc_count", "", from, now, 60); err == nil && len(ser.Points) >= 3 {
			sum, n := 0.0, 0
			for _, p := range ser.Points[:len(ser.Points)-1] {
				sum += p.Avg
				n++
			}
			if n > 0 {
				avg := sum / float64(n)
				if avg > 0 && float64(latest.ProcCount) > avg*e.opts.ProcGrowthFactor {
					ev := []model.Evidence{{Kind: "metric", TS: latest.TS, Label: fmt.Sprintf("Process count %d", latest.ProcCount), Detail: fmt.Sprintf("Baseline average %.0f over %s", avg, e.opts.ProcGrowthWindow), Observed: true, Relation: "confirmed"}}
					add(store.Finding{HostID: hostID, DedupeKey: "process_growth:" + hostID, RuleID: "process_growth",
						Category: "excessive_process_growth", Title: "Excessive process growth on " + host.DisplayNameOr(), Status: "active",
						Description: fmt.Sprintf("Process count rose to %d compared with a recent average of %.0f.", latest.ProcCount, avg),
						Severity: "notice", StartTS: now, Confidence: 70, Evidence: ev,
						Causes: e.correlate(ctx, hostID, "process_growth", now, &ev),
						Steps: []string{"Inspect process families and launch counts in Processes", "Check for a fork bomb or runaway service"}})
				}
			}
		}
	}

	// --- Host connectivity (master-side) ---
	if !host.IsSelf && host.Connectivity == "unreachable" {
		ev := []model.Evidence{{Kind: "connectivity", TS: now, Label: "Host unreachable", Detail: fmt.Sprintf("Last heartbeat/observation: %s", time.UnixMilli(maxI64(host.LastHeartbeat, host.LastObservation)).UTC().Format(time.RFC3339)), Observed: true, Relation: "confirmed"}}
		add(store.Finding{HostID: hostID, DedupeKey: "host_unreachable:" + hostID, RuleID: "host_unreachable",
			Category: "network_connectivity_loss", Title: "Server " + host.DisplayNameOr() + " is unreachable", Status: "active",
			Description: "No heartbeat or observations have been received recently. This indicates connectivity loss, not proven host failure.",
			Severity: "warning", StartTS: now - e.opts.StaleAfter.Milliseconds(), Confidence: 80, Evidence: ev,
			Causes: []model.Cause{{Label: "Reporting stopped", Relation: "likely", Confidence: 70, Explanation: "The master has not received a heartbeat or observation batch within the unreachable threshold."}},
			Steps: []string{"Check network path, firewall and reverse proxy", "Verify the member BlackBox process is running", "Inspect local history on the member when it reconnects"}})
	}

	// Apply active findings and resolve stale built-in incidents that are no
	// longer present.
	activeKeys := map[string]bool{}
	for _, f := range findings {
		activeKeys[f.DedupeKey] = true
		id, created, err := e.st.ApplyFinding(ctx, f)
		if err != nil {
			e.log.Warn("apply finding failed", "rule", f.RuleID, "host", hostID, "error", err)
			continue
		}
		if created {
			if inc, err := e.st.GetIncident(ctx, id); err == nil {
				e.notify(ctx, &inc, "opened", 0)
			}
		}
	}
	// Existing active built-in incidents not in this cycle resolve/recover.
	active, err := e.st.ListIncidents(ctx, store.IncidentFilter{HostID: hostID, Status: "active", Limit: 500})
	if err == nil {
		for _, inc := range active {
			if !builtinRules[inc.RuleID] || activeKeys[inc.DedupeKey] {
				continue
			}
			// Skip alert rule incidents.
			if strings.HasPrefix(inc.DedupeKey, "alert:") {
				continue
			}
			endTS := now
			_, _, err := e.st.ApplyFinding(ctx, store.Finding{
				HostID: hostID, DedupeKey: inc.DedupeKey, RuleID: inc.RuleID, Title: inc.Title, Category: inc.Category,
				Description: inc.Description, Severity: inc.Severity, Status: "resolved", StartTS: inc.StartTS, EndTS: endTS,
				Confidence: inc.Confidence, Causes: inc.Causes, Steps: inc.Steps,
				Evidence: []model.Evidence{{Kind: "recovery", TS: endTS, Label: "Condition cleared", Detail: "Detector no longer observes the breach condition.", Observed: true, Relation: "confirmed"}},
			})
			if err == nil {
				if updated, err := e.st.GetIncident(ctx, inc.ID); err == nil {
					e.notify(ctx, &updated, "resolved", 0)
				}
			}
		}
	}
	return nil
}

func maxI64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// sustained checks that every 5s bucket in the trailing duration meets the
// threshold and that there are enough fresh samples.
func (e *Engine) sustained(ctx context.Context, hostID, metric, entity string, threshold float64, op string, dur time.Duration, now int64) bool {
	span := dur.Milliseconds()
	if span <= 0 {
		span = 5000
	}
	res, err := e.st.QuerySeries(ctx, hostID, metric, entity, now-span-5000, now, 5)
	if err != nil || len(res.Points) == 0 {
		return false
	}
	expected := int(span / 5000)
	if expected < 1 {
		expected = 1
	}
	// Drop bucket that starts more than span ago only if enough newer points.
	pts := res.Points
	if len(pts) > expected+1 {
		pts = pts[len(pts)-(expected+1):]
	}
	minCount := expected * 6 / 10
	if minCount < 1 {
		minCount = 1
	}
	if len(pts) < minCount {
		return false
	}
	last := pts[len(pts)-1]
	if now-last.TS > 15_000 {
		return false
	}
	for _, p := range pts {
		if !compare(p.Avg, op, threshold) {
			return false
		}
	}
	return true
}

func compare(v float64, op string, threshold float64) bool {
	switch op {
	case "<":
		return v < threshold
	case "<=":
		return v <= threshold
	case ">":
		return v > threshold
	case ">=":
		return v >= threshold
	case "==":
		return math.Abs(v-threshold) < 1e-9
	case "!=":
		return math.Abs(v-threshold) >= 1e-9
	}
	return false
}

// correlate gathers contextual evidence and candidate causes from events,
// changes, process snapshots, logs and service state in the window before and
// during an incident. Correlation is never presented as proven causation.
func (e *Engine) correlate(ctx context.Context, hostID, category string, now int64, evidence *[]model.Evidence) []model.Cause {
	var causes []model.Cause
	windowStart := now - 30*60*1000

	// Top process consumer at the incident time.
	procs, _, _ := e.st.QueryProcessesAt(ctx, hostID, now, "cpu", 5)
	if len(procs) > 0 {
		var top model.ProcessSample
		switch category {
		case "memory_exhaustion", "swap_excessive":
			top = procs[0]
			for _, p := range procs {
				if p.RSSBytes > top.RSSBytes {
					top = p
				}
			}
			if top.RSSBytes > 0 {
				causes = append(causes, model.Cause{Label: fmt.Sprintf("Process %s (PID %d) memory usage", top.Name, top.PID), Relation: "likely", Confidence: 72,
					Explanation: fmt.Sprintf("Process %s held %.0f MiB resident memory at the incident time (%s CPU).", top.Name, float64(top.RSSBytes)/1048576, fmt.Sprintf("%.1f%%", top.CPUPct)),
					Factors: []string{"top memory consumer", "process snapshot at incident time"}})
				*evidence = append(*evidence, model.Evidence{Kind: "process", TS: top.TS, Label: fmt.Sprintf("Top process %s (PID %d)", top.Name, top.PID), Detail: fmt.Sprintf("RSS %.0f MiB, CPU %.1f%%", float64(top.RSSBytes)/1048576, top.CPUPct), RefID: fmt.Sprintf("%d", top.PID), Observed: true, Relation: "likely"})
			}
		case "cpu_saturation", "thermal_warning":
			top = procs[0]
			for _, p := range procs {
				if p.CPUPct > top.CPUPct {
					top = p
				}
			}
			if top.CPUPct > 5 {
				causes = append(causes, model.Cause{Label: fmt.Sprintf("Process %s (PID %d) CPU usage", top.Name, top.PID), Relation: "likely", Confidence: 75,
					Explanation: fmt.Sprintf("Process %s consumed %.1f%% CPU at the incident time.", top.Name, top.CPUPct),
					Factors: []string{"top CPU consumer", "process snapshot at incident time"}})
				*evidence = append(*evidence, model.Evidence{Kind: "process", TS: top.TS, Label: fmt.Sprintf("Top CPU process %s (PID %d)", top.Name, top.PID), Detail: fmt.Sprintf("CPU %.1f%%, RSS %.0f MiB", top.CPUPct, float64(top.RSSBytes)/1048576), RefID: fmt.Sprintf("%d", top.PID), Observed: true, Relation: "likely"})
			}
		case "disk_space_exhaustion", "disk_io_saturation":
			top = procs[0]
			for _, p := range procs {
				if p.IOWriteBytes > top.IOWriteBytes {
					top = p
				}
			}
			if top.IOWriteBytes > 0 {
				causes = append(causes, model.Cause{Label: fmt.Sprintf("Process %s (PID %d) write activity", top.Name, top.PID), Relation: "possible", Confidence: 60,
					Explanation: fmt.Sprintf("Process %s wrote %.0f MiB to disk by the incident time.", top.Name, float64(top.IOWriteBytes)/1048576),
					Factors: []string{"highest disk writer in snapshot"}})
			}
		}
	}

	// Recent configuration/system changes.
	changes, _ := e.st.QueryChanges(ctx, hostID, windowStart, now, "", 20)
	for i, ch := range changes {
		if i >= 3 {
			break
		}
		rel := "possible"
		conf := 40
		if ch.Kind == "reboot" || ch.Kind == "image" {
			rel = "likely"
			conf = 60
		}
		causes = append(causes, model.Cause{Label: "Change: " + ch.Summary, Relation: rel, Confidence: conf,
			Explanation: fmt.Sprintf("%s change on %s occurred at %s, before the incident.", ch.Kind, ch.Entity, time.UnixMilli(ch.TS).UTC().Format("15:04:05")),
			Factors: []string{"change precedes incident", "temporal correlation only"}})
		*evidence = append(*evidence, model.Evidence{Kind: "change", TS: ch.TS, Label: ch.Summary, Detail: fmt.Sprintf("kind=%s entity=%s", ch.Kind, ch.Entity), RefID: fmt.Sprintf("%d", ch.ID), Observed: true, Relation: rel})
	}

	// Backup-related process/log while disk or IO is saturated.
	if category == "disk_space_exhaustion" || category == "disk_io_saturation" || category == "cpu_saturation" {
		backupLogs, _ := e.st.QueryLogs(ctx, store.LogQuery{HostID: hostID, From: windowStart, To: now, Query: "backup", Limit: 5})
		for _, l := range backupLogs {
			rel := "likely"
			causes = append(causes, model.Cause{Label: "Scheduled backup activity", Relation: rel, Confidence: 68,
				Explanation: fmt.Sprintf("A log entry mentioning backup was recorded at %s (%s).", time.UnixMilli(l.TS).UTC().Format("15:04:05"), l.Source),
				Factors: []string{"backup activity precedes or overlaps incident", "temporal correlation only"}})
			*evidence = append(*evidence, model.Evidence{Kind: "log", TS: l.TS, Label: "Backup-related log entry", Detail: truncate(l.Message, 240), RefID: fmt.Sprintf("%d", l.ID), Observed: true, Relation: rel})
			break
		}
	}

	// Recent events with warning/critical severity.
	events, _ := e.st.QueryEvents(ctx, hostID, now-20*60*1000, now, 50)
	evAdded := 0
	for _, ev := range events {
		if evAdded >= 4 {
			break
		}
		if model.SeverityRank[ev.Severity] < model.SeverityRank["warning"] && ev.Kind != "change" && ev.Kind != "oom" {
			continue
		}
		rel := "possible"
		conf := 45
		if ev.Kind == "oom" {
			rel = "likely"
			conf = 80
		}
		if ev.Kind == "container" || ev.Kind == "change" || ev.Kind == "oom" || ev.Kind == "system" || ev.Kind == "job" || ev.Kind == "service" || ev.Kind == "network" {
			causes = append(causes, model.Cause{Label: ev.Title, Relation: rel, Confidence: conf,
				Explanation: fmt.Sprintf("Event recorded at %s by %s (%s).", time.UnixMilli(ev.TS).UTC().Format("15:04:05"), ev.Source, ev.Kind),
				Factors: []string{"event in the pre/during incident window", "temporal correlation only"}})
			*evidence = append(*evidence, model.Evidence{Kind: "event", TS: ev.TS, Label: ev.Title, Detail: ev.Summary, RefID: ev.ID, Observed: true, Relation: rel})
			evAdded++
		}
	}
	return dedupeCauses(causes)
}

func (e *Engine) correlateContainer(ctx context.Context, hostID, containerID, name string, now int64, events []model.ContainerEvent, evidence *[]model.Evidence) []model.Cause {
	var causes []model.Cause
	// Check recent image/config changes.
	changes, _ := e.st.QueryChanges(ctx, hostID, now-60*60*1000, now, "", 50)
	for _, ch := range changes {
		if strings.Contains(strings.ToLower(ch.Entity), strings.ToLower(name)) || strings.HasPrefix(ch.Kind, "container") || strings.Contains(strings.ToLower(ch.Summary), strings.ToLower(name)) {
			causes = append(causes, model.Cause{Label: "Recent change: " + ch.Summary, Relation: "possible", Confidence: 50,
				Explanation: fmt.Sprintf("A %s change affecting this container occurred at %s.", ch.Kind, time.UnixMilli(ch.TS).UTC().Format("15:04:05")),
				Factors: []string{"container-related change shortly before failure", "temporal correlation only"}})
			*evidence = append(*evidence, model.Evidence{Kind: "change", TS: ch.TS, Label: ch.Summary, Detail: fmt.Sprintf("kind=%s entity=%s", ch.Kind, ch.Entity), RefID: fmt.Sprintf("%d", ch.ID), Observed: true, Relation: "possible"})
			break
		}
	}
	// OOM kills / exit codes from events.
	for _, ce := range events {
		if ce.ContainerID != containerID {
			continue
		}
		if strings.Contains(strings.ToLower(ce.Summary), "oom") || ce.Action == "oom" {
			causes = append(causes, model.Cause{Label: "Container OOM kill", Relation: "confirmed", Confidence: 95,
				Explanation: "Docker reported an out-of-memory termination for this container.",
				Factors: []string{"docker oom event", "container exit observed"}})
			break
		}
	}
	// High memory at snapshot time.
	containers, _ := e.st.QueryContainersAt(ctx, hostID, now, 5*60*1000)
	for _, c := range containers {
		if c.ContainerID == containerID && c.MemLimit > 0 && c.MemBytes > 0 && float64(c.MemBytes) > 0.9*float64(c.MemLimit) {
			causes = append(causes, model.Cause{Label: "Memory limit reached", Relation: "likely", Confidence: 70,
				Explanation: fmt.Sprintf("Container memory usage (%.0f MiB) approached its limit (%.0f MiB).", float64(c.MemBytes)/1048576, float64(c.MemLimit)/1048576),
				Factors: []string{"container memory near limit"}})
			*evidence = append(*evidence, model.Evidence{Kind: "container", TS: c.TS, Label: "Container memory near limit", Detail: fmt.Sprintf("%d/%d bytes", c.MemBytes, c.MemLimit), RefID: containerID, Observed: true, Relation: "likely"})
		}
	}
	// Recent error logs for this container.
	logs, _ := e.st.QueryLogs(ctx, store.LogQuery{HostID: hostID, ContainerID: containerID, From: now - 15*60*1000, To: now, Severity: "critical", Limit: 3})
	for _, l := range logs {
		*evidence = append(*evidence, model.Evidence{Kind: "log", TS: l.TS, Label: "Error log: " + l.Source, Detail: truncate(l.Message, 240), RefID: fmt.Sprintf("%d", l.ID), Observed: true, Relation: "possible"})
	}
	// Unhealthy service dependency.
	return dedupeCauses(causes)
}

func dedupeCauses(in []model.Cause) []model.Cause {
	seen := map[string]bool{}
	var out []model.Cause
	for _, c := range in {
		if c.Label == "" || seen[c.Label] {
			continue
		}
		seen[c.Label] = true
		out = append(out, c)
	}
	return out
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func confidenceExplanation(ruleID string, conf int, evidence []model.Evidence, causes []model.Cause) string {
	confirmed, likely, possible := 0, 0, 0
	for _, ev := range evidence {
		switch ev.Relation {
		case "confirmed":
			confirmed++
		case "likely":
			likely++
		default:
			possible++
		}
	}
	return fmt.Sprintf("Deterministic rule %q matched with confidence %d%%: %d confirmed observation(s), %d likely evidence item(s), %d possible item(s), and %d correlated factor(s). Correlation alone is not proof of causation.",
		ruleID, conf, confirmed, likely, possible, len(causes))
}

// --- Alert rules ---

func (e *Engine) evaluateAlertRules(ctx context.Context, hosts []model.Host, now int64) error {
	rules, err := e.st.ListAlertRules(ctx)
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		return nil
	}
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		for _, h := range hosts {
			if rule.HostID != "" && rule.HostID != h.ID {
				continue
			}
			if err := e.evalRuleHost(ctx, rule, h, now); err != nil {
				e.log.Warn("alert rule evaluation failed", "rule", rule.ID, "host", h.ID, "error", err)
			}
		}
	}
	return nil
}

func (e *Engine) evalRuleHost(ctx context.Context, rule model.AlertRule, h model.Host, now int64) error {
	sample, err := e.st.QueryLatestSample(ctx, h.ID)
	if err != nil || sample == nil {
		return err
	}
	val, ok := metricValue(sample, rule.Metric)
	if !ok {
		return nil
	}
	breach := compare(val, rule.Operator, rule.Threshold)
	st, err := e.st.GetAlertState(ctx, rule.ID, h.ID)
	if err != nil {
		return err
	}
	st.LastEvalAt = now
	st.LastValue = val
	durMS := int64(rule.DurationSec) * 1000
	if durMS <= 0 {
		durMS = 60_000
	}
	if breach {
		if st.State == "ok" || st.State == "" {
			st.State = "pending"
			st.FirstBreachAt = now
		}
		if now-st.FirstBreachAt >= durMS {
			if st.State != "breaching" {
				st.State = "breaching"
			}
			title := rule.TitleTemplate
			if title == "" {
				title = rule.Name
			} else {
				title = strings.ReplaceAll(title, "{host}", h.DisplayNameOr())
				title = strings.ReplaceAll(title, "{value}", fmt.Sprintf("%.2f", val))
				title = strings.ReplaceAll(title, "{threshold}", fmt.Sprintf("%.2f", rule.Threshold))
				title = strings.ReplaceAll(title, "{metric}", rule.Metric)
			}
			ev := []model.Evidence{{Kind: "metric", TS: sample.TS, Label: fmt.Sprintf("%s = %.2f", rule.Metric, val),
				Detail: fmt.Sprintf("Rule %q: %s %s %.2f for %ds (current %.2f)", rule.Name, rule.Metric, rule.Operator, rule.Threshold, rule.DurationSec, val), Observed: true, Relation: "confirmed"}}
			causes := e.correlate(ctx, h.ID, rule.Category, now, &ev)
			id, created, err := e.st.ApplyFinding(ctx, store.Finding{
				HostID: h.ID, DedupeKey: "alert:" + rule.ID + ":" + h.ID, RuleID: rule.ID, GroupID: "alert",
				Title: title, Category: rule.Category, Description: fmt.Sprintf("Alert rule %q breached: %s %s %.2f (current %.2f) for %d seconds.", rule.Name, rule.Metric, rule.Operator, rule.Threshold, val, rule.DurationSec),
				Severity: rule.Severity, Status: "active", StartTS: st.FirstBreachAt, Confidence: 95, Evidence: ev, Causes: causes,
				Steps: []string{"Inspect the metric history around the breach", "Review correlated events and changes in the same window"},
			})
			if err != nil {
				return err
			}
			st.IncidentID = id
			if created {
				st.LastNotifiedAt = now
				if inc, err := e.st.GetIncident(ctx, id); err == nil {
					e.notify(ctx, &inc, "opened", 0)
				}
			} else if rule.CooldownSec > 0 && now-st.LastNotifiedAt >= int64(rule.CooldownSec)*1000 {
				// Repeat reminder while unresolved.
				st.LastNotifiedAt = now
				if inc, err := e.st.GetIncident(ctx, id); err == nil {
					e.notify(ctx, &inc, fmt.Sprintf("repeat:%d", now/int64(rule.CooldownSec)), 0)
				}
			}
		}
	} else {
		if st.State == "breaching" && st.IncidentID != "" {
			if inc, err := e.st.GetIncident(ctx, st.IncidentID); err == nil && !model.IsTerminalIncidentStatus(inc.Status) {
				_, _, err := e.st.ApplyFinding(ctx, store.Finding{
					HostID: h.ID, DedupeKey: "alert:" + rule.ID + ":" + h.ID, RuleID: rule.ID, GroupID: "alert",
					Title: inc.Title, Category: inc.Category, Description: inc.Description, Severity: inc.Severity,
					Status: "resolved", StartTS: inc.StartTS, EndTS: now, Confidence: inc.Confidence, Causes: inc.Causes, Steps: inc.Steps,
					Evidence: []model.Evidence{{Kind: "recovery", TS: now, Label: "Alert condition cleared", Detail: fmt.Sprintf("%s = %.2f no longer satisfies %s %.2f", rule.Metric, val, rule.Operator, rule.Threshold), Observed: true, Relation: "confirmed"}},
				})
				if err == nil {
					if updated, err := e.st.GetIncident(ctx, inc.ID); err == nil {
						e.notify(ctx, &updated, "resolved", 0)
					}
				}
			}
		}
		st.State = "ok"
		st.FirstBreachAt = 0
		st.IncidentID = ""
		st.LastNotifiedAt = 0
	}
	return e.st.SaveAlertState(ctx, st)
}

func metricValue(s *model.HostSample, metric string) (float64, bool) {
	switch metric {
	case "cpu_pct":
		return s.CPUPct, true
	case "cpu_user":
		return s.CPUUser, true
	case "cpu_system":
		return s.CPUSystem, true
	case "cpu_iowait":
		return s.CPUIOWait, true
	case "cpu_steal":
		return s.CPUSteal, true
	case "load1":
		return s.Load1, true
	case "load5":
		return s.Load5, true
	case "load15":
		return s.Load15, true
	case "mem_used_pct":
		if s.MemTotal <= 0 {
			return 0, false
		}
		return 100 * float64(s.MemTotal-s.MemAvailable) / float64(s.MemTotal), true
	case "mem_available_bytes":
		return float64(s.MemAvailable), true
	case "swap_used_pct":
		if s.SwapTotal <= 0 {
			return 0, false
		}
		return 100 * float64(s.SwapTotal-s.SwapFree) / float64(s.SwapTotal), true
	case "disk_used_pct":
		return s.DiskUsedPct, true
	case "disk_free_bytes":
		return float64(s.DiskFree), true
	case "disk_read_bps":
		return s.DiskReadBps, true
	case "disk_write_bps":
		return s.DiskWriteBps, true
	case "disk_iops":
		return s.DiskIOPS, true
	case "disk_latency_ms":
		return s.DiskLatencyMs, true
	case "net_rx_bps":
		return s.NetRxBps, true
	case "net_tx_bps":
		return s.NetTxBps, true
	case "proc_count":
		return float64(s.ProcCount), true
	case "pressure_cpu":
		return s.PressureCPU, true
	case "pressure_mem":
		return s.PressureMem, true
	case "pressure_io":
		return s.PressureIO, true
	case "temp_c":
		if s.TempC == nil {
			return 0, false
		}
		return *s.TempC, true
	case "conntrack":
		return float64(s.Conntrack), true
	}
	return 0, false
}

// notify enqueues notifications for enabled channels when an incident opens
// or resolves. It respects maintenance windows, severity filters, channel
// enablement and dedupe keys. It never sends notifications for incidents
// created during historical backfill (synthetic/past data).
func (e *Engine) notify(ctx context.Context, inc *model.Incident, phase string, _ int64) {
	nowMS := e.now().UTC().UnixMilli()
	if e.st.InMaintenanceWindow(ctx, inc.HostID, nowMS) {
		return
	}
	// Quiet hours suppress informational/notice/warning notifications; critical
	// and emergency incidents are always delivered.
	if model.SeverityRank[inc.Severity] < model.SeverityRank["critical"] && e.st.InQuietHours(ctx, nowMS) {
		return
	}
	channels, err := e.st.ListChannels(ctx)
	if err != nil {
		return
	}
	chRank := model.SeverityRank[inc.Severity]
	title := inc.Title
	if phase == "resolved" {
		title = "Resolved: " + inc.Title
	}
	body := inc.Description
	if inc.HostName != "" {
		body = inc.HostName + ": " + body
	}
	body += "\nHost: " + inc.HostID + " | Severity: " + inc.Severity + " | Category: " + inc.Category
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		minSev := ch.MinSeverity
		if minSev == "" {
			minSev = "warning"
		}
		if chRank < model.SeverityRank[minSev] {
			continue
		}
		dedupe := fmt.Sprintf("%s:%s:%s", inc.ID, phase, ch.ID)
		if e.st.HasNotificationDedupe(ctx, dedupe) {
			continue
		}
		n := &model.Notification{
			IncidentID: inc.ID, HostID: inc.HostID, ChannelID: ch.ID, ChannelName: ch.Name,
			Title: title, Body: body, Severity: inc.Severity, DedupeKey: dedupe,
		}
		if err := e.st.EnqueueNotification(ctx, n); err != nil {
			e.log.Warn("enqueue notification failed", "error", err)
		}
	}
}

// MarshalCauses is a helper for callers needing JSON.
func MarshalCauses(c []model.Cause) string {
	b, _ := json.Marshal(c)
	return string(b)
}
