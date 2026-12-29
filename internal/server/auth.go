package server

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
)

const sessionCookie = "bb_session"

type ctxKey string

const (
	ctxUser    ctxKey = "user"
	ctxSession ctxKey = "session"
)

func userFrom(ctx context.Context) model.User {
	u, _ := ctx.Value(ctxUser).(model.User)
	return u
}

func sessionFrom(ctx context.Context) store.SessionRecord {
	s, _ := ctx.Value(ctxSession).(store.SessionRecord)
	return s
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		hash := secure.HashToken(c.Value)
		sess, err := s.st.GetSession(r.Context(), hash)
		if err != nil {
			// Clear invalid cookie.
			s.clearSessionCookie(w)
			writeError(w, http.StatusUnauthorized, "session expired")
			return
		}
		now := time.Now().UTC().UnixMilli()
		if now-sess.LastSeen > 60_000 {
			_ = s.st.TouchSession(r.Context(), hash, now)
		}
		ctx := context.WithValue(r.Context(), ctxUser, sess.User)
		ctx = context.WithValue(ctx, ctxSession, sess)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		if !s.validOrigin(r) {
			writeError(w, http.StatusForbidden, "cross-origin request rejected")
			return
		}
		sess := sessionFrom(r.Context())
		hdr := r.Header.Get("X-CSRF-Token")
		if hdr == "" || !secure.ConstantTimeEqual(hdr, sess.CSRFToken) {
			writeError(w, http.StatusForbidden, "invalid CSRF token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) validOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		origin = r.Header.Get("Referer")
	}
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		// keep host:port comparison using full host
		_ = h
	}
	if strings.EqualFold(u.Host, host) {
		return true
	}
	// Trusted reverse proxies may present a different Host; compare against
	// configured BaseURL as well.
	if base, err := url.Parse(s.cfg.BaseURL); err == nil && base.Host != "" && strings.EqualFold(u.Host, base.Host) {
		return true
	}
	return false
}

func (s *Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if userFrom(r.Context()).Role != "admin" {
			writeError(w, http.StatusForbidden, "administrator role required")
			return
		}
		next(w, r)
	}
}

func (s *Server) operatorOrAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		role := userFrom(r.Context()).Role
		if role != "admin" && role != "operator" {
			writeError(w, http.StatusForbidden, "operator or administrator role required")
			return
		}
		next(w, r)
	}
}

// canAccessHost reports whether the user may read a host's data.
func (s *Server) canAccessHost(ctx context.Context, u model.User, hostID string) bool {
	if u.Role == "admin" {
		return true
	}
	if hostID == "" {
		return false
	}
	for _, h := range u.Hosts {
		if h == hostID {
			return true
		}
	}
	if len(u.Groups) > 0 {
		if host, err := s.st.GetHost(ctx, hostID); err == nil {
			for _, g := range u.Groups {
				if host.GroupName == g {
					return true
				}
			}
		}
	}
	return false
}

// accessibleHosts filters a host list for the user. Admins see all.
func (s *Server) accessibleHosts(ctx context.Context, u model.User, hosts []model.Host) []model.Host {
	if u.Role == "admin" {
		return hosts
	}
	var out []model.Host
	for _, h := range hosts {
		if s.canAccessHost(ctx, u, h.ID) {
			out = append(out, h)
		}
	}
	return out
}

// requireHostAccess checks the host id from the path and returns it.
func (s *Server) requireHostAccess(w http.ResponseWriter, r *http.Request, hostID string) bool {
	u := userFrom(r.Context())
	if !s.canAccessHost(r.Context(), u, hostID) {
		// Check existence to avoid leaking host ids: return 404 for inaccessible.
		writeError(w, http.StatusNotFound, "host not found")
		return false
	}
	return true
}

// effectiveHostIDs returns the host ids a user may query for list endpoints.
// nil means all hosts (admin).
func (s *Server) effectiveHostIDs(ctx context.Context, u model.User) []string {
	if u.Role == "admin" {
		return nil
	}
	hosts, _ := s.st.ListHosts(ctx)
	var ids []string
	for _, h := range hosts {
		if s.canAccessHost(ctx, u, h.ID) {
			ids = append(ids, h.ID)
		}
	}
	if ids == nil {
		ids = []string{}
	}
	return ids
}

func (s *Server) clientIP(r *http.Request) string {
	// Trust X-Forwarded-For only from configured proxies; keep simple and safe:
	// use RemoteAddr unless peer matches trusted proxy prefixes.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	for _, proxy := range s.cfg.TrustedProxies {
		if host == proxy || strings.HasPrefix(host, proxy) {
			if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
				parts := strings.Split(xff, ",")
				return strings.TrimSpace(parts[0])
			}
		}
	}
	return host
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", Expires: expires, MaxAge: int(time.Until(expires).Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.SessionSecure,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.cfg.SessionSecure})
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request, userID string) (string, error) {
	tok, err := secure.Token(32)
	if err != nil {
		return "", err
	}
	csrf, err := secure.Token(32)
	if err != nil {
		return "", err
	}
	ttl := s.cfg.SessionTTL
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	if err := s.st.CreateSession(r.Context(), secure.HashToken(tok), userID, csrf, s.clientIP(r), r.UserAgent(), ttl.Milliseconds()); err != nil {
		return "", err
	}
	s.setSessionCookie(w, tok, time.Now().Add(ttl))
	return csrf, nil
}

