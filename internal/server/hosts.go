package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

func (s *Server) handleListHosts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	hosts, err := s.st.ListHosts(ctx)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	hosts = s.accessibleHosts(ctx, u, hosts)
	if hosts == nil {
		hosts = []model.Host{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hosts": hosts})
}

func (s *Server) handleGetHost(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	h, err := s.st.GetHost(ctx, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	latest, _ := s.st.QueryLatestSample(ctx, id)
	writeJSON(w, http.StatusOK, map[string]any{"host": h, "latest_sample": latest})
}

func (s *Server) handleUpdateHost(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	var req struct {
		DisplayName *string  `json:"display_name"`
		Description *string  `json:"description"`
		GroupName   *string  `json:"group_name"`
		Location    *string  `json:"location"`
		Tags        []string `json:"tags"`
		SharingPaused *bool  `json:"sharing_paused"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	h, err := s.st.UpdateHostMetadata(ctx, id, func(h *model.Host) {
		if req.DisplayName != nil {
			h.DisplayName = strings.TrimSpace(*req.DisplayName)
		}
		if req.Description != nil {
			h.Description = strings.TrimSpace(*req.Description)
		}
		if req.GroupName != nil {
			h.GroupName = strings.TrimSpace(*req.GroupName)
		}
		if req.Location != nil {
			h.Location = strings.TrimSpace(*req.Location)
		}
		if req.Tags != nil {
			h.Tags = req.Tags
		}
		if req.SharingPaused != nil {
			h.SharingPaused = *req.SharingPaused
		}
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "host_updated", id, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"host": h})
}

// resolveAt determines the timestamp for historical snapshot queries.
func resolveAt(r *http.Request, defaultTS int64) int64 {
	if v := parseQueryInt64(r, "at", 0); v > 0 {
		return v
	}
	if v := parseQueryInt64(r, "ts", 0); v > 0 {
		return v
	}
	return defaultTS
}

type hostOverviewResponse struct {
	Host            model.Host               `json:"host"`
	At              int64                    `json:"at"`
	Live            bool                     `json:"live"`
	Sample          *model.HostSample        `json:"sample"`
	HasData         bool                     `json:"has_data"`
	SampleAgeMS     int64                    `json:"sample_age_ms"`
	Processes       []model.ProcessSample    `json:"processes"`
	ProcessSnapshot int64                    `json:"process_snapshot_ts"`
	Containers      containerSummary         `json:"containers"`
	Services        serviceSummary           `json:"services"`
	Incidents       []model.Incident         `json:"incidents"`
	RecentChanges   []model.Change           `json:"recent_changes"`
	Activity        []model.Event            `json:"activity"`
	Filesystems     []model.FSSample         `json:"filesystems"`
	Networks        []model.NetSample        `json:"networks"`
	Gaps            []model.Gap              `json:"gaps"`
	Storage         store.StorageUsage       `json:"storage_usage"`
	RetentionDays   map[string]int           `json:"retention_days"`
}

type containerSummary struct {
	Total     int                       `json:"total"`
	Running   int                       `json:"running"`
	Stopped   int                       `json:"stopped"`
	Unhealthy int                       `json:"unhealthy"`
	Items     []model.ContainerSnapshot `json:"items"`
}

type serviceSummary struct {
	Total   int                  `json:"total"`
	Up      int                  `json:"up"`
	Down    int                  `json:"down"`
	Unknown int                  `json:"unknown"`
	Items   []store.ServiceState `json:"items"`
}

func summarizeContainers(items []model.ContainerSnapshot) containerSummary {
	out := containerSummary{Items: items}
	out.Total = len(items)
	for _, c := range items {
		if c.State == "running" {
			out.Running++
		} else {
			out.Stopped++
		}
		if c.Health == "unhealthy" {
			out.Unhealthy++
		}
	}
	return out
}

func summarizeServices(items []store.ServiceState) serviceSummary {
	out := serviceSummary{Items: items}
	out.Total = len(items)
	for _, s := range items {
		if !s.HasResult {
			out.Unknown++
		} else if s.OK {
			out.Up++
		} else {
			out.Down++
		}
	}
	return out
}

func (s *Server) handleHostOverview(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	h, err := s.st.GetHost(ctx, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	now := time.Now().UTC().UnixMilli()
	atParam := parseQueryInt64(r, "at", 0)
	live := atParam == 0
	at := now
	if atParam > 0 {
		at = atParam
	}
	var sample *model.HostSample
	if live {
		sample, _ = s.st.QueryLatestSample(ctx, id)
		if sample != nil {
			at = sample.TS
		}
	} else {
		sample, _ = s.st.QuerySampleAt(ctx, id, at)
	}
	resp := hostOverviewResponse{Host: h, At: at, Live: live, Sample: sample}
	if sample != nil {
		resp.HasData = true
		resp.SampleAgeMS = now - sample.TS
		if resp.SampleAgeMS < 0 {
			resp.SampleAgeMS = 0
		}
	}
	procs, snapTS, _ := s.st.QueryProcessesAt(ctx, id, at, "cpu", 12)
	resp.Processes = procs
	resp.ProcessSnapshot = snapTS
	containers, _ := s.st.QueryContainersAt(ctx, id, at, 10*60*1000)
	resp.Containers = summarizeContainers(containers)
	svc, _ := s.st.LatestServiceStates(ctx, id, at)
	resp.Services = summarizeServices(svc)
	resp.Incidents, _ = s.st.ActiveIncidentsAt(ctx, []string{id}, at)
	resp.RecentChanges, _ = s.st.QueryChanges(ctx, id, at-7*24*3600*1000, at, "", 8)
	resp.Activity, _ = s.st.QueryEvents(ctx, id, at-24*3600*1000, at, 15)
	resp.Filesystems, _ = s.st.QueryFilesystemsAt(ctx, id, at)
	resp.Networks, _ = s.st.QueryNetworksAt(ctx, id, at)
	resp.Gaps, _ = s.st.QueryGaps(ctx, id, at-24*3600*1000, at)
	rd, _ := s.retentionConfig(ctx)
	ceiling := int64(0)
	if rd.StorageCeilingGB > 0 {
		ceiling = int64(rd.StorageCeilingGB * 1e9)
	}
	su, _ := s.st.StorageUsage(ctx, ceiling)
	su.RetentionDays = map[string]int{"raw": rd.RawDays, "1m": rd.OneMinDays, "15m": rd.FifteenMinDays, "1h": rd.HourlyDays, "logs": rd.LogsDays, "processes": rd.ProcessesDays, "incidents": rd.IncidentsDays}
	resp.Storage = su
	resp.RetentionDays = su.RetentionDays
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleHostSnapshot(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	now := time.Now().UTC().UnixMilli()
	ts := resolveAt(r, now)
	var sample *model.HostSample
	var err error
	if ts >= now-5000 {
		sample, err = s.st.QueryLatestSample(ctx, id)
	} else {
		sample, err = s.st.QuerySampleAt(ctx, id, ts)
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	procs, procTS, _ := s.st.QueryProcessesAt(ctx, id, ts, "rss", 20)
	containers, _ := s.st.QueryContainersAt(ctx, id, ts, 10*60*1000)
	services, _ := s.st.LatestServiceStates(ctx, id, ts)
	incidents, _ := s.st.ActiveIncidentsAt(ctx, []string{id}, ts)
	events, _ := s.st.QueryEvents(ctx, id, ts-10*60*1000, ts+60*1000, 30)
	changes, _ := s.st.QueryChanges(ctx, id, ts-60*60*1000, ts+60*1000, "", 20)
	logs, _ := s.st.QueryLogs(ctx, store.LogQuery{HostID: id, From: ts - 60*1000, To: ts + 60*1000, Limit: 100, Ascending: true})
	gaps, _ := s.st.QueryGaps(ctx, id, ts-10*60*1000, ts+10*60*1000)
	filesystems, _ := s.st.QueryFilesystemsAt(ctx, id, ts)
	networks, _ := s.st.QueryNetworksAt(ctx, id, ts)
	writeJSON(w, http.StatusOK, map[string]any{
		"host_id": id, "ts": ts, "sample": sample, "has_data": sample != nil,
		"process_snapshot_ts": procTS, "processes": procs, "containers": containers,
		"services": services, "incidents": incidents, "events": events, "changes": changes,
		"logs": logs, "gaps": gaps, "filesystems": filesystems, "networks": networks,
	})
}

func (s *Server) handleHostSeries(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	metrics := strings.Split(r.URL.Query().Get("metric"), ",")
	entity := r.URL.Query().Get("entity")
	from, to := parseRange(r, 3600*1000)
	res := parseQueryInt64(r, "res", 0)
	var out []store.SeriesResult
	for _, m := range metrics {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		sr, err := s.st.QuerySeries(ctx, id, m, entity, from, to, res)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		out = append(out, sr)
	}
	if len(out) == 1 && !strings.Contains(r.URL.Query().Get("metric"), ",") {
		writeJSON(w, http.StatusOK, out[0])
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"series": out})
}

type timelineTrack struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Unit   string `json:"unit"`
	Metric string `json:"metric,omitempty"`
	Entity string `json:"entity,omitempty"`
	Color  string `json:"color"`
	Max    float64 `json:"max,omitempty"`
	Kind   string `json:"kind"` // metric, markers
}

var timelineTracks = []timelineTrack{
	{ID: "cpu", Label: "CPU", Unit: "%", Metric: "cpu_pct", Color: "#FF6B21", Max: 100, Kind: "metric"},
	{ID: "memory", Label: "Memory", Unit: "%", Metric: "mem_used_pct", Color: "#60A5FA", Max: 100, Kind: "metric"},
	{ID: "swap", Label: "Swap", Unit: "%", Metric: "swap_used_pct", Color: "#A78BFA", Max: 100, Kind: "metric"},
	{ID: "storage", Label: "Storage", Unit: "%", Metric: "disk_used_pct", Color: "#FBBF24", Max: 100, Kind: "metric"},
	{ID: "disk_io", Label: "Disk I/O", Unit: "B/s", Metric: "disk_write_bps", Color: "#FF983D", Kind: "metric"},
	{ID: "network", Label: "Network", Unit: "B/s", Metric: "net_rx_bps", Color: "#36D399", Kind: "metric"},
	{ID: "processes", Label: "Processes", Unit: "count", Metric: "proc_count", Color: "#94A3B8", Kind: "metric"},
	{ID: "containers", Label: "Containers", Unit: "", Color: "#36D399", Kind: "markers"},
	{ID: "services", Label: "Services", Unit: "", Color: "#60A5FA", Kind: "markers"},
	{ID: "events", Label: "System events", Unit: "", Color: "#FBBF24", Kind: "markers"},
	{ID: "changes", Label: "Changes", Unit: "", Color: "#A78BFA", Kind: "markers"},
	{ID: "logs", Label: "Logs", Unit: "entries", Metric: "log_rate", Color: "#94A3B8", Kind: "metric"},
	{ID: "incidents", Label: "Incidents", Unit: "", Color: "#F05252", Kind: "markers"},
	{ID: "annotations", Label: "Annotations", Unit: "", Color: "#FF983D", Kind: "markers"},
	{ID: "recorder", Label: "Recorder availability", Unit: "", Color: "#F05252", Kind: "markers"},
}

func (s *Server) handleHostTimeline(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	from, to := parseRange(r, 3600*1000)
	events, _ := s.st.QueryEvents(ctx, id, from, to, 1000)
	changes, _ := s.st.QueryChanges(ctx, id, from, to, "", 1000)
	gaps, _ := s.st.QueryGaps(ctx, id, from, to)
	cevents, _ := s.st.QueryContainerEvents(ctx, id, from, to, 1000)
	incidents, _ := s.st.ListIncidents(ctx, store.IncidentFilter{HostID: id, From: from, To: to, Limit: 500})
	annotations, _ := s.st.ListAnnotations(ctx, id, from, to)
	checks, _ := s.st.ListServiceChecks(ctx, id)
	svcResults := []model.ServiceCheckResult{}
	for _, c := range checks {
		if res, err := s.st.QueryServiceResults(ctx, c.ID, from, to, 500); err == nil {
			svcResults = append(svcResults, res...)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host_id": id, "from": from, "to": to, "tracks": timelineTracks,
		"events": events, "changes": changes, "gaps": gaps, "container_events": cevents,
		"incidents": incidents, "annotations": annotations,
		"service_checks": checks, "service_results": svcResults,
		"resolution": map[string]any{"raw_ms": 5000, "rollup_60s_ms": 60000, "rollup_900s_ms": 900000, "rollup_3600s_ms": 3600000},
	})
}

func (s *Server) handleHostProcesses(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	ts := resolveAt(r, time.Now().UTC().UnixMilli())
	sortBy := r.URL.Query().Get("sort")
	limit := parseQueryInt(r, "limit", 50)
	procs, snapTS, err := s.st.QueryProcessesAt(ctx, id, ts, sortBy, limit)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"host_id": id, "ts": ts, "snapshot_ts": snapTS, "processes": procs,
		"note": "Process snapshots are recorded at 15s intervals; values reflect the nearest snapshot at or before the selected time."})
}

func (s *Server) handleHostContainers(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	ts := resolveAt(r, time.Now().UTC().UnixMilli())
	from, to := parseRange(r, 24*3600*1000)
	items, err := s.st.QueryContainersAt(ctx, id, ts, 10*60*1000)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	events, _ := s.st.QueryContainerEvents(ctx, id, from, to, 500)
	// Historical containers that had events in range but are no longer present.
	known := map[string]bool{}
	for _, c := range items {
		known[c.ContainerID] = true
	}
	historical := []string{}
	for _, e := range events {
		if e.ContainerID != "" && !known[e.ContainerID] {
			known[e.ContainerID] = true
			historical = append(historical, e.ContainerID)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"host_id": id, "ts": ts, "containers": items,
		"events": events, "historical_container_ids": historical, "lookback_ms": 600000})
}

func (s *Server) handleContainerDetail(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	cid := chiURLParam(r, "cid")
	ctx := r.Context()
	from, to := parseRange(r, 24*3600*1000)
	snaps, events, err := s.st.QueryContainerHistory(ctx, id, cid, from, to)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	logs, _ := s.st.QueryContainerLogs(ctx, id, cid, from, to, 200)
	incs, _ := s.st.ListIncidents(ctx, store.IncidentFilter{HostID: id, From: from, To: to, Limit: 200})
	var related []model.Incident
	name := ""
	if len(snaps) > 0 {
		name = snaps[len(snaps)-1].Name
	}
	for _, inc := range incs {
		for _, c := range inc.AffectedContainers {
			if c == cid || (name != "" && c == name) {
				related = append(related, inc)
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"host_id": id, "container_id": cid, "name": name,
		"from": from, "to": to, "snapshots": snaps, "events": events, "logs": logs, "incidents": related})
}

func (s *Server) handleHostStorage(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	now := time.Now().UTC().UnixMilli()
	ts := resolveAt(r, now)
	from, to := parseRange(r, 24*3600*1000)
	mounts, _ := s.st.QueryFilesystemsAt(ctx, id, ts)
	dirs, _ := s.st.QueryDirectoryUsage(ctx, id, "", from, to, 500)
	// Directory latest per path and history summary.
	latestDirs := map[string]model.DirectoryUsage{}
	for _, d := range dirs {
		if prev, ok := latestDirs[d.Path]; !ok || d.TS > prev.TS {
			latestDirs[d.Path] = d
		}
	}
	// Projections from up to 7 days of hourly-ish fs data.
	projFrom := now - 7*24*3600*1000
	if projFrom < from {
		projFrom = from
	}
	type proj struct {
		Mount          string   `json:"mount"`
		ProjectedDays  *float64 `json:"projected_days,omitempty"`
		GrowthPerDay   float64  `json:"growth_bytes_per_day"`
		Note           string   `json:"note"`
	}
	projections := []proj{}
	for _, m := range mounts {
		p := proj{Mount: m.Mount, Note: "insufficient historical data for projection"}
		ser, err := s.st.QuerySeries(ctx, id, "fs_used_bytes", m.Mount, projFrom, to, 0)
		if err == nil && len(ser.Points) >= 4 {
			first, last := ser.Points[0], ser.Points[len(ser.Points)-1]
			spanH := float64(last.TS-first.TS) / 3600000.0
			if spanH >= 1 {
				growthPerDay := (last.Avg - first.Avg) / spanH * 24
				p.GrowthPerDay = growthPerDay
				if growthPerDay > 0 && m.FreeBytes > 0 {
					days := float64(m.FreeBytes) / growthPerDay
					p.ProjectedDays = &days
					p.Note = "linear projection from recorded filesystem history; actual usage can change non-linearly"
				} else {
					p.Note = "no positive growth trend detected"
				}
			}
		}
		projections = append(projections, p)
	}
	writeJSON(w, http.StatusOK, map[string]any{"host_id": id, "ts": ts, "filesystems": mounts,
		"directory_usage": dirs, "latest_directories": latestDirs, "projections": projections, "from": from, "to": to})
}

func (s *Server) handleHostNetwork(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	ts := resolveAt(r, time.Now().UTC().UnixMilli())
	from, to := parseRange(r, 3600*1000)
	items, _ := s.st.QueryNetworksAt(ctx, id, ts)
	series, _ := s.st.QuerySeries(ctx, id, "net_rx_bps", "", from, to, 0)
	seriesTx, _ := s.st.QuerySeries(ctx, id, "net_tx_bps", "", from, to, 0)
	writeJSON(w, http.StatusOK, map[string]any{"host_id": id, "ts": ts, "interfaces": items, "rx": series, "tx": seriesTx})
}

func (s *Server) handleHostServices(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	ctx := r.Context()
	now := time.Now().UTC().UnixMilli()
	ts := resolveAt(r, now)
	states, _ := s.st.LatestServiceStates(ctx, id, ts)
	writeJSON(w, http.StatusOK, map[string]any{"host_id": id, "ts": ts, "services": states})
}

func (s *Server) handleHostEvents(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	from, to := parseRange(r, 24*3600*1000)
	events, err := s.st.QueryEvents(r.Context(), id, from, to, parseQueryInt(r, "limit", 200))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events, "from": from, "to": to})
}

func (s *Server) handleHostChanges(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	from, to := parseRange(r, 7*24*3600*1000)
	items, err := s.st.QueryChanges(r.Context(), id, from, to, r.URL.Query().Get("kind"), parseQueryInt(r, "limit", 300))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"changes": items, "from": from, "to": to})
}

func (s *Server) handleHostGaps(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	from, to := parseRange(r, 24*3600*1000)
	gaps, err := s.st.QueryGaps(r.Context(), id, from, to)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"gaps": gaps, "from": from, "to": to})
}

func (s *Server) handleHostLogs(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	s.serveLogs(w, r, id)
}

func (s *Server) serveLogs(w http.ResponseWriter, r *http.Request, hostID string) {
	q := r.URL.Query()
	from, to := parseRange(r, 24*3600*1000)
	lq := store.LogQuery{
		HostID: hostID, From: parseQueryInt64(r, "from", from), To: parseQueryInt64(r, "to", to),
		Query: strings.TrimSpace(q.Get("q")), Severity: q.Get("severity"), Source: q.Get("source"),
		ContainerID: q.Get("container"), Limit: parseQueryInt(r, "limit", 200),
		BeforeID: parseQueryInt64(r, "before_id", 0), AfterID: parseQueryInt64(r, "after_id", 0),
		Ascending: q.Get("order") == "asc",
	}
	logs, err := s.st.QueryLogs(r.Context(), lq)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs, "count": len(logs), "from": lq.From, "to": lq.To,
		"note": "Sensitive values are redacted before storage."})
}

func (s *Server) handleListAnnotations(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	from, to := parseRange(r, 30*24*3600*1000)
	list, err := s.st.ListAnnotations(r.Context(), id, from, to)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"annotations": list})
}

func (s *Server) handleCreateAnnotation(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	var req struct {
		TS    int64  `json:"ts"`
		Label string `json:"label"`
		Note  string `json:"note"`
		Kind  string `json:"kind"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.TS <= 0 || strings.TrimSpace(req.Label) == "" {
		writeError(w, http.StatusUnprocessableEntity, "ts and label required")
		return
	}
	if req.Kind != "bookmark" && req.Kind != "annotation" {
		req.Kind = "annotation"
	}
	u := userFrom(r.Context())
	a := model.Annotation{HostID: id, TS: req.TS, Label: strings.TrimSpace(req.Label), Note: req.Note, Kind: req.Kind, CreatedBy: u.Username}
	if err := s.st.CreateAnnotation(r.Context(), &a); err != nil {
		writeStoreError(w, err)
		return
	}
	_ = s.st.AddAudit(r.Context(), u.Username, "annotation_created", id, a.Label, s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"annotation": a})
}

func (s *Server) handleDeleteAnnotation(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, id) {
		return
	}
	aid := parseQueryInt64(r, "aid", 0)
	if aid == 0 {
		var err error
		aid, err = parseInt64Param(chiURLParam(r, "aid"))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid annotation id")
			return
		}
	}
	if err := s.st.DeleteAnnotation(r.Context(), aid, id); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func parseInt64Param(s string) (int64, error) {
	var n int64
	if s == "" {
		return 0, errors.New("empty")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int64(s[i]-'0')
	}
	return n, nil
}

// handleLogs is the global log explorer with host scoping.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ctx := r.Context()
	hostID := r.URL.Query().Get("host")
	if hostID != "" {
		if !s.requireHostAccess(w, r, hostID) {
			return
		}
		s.serveLogs(w, r, hostID)
		return
	}
	if u.Role != "admin" {
		// Restrict to first accessible host or aggregate across accessible hosts.
		ids := s.effectiveHostIDs(ctx, u)
		if len(ids) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{"logs": []model.LogEntry{}, "count": 0})
			return
		}
		// For simplicity query each accessible host and merge.
		from, to := parseRange(r, 24*3600*1000)
		var merged []model.LogEntry
		for _, id := range ids {
			lq := store.LogQuery{HostID: id, From: from, To: to, Query: strings.TrimSpace(r.URL.Query().Get("q")),
				Severity: r.URL.Query().Get("severity"), Source: r.URL.Query().Get("source"),
				ContainerID: r.URL.Query().Get("container"), Limit: parseQueryInt(r, "limit", 200), Ascending: r.URL.Query().Get("order") == "asc"}
			if logs, err := s.st.QueryLogs(ctx, lq); err == nil {
				merged = append(merged, logs...)
			}
		}
		sort.SliceStable(merged, func(i, j int) bool { return merged[i].TS < merged[j].TS })
		if r.URL.Query().Get("order") != "asc" {
			for i, j := 0, len(merged)-1; i < j; i, j = i+1, j-1 {
				merged[i], merged[j] = merged[j], merged[i]
			}
		}
		if len(merged) > parseQueryInt(r, "limit", 200) {
			merged = merged[:parseQueryInt(r, "limit", 200)]
		}
		writeJSON(w, http.StatusOK, map[string]any{"logs": merged, "count": len(merged)})
		return
	}
	s.serveLogs(w, r, "")
}

