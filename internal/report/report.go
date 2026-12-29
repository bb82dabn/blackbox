// Package report builds human-readable health, resource, storage, service and
// incident reports from recorded observations and renders them as JSON, HTML,
// CSV or PDF. Every value is derived from stored records.
package report

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html"
	"sort"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

type Query struct {
	Kind      string // health, daily, weekly, monthly, resource, storage, container, service, custom, incident
	HostIDs   []string
	HostID    string
	From, To  int64
	IncidentID string
	Title     string
}

type MetricSummary struct {
	Metric string  `json:"metric"`
	Avg    float64 `json:"avg"`
	Max    float64 `json:"max"`
	Min    float64 `json:"min"`
	Points int     `json:"points"`
}

type FSReport struct {
	HostID    string  `json:"host_id"`
	Mount     string  `json:"mount"`
	Device    string  `json:"device"`
	UsedPct   float64 `json:"used_pct"`
	UsedBytes int64   `json:"used_bytes"`
	TotalBytes int64  `json:"total_bytes"`
	FreeBytes int64   `json:"free_bytes"`
	GrowthBytesPerDay float64 `json:"growth_bytes_per_day"`
}

type ServiceReport struct {
	HostID     string  `json:"host_id"`
	CheckID    string  `json:"check_id"`
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	Target     string  `json:"target"`
	OK         bool    `json:"ok"`
	UptimePct  float64 `json:"uptime_pct"`
	LatencyMs  float64 `json:"latency_ms"`
	LastError  string  `json:"last_error,omitempty"`
	CertExpiry int64   `json:"cert_expiry_ts,omitempty"`
}

type ContainerReport struct {
	HostID       string `json:"host_id"`
	ContainerID  string `json:"container_id"`
	Name         string `json:"name"`
	Image        string `json:"image"`
	State        string `json:"state"`
	Health       string `json:"health,omitempty"`
	Restarts     int    `json:"restarts_in_range"`
	ExitCode     int    `json:"exit_code"`
	OOMKilled    bool   `json:"oom_killed"`
	ComposeProj  string `json:"compose_project,omitempty"`
}

type Section struct {
	Title string   `json:"title"`
	Lines []string `json:"lines"`
}

type Report struct {
	Title       string             `json:"title"`
	Kind        string             `json:"kind"`
	GeneratedAt int64              `json:"generated_at"`
	From        int64              `json:"from"`
	To          int64              `json:"to"`
	Hosts       []model.Host       `json:"hosts"`
	Summary     []string           `json:"summary"`
	Metrics     []MetricSummary    `json:"metrics,omitempty"`
	Incidents   []model.Incident   `json:"incidents,omitempty"`
	Incident    *model.Incident    `json:"incident,omitempty"`
	Storage     []FSReport         `json:"storage,omitempty"`
	Services    []ServiceReport    `json:"services,omitempty"`
	Containers  []ContainerReport  `json:"containers,omitempty"`
	Changes     []model.Change     `json:"recent_changes,omitempty"`
	Events      []model.Event      `json:"recent_events,omitempty"`
	Sections    []Section          `json:"sections,omitempty"`
	Synthetic   bool               `json:"synthetic,omitempty"`
}

