package server

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
)

func validServiceTarget(kind, target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return false
	}
	switch kind {
	case "http", "https":
		u, err := url.Parse(target)
		return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
	case "tls_expiry":
		u, err := url.Parse(target)
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			return true
		}
		return !strings.ContainsAny(target, " \t\n/")
	case "tcp":
		host, port, err := splitHostPort(target)
		return err == nil && host != "" && port != ""
	case "dns":
		return !strings.ContainsAny(target, " \t\n/")
	case "systemd":
		return regexp.MustCompile(`^[A-Za-z0-9_.@\\-]+$`).MatchString(target)
	case "docker_health":
		return !strings.ContainsAny(target, " \t\n/")
	}
	return false
}

func splitHostPort(s string) (string, string, error) {
	i := strings.LastIndex(s, ":")
	if i <= 0 || i == len(s)-1 {
		return "", "", errInvalid("host:port required")
	}
	return s[:i], s[i+1:], nil
}

func (s *Server) handleListServices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	hostID := r.URL.Query().Get("host")
	if hostID != "" && !s.requireHostAccess(w, r, hostID) {
		return
	}
	checks, err := s.st.ListServiceChecks(ctx, hostID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	// Non-admins only see checks for hosts they can access (or global checks).
	if u.Role != "admin" {
		var out []model.ServiceCheck
		for _, c := range checks {
			if c.HostID == "" || s.canAccessHost(ctx, u, c.HostID) {
				out = append(out, c)
			}
		}
		checks = out
	}
	writeJSON(w, http.StatusOK, map[string]any{"checks": checks})
}

func (s *Server) handleCreateService(w http.ResponseWriter, r *http.Request) {
	var req model.ServiceCheck
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 120 {
		writeError(w, http.StatusUnprocessableEntity, "name required")
		return
	}
	if !validServiceTarget(req.Kind, req.Target) {
		writeError(w, http.StatusUnprocessableEntity, "invalid target for check kind")
		return
	}
	if req.HostID != "" && !s.requireHostAccess(w, r, req.HostID) {
		return
	}
	if req.IntervalSec == 0 {
		req.IntervalSec = 30
	}
	if req.IntervalSec < 5 || req.IntervalSec > 86400 {
		writeError(w, http.StatusUnprocessableEntity, "interval_sec must be between 5 and 86400")
		return
	}
	if req.TimeoutMs == 0 {
		req.TimeoutMs = 5000
	}
	if req.TimeoutMs < 100 || req.TimeoutMs > 120000 {
		writeError(w, http.StatusUnprocessableEntity, "timeout_ms out of range")
		return
	}
	if req.Retries == 0 {
		req.Retries = 1
	}
	if req.Retries < 1 || req.Retries > 5 {
		writeError(w, http.StatusUnprocessableEntity, "retries must be 1-5")
		return
	}
	if err := s.st.CreateServiceCheck(r.Context(), &req); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "service_check_created", req.ID, req.Kind+" "+req.Target, s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"check": req})
}

func (s *Server) handleUpdateService(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	var req model.ServiceCheck
	if !decodeJSON(w, r, &req) {
		return
	}
	req.ID = id
	if !validServiceTarget(req.Kind, req.Target) {
		writeError(w, http.StatusUnprocessableEntity, "invalid target for check kind")
		return
	}
	if req.IntervalSec < 5 || req.IntervalSec > 86400 || req.TimeoutMs < 100 || req.TimeoutMs > 120000 {
		writeError(w, http.StatusUnprocessableEntity, "invalid interval or timeout")
		return
	}
	updated, err := s.st.UpdateServiceCheck(r.Context(), req)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "service_check_updated", id, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"check": updated})
}

func (s *Server) handleDeleteService(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if err := s.st.DeleteServiceCheck(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleServiceResults(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	// Verify access through check host id.
	checks, _ := s.st.ListServiceChecks(r.Context(), "")
	var check *model.ServiceCheck
	for i := range checks {
		if checks[i].ID == id {
			check = &checks[i]
			break
		}
	}
	if check == nil {
		writeError(w, http.StatusNotFound, "service check not found")
		return
	}
	if check.HostID != "" && !s.requireHostAccess(w, r, check.HostID) {
		return
	}
	from, to := parseRange(r, 24*3600*1000)
	results, err := s.st.QueryServiceResults(r.Context(), id, from, to, parseQueryInt(r, "limit", 1000))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"check": check, "results": results, "from": from, "to": to})
}

