package server

import (
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

// handleInvestigate summarizes everything significant recorded during a time
// interval using only stored observations. It is deterministic and does not
// infer causes beyond the recorded incident analysis.
func (s *Server) handleInvestigate(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	from, to := parseRange(r, 60*60*1000)
	if to-from > 90*24*3600*1000 {
		writeError(w, http.StatusUnprocessableEntity, "investigation window is limited to 90 days")
		return
	}
	host, err := s.st.GetHost(ctx, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	events, _ := s.st.QueryEvents(ctx, id, from, to, 500)
	changes, _ := s.st.QueryChanges(ctx, id, from, to, "", 500)
	gaps, _ := s.st.QueryGaps(ctx, id, from, to)
	cevents, _ := s.st.QueryContainerEvents(ctx, id, from, to, 500)
	incidents, _ := s.st.ListIncidents(ctx, store.IncidentFilter{HostID: id, From: from, To: to, Limit: 200})
	annotations, _ := s.st.ListAnnotations(ctx, id, from, to)

	type peak struct {
		Metric string  `json:"metric"`
		Avg    float64 `json:"avg"`
		Max    float64 `json:"max"`
		Min    float64 `json:"min"`
		Points int     `json:"points"`
	}
	var peaks []peak
	for _, m := range []string{"cpu_pct", "mem_used_pct", "swap_used_pct", "disk_used_pct", "disk_latency_ms", "net_rx_bps", "temp_c", "proc_count"} {
		ser, err := s.st.QuerySeries(ctx, id, m, "", from, to, 0)
		if err != nil || len(ser.Points) == 0 {
			continue
		}
		p := peak{Metric: m, Points: len(ser.Points)}
		sum := 0.0
		var cnt int64
		first := true
		for _, pt := range ser.Points {
			sum += pt.Avg * float64(pt.Count)
			cnt += pt.Count
			if first || pt.Max > p.Max {
				p.Max = pt.Max
			}
			if first || pt.Min < p.Min {
				p.Min = pt.Min
			}
			first = false
		}
		if cnt > 0 {
			p.Avg = sum / float64(cnt)
		}
		peaks = append(peaks, p)
	}
	// Top resource consumers in the range: gather processes from snapshot at
	// the midpoint/end? Use the latest process snapshot at or before "to".
	procs, procTS, _ := s.st.QueryProcessesAt(ctx, id, to, "cpu", 5)
	containers, _ := s.st.QueryContainersAt(ctx, id, to, 10*60*1000)

	summary := []string{
		fmt.Sprintf("Interval %s → %s UTC on %s.", time.UnixMilli(from).UTC().Format("2006-01-02 15:04:05"), time.UnixMilli(to).UTC().Format("2006-01-02 15:04:05"), host.DisplayNameOr()),
		fmt.Sprintf("Recorded %d incident(s), %d event(s), %d change(s), %d container lifecycle event(s), %d recording gap(s).", len(incidents), len(events), len(changes), len(cevents), len(gaps)),
	}
	for _, inc := range incidents {
		state := inc.Status
		if inc.EndTS != nil {
			state = fmt.Sprintf("%s, %.0fs", inc.Status, float64(*inc.EndTS-inc.StartTS)/1000)
		}
		line := fmt.Sprintf("Incident [%s] %s (%s, confidence %d%%).", inc.Severity, inc.Title, state, inc.Confidence)
		if len(inc.Causes) > 0 {
			line += " Leading factor: " + inc.Causes[0].Label + " (" + inc.Causes[0].Relation + ")."
		}
		summary = append(summary, line)
	}
	for _, p := range peaks {
		switch p.Metric {
		case "cpu_pct":
			summary = append(summary, fmt.Sprintf("CPU averaged %.1f%%, peaking at %.1f%%.", p.Avg, p.Max))
		case "mem_used_pct":
			summary = append(summary, fmt.Sprintf("Memory utilization averaged %.1f%%, peaking at %.1f%%.", p.Avg, p.Max))
		case "disk_used_pct":
			summary = append(summary, fmt.Sprintf("Disk usage averaged %.1f%%, peaking at %.1f%%.", p.Avg, p.Max))
		case "temp_c":
			summary = append(summary, fmt.Sprintf("Hardware temperature peaked at %.1f°C.", p.Max))
		}
	}
	for _, g := range gaps {
		summary = append(summary, fmt.Sprintf("Recording gap from %s to %s (%s).", time.UnixMilli(g.StartTS).UTC().Format("15:04:05"), time.UnixMilli(g.EndTS).UTC().Format("15:04:05"), g.Reason))
	}
	if len(events) > 0 {
		sort.SliceStable(events, func(i, j int) bool { return events[i].TS < events[j].TS })
		shown := 0
		for _, ev := range events {
			if model.SeverityRank[ev.Severity] < model.SeverityRank["notice"] && shown > 0 {
				continue
			}
			if shown >= 6 {
				break
			}
			summary = append(summary, fmt.Sprintf("%s — %s", time.UnixMilli(ev.TS).UTC().Format("15:04:05"), ev.Title))
			shown++
		}
	}
	for _, c := range changes {
		if len(changes) > 6 {
			break
		}
		summary = append(summary, fmt.Sprintf("%s — Change: %s", time.UnixMilli(c.TS).UTC().Format("15:04:05"), c.Summary))
	}
	if len(procs) > 0 {
		top := procs[0]
		summary = append(summary, fmt.Sprintf("Top CPU consumer in the nearest process snapshot (%s UTC): %s (PID %d) at %.1f%% CPU.", time.UnixMilli(procTS).UTC().Format("15:04:05"), top.Name, top.PID, top.CPUPct))
	}
	if len(containers) > 0 {
		unhealthy := 0
		for _, c := range containers {
			if c.Health == "unhealthy" {
				unhealthy++
			}
		}
		summary = append(summary, fmt.Sprintf("At interval end, %d container(s) observed; %d unhealthy.", len(containers), unhealthy))
	}
	if len(annotations) > 0 {
		for _, a := range annotations {
			summary = append(summary, fmt.Sprintf("Annotation at %s: %s", time.UnixMilli(a.TS).UTC().Format("15:04:05"), a.Label))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host_id": id, "host_name": host.DisplayNameOr(), "from": from, "to": to,
		"summary": summary, "incidents": incidents, "events": events, "changes": changes,
		"gaps": gaps, "container_events": cevents, "peaks": peaks, "processes": procs,
		"process_snapshot_ts": procTS, "containers": containers, "annotations": annotations,
		"note": "Summary derived only from recorded observations in the interval. Incidents were produced by deterministic rules; correlation is not proof of causation.",
	})
}
