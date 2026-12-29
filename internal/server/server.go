// Package server implements the BlackBox HTTP API, authentication, SSE,
// setup wizard, fleet/receiver endpoints and static dashboard serving.
package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"github.com/bb82dabn/blackbox/internal/config"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
	"github.com/bb82dabn/blackbox/internal/webui"
)

type Deps struct {
	Config   config.Config
	Store    *store.Store
	Box      *secure.SecretBox
	Logger   *slog.Logger
	Argon2   secure.Argon2Params
	Version  string
}

type Server struct {
	cfg      config.Config
	st       *store.Store
	box      *secure.SecretBox
	log      *slog.Logger
	argon    secure.Argon2Params
	version  string
	setupToken string
	limiter  *loginLimiter
	notifier NotificationTester
}

// NotificationTester sends a test notification for a channel (wired by app).
type NotificationTester interface {
	SendTest(ctx context.Context, chID string) error
}

type Options struct {
	Deps
	Notifier NotificationTester
}

func New(d Deps) *Server {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	if d.Argon2.Memory == 0 {
		d.Argon2 = secure.DefaultArgon2Params
	}
	if d.Version == "" {
		d.Version = d.Config.Version
	}
	s := &Server{
		cfg: d.Config, st: d.Store, box: d.Box, log: d.Logger, argon: d.Argon2,
		version: d.Version, limiter: newLoginLimiter(),
	}
	s.ensureSetupToken()
	return s
}

func (s *Server) SetNotifier(n NotificationTester) { s.notifier = n }

// ensureSetupToken creates a one-time local setup token when no administrator
// exists and writes it to the configured restricted file.
func (s *Server) ensureSetupToken() {
	ctx := context.Background()
	if admins, err := s.st.CountAdmins(ctx); err == nil && admins > 0 {
		return
	}
	if b, err := os.ReadFile(s.cfg.SetupTokenFile); err == nil {
		tok := strings.TrimSpace(string(b))
		if tok != "" {
			s.setupToken = tok
			return
		}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		s.log.Error("generate setup token", "error", err)
		return
	}
	tok := hex.EncodeToString(buf)
	if err := os.MkdirAll(dirOf(s.cfg.SetupTokenFile), 0o750); err != nil {
		s.log.Error("create setup token dir", "error", err)
	}
	if err := os.WriteFile(s.cfg.SetupTokenFile, []byte(tok+"\n"), 0o600); err != nil {
		s.log.Error("write setup token", "error", err)
	}
	s.setupToken = tok
	s.log.Info("BlackBox first-run setup token generated", "file", s.cfg.SetupTokenFile)
	s.log.Info("Open the setup wizard at " + s.cfg.BaseURL + "/setup and enter the setup token", "setup_token", tok)
}

func dirOf(p string) string {
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return "."
	}
	return p[:i]
}

// SetupToken returns the active first-run token (used by app/CLI messages).
func (s *Server) SetupToken() string { return s.setupToken }