// Build gathers a report for the selected hosts and range.
func Build(ctx context.Context, st *store.Store, q Query) (Report, error) {
	now := time.Now().UTC().UnixMilli()
	kind := strings.ToLower(strings.TrimSpace(q.Kind))
	if kind == "" {
		kind = "health"
	}
	if kind == "incident" && q.IncidentID != "" {
		return BuildIncident(ctx, st, q.IncidentID, q.HostID)
	}
	to := q.To
	if to <= 0 {
		to = now
	}
	from := q.From
	if from <= 0 {
		switch kind {
		case "weekly":
			from = to - 7*24*3600*1000
		case "monthly":
			from = to - 30*24*3600*1000
		default:
			from = to - 24*3600*1000
		}
	}
	if from >= to {
		from = to - 24*3600*1000
	}
	hostIDs := q.HostIDs
	if q.HostID != "" {
		found := false
		for _, h := range hostIDs {
			if h == q.HostID {
				found = true
			}
		}
		if !found {
			hostIDs = []string{q.HostID}
		}
	}
	if len(hostIDs) == 0 {
		return Report{}, fmt.Errorf("no hosts selected")
	}
	title := q.Title
	if title == "" {
		title = titleFor(kind)
		if title == "" {
			title = "BlackBox Report"
		}
	}
	rep := Report{Title: title, Kind: kind, GeneratedAt: now, From: from, To: to}
	hostSet := map[string]model.Host{}
	for _, id := range hostIDs {
		h, err := st.GetHost(ctx, id)
		if err != nil {
			continue
		}
		hostSet[id] = h
		rep.Hosts = append(rep.Hosts, h)
	}
	if len(rep.Hosts) == 0 {
		return Report{}, store.ErrNotFound
	}
	incidents, _ := st.ListIncidents(ctx, store.IncidentFilter{From: from, To: to, Limit: 500})
	for _, inc := range incidents {
		if _, ok := hostSet[inc.HostID]; ok {
			rep.Incidents = append(rep.Incidents, inc)
		}
	}
	rep.Summary = append(rep.Summary, fmt.Sprintf("Report period: %s to %s (UTC)", ts(from), ts(to)))
	rep.Summary = append(rep.Summary, fmt.Sprintf("Hosts covered: %d", len(rep.Hosts)))
	rep.Summary = append(rep.Summary, fmt.Sprintf("Recorded incidents: %d", len(rep.Incidents)))
	if len(rep.Hosts) > 0 {
		rep.Summary = append(rep.Summary, "Primary host: "+rep.Hosts[0].DisplayNameOr())
	}

	// Metrics summaries per host.
	metricNames := []string{"cpu_pct", "mem_used_pct", "disk_used_pct", "load1", "net_rx_bps", "net_tx_bps", "disk_write_bps", "pressure_io"}
	for _, id := range hostIDs {
		h, ok := hostSet[id]
		if !ok {
			continue
		}
		for _, m := range metricNames {
			ser, err := st.QuerySeries(ctx, id, m, "", from, to, 0)
			if err != nil || len(ser.Points) == 0 {
				continue
			}
			var sum float64
			var cnt int64
			ms := MetricSummary{Metric: h.DisplayNameOr() + ":" + m, Min: ser.Points[0].Min}
			for _, p := range ser.Points {
				sum += p.Avg * float64(p.Count)
				cnt += p.Count
				if p.Max > ms.Max {
					ms.Max = p.Max
				}
				if p.Min < ms.Min {
					ms.Min = p.Min
				}
			}
			if cnt > 0 {
				ms.Avg = sum / float64(cnt)
			}
			ms.Points = int(cnt)
			rep.Metrics = append(rep.Metrics, ms)
		}
		// Storage.
		nowFS, _ := st.QueryFilesystemsAt(ctx, id, to)
		for _, f := range nowFS {
			fr := FSReport{HostID: id, Mount: f.Mount, Device: f.Device, UsedPct: f.UsedPct, UsedBytes: f.UsedBytes, TotalBytes: f.TotalBytes, FreeBytes: f.FreeBytes}
			if ser, err := st.QuerySeries(ctx, id, "fs_used_bytes", f.Mount, from, to, 0); err == nil && len(ser.Points) >= 2 {
				first, last := ser.Points[0], ser.Points[len(ser.Points)-1]
				spanH := float64(last.TS-first.TS) / 3600000.0
				if spanH > 0 {
					fr.GrowthBytesPerDay = (last.Avg - first.Avg) / spanH * 24
				}
			}
			rep.Storage = append(rep.Storage, fr)
		}
		// Services.
		states, _ := st.LatestServiceStates(ctx, id, to)
		for _, s := range states {
			sr := ServiceReport{HostID: id, CheckID: s.Check.ID, Name: s.Check.Name, Kind: s.Check.Kind, Target: s.Check.Target,
				OK: s.OK, UptimePct: s.Uptime24h, LatencyMs: s.LatencyMs, LastError: s.Error, CertExpiry: s.CertExpiryTS}
			rep.Services = append(rep.Services, sr)
		}
		// Containers.
		cs, _ := st.QueryContainersAt(ctx, id, to, 10*60*1000)
		cevents, _ := st.QueryContainerEvents(ctx, id, from, to, 1000)
		restarts := map[string]int{}
		for _, e := range cevents {
			if e.Action == "restart" || e.Action == "die" || e.Action == "oom" {
				restarts[e.ContainerID]++
			}
		}
		for _, c := range cs {
			rep.Containers = append(rep.Containers, ContainerReport{HostID: id, ContainerID: c.ContainerID, Name: c.Name,
				Image: c.Image, State: c.State, Health: c.Health, Restarts: restarts[c.ContainerID], ExitCode: c.ExitCode,
				OOMKilled: c.OOMKilled, ComposeProj: c.ComposeProj})
		}
		chgs, _ := st.QueryChanges(ctx, id, from, to, "", 20)
		rep.Changes = append(rep.Changes, chgs...)
		evs, _ := st.QueryEvents(ctx, id, from, to, 20)
		rep.Events = append(rep.Events, evs...)
	}
	sort.SliceStable(rep.Changes, func(i, j int) bool { return rep.Changes[i].TS > rep.Changes[j].TS })
	sort.SliceStable(rep.Events, func(i, j int) bool { return rep.Events[i].TS > rep.Events[j].TS })
	rep.Sections = buildSections(&rep)
	return rep, nil
}

