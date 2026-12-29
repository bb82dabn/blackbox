package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/report"
	"github.com/bb82dabn/blackbox/internal/store"
)

func (s *Server) visibleIncidents(w http.ResponseWriter, r *http.Request, f store.IncidentFilter) ([]model.Incident, bool) {
	u := userFrom(r.Context())
	ctx := r.Context()
	if f.HostID != "" {
		if !s.canAccessHost(ctx, u, f.HostID) {
			writeError(w, http.StatusNotFound, "host not found")
			return nil, false
		}
		items, err := s.st.ListIncidents(ctx, f)
		if err != nil {
			writeStoreError(w, err)
			return nil, false
		}
		return items, true
	}
	items, err := s.st.ListIncidents(ctx, f)
	if err != nil {
		writeStoreError(w, err)
		return nil, false
	}
	if u.Role == "admin" {
		return items, true
	}
	var out []model.Incident
	for _, inc := range items {
		if s.canAccessHost(ctx, u, inc.HostID) {
			out = append(out, inc)
		}
	}
	return out, true
}

func (s *Server) handleListIncidents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.IncidentFilter{
		HostID: q.Get("host"), Status: q.Get("status"), Severity: q.Get("severity"),
		Limit: parseQueryInt(r, "limit", 100),
	}
	if v := parseQueryInt64(r, "from", 0); v > 0 {
		f.From = v
	}
	if v := parseQueryInt64(r, "to", 0); v > 0 {
		f.To = v
	}
	items, ok := s.visibleIncidents(w, r, f)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incidents": items})
}