// Handler builds the complete HTTP router.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(chimw.Recoverer)
	r.Use(s.securityHeaders)
	r.Use(s.requestLogger)
	r.Use(s.bodyLimit)

	r.Get("/healthz", s.handleHealth)
	r.Get("/readyz", s.handleReady)

	// Public auth/setup endpoints.
	r.Get("/api/setup/status", s.handleSetupStatus)
	r.Post("/api/setup/init", s.handleSetupInit)
	r.Post("/api/auth/login", s.handleLogin)
	r.Get("/api/auth/me", s.handleMe)
	r.Get("/api/auth/me/optional", s.handleMe)

	// Fleet enrollment (invitation + poll secret; no session).
	r.Post("/api/fleet/v1/enroll", s.handleFleetEnrollBegin)
	r.Get("/api/fleet/v1/enroll/{id}", s.handleFleetEnrollPoll)

	// Token-authenticated ingest endpoints.
	r.Post("/api/fleet/v1/batches", s.handleFleetBatchIngest)
	r.Post("/api/fleet/v1/heartbeat", s.handleFleetHeartbeat)
	r.Get("/api/fleet/v1/config", s.handleFleetConfig)
	r.Post("/api/recorder/v1/batches", s.handleRecorderBatchIngest)

	// Cookie-authenticated API.
	r.Group(func(pr chi.Router) {
		pr.Use(s.requireAuth)
		pr.Use(s.csrfProtect)

		pr.Post("/api/auth/logout", s.handleLogout)
		pr.Post("/api/auth/totp/setup", s.handleTOTPSetup)
		pr.Post("/api/auth/totp/enable", s.handleTOTPEnable)
		pr.Post("/api/auth/totp/disable", s.handleTOTPDisable)
		pr.Post("/api/auth/password", s.handleChangePassword)

		// Setup wizard continuation.
		pr.Get("/api/setup/state", s.handleSetupState)
		pr.Post("/api/setup/step", s.adminOnly(s.handleSetupStep))
		pr.Post("/api/setup/complete", s.adminOnly(s.handleSetupComplete))

		// Users, scopes, audit, settings, maintenance.
		pr.Route("/api/v1", func(api chi.Router) {
			api.Get("/me", s.handleMe)
			api.Get("/search", s.handleGlobalSearch)

			api.Get("/users", s.adminOnly(s.handleListUsers))
			api.Post("/users", s.adminOnly(s.handleCreateUser))
			api.Patch("/users/{id}", s.adminOnly(s.handleUpdateUser))
			api.Delete("/users/{id}", s.adminOnly(s.handleDeleteUser))
			api.Put("/users/{id}/scopes", s.adminOnly(s.handleSetUserScopes))
			api.Get("/audit", s.adminOnly(s.handleListAudit))

			api.Get("/settings", s.handleGetSettings)
			api.Put("/settings", s.adminOnly(s.handleUpdateSettings))
			api.Get("/storage/usage", s.handleStorageUsage)
			api.Get("/storage/retention-preview", s.adminOnly(s.handleRetentionPreview))
			api.Get("/backups", s.adminOnly(s.handleListBackups))
			api.Post("/backups", s.adminOnly(s.handleCreateBackup))

			// Hosts.
			api.Get("/hosts", s.handleListHosts)
			api.Get("/hosts/{id}", s.handleGetHost)
			api.Patch("/hosts/{id}", s.operatorOrAdmin(s.handleUpdateHost))
			api.Get("/hosts/{id}/overview", s.handleHostOverview)
			api.Get("/hosts/{id}/snapshot", s.handleHostSnapshot)
			api.Get("/hosts/{id}/series", s.handleHostSeries)
			api.Get("/hosts/{id}/timeline", s.handleHostTimeline)
			api.Get("/hosts/{id}/investigate", s.handleInvestigate)
			api.Get("/hosts/{id}/processes", s.handleHostProcesses)
			api.Get("/hosts/{id}/containers", s.handleHostContainers)
			api.Get("/hosts/{id}/containers/{cid}", s.handleContainerDetail)
			api.Get("/hosts/{id}/storage", s.handleHostStorage)
			api.Get("/hosts/{id}/network", s.handleHostNetwork)
			api.Get("/hosts/{id}/services", s.handleHostServices)
			api.Get("/hosts/{id}/events", s.handleHostEvents)
			api.Get("/hosts/{id}/changes", s.handleHostChanges)
			api.Get("/hosts/{id}/gaps", s.handleHostGaps)
			api.Get("/hosts/{id}/logs", s.handleHostLogs)
			api.Get("/hosts/{id}/annotations", s.handleListAnnotations)
			api.Post("/hosts/{id}/annotations", s.operatorOrAdmin(s.handleCreateAnnotation))
			api.Delete("/hosts/{id}/annotations/{aid}", s.operatorOrAdmin(s.handleDeleteAnnotation))
			api.Post("/hosts/{id}/recorders", s.adminOnly(s.handleCreateRecorderSource))
			api.Get("/hosts/{id}/recorders", s.adminOnly(s.handleListRecorderSources))

			// Incidents.
			api.Get("/incidents", s.handleListIncidents)
			api.Get("/incidents/{id}", s.handleGetIncident)
			api.Patch("/incidents/{id}", s.operatorOrAdmin(s.handleUpdateIncident))
			api.Get("/incidents/{id}/report", s.handleIncidentReport)

			// Global-ish logs and changes views (with host scope enforcement).
			api.Get("/logs", s.handleLogs)
			api.Get("/logs/context", s.handleLogContext)
			api.Get("/changes", s.handleChanges)
			api.Get("/events", s.handleEvents)

			// Services and dependencies.
			api.Get("/services", s.handleListServices)
			api.Get("/services/{id}/results", s.handleServiceResults)
			api.Post("/services", s.adminOnly(s.handleCreateService))
			api.Patch("/services/{id}", s.adminOnly(s.handleUpdateService))
			api.Delete("/services/{id}", s.adminOnly(s.handleDeleteService))
			api.Get("/service-dependencies", s.handleListServiceDeps)
			api.Post("/service-dependencies", s.adminOnly(s.handleCreateServiceDep))
			api.Delete("/service-dependencies/{id}", s.adminOnly(s.handleDeleteServiceDep))

			// Directory monitoring configs, log sources.
			api.Get("/directories", s.handleListDirectories)
			api.Post("/directories", s.adminOnly(s.handleCreateDirectory))
			api.Delete("/directories/{id}", s.adminOnly(s.handleDeleteDirectory))
			api.Get("/log-sources", s.handleListLogSources)
			api.Post("/log-sources", s.adminOnly(s.handleCreateLogSource))
			api.Delete("/log-sources/{id}", s.adminOnly(s.handleDeleteLogSource))

			// Alerts & notifications.
			api.Get("/alert-rules", s.handleListAlertRules)
			api.Post("/alert-rules", s.adminOnly(s.handleCreateAlertRule))
			api.Patch("/alert-rules/{id}", s.adminOnly(s.handleUpdateAlertRule))
			api.Delete("/alert-rules/{id}", s.adminOnly(s.handleDeleteAlertRule))
			api.Get("/notification-channels", s.adminOnly(s.handleListChannels))
			api.Post("/notification-channels", s.adminOnly(s.handleCreateChannel))
			api.Patch("/notification-channels/{id}", s.adminOnly(s.handleUpdateChannel))
			api.Delete("/notification-channels/{id}", s.adminOnly(s.handleDeleteChannel))
			api.Post("/notification-channels/{id}/test", s.adminOnly(s.handleTestChannel))
			api.Get("/notifications", s.handleListNotifications)
			api.Get("/maintenance-windows", s.handleListMaintenance)
			api.Post("/maintenance-windows", s.adminOnly(s.handleCreateMaintenance))
			api.Delete("/maintenance-windows/{id}", s.adminOnly(s.handleDeleteMaintenance))
			api.Get("/quiet-hours", s.handleListQuietHours)
			api.Post("/quiet-hours", s.adminOnly(s.handleCreateQuietHours))
			api.Delete("/quiet-hours/{id}", s.adminOnly(s.handleDeleteQuietHours))

			// Reports.
			api.Get("/reports", s.handleReports)
			api.Get("/reports/briefing", s.handleBriefing)
			api.Get("/reports/export", s.handleReportExport)

			// Fleet administration.
			api.Get("/fleet/overview", s.handleFleetOverview)
			api.Get("/fleet/settings", s.handleFleetSettings)
			api.Post("/fleet/connect", s.adminOnly(s.handleFleetConnect))
			api.Get("/fleet/connect/status", s.adminOnly(s.handleFleetConnectStatus))
			api.Post("/fleet/disconnect", s.adminOnly(s.handleFleetDisconnect))
			api.Put("/fleet/settings", s.adminOnly(s.handleFleetSettingsUpdate))
			api.Get("/fleet/invitations", s.adminOnly(s.handleListInvitations))
			api.Post("/fleet/invitations", s.adminOnly(s.handleCreateInvitation))
			api.Get("/fleet/enrollments", s.adminOnly(s.handleListEnrollments))
			api.Post("/fleet/enrollments/{id}/approve", s.adminOnly(s.handleApproveEnrollment))
			api.Post("/fleet/enrollments/{id}/reject", s.adminOnly(s.handleRejectEnrollment))
			api.Get("/fleet/members", s.handleListMembers)
			api.Patch("/fleet/members/{id}", s.adminOnly(s.handleUpdateMember))
			api.Post("/fleet/members/{id}/rotate", s.adminOnly(s.handleRotateMember))
			api.Post("/fleet/members/{id}/revoke", s.adminOnly(s.handleRevokeMember))
			api.Get("/fleet/backfill-jobs", s.adminOnly(s.handleListBackfillJobs))
			api.Post("/fleet/backfill-jobs", s.adminOnly(s.handleCreateBackfillJob))
			api.Post("/fleet/backfill-jobs/{id}/cancel", s.adminOnly(s.handleCancelBackfillJob))
			api.Get("/fleet/outbox", s.handleOutboxStats)

			// SSE live stream.
			api.Get("/stream", s.handleSSE)
		})
	})

	// Static dashboard (SPA). API routes are matched above; fall through to UI.
	ui := webui.Handler()
	r.NotFound(ui.ServeHTTP)
	r.Get("/*", ui.ServeHTTP)
	return r
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "version": s.version, "time": time.Now().UTC().UnixMilli()})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if _, err := s.st.SchemaVersion(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database not ready")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		if s.cfg.SessionSecure || r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/assets/") || r.URL.Path == "/healthz" {
			return
		}
		// Never log query values (invitation codes, filters may be sensitive).
		s.log.Debug("http request", "method", r.Method, "path", r.URL.Path, "status", sw.status,
			"bytes", sw.bytes, "duration_ms", time.Since(start).Milliseconds())
	})
}