func (s *Server) handleListServiceDeps(w http.ResponseWriter, r *http.Request) {
	u := userFrom(r.Context())
	deps, err := s.st.ListServiceDependencies(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if u.Role != "admin" {
		var out []model.ServiceDependency
		for _, d := range deps {
			srcOK := d.SourceHostID == "" || s.canAccessHost(r.Context(), u, d.SourceHostID)
			dstOK := d.TargetHostID == "" || s.canAccessHost(r.Context(), u, d.TargetHostID)
			if srcOK && dstOK {
				out = append(out, d)
			}
		}
		deps = out
	}
	writeJSON(w, http.StatusOK, map[string]any{"dependencies": deps})
}

func (s *Server) handleCreateServiceDep(w http.ResponseWriter, r *http.Request) {
	var d model.ServiceDependency
	if !decodeJSON(w, r, &d) {
		return
	}
	d.SourceService = strings.TrimSpace(d.SourceService)
	d.TargetService = strings.TrimSpace(d.TargetService)
	if d.SourceService == "" || d.TargetService == "" {
		writeError(w, http.StatusUnprocessableEntity, "source_service and target_service required")
		return
	}
	if d.SourceHostID != "" && !s.requireHostAccess(w, r, d.SourceHostID) {
		return
	}
	if d.TargetHostID != "" && !s.requireHostAccess(w, r, d.TargetHostID) {
		return
	}
	if err := s.st.CreateServiceDependency(r.Context(), &d); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"dependency": d})
}

func (s *Server) handleDeleteServiceDep(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteServiceDependency(r.Context(), chiURLParam(r, "id")); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListDirectories(w http.ResponseWriter, r *http.Request) {
	hostID := r.URL.Query().Get("host")
	if hostID != "" && !s.requireHostAccess(w, r, hostID) {
		return
	}
	cfgs, err := s.st.ListDirectoryConfigs(r.Context(), hostID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"directories": cfgs})
}

func (s *Server) handleCreateDirectory(w http.ResponseWriter, r *http.Request) {
	var d model.DirectoryConfig
	if !decodeJSON(w, r, &d) {
		return
	}
	d.Path = strings.TrimSpace(d.Path)
	if d.Path == "" || !strings.HasPrefix(d.Path, "/") || strings.Contains(d.Path, "..") {
		writeError(w, http.StatusUnprocessableEntity, "absolute authorized path required")
		return
	}
	if d.HostID != "" && !s.requireHostAccess(w, r, d.HostID) {
		return
	}
	if d.MaxDepth <= 0 {
		d.MaxDepth = 2
	}
	if d.MaxDepth > 6 {
		writeError(w, http.StatusUnprocessableEntity, "max_depth must be 1-6")
		return
	}
	if d.IntervalSec <= 0 {
		d.IntervalSec = 900
	}
	if d.IntervalSec < 60 {
		writeError(w, http.StatusUnprocessableEntity, "interval_sec must be at least 60")
		return
	}
	if err := s.st.CreateDirectoryConfig(r.Context(), &d); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "directory_monitor_created", d.ID, d.Path, s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"directory": d})
}

func (s *Server) handleDeleteDirectory(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteDirectoryConfig(r.Context(), chiURLParam(r, "id")); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListLogSources(w http.ResponseWriter, r *http.Request) {
	hostID := r.URL.Query().Get("host")
	if hostID != "" && !s.requireHostAccess(w, r, hostID) {
		return
	}
	sources, err := s.st.ListLogSources(r.Context(), hostID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"log_sources": sources})
}

func (s *Server) handleCreateLogSource(w http.ResponseWriter, r *http.Request) {
	var l model.LogSource
	if !decodeJSON(w, r, &l) {
		return
	}
	l.Name = strings.TrimSpace(l.Name)
	if l.Name == "" {
		writeError(w, http.StatusUnprocessableEntity, "name required")
		return
	}
	if l.Kind == "" {
		l.Kind = "file"
	}
	switch l.Kind {
	case "file":
		if l.Path == "" || !strings.HasPrefix(l.Path, "/") || strings.Contains(l.Path, "..") {
			writeError(w, http.StatusUnprocessableEntity, "absolute file path required")
			return
		}
	case "journal":
		if l.Path == "" {
			l.Path = "*"
		}
	case "docker":
		// Docker log ingestion is not yet enabled in this release; fail
		// clearly rather than silently accepting a non-functional source.
		writeError(w, http.StatusUnprocessableEntity, "docker log source is not supported in this release; use file logs with the recorder")
		return
	default:
		writeError(w, http.StatusUnprocessableEntity, "invalid log source kind")
		return
	}
	if l.HostID != "" && !s.requireHostAccess(w, r, l.HostID) {
		return
	}
	if err := s.st.CreateLogSource(r.Context(), &l); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "log_source_created", l.ID, l.Kind+" "+l.Path, s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"log_source": l})
}

func (s *Server) handleDeleteLogSource(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteLogSource(r.Context(), chiURLParam(r, "id")); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