func (s *Server) handleGetIncident(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	u := userFrom(r.Context())
	inc, err := s.st.GetIncident(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !s.canAccessHost(r.Context(), u, inc.HostID) {
		writeError(w, http.StatusNotFound, "incident not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"incident": inc})
}

func (s *Server) handleUpdateIncident(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	ctx := r.Context()
	u := userFrom(ctx)
	if _, err := s.st.GetIncident(ctx, id); err != nil {
		writeStoreError(w, err)
		return
	}
	inc, err := s.st.GetIncident(ctx, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !s.canAccessHost(ctx, u, inc.HostID) {
		writeError(w, http.StatusNotFound, "incident not found")
		return
	}
	var req struct {
		Acknowledged    *bool   `json:"acknowledged"`
		Archived        *bool   `json:"archived"`
		Status          *string `json:"status"`
		Notes           *string `json:"notes"`
		ResolutionNotes *string `json:"resolution_notes"`
		CauseLabel      string  `json:"cause_label"`
		CauseFeedback   string  `json:"cause_feedback"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.CauseLabel != "" {
		if req.CauseFeedback != "" && req.CauseFeedback != "confirmed" && req.CauseFeedback != "rejected" {
			writeError(w, http.StatusUnprocessableEntity, "cause_feedback must be confirmed, rejected or empty")
			return
		}
	}
	updated, err := s.st.UpdateIncidentWorkflow(ctx, id, store.IncidentWorkflowUpdate{
		Status: req.Status, Notes: req.Notes, ResolutionNotes: req.ResolutionNotes,
		Ack: req.Acknowledged, Archived: req.Archived, Actor: u.Username,
		CauseLabel: req.CauseLabel, CauseFeedback: req.CauseFeedback,
	})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	_ = s.st.AddAudit(ctx, u.Username, "incident_updated", id, "status="+updated.Status, s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"incident": updated})
}

func (s *Server) handleIncidentReport(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	ctx := r.Context()
	u := userFrom(ctx)
	inc, err := s.st.GetIncident(ctx, id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !s.canAccessHost(ctx, u, inc.HostID) {
		writeError(w, http.StatusNotFound, "incident not found")
		return
	}
	rep, err := report.BuildIncident(ctx, s.st, id, "")
	if err != nil {
		writeStoreError(w, err)
		return
	}
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		format = "json"
	}
	data, ctype, err := report.Render(rep, format)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.st.AddAudit(ctx, u.Username, "incident_report_exported", id, "format="+format, s.clientIP(r))
	filename := fmt.Sprintf("blackbox-incident-%s.%s", id, format)
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleReports(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ctx := r.Context()
	hostID := r.URL.Query().Get("host")
	kind := r.URL.Query().Get("kind")
	from, to := parseRange(r, 24*3600*1000)
	var hostIDs []string
	if hostID != "" {
		if !s.requireHostAccess(w, r, hostID) {
			return
		}
		hostIDs = []string{hostID}
	} else {
		hosts, _ := s.st.ListHosts(ctx)
		hosts = s.accessibleHosts(ctx, u, hosts)
		for _, h := range hosts {
			hostIDs = append(hostIDs, h.ID)
		}
	}
	rep, err := report.Build(ctx, s.st, report.Query{Kind: kind, HostIDs: hostIDs, From: from, To: to})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) handleBriefing(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ctx := r.Context()
	hostID := r.URL.Query().Get("host")
	var ids []string
	if hostID != "" {
		if !s.requireHostAccess(w, r, hostID) {
			return
		}
		ids = []string{hostID}
	} else {
		hosts, _ := s.st.ListHosts(ctx)
		hosts = s.accessibleHosts(ctx, u, hosts)
		for _, h := range hosts {
			ids = append(ids, h.ID)
		}
	}
	b, err := report.BuildBriefing(ctx, s.st, ids, parseQueryInt64(r, "at", 0))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, b)
}

func (s *Server) handleReportExport(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	ctx := r.Context()
	hostID := r.URL.Query().Get("host")
	kind := r.URL.Query().Get("kind")
	format := strings.ToLower(r.URL.Query().Get("format"))
	if format == "" {
		format = "json"
	}
	from, to := parseRange(r, 24*3600*1000)
	var hostIDs []string
	if hostID != "" {
		if !s.requireHostAccess(w, r, hostID) {
			return
		}
		hostIDs = []string{hostID}
	} else {
		hosts, _ := s.st.ListHosts(ctx)
		hosts = s.accessibleHosts(ctx, u, hosts)
		for _, h := range hosts {
			hostIDs = append(hostIDs, h.ID)
		}
	}
	rep, err := report.Build(ctx, s.st, report.Query{Kind: kind, HostIDs: hostIDs, From: from, To: to})
	if err != nil {
		writeStoreError(w, err)
		return
	}
	data, ctype, err := report.Render(rep, format)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.st.AddAudit(ctx, u.Username, "report_exported", kind, "format="+format, s.clientIP(r))
	filename := "blackbox-report"
	if kind != "" {
		filename += "-" + kind
	}
	filename += "." + format
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	_, _ = w.Write(data)
}

func (s *Server) handleGlobalSearch(w http.ResponseWriter, r *http.Request) {
	// Global search is scoped: returns matching hosts, incidents, and logs the
	// user is authorized to see.
	u := userFrom(r.Context())
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 {
		writeJSON(w, http.StatusOK, map[string]any{"hosts": []any{}, "incidents": []any{}, "logs": []any{}})
		return
	}
	hosts, _ := s.st.ListHosts(ctx)
	hosts = s.accessibleHosts(ctx, u, hosts)
	type hostHit struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Hostname    string `json:"hostname"`
		Group       string `json:"group,omitempty"`
		Location    string `json:"location,omitempty"`
		Connectivity string `json:"connectivity"`
	}
	lq := strings.ToLower(q)
	var hh []hostHit
	hostIDs := []string{}
	for _, h := range hosts {
		hostIDs = append(hostIDs, h.ID)
		if strings.Contains(strings.ToLower(h.DisplayName+" "+h.Hostname+" "+h.GroupName+" "+h.Location+" "+strings.Join(h.Tags, " ")), lq) {
			hh = append(hh, hostHit{ID: h.ID, Name: h.DisplayNameOr(), Hostname: h.Hostname, Group: h.GroupName, Location: h.Location, Connectivity: h.Connectivity})
		}
	}
	if hh == nil {
		hh = []hostHit{}
	}
	incs, _ := s.st.ListIncidents(ctx, store.IncidentFilter{Limit: 200})
	var ih []model.Incident
	for _, inc := range incs {
		if !s.canAccessHost(ctx, u, inc.HostID) {
			continue
		}
		if strings.Contains(strings.ToLower(inc.Title+" "+inc.Description+" "+inc.Category), lq) {
			ih = append(ih, inc)
			if len(ih) >= 10 {
				break
			}
		}
	}
	var lh []model.LogEntry
	for _, id := range hostIDs {
		logs, _ := s.st.QueryLogs(ctx, store.LogQuery{HostID: id, Query: q, Limit: 10})
		lh = append(lh, logs...)
		if len(lh) >= 10 {
			lh = lh[:10]
			break
		}
	}
	if ih == nil {
		ih = []model.Incident{}
	}
	if lh == nil {
		lh = []model.LogEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hosts": hh, "incidents": ih, "logs": lh})
}

var _ = url.QueryEscape