func (s *Server) bodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			max := s.cfg.MaxBodyBytes
			if max <= 0 {
				max = 4 << 20
			}
			if strings.HasPrefix(r.URL.Path, "/api/fleet/v1/batches") || strings.HasPrefix(r.URL.Path, "/api/recorder/v1/batches") {
				max = 16 << 20
			}
			r.Body = http.MaxBytesReader(w, r.Body, max)
		}
		next.ServeHTTP(w, r)
	})
}

// --- response helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "status": status})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		if err == io.EOF {
			writeError(w, http.StatusBadRequest, "request body required")
		} else {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		}
		return false
	}
	return true
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, store.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, store.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, store.ErrValidation):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusInternalServerError
	}
}

func writeStoreError(w http.ResponseWriter, err error) {
	status := statusFor(err)
	msg := err.Error()
	if status == http.StatusInternalServerError {
		msg = "internal error"
	}
	writeError(w, status, msg)
}

func parseQueryInt64(r *http.Request, key string, def int64) int64 {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	var n int64
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return def
		}
		n = n*10 + int64(v[i]-'0')
	}
	return n
}

func parseQueryInt(r *http.Request, key string, def int) int {
	return int(parseQueryInt64(r, key, int64(def)))
}

func chiURLParam(r *http.Request, key string) string {
	return chi.URLParam(r, key)
}

func parseRange(r *http.Request, defSpan int64) (from, to int64) {
	now := time.Now().UTC().UnixMilli()
	to = parseQueryInt64(r, "to", now)
	from = parseQueryInt64(r, "from", to-defSpan)
	if from <= 0 {
		from = to - defSpan
	}
	if to <= 0 {
		to = now
	}
	if from > to {
		from, to = to, from
	}
	return from, to
}