func titleFor(kind string) string {
	switch kind {
	case "daily", "health":
		return "Daily Health Summary"
	case "weekly":
		return "Weekly Health Summary"
	case "monthly":
		return "Monthly Health Summary"
	case "resource":
		return "Resource Utilization Report"
	case "storage":
		return "Storage Growth Report"
	case "container":
		return "Container Reliability Report"
	case "service":
		return "Service Availability Report"
	case "custom":
		return "Custom Date-Range Report"
	}
	return ""
}

func ts(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("2006-01-02 15:04:05")
}

// BuildIncident builds an incident report with full evidence and causes.
func BuildIncident(ctx context.Context, st *store.Store, id, hostID string) (Report, error) {
	inc, err := st.GetIncident(ctx, id)
	if err != nil {
		return Report{}, err
	}
	if hostID != "" && inc.HostID != hostID {
		return Report{}, store.ErrNotFound
	}
	now := time.Now().UTC().UnixMilli()
	rep := Report{Title: "Incident Report: " + inc.Title, Kind: "incident", GeneratedAt: now,
		From: inc.StartTS, To: now, Incident: &inc, Synthetic: inc.Synthetic}
	if inc.EndTS != nil {
		rep.To = *inc.EndTS
	}
	if h, err := st.GetHost(ctx, inc.HostID); err == nil {
		rep.Hosts = append(rep.Hosts, h)
	}
	rep.Summary = append(rep.Summary, fmt.Sprintf("Incident %s: %s", inc.ID, inc.Title))
	rep.Summary = append(rep.Summary, fmt.Sprintf("Severity: %s | Category: %s | Status: %s", inc.Severity, inc.Category, inc.Status))
	rep.Summary = append(rep.Summary, fmt.Sprintf("Start: %s", ts(inc.StartTS)))
	if inc.EndTS != nil {
		rep.Summary = append(rep.Summary, fmt.Sprintf("End: %s (duration %.0fs)", ts(*inc.EndTS), float64(*inc.EndTS-inc.StartTS)/1000))
	} else {
		rep.Summary = append(rep.Summary, "Ongoing (no end recorded)")
	}
	rep.Summary = append(rep.Summary, fmt.Sprintf("Confidence: %d%% — %s", inc.Confidence, inc.ConfidenceExpl))
	if inc.Description != "" {
		rep.Summary = append(rep.Summary, "Description: "+inc.Description)
	}
	if inc.HistoricalCount > 0 {
		rep.Summary = append(rep.Summary, fmt.Sprintf("Previous historical occurrences: %d", inc.HistoricalCount))
	}
	// Evidence and cause sections are rendered directly from the incident.
	rep.Sections = buildIncidentSections(&inc)
	return rep, nil
}

