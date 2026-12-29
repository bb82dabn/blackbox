package server

import (
	"math"
	"net/http"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
)

var allowedRuleMetrics = map[string]bool{
	"cpu_pct": true, "cpu_user": true, "cpu_system": true, "cpu_iowait": true, "cpu_steal": true,
	"load1": true, "load5": true, "load15": true,
	"mem_used_pct": true, "mem_available_bytes": true, "swap_used_pct": true,
	"disk_used_pct": true, "disk_free_bytes": true, "disk_read_bps": true, "disk_write_bps": true,
	"disk_iops": true, "disk_latency_ms": true, "net_rx_bps": true, "net_tx_bps": true,
	"proc_count": true, "pressure_cpu": true, "pressure_mem": true, "pressure_io": true,
	"temp_c": true, "conntrack": true,
}

func validOperator(op string) bool {
	switch op {
	case "<", "<=", ">", ">=", "==", "!=":
		return true
	}
	return false
}

func validateAlertRule(a *model.AlertRule) string {
	a.Name = strings.TrimSpace(a.Name)
	if a.Name == "" || len(a.Name) > 120 {
		return "name required"
	}
	if !allowedRuleMetrics[a.Metric] {
		return "unsupported metric"
	}
	if !validOperator(a.Operator) {
		return "unsupported operator"
	}
	if math.IsNaN(a.Threshold) || math.IsInf(a.Threshold, 0) {
		return "invalid threshold"
	}
	if a.DurationSec <= 0 {
		a.DurationSec = 60
	}
	if a.DurationSec > 86400 {
		return "duration_sec too large"
	}
	if a.CooldownSec <= 0 {
		a.CooldownSec = 3600
	}
	if a.CooldownSec > 30*86400 {
		return "cooldown_sec too large"
	}
	if !model.ValidSeverity(a.Severity) {
		a.Severity = "warning"
	}
	if a.Category == "" {
		a.Category = "threshold"
	}
	return ""
}

func (s *Server) handleListAlertRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	rules, err := s.st.ListAlertRules(ctx)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if u.Role != "admin" {
		var out []model.AlertRule
		for _, a := range rules {
			if a.HostID == "" || s.canAccessHost(ctx, u, a.HostID) {
				out = append(out, a)
			}
		}
		rules = out
	}
	writeJSON(w, http.StatusOK, map[string]any{"alert_rules": rules})
}

func (s *Server) handleCreateAlertRule(w http.ResponseWriter, r *http.Request) {
	var req model.AlertRule
	if !decodeJSON(w, r, &req) {
		return
	}
	if msg := validateAlertRule(&req); msg != "" {
		writeError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	if req.HostID != "" {
		if _, err := s.st.GetHost(r.Context(), req.HostID); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	req.CreatedBy = userFrom(r.Context()).Username
	if err := s.st.CreateAlertRule(r.Context(), &req); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "alert_rule_created", req.ID, req.Name, s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"alert_rule": req})
}