// --- login rate limiting ---

type loginLimiter struct {
	mu      sync.Mutex
	entries map[string]*limitEntry
}

type limitEntry struct {
	count int
	reset time.Time
}

func newLoginLimiter() *loginLimiter { return &loginLimiter{entries: map[string]*limitEntry{}} }

func (l *loginLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	now := time.Now()
	if e == nil || now.After(e.reset) {
		l.entries[key] = &limitEntry{count: 0, reset: now.Add(15 * time.Minute)}
		return true
	}
	return e.count < 10
}

func (l *loginLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entries[key]
	if e == nil || time.Now().After(e.reset) {
		l.entries[key] = &limitEntry{count: 1, reset: time.Now().Add(15 * time.Minute)}
		return
	}
	e.count++
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// --- handlers ---

type meResponse struct {
	Authenticated bool           `json:"authenticated"`
	User          *model.User    `json:"user,omitempty"`
	CSRFToken     string         `json:"csrf_token,omitempty"`
	NeedsSetup    bool           `json:"needs_setup"`
	SetupComplete bool           `json:"setup_complete"`
	SetupTokenRequired bool      `json:"setup_token_required"`
	FleetMode     string         `json:"fleet_mode"`
	Version       string         `json:"version"`
	InstallationName string      `json:"installation_name"`
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp := meResponse{Version: s.version, FleetMode: s.st.FleetMode(ctx), SetupComplete: s.st.IsSetupComplete(ctx),
		InstallationName: s.st.GetSettingDefault(ctx, store.SetInstallationName, "BlackBox")}
	admins, _ := s.st.CountAdmins(ctx)
	resp.NeedsSetup = admins == 0
	resp.SetupTokenRequired = admins == 0
	// Optional session resolution.
	if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
		if sess, err := s.st.GetSession(ctx, secure.HashToken(c.Value)); err == nil {
			u := sess.User
			resp.Authenticated = true
			resp.User = &u
			resp.CSRFToken = sess.CSRFToken
		}
	}
	if !resp.Authenticated && strings.HasPrefix(r.URL.Path, "/api/auth/me/optional") {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if !resp.Authenticated {
		writeJSON(w, http.StatusOK, resp)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.validOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-origin request rejected")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
		RecoveryCode string `json:"recovery_code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	key := strings.ToLower(strings.TrimSpace(req.Username)) + "|" + s.clientIP(r)
	if !s.limiter.allow(key) {
		writeError(w, http.StatusTooManyRequests, "too many login attempts, try again later")
		return
	}
	rec, err := s.st.GetUserByUsername(r.Context(), req.Username)
	if err != nil || rec.Disabled || !secure.VerifyPassword(req.Password, rec.PasswordHash) {
		s.limiter.fail(key)
		_ = s.st.AddAudit(r.Context(), strings.TrimSpace(req.Username), "login_failed", "", "", s.clientIP(r))
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if rec.TOTPEnabled {
		ok := false
		if req.RecoveryCode != "" {
			used, err := s.st.ConsumeRecoveryCode(r.Context(), rec.ID, secure.HashToken(strings.TrimSpace(req.RecoveryCode)))
			ok = err == nil && used
		} else if req.TOTPCode != "" && s.box != nil {
			secret, err := s.box.Decrypt(rec.TOTPSecret)
			if err == nil {
				if step, valid := secure.ValidateTOTP(secret, req.TOTPCode, time.Now()); valid && int64(step) > rec.TOTPLastStep {
					ok = true
					_ = s.st.SetTOTP(r.Context(), rec.ID, rec.TOTPSecret, true, int64(step))
				}
			}
		}
		if !ok {
			s.limiter.fail(key)
			writeError(w, http.StatusUnauthorized, "two-factor authentication required or invalid")
			return
		}
	}
	csrf, err := s.createSession(w, r, rec.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	s.limiter.reset(key)
	_ = s.st.AddAudit(r.Context(), rec.Username, "login", rec.ID, "", s.clientIP(r))
	u := rec.User
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "csrf_token": csrf})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	sess := sessionFrom(r.Context())
	_ = s.st.DeleteSession(r.Context(), sess.ID)
	u := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), u.Username, "logout", u.ID, "", s.clientIP(r))
	s.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request) {
	if s.box == nil {
		writeError(w, http.StatusInternalServerError, "secret key unavailable")
		return
	}
	u := userFrom(r.Context())
	secret, err := secure.GenerateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "generate secret")
		return
	}
	enc, err := s.box.Encrypt(secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "encrypt secret")
		return
	}
	// Store pending encrypted secret (disabled until verified).
	if err := s.st.SetTOTP(r.Context(), u.ID, enc, false, 0); err != nil {
		writeWriteErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret": secret, "otpauth_url": secure.TOTPAuthURL("BlackBox", u.Username, secret),
	})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	u := userFrom(r.Context())
	rec, err := s.st.GetUser(r.Context(), u.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if rec.TOTPSecret == "" || s.box == nil {
		writeError(w, http.StatusBadRequest, "start TOTP setup first")
		return
	}
	secret, err := s.box.Decrypt(rec.TOTPSecret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "decrypt secret")
		return
	}
	step, ok := secure.ValidateTOTP(secret, req.Code, time.Now())
	if !ok {
		writeError(w, http.StatusUnprocessableEntity, "invalid code")
		return
	}
	if err := s.st.SetTOTP(r.Context(), u.ID, rec.TOTPSecret, true, int64(step)); err != nil {
		writeStoreErr(w, err)
		return
	}
	// Generate recovery codes.
	codes := make([]string, 8)
	hashes := make([]string, 8)
	for i := range codes {
		c, _ := secure.HexToken(5)
		codes[i] = c[:5] + "-" + c[5:]
		hashes[i] = secure.HashToken(strings.ReplaceAll(codes[i], "-", ""))
	}
	_ = s.st.SetRecoveryCodes(r.Context(), u.ID, hashes)
	_ = s.st.AddAudit(r.Context(), u.Username, "totp_enabled", u.ID, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "recovery_codes": codes})
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	u := userFrom(r.Context())
	rec, err := s.st.GetUser(r.Context(), u.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !secure.VerifyPassword(req.Password, rec.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	if err := s.st.SetTOTP(r.Context(), u.ID, "", false, 0); err != nil {
		writeStoreErr(w, err)
		return
	}
	_ = s.st.SetRecoveryCodes(r.Context(), u.ID, nil)
	_ = s.st.AddAudit(r.Context(), u.Username, "totp_disabled", u.ID, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.NewPassword) < 10 {
		writeError(w, http.StatusUnprocessableEntity, "new password must be at least 10 characters")
		return
	}
	u := userFrom(r.Context())
	rec, err := s.st.GetUser(r.Context(), u.ID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if !secure.VerifyPassword(req.CurrentPassword, rec.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "current password incorrect")
		return
	}
	hash, err := secure.HashPassword(req.NewPassword, s.argon)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hash password")
		return
	}
	if err := s.st.UpdateUserPassword(r.Context(), u.ID, hash); err != nil {
		writeStoreErr(w, err)
		return
	}
	_ = s.st.DeleteUserSessions(r.Context(), u.ID)
	_ = s.st.AddAudit(r.Context(), u.Username, "password_changed", u.ID, "", s.clientIP(r))
	s.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reauthenticate": true})
}

func writeStoreErr(w http.ResponseWriter, err error) { writeStoreError(w, err) }
func writeWriteErr(w http.ResponseWriter, err error) { writeStoreError(w, err) }

// --- User management ---

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.st.ListUsers(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string   `json:"username"`
		DisplayName string   `json:"display_name"`
		Password    string   `json:"password"`
		Role        string   `json:"role"`
		Hosts       []string `json:"hosts"`
		Groups      []string `json:"groups"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.Password) < 10 {
		writeError(w, http.StatusUnprocessableEntity, "password must be at least 10 characters")
		return
	}
	req.Username = strings.ToLower(strings.TrimSpace(req.Username))
	if req.Username == "" || len(req.Username) > 64 {
		writeError(w, http.StatusUnprocessableEntity, "valid username required")
		return
	}
	hash, err := secure.HashPassword(req.Password, s.argon)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "hash password")
		return
	}
	u, err := s.st.CreateUser(r.Context(), model.User{Username: req.Username, DisplayName: req.DisplayName, Role: req.Role}, hash)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if err := s.st.SetUserScopes(r.Context(), u.ID, req.Hosts, req.Groups); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "user_created", u.ID, "role="+u.Role, s.clientIP(r))
	u.Hosts, u.Groups = req.Hosts, req.Groups
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	var req struct {
		DisplayName *string  `json:"display_name"`
		Role        *string  `json:"role"`
		Disabled    *bool    `json:"disabled"`
		Hosts       []string `json:"hosts"`
		Groups      []string `json:"groups"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	u, err := s.st.UpdateUser(r.Context(), id, req.DisplayName, req.Role, req.Disabled)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if req.Hosts != nil || req.Groups != nil {
		if err := s.st.SetUserScopes(r.Context(), id, req.Hosts, req.Groups); err != nil {
			writeStoreError(w, err)
			return
		}
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "user_updated", id, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	if err := s.st.DeleteUser(r.Context(), id); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "user_deleted", id, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetUserScopes(w http.ResponseWriter, r *http.Request) {
	id := chiURLParam(r, "id")
	var req struct {
		Hosts  []string `json:"hosts"`
		Groups []string `json:"groups"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if err := s.st.SetUserScopes(r.Context(), id, req.Hosts, req.Groups); err != nil {
		writeStoreError(w, err)
		return
	}
	actor := userFrom(r.Context())
	_ = s.st.AddAudit(r.Context(), actor.Username, "user_scopes_updated", id, "", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	entries, err := s.st.ListAudit(r.Context(), parseQueryInt(r, "limit", 200))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}