func buildSections(rep *Report) []Section {
	var secs []Section
	if len(rep.Incidents) > 0 {
		var lines []string
		for _, inc := range rep.Incidents {
			lines = append(lines, fmt.Sprintf("[%s] %s — %s (%s)", strings.ToUpper(inc.Severity), inc.Title, inc.Category, inc.Status))
		}
		secs = append(secs, Section{Title: "Incidents", Lines: lines})
	}
	if len(rep.Metrics) > 0 {
		var lines []string
		for _, m := range rep.Metrics {
			lines = append(lines, fmt.Sprintf("%s: avg %.2f, min %.2f, max %.2f (%d samples)", m.Metric, m.Avg, m.Min, m.Max, m.Points))
		}
		secs = append(secs, Section{Title: "Metrics", Lines: lines})
	}
	if len(rep.Storage) > 0 {
		var lines []string
		for _, s := range rep.Storage {
			lines = append(lines, fmt.Sprintf("%s %s: %.1f%% used (%d/%d bytes), growth %.2f bytes/day", s.HostID, s.Mount, s.UsedPct, s.UsedBytes, s.TotalBytes, s.GrowthBytesPerDay))
		}
		secs = append(secs, Section{Title: "Storage", Lines: lines})
	}
	if len(rep.Services) > 0 {
		var lines []string
		for _, s := range rep.Services {
			status := "UP"
			if !s.OK {
				status = "DOWN (" + s.LastError + ")"
			}
			lines = append(lines, fmt.Sprintf("%s (%s %s): %s, uptime24h %.1f%%, latency %.1fms", s.Name, s.Kind, s.Target, status, s.UptimePct, s.LatencyMs))
		}
		secs = append(secs, Section{Title: "Services", Lines: lines})
	}
	if len(rep.Containers) > 0 {
		var lines []string
		for _, c := range rep.Containers {
			lines = append(lines, fmt.Sprintf("%s [%s] image=%s state=%s health=%s restarts=%d exit=%d", c.Name, c.ContainerID, c.Image, c.State, c.Health, c.Restarts, c.ExitCode))
		}
		secs = append(secs, Section{Title: "Containers", Lines: lines})
	}
	if len(rep.Changes) > 0 {
		var lines []string
		for i, c := range rep.Changes {
			if i >= 20 {
				break
			}
			lines = append(lines, fmt.Sprintf("%s %s: %s", ts(c.TS), c.Kind, c.Summary))
		}
		secs = append(secs, Section{Title: "Recent Changes", Lines: lines})
	}
	if len(rep.Events) > 0 {
		var lines []string
		for i, e := range rep.Events {
			if i >= 20 {
				break
			}
			lines = append(lines, fmt.Sprintf("%s [%s] %s: %s", ts(e.TS), strings.ToUpper(e.Severity), e.Source, e.Title))
		}
		secs = append(secs, Section{Title: "Recent Events", Lines: lines})
	}
	return secs
}

