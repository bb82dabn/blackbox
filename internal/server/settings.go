package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bb82dabn/blackbox/internal/config"
	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

type settingsResponse struct {
	InstallationName string               `json:"installation_name"`
	RecordingMode    string               `json:"recording_mode"`
	FleetMode        string               `json:"fleet_mode"`
	MasterURL        string               `json:"master_url,omitempty"`
	StaleAfterSec    int                  `json:"stale_after_sec"`
	UnreachableSec   int                  `json:"unreachable_after_sec"`
	Retention        config.RetentionDays `json:"retention"`
	SetupComplete    bool                 `json:"setup_complete"`
	Version          string               `json:"version"`
	DataDir          string               `json:"data_dir"`
	BaseURL          string               `json:"base_url"`
	DockerEnabled    bool                 `json:"docker_enabled"`
	DockerAvailable  bool                 `json:"docker_available"`
	SessionSecure    bool                 `json:"session_secure"`
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rd, _ := s.retentionConfig(ctx)
	resp := settingsResponse{
		InstallationName: s.st.GetSettingDefault(ctx, store.SetInstallationName, "BlackBox"),
		RecordingMode:    s.st.GetSettingDefault(ctx, store.SetRecordingMode, "local"),
		FleetMode:        s.st.FleetMode(ctx),
		MasterURL:        s.st.GetSettingDefault(ctx, store.SetMasterURL, ""),
		StaleAfterSec:    45, UnreachableSec: 90,
		Retention: rd, SetupComplete: s.st.IsSetupComplete(ctx), Version: s.version,
		DataDir: s.cfg.DataDir, BaseURL: s.cfg.BaseURL, DockerEnabled: s.cfg.DockerEnabled,
		SessionSecure: s.cfg.SessionSecure,
	}
	if _, err := os.Stat(s.cfg.DockerSocket); err == nil {
		resp.DockerAvailable = true
	}
	_ = s.st.GetJSONSetting(ctx, store.SetStaleAfterSec, &resp.StaleAfterSec)
	_ = s.st.GetJSONSetting(ctx, store.SetUnreachableAfterSec, &resp.UnreachableSec)
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InstallationName *string               `json:"installation_name"`
		RecordingMode    *string               `json:"recording_mode"`
		Retention        *config.RetentionDays `json:"retention"`
		StaleAfterSec    *int                  `json:"stale_after_sec"`
		UnreachableSec   *int                  `json:"unreachable_after_sec"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if req.InstallationName != nil {
		name := strings.TrimSpace(*req.InstallationName)
		if name == "" || len(name) > 120 {
			writeError(w, http.StatusUnprocessableEntity, "invalid installation name")
			return
		}
		if err := s.st.SetSetting(ctx, store.SetInstallationName, name); err != nil {
			writeStoreError(w, err)
			return
		}
		if hid := s.st.LocalHostID(ctx); hid != "" {
			_, _ = s.st.UpdateHostMetadata(ctx, hid, func(h *model.Host) { h.DisplayName = name })
		}
	}
	if req.RecordingMode != nil {
		switch *req.RecordingMode {
		case "local", "remote", "both":
			if err := s.st.SetSetting(ctx, store.SetRecordingMode, *req.RecordingMode); err != nil {
				writeStoreError(w, err)
				return
			}
		default:
			writeError(w, http.StatusUnprocessableEntity, "invalid recording_mode")
			return
		}
	}
	if req.Retention != nil {
		if err := s.updateRetentionConfig(ctx, *req.Retention); err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
	}
	if req.StaleAfterSec != nil {
		if *req.StaleAfterSec < 10 || *req.StaleAfterSec > 3600 {
			writeError(w, http.StatusUnprocessableEntity, "stale_after_sec must be 10-3600")
			return
		}
		_ = s.st.SetJSONSetting(ctx, store.SetStaleAfterSec, *req.StaleAfterSec)
	}
	if req.UnreachableSec != nil {
		if *req.UnreachableSec < 20 || *req.UnreachableSec > 7200 || (req.StaleAfterSec != nil && *req.UnreachableSec <= *req.StaleAfterSec) {
			writeError(w, http.StatusUnprocessableEntity, "unreachable_after_sec must be greater than stale_after_sec")
			return
		}
		_ = s.st.SetJSONSetting(ctx, store.SetUnreachableAfterSec, *req.UnreachableSec)
	}
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "settings_updated", "", "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleStorageUsage(w http.ResponseWriter, r *http.Request) {
	rd, _ := s.retentionConfig(r.Context())
	ceiling := int64(0)
	if rd.StorageCeilingGB > 0 {
		ceiling = int64(rd.StorageCeilingGB * 1e9)
	}
	su, err := s.st.StorageUsage(r.Context(), ceiling)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	su.RetentionDays = map[string]int{"raw": rd.RawDays, "1m": rd.OneMinDays, "15m": rd.FifteenMinDays, "1h": rd.HourlyDays,
		"logs": rd.LogsDays, "processes": rd.ProcessesDays, "incidents": rd.IncidentsDays}
	writeJSON(w, http.StatusOK, su)
}

func (s *Server) handleRetentionPreview(w http.ResponseWriter, r *http.Request) {
	policy := s.retentionPolicy(r.Context())
	preview, err := s.st.RetentionPreview(r.Context(), policy)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"would_delete": preview, "policy": policy})
}

func (s *Server) handleListBackups(w http.ResponseWriter, r *http.Request) {
	items, err := s.st.ListBackups(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	for i := range items {
		if _, err := os.Stat(items[i].Path); err != nil {
			items[i].Path = items[i].Path + " (missing)"
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": items})
}

func (s *Server) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	dir := filepath.Join(s.cfg.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		writeError(w, http.StatusInternalServerError, "create backup directory")
		return
	}
	name := fmt.Sprintf("blackbox-%s.db", time.Now().UTC().Format("20060102-150405"))
	info, err := s.st.BackupTo(ctx, filepath.Join(dir, name))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(ctx)
	_ = s.st.AddAudit(ctx, actor.Username, "backup_created", info.Path, fmt.Sprintf("bytes=%d", info.SizeBytes), s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{"backup": info})
}

func (s *Server) handleCreateRecorderSource(w http.ResponseWriter, r *http.Request) {
	hostID := chiURLParam(r, "id")
	if _, err := s.st.GetHost(r.Context(), hostID); err != nil {
		writeStoreError(w, err)
		return
	}
	var req struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		req.Name = "Recorder"
	}
	if req.Kind == "" {
		req.Kind = "independent"
	}
	if req.Kind != "independent" && req.Kind != "embedded" && req.Kind != "member" {
		writeError(w, http.StatusUnprocessableEntity, "invalid recorder kind")
		return
	}
	id, token, err := s.st.CreateRecorderSource(r.Context(), hostID, req.Name, req.Kind)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "recorder_token_created", id, "host="+hostID, s.clientIP(r))
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": id, "host_id": hostID, "token": token,
		"note": "Store this token securely. It will not be shown again.",
	})
}

func (s *Server) handleListRecorderSources(w http.ResponseWriter, r *http.Request) {
	hostID := chiURLParam(r, "id")
	if !s.requireHostAccess(w, r, hostID) {
		return
	}
	items, err := s.st.ListRecorderSources(r.Context(), hostID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recorders": items})
}

// --- SSE ---

var sseClients int64

func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := userFrom(ctx)
	hostID := r.URL.Query().Get("host")
	if hostID == "" {
		hostID = s.st.LocalHostID(ctx)
	}
	if !s.requireHostAccess(w, r, hostID) {
		return
	}
	if atomic.AddInt64(&sseClients, 1) > 128 {
		atomic.AddInt64(&sseClients, -1)
		writeError(w, http.StatusServiceUnavailable, "too many live connections")
		return
	}
	defer atomic.AddInt64(&sseClients, -1)
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	send := func(event string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}
	if err := send("connected", map[string]any{"ts": time.Now().UTC().UnixMilli(), "host_id": hostID}); err != nil {
		return
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now().UTC().UnixMilli()
			payload := map[string]any{"ts": now, "host_id": hostID, "live": true}
			if sm, err := s.st.QueryLatestSample(ctx, hostID); err == nil && sm != nil {
				payload["sample"] = sm
				payload["sample_age_ms"] = now - sm.TS
			}
			if incs, err := s.st.ActiveIncidentsAt(ctx, []string{hostID}, now); err == nil {
				payload["active_incidents"] = len(incs)
			}
			if events, err := s.st.QueryEvents(ctx, hostID, now-60_000, now, 5); err == nil {
				payload["recent_events"] = events
			}
			if h, err := s.st.GetHost(ctx, hostID); err == nil {
				payload["connectivity"] = h.Connectivity
			}
			if err := send("tick", payload); err != nil {
				return
			}
			// Respect access changes: re-verify session on each tick is handled
			// by connection lifetime; refresh user check cheaply.
			if u.Role != "admin" && !s.canAccessHost(ctx, u, hostID) {
				return
			}
		}
	}
}

var _ = context.Background