func (s *Server) handleLogContext(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	hostID := r.URL.Query().Get("host")
	if hostID == "" {
		hostID = s.st.LocalHostID(r.Context())
	}
	if !s.requireHostAccess(w, r, hostID) {
		return
	}
	id := parseQueryInt64(r, "id", 0)
	if id <= 0 {
		writeError(w, http.StatusBadRequest, "id required")
		return
	}
	entries, err := s.st.QueryLogContext(r.Context(), hostID, id, parseQueryInt(r, "before", 20), parseQueryInt(r, "after", 20))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	_ = u
	writeJSON(w, http.StatusOK, map[string]any{"logs": entries})
}

func (s *Server) handleChanges(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ctx := r.Context()
	hostID := r.URL.Query().Get("host")
	from, to := parseRange(r, 7*24*3600*1000)
	if hostID != "" {
		if !s.requireHostAccess(w, r, hostID) {
			return
		}
		items, err := s.st.QueryChanges(ctx, hostID, from, to, r.URL.Query().Get("kind"), parseQueryInt(r, "limit", 300))
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"changes": items})
		return
	}
	hosts, _ := s.st.ListHosts(ctx)
	hosts = s.accessibleHosts(ctx, u, hosts)
	var all []model.Change
	for _, h := range hosts {
		items, _ := s.st.QueryChanges(ctx, h.ID, from, to, r.URL.Query().Get("kind"), 300)
		for i := range items {
			items[i].HostID = h.ID
		}
		all = append(all, items...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].TS > all[j].TS })
	if len(all) > 500 {
		all = all[:500]
	}
	writeJSON(w, http.StatusOK, map[string]any{"changes": all})
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ctx := r.Context()
	hostID := r.URL.Query().Get("host")
	from, to := parseRange(r, 24*3600*1000)
	limit := parseQueryInt(r, "limit", 200)
	if hostID != "" {
		if !s.requireHostAccess(w, r, hostID) {
			return
		}
		events, err := s.st.QueryEvents(ctx, hostID, from, to, limit)
		if err != nil {
			writeStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"events": events})
		return
	}
	hosts, _ := s.st.ListHosts(ctx)
	hosts = s.accessibleHosts(ctx, u, hosts)
	var all []model.Event
	for _, h := range hosts {
		evs, _ := s.st.QueryEvents(ctx, h.ID, from, to, limit)
		all = append(all, evs...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].TS > all[j].TS })
	if len(all) > limit {
		all = all[:limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": all})
}

// small helper for rounding projections.
func round1(v float64) float64 { return math.Round(v*10) / 10 }

var _ = context.Background
var _ = round1