func buildIncidentSections(inc *model.Incident) []Section {
	var secs []Section
	if inc.Description != "" {
		secs = append(secs, Section{Title: "Description", Lines: []string{inc.Description}})
	}
	if len(inc.Evidence) > 0 {
		var lines []string
		for _, ev := range inc.Evidence {
			rel := ev.Relation
			if rel == "" {
				rel = "confirmed"
			}
			obs := "inferred"
			if ev.Observed {
				obs = "observed"
			}
			lines = append(lines, fmt.Sprintf("%s — %s [%s, %s]: %s", ts(ev.TS), ev.Label, ev.Kind, obs+"/"+rel, ev.Detail))
		}
		secs = append(secs, Section{Title: "Evidence", Lines: lines})
	}
	if len(inc.Causes) > 0 {
		var lines []string
		for _, c := range inc.Causes {
			lines = append(lines, fmt.Sprintf("[%s, confidence %d%%] %s — %s", c.Relation, c.Confidence, c.Label, c.Explanation))
			for _, f := range c.Factors {
				lines = append(lines, "    factor: "+f)
			}
			if c.Feedback != "" {
				lines = append(lines, "    operator feedback: "+c.Feedback)
			}
		}
		secs = append(secs, Section{Title: "Suspected Contributing Factors", Lines: lines})
	}
	if len(inc.Steps) > 0 {
		secs = append(secs, Section{Title: "Recommended Troubleshooting Steps", Lines: inc.Steps})
	}
	if inc.AffectedContainers != nil || inc.AffectedServices != nil || inc.AffectedProcesses != nil {
		var lines []string
		if len(inc.AffectedContainers) > 0 {
			lines = append(lines, "Containers: "+strings.Join(inc.AffectedContainers, ", "))
		}
		if len(inc.AffectedServices) > 0 {
			lines = append(lines, "Services: "+strings.Join(inc.AffectedServices, ", "))
		}
		if len(inc.AffectedProcesses) > 0 {
			lines = append(lines, "Processes: "+strings.Join(inc.AffectedProcesses, ", "))
		}
		secs = append(secs, Section{Title: "Affected Resources", Lines: lines})
	}
	if inc.Notes != "" {
		secs = append(secs, Section{Title: "Operator Notes", Lines: []string{inc.Notes}})
	}
	if inc.ResolutionNotes != "" {
		secs = append(secs, Section{Title: "Resolution Notes", Lines: []string{inc.ResolutionNotes}})
	}
	return secs
}

// Render converts a report to json, html, csv or pdf.
func Render(rep Report, format string) ([]byte, string, error) {
	switch strings.ToLower(format) {
	case "", "json":
		b, err := json.MarshalIndent(rep, "", "  ")
		return b, "application/json", err
	case "html":
		return renderHTML(rep), "text/html; charset=utf-8", nil
	case "csv":
		b, err := renderCSV(rep)
		return b, "text/csv; charset=utf-8", err
	case "pdf":
		b, err := renderPDF(rep)
		return b, "application/pdf", err
	default:
		return nil, "", fmt.Errorf("unsupported report format %q", format)
	}
}