func (s *Server) handleUpdateAlertRule(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	existing, err := s.st.GetAlertRule(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var req model.AlertRule
	if !decodeJSON(w, r, &req) {
		return
	}
	req.ID = id
	req.CreatedAt = existing.CreatedAt
	req.CreatedBy = existing.CreatedBy
	if req.Category == "" {
		req.Category = existing.Category
	}
	if msg := validateAlertRule(&req); msg != "" {
		writeError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	if req.HostID != "" {
		if _, err := s.st.GetHost(r.Context(), req.HostID); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	updated, err := s.st.UpdateAlertRule(r.Context(), req)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "alert_rule_updated", id, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"alert_rule": updated})
}

func (s *Server) handleDeleteAlertRule(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteAlertRule(r.Context(), chiURLParam(r, "id")); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func validateChannel(c *model.NotificationChannel) string {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 120 {
		return "name required"
	}
	switch c.Type {
	case "inapp", "discord", "webhook", "smtp", "ntfy", "gotify", "telegram":
	default:
		return "unsupported channel type"
	}
	if c.MinSeverity == "" {
		c.MinSeverity = "warning"
	}
	if !model.ValidSeverity(c.MinSeverity) {
		return "invalid minimum severity"
	}
	cfg := c.Config
	if cfg == nil {
		cfg = map[string]any{}
	}
	need := func(key string) bool {
		v, _ := cfg[key].(string)
		return strings.TrimSpace(v) != ""
	}
	switch c.Type {
	case "discord", "webhook", "ntfy", "gotify":
		if !need("url") {
			return "config.url required"
		}
	case "smtp":
		for _, k := range []string{"host", "from", "to"} {
			if !need(k) {
				return "config." + k + " required"
			}
		}
	case "telegram":
		if !need("bot_token") || !need("chat_id") {
			return "config.bot_token and config.chat_id required"
		}
	}
	return ""
}

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	chs, err := s.st.ListChannels(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	// Do not echo secret-bearing config values back to ordinary readers; this
	// endpoint is admin-only. Mask obvious secret fields while preserving shape.
	for i := range chs {
		masked := map[string]any{}
		for k, v := range chs[i].Config {
			lk := strings.ToLower(k)
			if strings.Contains(lk, "token") || strings.Contains(lk, "password") || strings.Contains(lk, "secret") || strings.Contains(lk, "url") {
				if str, ok := v.(string); ok && str != "" {
					masked[k] = "••••••••"
					continue
				}
			}
			masked[k] = v
		}
		chs[i].Config = masked
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": chs})
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	var req model.NotificationChannel
	if !decodeJSON(w, r, &req) {
		return
	}
	if msg := validateChannel(&req); msg != "" {
		writeError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	// Channels are disabled until explicitly enabled by the administrator.
	if err := s.st.CreateChannel(r.Context(), &req); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "notification_channel_created", req.ID, req.Type, s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"channel": req})
}

func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	existing, err := s.st.GetChannel(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var req model.NotificationChannel
	if !decodeJSON(w, r, &req) {
		return
	}
	req.ID = id
	req.CreatedAt = existing.CreatedAt
	// Preserve existing config if request omits it (e.g., enabling only).
	if req.Config == nil {
		req.Config = existing.Config
	} else {
		// Masked values sent back from UI should not overwrite real secrets.
		for k, v := range req.Config {
			if str, ok := v.(string); ok && strings.HasPrefix(str, "••") {
				if old, ok := existing.Config[k]; ok {
					req.Config[k] = old
				}
			}
		}
	}
	if msg := validateChannel(&req); msg != "" {
		writeError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	updated, err := s.st.UpdateChannel(r.Context(), req)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "notification_channel_updated", id, "enabled="+boolStr(updated.Enabled), s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"channel": updated})
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteChannel(r.Context(), chiURLParam(r, "id")); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request) {
	if s.notifier == nil {
		writeError(w, http.StatusServiceUnavailable, "notification dispatcher unavailable")
		return
	}
	id := chiURLParam(r, "id")
	ch, err := s.st.GetChannel(r.Context(), id)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if err := s.notifier.SendTest(r.Context(), ch.ID); err != nil {
		writeError(w, http.StatusBadGateway, "test notification failed: "+err.Error())
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "notification_channel_tested", id, ch.Type, s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	items, err := s.st.ListNotifications(ctx, parseQueryInt(r, "limit", 100))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if u.Role != "admin" {
		var out []model.Notification
		for _, n := range items {
			if n.HostID == "" || s.canAccessHost(ctx, u, n.HostID) {
				out = append(out, n)
			}
		}
		items = out
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": items})
}

func (s *Server) handleListMaintenance(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.ListMaintenanceWindows(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"maintenance_windows": items})
}

func (s *Server) handleCreateMaintenance(w http.ResponseWriter, r *http.Request) {
	var m model.MaintenanceWindow
	if !decodeJSON(w, r, &m) {
		return
	}
	m.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		writeError(w, http.StatusUnprocessableEntity, "name required")
		return
	}
	if m.StartsAt <= 0 || m.EndsAt <= m.StartsAt {
		writeError(w, http.StatusUnprocessableEntity, "starts_at and ends_at required (ends_at > starts_at)")
		return
	}
	if m.HostID != "" && !s.requireHostAccess(w, r, m.HostID) {
		return
	}
	if err := s.st.CreateMaintenanceWindow(r.Context(), &m); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"maintenance_window": m})
}

func (s *Server) handleDeleteMaintenance(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteMaintenanceWindow(r.Context(), chiURLParam(r, "id")); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

