package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/bb82dabn/blackbox/internal/config"
	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
)

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	admins, _ := s.st.CountAdmins(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"needs_setup":        admins == 0,
		"setup_complete":     s.st.IsSetupComplete(ctx),
		"setup_token_required": admins == 0,
		"installation_name":  s.st.GetSettingDefault(ctx, store.SetInstallationName, "BlackBox"),
		"version":            s.version,
		"fleet_mode":         s.st.FleetMode(ctx),
		"base_url":           s.cfg.BaseURL,
	})
}

func (s *Server) handleSetupInit(w http.ResponseWriter, r *http.Request) {
	if !s.validOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	ctx := r.Context()
	if admins, _ := s.st.CountAdmins(ctx); admins > 0 {
		writeError(w, http.StatusConflict, "setup already completed")
		return
	}
	var req struct {
		SetupToken       string `json:"setup_token"`
		Username         string `json:"username"`
		DisplayName      string `json:"display_name"`
		Password         string `json:"password"`
		InstallationName string `json:"installation_name"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	token := strings.TrimSpace(req.SetupToken)
	if token == "" {
		token = strings.TrimSpace(r.Header.Get("X-Setup-Token"))
	}
	expected := s.setupToken
	if b, err := os.ReadFile(s.cfg.SetupTokenFile); err == nil {
		expected = strings.TrimSpace(string(b))
	}
	if expected == "" || !secure.ConstantTimeEqual(token, expected) {
		writeError(w, http.StatusForbidden, "invalid setup token")
		return
	}
	username := strings.ToLower(strings.TrimSpace(req.Username))
	if username == "" || len(username) > 64 {
		writeError(w, http.StatusUnprocessableEntity, "username required")
		return
	}
	if len(req.Password) < 10 {
		writeError(w, http.StatusUnprocessableEntity, "password must be at least 10 characters")
		return
	}
	hash, err := secure.HashPassword(req.Password, s.argon)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hash password")
		return
	}
	u, err := s.st.CreateUser(ctx, model.User{Username: username, DisplayName: req.DisplayName, Role: "admin"}, hash)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	instName := strings.TrimSpace(req.InstallationName)
	if instName == "" {
		instName = "BlackBox"
	}
	_ = s.st.SetSetting(ctx, store.SetInstallationName, instName)
	if lh, err := s.st.EnsureLocalHost(ctx, instName, s.version); err != nil {
		s.log.Warn("ensure local host", "error", err)
	} else {
		_, _ = s.st.UpdateHostMetadata(ctx, lh.ID, func(h *model.Host) { h.DisplayName = instName })
	}
	// Setup token is single-use.
	_ = os.Remove(s.cfg.SetupTokenFile)
	s.setupToken = ""
	_ = s.st.AddAudit(ctx, u.Username, "setup_admin_created", u.ID, "", s.clientIP(r))
	csrf, err := s.createSession(w, r, u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "create session")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u, "csrf_token": csrf})
}

type setupStateResponse struct {
	NeedsSetup       bool                    `json:"needs_setup"`
	SetupComplete    bool                    `json:"setup_complete"`
	InstallationName string                  `json:"installation_name"`
	RecordingMode    string                  `json:"recording_mode"`
	Integrations     map[string]bool         `json:"integrations"`
	Retention        config.RetentionDays    `json:"retention"`
	Recorder         setupRecorderState      `json:"recorder"`
	FleetMode        string                  `json:"fleet_mode"`
	Channels         []model.NotificationChannel `json:"channels,omitempty"`
	Hosts            []model.Host            `json:"hosts"`
}

type setupRecorderState struct {
	Connected  bool  `json:"connected"`
	Samples    int   `json:"samples"`
	LastSample int64 `json:"last_sample,omitempty"`
}

func (s *Server) setupState(ctx context.Context) setupStateResponse {
	rd, _ := s.retentionConfig(ctx)
	st := setupStateResponse{
		SetupComplete:    s.st.IsSetupComplete(ctx),
		InstallationName: s.st.GetSettingDefault(ctx, store.SetInstallationName, "BlackBox"),
		RecordingMode:    s.st.GetSettingDefault(ctx, store.SetRecordingMode, "local"),
		Integrations:     map[string]bool{},
		Retention:        rd,
		FleetMode:        s.st.FleetMode(ctx),
	}
	admins, _ := s.st.CountAdmins(ctx)
	st.NeedsSetup = admins == 0
	if v, err := s.st.GetSetting(ctx, "integrations"); err == nil {
		_ = json.Unmarshal([]byte(v), &st.Integrations)
	}
	if hosts, err := s.st.ListHosts(ctx); err == nil {
		st.Hosts = hosts
		if local, err := s.st.GetHost(ctx, s.st.LocalHostID(ctx)); err == nil {
			if sm, _ := s.st.QueryLatestSample(ctx, local.ID); sm != nil {
				st.Recorder.Connected = true
				st.Recorder.LastSample = sm.TS
				st.Recorder.Samples = 1
			}
		}
	}
	if chs, err := s.st.ListChannels(ctx); err == nil {
		st.Channels = chs
	}
	return st
}

func (s *Server) handleSetupState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.setupState(r.Context()))
}

func (s *Server) handleSetupStep(w http.ResponseWriter, r *http.Request) {
	var req struct {
		InstallationName string                  `json:"installation_name"`
		RecordingMode    string                  `json:"recording_mode"`
		Integrations     map[string]bool         `json:"integrations"`
		Retention        *config.RetentionDays   `json:"retention"`
		Complete         bool                    `json:"complete"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	if name := strings.TrimSpace(req.InstallationName); name != "" {
		if len(name) > 120 {
			writeError(w, http.StatusUnprocessableEntity, "installation name too long")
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
	if rm := req.RecordingMode; rm != "" {
		switch rm {
		case "local", "remote", "both":
			if err := s.st.SetSetting(ctx, store.SetRecordingMode, rm); err != nil {
				writeStoreError(w, err)
				return
			}
		default:
			writeError(w, http.StatusUnprocessableEntity, "invalid recording mode")
			return
		}
	}
	if req.Integrations != nil {
		_ = s.st.SetJSONSetting(ctx, "integrations", req.Integrations)
	}
	if req.Retention != nil {
		if err := s.updateRetentionConfig(ctx, *req.Retention); err != nil {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
	}
	u := userFrom(r.Context())
	_ = s.st.AddAudit(ctx, u.Username, "setup_step_updated", "", "", s.clientIP(r))
	writeJSON(w, http.StatusOK, s.setupState(ctx))
}

func (s *Server) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	admins, _ := s.st.CountAdmins(ctx)
	if admins == 0 {
		writeError(w, http.StatusConflict, "administrator account required first")
		return
	}
	if err := s.st.SetSetting(ctx, store.SetSetupComplete, "true"); err != nil {
		writeStoreError(w, err)
		return
	}
	u := userFrom(r.Context())
	_ = s.st.AddAudit(ctx, u.Username, "setup_completed", "", "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"setup_complete": true})
}

// retentionConfig loads retention settings with config defaults.
func (s *Server) retentionConfig(ctx context.Context) (config.RetentionDays, error) {
	rd := s.cfg.DefaultRetentionDays()
	var stored config.RetentionDays
	if err := s.st.GetJSONSetting(ctx, store.SetRetentionPolicy, &stored); err == nil {
		// Validate positive values; zero means keep config default unless
		// explicitly zeroed? Treat <=0 as disabled/default.
		if stored.RawDays > 0 {
			rd.RawDays = stored.RawDays
		}
		if stored.OneMinDays > 0 {
			rd.OneMinDays = stored.OneMinDays
		}
		if stored.FifteenMinDays > 0 {
			rd.FifteenMinDays = stored.FifteenMinDays
		}
		if stored.HourlyDays > 0 {
			rd.HourlyDays = stored.HourlyDays
		}
		if stored.LogsDays > 0 {
			rd.LogsDays = stored.LogsDays
		}
		if stored.ProcessesDays > 0 {
			rd.ProcessesDays = stored.ProcessesDays
		}
		if stored.IncidentsDays > 0 {
			rd.IncidentsDays = stored.IncidentsDays
		}
		rd.StorageCeilingGB = stored.StorageCeilingGB
	}
	if v, err := s.st.GetSetting(ctx, store.SetStorageCeilingGB); err == nil && v != "" {
		// Fallback older key; ignored if JSON had value.
		if rd.StorageCeilingGB == 0 {
			var gb float64
			if json.Unmarshal([]byte(v), &gb) == nil && gb >= 0 {
				rd.StorageCeilingGB = gb
			}
		}
	}
	return rd, nil
}

func (s *Server) retentionPolicy(ctx context.Context) store.RetentionPolicy {
	rd, _ := s.retentionConfig(ctx)
	raw, one, fifteen, hourly, logs, procs, inc := rd.Durations()
	p := store.DefaultRetentionPolicy()
	p.Raw = raw
	p.OneMin = one
	p.FifteenMin = fifteen
	p.Hourly = hourly
	p.Logs = logs
	p.Processes = procs
	p.Incidents = inc
	if rd.StorageCeilingGB > 0 {
		p.StorageCeiling = int64(rd.StorageCeilingGB * 1e9)
	}
	return p
}

func (s *Server) updateRetentionConfig(ctx context.Context, rd config.RetentionDays) error {
	if rd.RawDays < 1 || rd.RawDays > 3650 || rd.OneMinDays < 1 || rd.FifteenMinDays < 1 || rd.HourlyDays < 1 ||
		rd.LogsDays < 1 || rd.ProcessesDays < 1 || rd.IncidentsDays < 1 {
		return errInvalid("retention values must be between 1 and 3650 days")
	}
	if rd.StorageCeilingGB < 0 || rd.StorageCeilingGB > 1000000 {
		return errInvalid("invalid storage ceiling")
	}
	return s.st.SetJSONSetting(ctx, store.SetRetentionPolicy, rd)
}

type invalidError string

func (e invalidError) Error() string { return string(e) }
func errInvalid(s string) error { return invalidError(s) }