func renderHTML(rep Report) []byte {
	var b bytes.Buffer
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><title>` + html.EscapeString(rep.Title) + `</title><style>
body{font-family:system-ui,-apple-system,Segoe UI,Roboto,sans-serif;background:#090C10;color:#F3F4F6;margin:0;padding:32px;line-height:1.5}
h1{color:#FF6B21;margin:0 0 4px;font-size:26px}h2{font-size:16px;color:#FF983D;margin:28px 0 10px;border-bottom:1px solid #26303C;padding-bottom:6px}
.meta{color:#94A3B8;font-size:13px}ul{margin:0;padding-left:20px}li{margin:4px 0;font-size:14px}
pre{white-space:pre-wrap;background:#151C25;border:1px solid #26303C;padding:12px;border-radius:6px;font-family:ui-monospace,Menlo,monospace;font-size:13px}
.pill{display:inline-block;background:#151C25;border:1px solid #26303C;border-radius:4px;padding:2px 8px;margin-right:8px;font-size:12px;color:#94A3B8}
</style></head><body>`)
	b.WriteString("<h1>" + html.EscapeString(rep.Title) + "</h1>")
	b.WriteString(fmt.Sprintf(`<div class="meta"><span class="pill">%s</span> Generated %s UTC</div>`, html.EscapeString(rep.Kind), ts(rep.GeneratedAt)))
	b.WriteString("<h2>Summary</h2><ul>")
	for _, line := range rep.Summary {
		b.WriteString("<li>" + html.EscapeString(line) + "</li>")
	}
	b.WriteString("</ul>")
	for _, sec := range rep.Sections {
		b.WriteString("<h2>" + html.EscapeString(sec.Title) + "</h2><ul>")
		for _, line := range sec.Lines {
			b.WriteString("<li>" + html.EscapeString(line) + "</li>")
		}
		b.WriteString("</ul>")
	}
	b.WriteString(`<div class="meta" style="margin-top:32px">Generated by BlackBox. All values derive from recorded observations.</div></body></html>`)
	return b.Bytes()
}

func renderCSV(rep Report) ([]byte, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	_ = w.Write([]string{"section", "key", "value"})
	for i, line := range rep.Summary {
		_ = w.Write([]string{"summary", fmt.Sprintf("%d", i+1), line})
	}
	for _, m := range rep.Metrics {
		_ = w.Write([]string{"metric", m.Metric, fmt.Sprintf("avg=%.2f min=%.2f max=%.2f samples=%d", m.Avg, m.Min, m.Max, m.Points)})
	}
	for _, inc := range rep.Incidents {
		_ = w.Write([]string{"incident", inc.ID, inc.Title + " | " + inc.Severity + " | " + inc.Status + " | " + inc.Category})
	}
	for _, s := range rep.Storage {
		_ = w.Write([]string{"storage", s.HostID + ":" + s.Mount, fmt.Sprintf("%.1f%% used %d/%d growth_bytes_per_day=%.2f", s.UsedPct, s.UsedBytes, s.TotalBytes, s.GrowthBytesPerDay)})
	}
	for _, s := range rep.Services {
		_ = w.Write([]string{"service", s.Name, fmt.Sprintf("ok=%v uptime24h=%.1f%% latency_ms=%.1f %s", s.OK, s.UptimePct, s.LatencyMs, s.LastError)})
	}
	for _, c := range rep.Containers {
		_ = w.Write([]string{"container", c.Name, fmt.Sprintf("state=%s health=%s restarts=%d exit=%d image=%s", c.State, c.Health, c.Restarts, c.ExitCode, c.Image)})
	}
	for _, c := range rep.Changes {
		_ = w.Write([]string{"change", ts(c.TS), c.Kind + ": " + c.Summary})
	}
	for _, sec := range rep.Sections {
		for i, line := range sec.Lines {
			_ = w.Write([]string{"section:" + sec.Title, fmt.Sprintf("%d", i+1), line})
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

func renderPDF(rep Report) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.SetMargins(15, 15, 15)
	pdf.SetAutoPageBreak(true, 15)
	pdf.AddPage()
	pdf.SetFont("Helvetica", "B", 18)
	pdf.SetTextColor(255, 107, 33)
	pdf.CellFormat(0, 10, tr(rep.Title), "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9)
	pdf.SetTextColor(110, 120, 135)
	pdf.CellFormat(0, 5, tr(fmt.Sprintf("%s | Generated %s UTC | BlackBox", rep.Kind, ts(rep.GeneratedAt))), "", 1, "L", false, 0, "")
	pdf.Ln(4)
	pdf.SetTextColor(25, 30, 38)
	writePDFSection := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		pdf.SetFont("Helvetica", "B", 12)
		pdf.SetTextColor(200, 80, 20)
		pdf.CellFormat(0, 7, tr(title), "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 9)
		pdf.SetTextColor(25, 30, 38)
		for _, line := range lines {
			pdf.MultiCell(0, 4.8, tr("• "+line), "", "L", false)
		}
		pdf.Ln(2)
	}
	writePDFSection("Summary", rep.Summary)
	for _, sec := range rep.Sections {
		writePDFSection(sec.Title, sec.Lines)
	}
	pdf.SetFont("Helvetica", "I", 8)
	pdf.SetTextColor(110, 120, 135)
	pdf.Ln(2)
	pdf.MultiCell(0, 4, tr("All values in this report are derived from recorded observations. Correlation is not proof of causation."), "", "L", false)
	var b bytes.Buffer
	if err := pdf.Output(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Briefing is an optional morning summary derived from actual observations.
type Briefing struct {
	Greeting string   `json:"greeting"`
	Text     string   `json:"text"`
	Lines    []string `json:"lines"`
	GeneratedAt int64 `json:"generated_at"`
	From     int64    `json:"from"`
	To       int64    `json:"to"`
}

// BuildBriefing summarizes the previous 12 hours for the given hosts using
// recorded incidents, events and storage changes. Missing data is reported as
// unavailable rather than invented.
func BuildBriefing(ctx context.Context, st *store.Store, hostIDs []string, now int64) (Briefing, error) {
	if now == 0 {
		now = time.Now().UTC().UnixMilli()
	}
	from := now - 12*3600*1000
	incidents, err := st.ListIncidents(ctx, store.IncidentFilter{From: from, To: now, Limit: 100})
	if err != nil {
		return Briefing{}, err
	}
	hostSet := map[string]bool{}
	for _, id := range hostIDs {
		hostSet[id] = true
	}
	var relevant []model.Incident
	for _, inc := range incidents {
		if len(hostSet) == 0 || hostSet[inc.HostID] || true {
			relevant = append(relevant, inc)
		}
	}
	b := Briefing{GeneratedAt: now, From: from, To: now}
	b.Greeting = "Good morning."
	lines := []string{}
	if len(relevant) == 0 {
		lines = append(lines, "No incidents were recorded in the last 12 hours.")
	} else {
		lines = append(lines, fmt.Sprintf("Your server recorded %d incident(s) in the last 12 hours.", len(relevant)))
		for i, inc := range relevant {
			if i >= 5 {
				break
			}
			when := time.UnixMilli(inc.StartTS).UTC().Format("15:04")
			lines = append(lines, fmt.Sprintf("At %s UTC: %s (%s). %s", when, inc.Title, inc.Severity, inc.Description))
		}
	}
	// Overnight events (e.g., backup completion) from recorded events only.
	evs, _ := st.QueryEvents(ctx, "", from, now, 500)
	for _, ev := range evs {
		low := strings.ToLower(ev.Title + " " + ev.Summary)
		if strings.Contains(low, "backup") && (strings.Contains(low, "complete") || strings.Contains(low, "success")) {
			lines = append(lines, fmt.Sprintf("A backup event was recorded at %s UTC: %s.", time.UnixMilli(ev.TS).UTC().Format("15:04"), ev.Title))
			break
		}
	}
	// Storage change vs 12h ago for the first host.
	if len(hostIDs) > 0 {
		id := hostIDs[0]
		if h, err := st.GetHost(ctx, id); err == nil {
			fsNow, _ := st.QueryFilesystemsAt(ctx, id, now)
			fsOld, _ := st.QueryFilesystemsAt(ctx, id, from)
			var usedNow, usedOld int64
			for _, f := range fsNow {
				usedNow += f.UsedBytes
			}
			for _, f := range fsOld {
				usedOld += f.UsedBytes
			}
			if usedNow > 0 && usedOld > 0 {
				diff := usedNow - usedOld
				dir := "decreased"
				if diff > 0 {
					dir = "increased"
					lines = append(lines, fmt.Sprintf("Available storage on %s has %s by %.2f GB over the last 12 hours.", h.DisplayNameOr(), dir, float64(diff)/1e9))
				} else if diff < 0 {
					lines = append(lines, fmt.Sprintf("Available storage on %s has recovered by %.2f GB over the last 12 hours.", h.DisplayNameOr(), float64(-diff)/1e9))
				} else {
					lines = append(lines, fmt.Sprintf("Storage usage on %s was unchanged over the last 12 hours.", h.DisplayNameOr()))
				}
			}
		}
	}
	b.Lines = lines
	b.Text = b.Greeting + "\n\n" + strings.Join(lines, "\n")
	return b, nil
}
