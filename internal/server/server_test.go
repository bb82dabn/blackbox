package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bb82dabn/blackbox/internal/config"
	"github.com/bb82dabn/blackbox/internal/fleet"
	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/secure"
	"github.com/bb82dabn/blackbox/internal/store"
)

type testEnv struct {
	t      *testing.T
	srv    *httptest.Server
	st     *store.Store
	cfg    config.Config
	server *Server
}

type apiClient struct {
	t    *testing.T
	base string
	hc   *http.Client
	csrf string
}

func newTestEnv(t *testing.T) (*testEnv, *apiClient) {
	t.Helper()
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		t.Fatal(err)
	}
	cfg := config.Load()
	cfg.DataDir = dataDir
	cfg.DBPath = filepath.Join(dataDir, "blackbox.db")
	cfg.SecretKeyPath = filepath.Join(dataDir, "secret.key")
	cfg.SetupTokenFile = filepath.Join(dataDir, "setup.token")
	cfg.BaseURL = "http://blackbox.test"
	cfg.SessionTTL = time.Hour
	cfg.Version = "0.1.0-test"
	ctx := context.Background()
	st, err := store.Open(ctx, store.Options{Path: cfg.DBPath})
	if err != nil {
		t.Fatal(err)
	}
	box, err := secure.LoadOrCreateSecretBox(cfg.SecretKeyPath)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Deps{Config: cfg, Store: st, Box: box, Argon2: secure.TestArgon2Params, Version: cfg.Version})
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		hs.Close()
		_ = st.Close()
	})
	env := &testEnv{t: t, srv: hs, st: st, cfg: cfg, server: srv}
	return env, env.client()
}

func (e *testEnv) client() *apiClient {
	jar, _ := cookiejar.New(nil)
	return &apiClient{t: e.t, base: e.srv.URL, hc: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

func (c *apiClient) req(method, path string, body any, extra map[string]string) (int, []byte, http.Header) {
	c.t.Helper()
	var rdr io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rdr = strings.NewReader(b)
		case []byte:
			rdr = bytes.NewReader(b)
		default:
			raw, err := json.Marshal(body)
			if err != nil {
				c.t.Fatal(err)
			}
			rdr = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.csrf != "" && !strings.HasPrefix(path, "/api/auth/login") && !strings.HasPrefix(path, "/api/setup/init") {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, data, resp.Header
}

func (c *apiClient) reqNoCSRF(method, path string, body any) (int, []byte) {
	c.t.Helper()
	saved := c.csrf
	c.csrf = ""
	defer func() { c.csrf = saved }()
	st, b, _ := c.req(method, path, body, nil)
	return st, b
}

func (c *apiClient) setupAdmin(env *testEnv, username, password string) {
	c.t.Helper()
	tok, err := os.ReadFile(env.cfg.SetupTokenFile)
	if err != nil {
		c.t.Fatalf("read setup token: %v", err)
	}
	st, data, _ := c.req("POST", "/api/setup/init", map[string]any{
		"setup_token": strings.TrimSpace(string(tok)), "username": username, "password": password, "installation_name": "Test Installation",
	}, nil)
	if st != http.StatusCreated {
		c.t.Fatalf("setup init: status %d body %s", st, data)
	}
	var out struct {
		CSRFToken string `json:"csrf_token"`
	}
	_ = json.Unmarshal(data, &out)
	c.csrf = out.CSRFToken
}

func (c *apiClient) login(username, password string) int {
	c.t.Helper()
	st, data, _ := c.req("POST", "/api/auth/login", map[string]any{"username": username, "password": password}, nil)
	if st == http.StatusOK {
		var out struct {
			CSRFToken string `json:"csrf_token"`
		}
		_ = json.Unmarshal(data, &out)
		c.csrf = out.CSRFToken
	}
	return st
}

func (c *apiClient) mustJSON(method, path string, body any, want int) map[string]any {
	c.t.Helper()
	st, data, _ := c.req(method, path, body, nil)
	if st != want {
		c.t.Fatalf("%s %s: status %d, want %d, body %s", method, path, st, want, data)
	}
	var out map[string]any
	if len(data) > 0 {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func TestSetupLoginCSRFAndReload(t *testing.T) {
	env, admin := newTestEnv(t)
	ctx := context.Background()
	// Setup status must not leak the token.
	st, data, _ := admin.req("GET", "/api/setup/status", nil, nil)
	if st != 200 || !strings.Contains(string(data), `"needs_setup":true`) {
		t.Fatalf("setup status %d %s", st, data)
	}
	// Wrong setup token rejected.
	st, _, _ = admin.req("POST", "/api/setup/init", map[string]any{"setup_token": "wrong", "username": "admin", "password": "correct-horse-staple"}, nil)
	if st != http.StatusForbidden {
		t.Fatalf("bad setup token status = %d", st)
	}
	admin.setupAdmin(env, "admin", "correct-horse-staple")
	// Token cannot be reused.
	st, _, _ = admin.req("POST", "/api/setup/init", map[string]any{"setup_token": "anything", "username": "x", "password": "correct-horse-staple"}, nil)
	if st != http.StatusConflict {
		t.Fatalf("second setup status = %d", st)
	}
	// /me returns authenticated user and CSRF token for reloads.
	me := admin.mustJSON("GET", "/api/auth/me", nil, 200)
	if me["authenticated"] != true || me["csrf_token"] == "" {
		t.Fatalf("me = %v", me)
	}
	if me["user"].(map[string]any)["username"] != "admin" {
		t.Fatalf("me user = %v", me["user"])
	}
	// Unsafe request without CSRF is rejected.
	st, _ = admin.reqNoCSRF("PUT", "/api/v1/settings", map[string]any{"installation_name": "Renamed"})
	if st != http.StatusForbidden {
		t.Fatalf("no-csrf status = %d", st)
	}
	// With CSRF it succeeds.
	admin.mustJSON("PUT", "/api/v1/settings", map[string]any{"installation_name": "Renamed"}, 200)
	// Complete setup and verify setup state.
	admin.mustJSON("POST", "/api/setup/complete", map[string]any{}, 200)
	if v, _ := env.st.GetSetting(ctx, store.SetSetupComplete); v != "true" {
		t.Fatalf("setup_complete = %q", v)
	}
	// Logout clears session.
	admin.mustJSON("POST", "/api/auth/logout", nil, 200)
	me2 := admin.mustJSON("GET", "/api/auth/me", nil, 200)
	if me2["authenticated"] != false {
		t.Fatalf("me after logout = %v", me2)
	}
	// Login wrong password then right password.
	if st := admin.login("admin", "wrong-password"); st != http.StatusUnauthorized {
		t.Fatalf("wrong login status = %d", st)
	}
	if st := admin.login("admin", "correct-horse-staple"); st != http.StatusOK {
		t.Fatalf("login status = %d", st)
	}
	// Second client reloads session with existing cookie.
	me3 := admin.mustJSON("GET", "/api/auth/me", nil, 200)
	if me3["csrf_token"] == "" {
		t.Fatal("csrf token missing from me after login")
	}
}

func TestLoginRateLimit(t *testing.T) {
	env, admin := newTestEnv(t)
	admin.setupAdmin(env, "admin", "correct-horse-staple")
	// Reuse another client from the same IP.
	other := env.client()
	for i := 0; i < 10; i++ {
		if st := other.login("admin", "wrong-password"); st != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d", i, st)
		}
	}
	if st := other.login("admin", "correct-horse-staple"); st != http.StatusTooManyRequests {
		t.Fatalf("rate limited login status = %d, want 429", st)
	}
}

func TestRolesHostScopesAndViewerIsolation(t *testing.T) {
	env, admin := newTestEnv(t)
	admin.setupAdmin(env, "admin", "correct-horse-staple")
	admin.mustJSON("POST", "/api/setup/complete", map[string]any{}, 200)
	ctx := context.Background()
	local, err := env.st.GetHost(ctx, env.st.LocalHostID(ctx))
	if err != nil {
		t.Fatal(err)
	}
	// Create a second host with data.
	other := model.Host{ID: "host-b", InstallationID: "inst-b", Hostname: "node-b", DisplayName: "Node B", SourceKind: "fleet-member", Role: "member", CreatedAt: env.st.NowMS(), UpdatedAt: env.st.NowMS()}
	if err := env.st.UpsertHost(ctx, &other); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().UnixMilli()
	seedHostData := func(hostID, logMsg string, incidentTitle string) {
		if _, err := env.st.Ingest(ctx, store.IngestRequest{SourceID: "test-" + hostID, HostID: hostID, Kind: "local", UpdateLiveness: true, Batch: model.Batch{
			Version: 1, ID: "batch-" + hostID, Stream: "s", Seq: 1, SentAt: now,
			Samples: []model.HostSample{{TS: now, CPUPct: 10, MemTotal: 1000, MemAvailable: 500}},
			Logs:    []model.LogEntry{{TS: now, Source: "app", Severity: "warning", Message: logMsg}},
		}}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := env.st.ApplyFinding(ctx, store.Finding{HostID: hostID, DedupeKey: "inc-" + hostID, RuleID: "test", Title: incidentTitle, Category: "test", Severity: "warning", Status: "active", StartTS: now}); err != nil {
			t.Fatal(err)
		}
	}
	seedHostData(local.ID, "local-only-secret-log", "Local incident")
	seedHostData(other.ID, "other-host-secret-log", "Other incident")

	mkUser := func(username, role string, scopes []string) {
		hash, err := secure.HashPassword("viewer-password-123", secure.TestArgon2Params)
		if err != nil {
			t.Fatal(err)
		}
		u, err := env.st.CreateUser(ctx, model.User{Username: username, Role: role}, hash)
		if err != nil {
			t.Fatal(err)
		}
		if len(scopes) > 0 {
			if err := env.st.SetUserScopes(ctx, u.ID, scopes, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	mkUser("scoped-viewer", "viewer", []string{local.ID})
	mkUser("empty-viewer", "viewer", nil)
	mkUser("operator", "operator", []string{local.ID})

	// Scoped viewer sees only local host and cannot reach host-b through any surface.
	viewer := env.client()
	if st := viewer.login("scoped-viewer", "viewer-password-123"); st != 200 {
		t.Fatalf("viewer login %d", st)
	}
	hosts := viewer.mustJSON("GET", "/api/v1/hosts", nil, 200)
	list := hosts["hosts"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != local.ID {
		t.Fatalf("scoped viewer hosts = %v", hosts)
	}
	for _, path := range []string{
		"/api/v1/hosts/host-b", "/api/v1/hosts/host-b/overview", "/api/v1/hosts/host-b/logs",
		"/api/v1/hosts/host-b/series?metric=cpu_pct", "/api/v1/incidents?host=host-b",
		"/api/v1/logs?host=host-b", "/api/v1/reports/export?format=json&host=host-b",
		"/api/v1/stream?host=host-b",
	} {
		st, data, _ := viewer.req("GET", path, nil, nil)
		if st != http.StatusNotFound && st != http.StatusForbidden {
			t.Fatalf("viewer GET %s = %d, want 404/403; body %s", path, st, data)
		}
	}
	// Viewer can read own-scope data but cannot mutate.
	viewer.mustJSON("GET", "/api/v1/hosts/"+local.ID+"/overview", nil, 200)
	if st, _, _ := viewer.req("POST", "/api/v1/hosts/"+local.ID+"/annotations", map[string]any{"ts": now, "label": "test"}, nil); st != http.StatusForbidden {
		t.Fatalf("viewer annotation status = %d", st)
	}
	incs := viewer.mustJSON("GET", "/api/v1/incidents?host="+local.ID, nil, 200)["incidents"].([]any)
	if len(incs) != 1 {
		t.Fatalf("viewer local incidents = %d", len(incs))
	}
	incID := incs[0].(map[string]any)["id"].(string)
	if st, _, _ := viewer.req("PATCH", "/api/v1/incidents/"+incID, map[string]any{"acknowledged": true}, nil); st != http.StatusForbidden {
		t.Fatalf("viewer incident patch status = %d", st)
	}
	// Operator in scope can acknowledge.
	op := env.client()
	if st := op.login("operator", "viewer-password-123"); st != 200 {
		t.Fatalf("operator login %d", st)
	}
	op.mustJSON("PATCH", "/api/v1/incidents/"+incID, map[string]any{"acknowledged": true}, 200)
	if st, _, _ := op.req("PATCH", "/api/v1/incidents/"+incID, map[string]any{"acknowledged": true}, nil); st != 200 {
		t.Fatalf("operator patch status = %d", st)
	}
	// Empty-scope viewer sees no hosts and no incidents.
	empty := env.client()
	if st := empty.login("empty-viewer", "viewer-password-123"); st != 200 {
		t.Fatalf("empty viewer login %d", st)
	}
	eh := empty.mustJSON("GET", "/api/v1/hosts", nil, 200)["hosts"].([]any)
	if len(eh) != 0 {
		t.Fatalf("empty viewer hosts = %d", len(eh))
	}
	if st, data, _ := empty.req("GET", "/api/v1/incidents?host="+local.ID, nil, nil); st != http.StatusNotFound {
		t.Fatalf("empty viewer incident access = %d %s", st, data)
	}
	// Admin sees both hosts.
	ah := admin.mustJSON("GET", "/api/v1/hosts", nil, 200)["hosts"].([]any)
	if len(ah) != 2 {
		t.Fatalf("admin hosts = %d, want 2", len(ah))
	}
}

func TestRecorderTokenIngestAndProtocol(t *testing.T) {
	env, admin := newTestEnv(t)
	admin.setupAdmin(env, "admin", "correct-horse-staple")
	admin.mustJSON("POST", "/api/setup/complete", map[string]any{}, 200)
	ctx := context.Background()
	localID := env.st.LocalHostID(ctx)
	res := admin.mustJSON("POST", "/api/v1/hosts/"+localID+"/recorders", map[string]any{"name": "test-recorder", "kind": "independent"}, 201)
	token := res["token"].(string)
	now := time.Now().UTC().UnixMilli()
	batch := model.Batch{Version: 1, ID: "rec-1", Stream: "recorder", Seq: 1, SentAt: now,
		Samples: []model.HostSample{{TS: now, CPUPct: 33, MemTotal: 1000, MemAvailable: 400}},
		Events:  []model.Event{{ID: "rec-evt", TS: now, Kind: "system", Severity: "notice", Source: "test", Title: "Recorder event"}},
	}
	raw, _ := json.Marshal(batch)
	noAuth := env.client()
	st, data, _ := noAuth.req("POST", "/api/recorder/v1/batches", raw, nil)
	if st != http.StatusUnauthorized {
		t.Fatalf("no token status = %d %s", st, data)
	}
	st, data, _ = noAuth.req("POST", "/api/recorder/v1/batches", raw, map[string]string{"Authorization": "Bearer wrong-token"})
	if st != http.StatusUnauthorized {
		t.Fatalf("bad token status = %d", st)
	}
	st, data, _ = noAuth.req("POST", "/api/recorder/v1/batches", raw, map[string]string{"Authorization": "Bearer " + token, "X-BlackBox-Protocol": "99"})
	if st != http.StatusUpgradeRequired {
		t.Fatalf("protocol mismatch status = %d body %s", st, data)
	}
	st, data, _ = noAuth.req("POST", "/api/recorder/v1/batches", raw, map[string]string{"Authorization": "Bearer " + token})
	if st != 200 {
		t.Fatalf("recorder ingest status = %d body %s", st, data)
	}
	var ack model.BatchAck
	_ = json.Unmarshal(data, &ack)
	if !ack.OK || ack.Duplicate {
		t.Fatalf("ack = %+v", ack)
	}
	// Retry same batch is acknowledged duplicate.
	st, data, _ = noAuth.req("POST", "/api/recorder/v1/batches", raw, map[string]string{"Authorization": "Bearer " + token})
	_ = json.Unmarshal(data, &ack)
	if st != 200 || !ack.Duplicate {
		t.Fatalf("duplicate ack status=%d body=%s", st, data)
	}
	// Same seq different batch is conflict.
	conflict := batch
	conflict.ID = "rec-1-different"
	raw2, _ := json.Marshal(conflict)
	st, data, _ = noAuth.req("POST", "/api/recorder/v1/batches", raw2, map[string]string{"Authorization": "Bearer " + token})
	if st != http.StatusConflict {
		t.Fatalf("conflict status = %d body %s", st, data)
	}
	// Verify sample stored exactly once.
	ser, err := env.st.QuerySeries(ctx, localID, "cpu_pct", "", now-5000, now+5000, 5)
	if err != nil || len(ser.Points) != 1 {
		t.Fatalf("series points = %d err=%v", len(ser.Points), err)
	}
}

func TestFleetEnrollmentApprovalIngestPauseRevoke(t *testing.T) {
	env, admin := newTestEnv(t)
	admin.setupAdmin(env, "admin", "correct-horse-staple")
	admin.mustJSON("POST", "/api/setup/complete", map[string]any{}, 200)
	admin.mustJSON("PUT", "/api/v1/fleet/settings", map[string]any{"fleet_mode": "master"}, 200)

	// Create invitation.
	invRes := admin.mustJSON("POST", "/api/v1/fleet/invitations", map[string]any{"note": "test member"}, 201)
	inv := invRes["invitation"].(map[string]any)
	code := inv["code"].(string)
	if code == "" || inv["verification_phrase"] == "" {
		t.Fatalf("invitation missing code/phrase: %v", inv)
	}
	// Public enrollment begin from member.
	memberClient := env.client()
	pollSecret := "member-poll-secret-value-123456"
	credential := "member-credential-secret-456789"
	payload := map[string]any{
		"invitation_code": code, "installation_id": "inst-m1", "host_id": "host-m1", "hostname": "node1", "name": "Node One",
		"fingerprint": fleet.Fingerprint("inst-m1", "host-m1"), "poll_secret_hash": secure.HashToken(pollSecret),
		"credential_hash": secure.HashToken(credential), "credential_prefix": secure.Prefix(credential), "member_kind": "full",
	}
	st, data, _ := memberClient.req("POST", "/api/fleet/v1/enroll", payload, map[string]string{"X-BlackBox-Protocol": "1"})
	if st != http.StatusCreated {
		t.Fatalf("enroll status = %d body %s", st, data)
	}
	var enr struct {
		ID                 string `json:"id"`
		Status             string `json:"status"`
		VerificationPhrase string `json:"verification_phrase"`
	}
	_ = json.Unmarshal(data, &enr)
	if enr.Status != "pending" || enr.VerificationPhrase == "" {
		t.Fatalf("enrollment response = %+v", enr)
	}
	// Replayed invitation rejected.
	st, data, _ = memberClient.req("POST", "/api/fleet/v1/enroll", payload, nil)
	if st != http.StatusForbidden {
		t.Fatalf("replayed invitation status = %d body %s", st, data)
	}
	// Expired invitation rejected (create directly in store).
	expiredInv, _ := env.st.CreateInvitation(context.Background(), "admin", time.Now().Add(-time.Minute).UnixMilli(), "expired")
	expiredPayload := map[string]any{
		"invitation_code": expiredInv.Code, "installation_id": "inst-exp", "host_id": "host-exp", "hostname": "expired", "fingerprint": "fp-exp",
		"poll_secret_hash": secure.HashToken("poll"), "credential_hash": secure.HashToken("cred"), "credential_prefix": "cred",
	}
	st, _, _ = memberClient.req("POST", "/api/fleet/v1/enroll", expiredPayload, nil)
	if st != http.StatusForbidden {
		t.Fatalf("expired invitation status = %d", st)
	}
	// Poll wrong secret -> 404, right secret -> pending.
	st, _, _ = memberClient.req("GET", "/api/fleet/v1/enroll/"+enr.ID, nil, map[string]string{"Authorization": "Bearer wrong"})
	if st != http.StatusNotFound {
		t.Fatalf("bad poll secret status = %d", st)
	}
	st, data, _ = memberClient.req("GET", "/api/fleet/v1/enroll/"+enr.ID, nil, map[string]string{"Authorization": "Bearer " + pollSecret})
	if st != 200 || !strings.Contains(string(data), `"pending"`) {
		t.Fatalf("poll status = %d body %s", st, data)
	}
	// Unapproved credential cannot ingest or heartbeat.
	now := time.Now().UTC().UnixMilli()
	batch := model.Batch{Version: 1, ID: "m-b1", Stream: "fleet", Seq: 1, SentAt: now,
		Host:    &model.Host{ID: "spoofed-host", Hostname: "node1", DisplayName: "Node One"},
		Samples: []model.HostSample{{TS: now, CPUPct: 45, MemTotal: 1000, MemAvailable: 600}},
		Logs:    []model.LogEntry{{TS: now, Source: "app", Severity: "info", Message: "private log entry"}},
		Processes: []model.ProcessSample{{TS: now, PID: 7, Name: "private-proc"}},
	}
	raw, _ := json.Marshal(batch)
	authHdr := map[string]string{"Authorization": "Bearer " + credential, "X-BlackBox-Protocol": "1"}
	st, data, _ = memberClient.req("POST", "/api/fleet/v1/batches", raw, authHdr)
	if st != http.StatusUnauthorized {
		t.Fatalf("unapproved ingest status = %d body %s", st, data)
	}
	// Viewers/admin list pending enrollments; approve via API.
	enrollments := admin.mustJSON("GET", "/api/v1/fleet/enrollments?status=pending", nil, 200)["enrollments"].([]any)
	if len(enrollments) != 1 {
		t.Fatalf("pending enrollments = %d", len(enrollments))
	}
	member := admin.mustJSON("POST", "/api/v1/fleet/enrollments/"+enr.ID+"/approve", map[string]any{"name": "Node One", "group": "prod", "shared_categories": model.DefaultSharedCategories}, 200)["member"].(map[string]any)
	memberID := member["id"].(string)

	// Approved credential ingests; spoofed host ID ignored; default policy strips logs/processes.
	st, data, _ = memberClient.req("POST", "/api/fleet/v1/batches", raw, authHdr)
	if st != 200 {
		t.Fatalf("approved ingest status = %d body %s", st, data)
	}
	var ack model.BatchAck
	_ = json.Unmarshal(data, &ack)
	if !ack.OK || ack.HostID != "host-m1" {
		t.Fatalf("fleet ack = %+v", ack)
	}
	ctx := context.Background()
	host, err := env.st.GetHost(ctx, "host-m1")
	if err != nil {
		t.Fatalf("member host not created: %v", err)
	}
	if host.Hostname != "node1" {
		t.Fatalf("member host = %+v", host)
	}
	// Spoofed host must not exist.
	if env.st.HostExists(ctx, "spoofed-host") {
		t.Fatal("spoofed host id was created")
	}
	// Sample stored under member host.
	ser, _ := env.st.QuerySeries(ctx, "host-m1", "cpu_pct", "", now-5000, now+5000, 5)
	if len(ser.Points) != 1 {
		t.Fatalf("fleet sample points = %d", len(ser.Points))
	}
	// Logs and processes not shared by default.
	logs, _ := env.st.QueryLogs(ctx, store.LogQuery{HostID: "host-m1", Query: "private"})
	if len(logs) != 0 {
		t.Fatalf("private logs leaked to master: %+v", logs)
	}
	procs, _, _ := env.st.QueryProcessesAt(ctx, "host-m1", now, "name", 10)
	if len(procs) != 0 {
		t.Fatalf("private processes leaked to master: %+v", procs)
	}
	// Duplicate retry: exactly one stored copy.
	st, data, _ = memberClient.req("POST", "/api/fleet/v1/batches", raw, authHdr)
	if st != 200 {
		t.Fatalf("duplicate fleet batch status = %d body %s", st, data)
	}
	ser, _ = env.st.QuerySeries(ctx, "host-m1", "cpu_pct", "", now-5000, now+5000, 5)
	if len(ser.Points) != 1 {
		t.Fatalf("duplicate created extra sample: points=%d", len(ser.Points))
	}
	// Heartbeat and config.
	st, data, _ = memberClient.req("POST", "/api/fleet/v1/heartbeat", map[string]any{"sent_at": time.Now().UTC().UnixMilli(), "version": "0.1.0"}, authHdr)
	if st != 200 || !strings.Contains(string(data), `"ok":true`) {
		t.Fatalf("heartbeat status = %d body %s", st, data)
	}
	st, data, _ = memberClient.req("GET", "/api/fleet/v1/config", nil, authHdr)
	if st != 200 || !strings.Contains(string(data), `"paused":false`) {
		t.Fatalf("config status = %d body %s", st, data)
	}
	// Pause sharing: batch is acknowledged but not persisted.
	admin.mustJSON("PATCH", "/api/v1/fleet/members/"+memberID, map[string]any{"paused": true}, 200)
	now2 := now + 5000
	batch2 := model.Batch{Version: 1, ID: "m-b2", Stream: "fleet", Seq: 2, SentAt: now2,
		Samples: []model.HostSample{{TS: now2, CPUPct: 99, MemTotal: 1000, MemAvailable: 600}},
		Logs:    []model.LogEntry{{TS: now2, Source: "app", Severity: "info", Message: "paused private log"}},
	}
	raw2, _ := json.Marshal(batch2)
	st, data, _ = memberClient.req("POST", "/api/fleet/v1/batches", raw2, authHdr)
	if st != 200 {
		t.Fatalf("paused batch status = %d body %s", st, data)
	}
	ser2, _ := env.st.QuerySeries(ctx, "host-m1", "cpu_pct", "", now2-5000, now2+5000, 5)
	if len(ser2.Points) != 0 {
		t.Fatalf("paused observation persisted: %+v", ser2.Points)
	}
	logs2, _ := env.st.QueryLogs(ctx, store.LogQuery{HostID: "host-m1", Query: "paused"})
	if len(logs2) != 0 {
		t.Fatal("paused log persisted")
	}
	// Protocol mismatch on member endpoint.
	st, _, _ = memberClient.req("GET", "/api/fleet/v1/config", nil, map[string]string{"Authorization": "Bearer " + credential, "X-BlackBox-Protocol": "2"})
	if st != http.StatusUpgradeRequired {
		t.Fatalf("member protocol mismatch status = %d", st)
	}
	// Credential rotation invalidates the old credential and accepts the new one.
	rot := admin.mustJSON("POST", "/api/v1/fleet/members/"+memberID+"/rotate", nil, 200)
	newCred := rot["credential"].(string)
	st, _, _ = memberClient.req("GET", "/api/fleet/v1/config", nil, authHdr)
	if st != http.StatusUnauthorized {
		t.Fatalf("old credential after rotate status = %d", st)
	}
	st, _, _ = memberClient.req("GET", "/api/fleet/v1/config", nil, map[string]string{"Authorization": "Bearer " + newCred, "X-BlackBox-Protocol": "1"})
	if st != 200 {
		t.Fatalf("new credential status = %d", st)
	}
	// Revoke invalidates credential and reports revoked.
	admin.mustJSON("POST", "/api/v1/fleet/members/"+memberID+"/revoke", nil, 200)
	st, data, _ = memberClient.req("GET", "/api/fleet/v1/config", nil, map[string]string{"Authorization": "Bearer " + newCred, "X-BlackBox-Protocol": "1"})
	if st != http.StatusUnauthorized || !strings.Contains(string(data), "revoked") {
		t.Fatalf("revoked credential status = %d body %s", st, data)
	}
	// History is preserved after revocation.
	if !env.st.HostExists(ctx, "host-m1") {
		t.Fatal("host history deleted on revoke")
	}
}

func TestIncidentReportExportAndInvestigate(t *testing.T) {
	env, admin := newTestEnv(t)
	admin.setupAdmin(env, "admin", "correct-horse-staple")
	admin.mustJSON("POST", "/api/setup/complete", map[string]any{}, 200)
	ctx := context.Background()
	hostID := env.st.LocalHostID(ctx)
	now := time.Now().UTC().UnixMilli()
	id, _, err := env.st.ApplyFinding(ctx, store.Finding{HostID: hostID, DedupeKey: "test:incident", RuleID: "test", Title: "Disk full", Category: "disk_space_exhaustion",
		Severity: "critical", Status: "active", StartTS: now - 10*60_000, Confidence: 95,
		Description: "Disk reached 99%", Causes: []model.Cause{{Label: "Backup", Relation: "likely", Confidence: 70, Explanation: "Backup ran before disk filled"}},
		Steps: []string{"Free space"}, Evidence: []model.Evidence{{Kind: "metric", TS: now - 5*60_000, Label: "Disk 99%", Detail: "free=1%", Observed: true, Relation: "confirmed"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"journal", "pdf", "html", "csv"} {
		if format == "journal" {
			format = "json"
		}
		st, data, hdr := admin.req("GET", "/api/v1/incidents/"+id+"/report?format="+format, nil, nil)
		if st != 200 || len(data) < 50 {
			t.Fatalf("incident report %s: status %d len %d", format, st, len(data))
		}
		if format == "pdf" && !strings.HasPrefix(string(data), "%PDF") {
			t.Fatalf("pdf report missing %%PDF header: %q", string(data[:min(10, len(data))]))
		}
		if hdr.Get("Content-Disposition") == "" {
			t.Fatalf("missing content-disposition for %s", format)
		}
	}
	// Report export formats.
	for _, format := range []string{"json", "html", "csv", "pdf"} {
		st, data, _ := admin.req("GET", "/api/v1/reports/export?format="+format+"&kind=health&from="+itoa(now-3600000)+"&to="+itoa(now), nil, nil)
		if st != 200 || len(data) < 30 {
			t.Fatalf("report export %s: status %d len %d", format, st, len(data))
		}
	}
	// Investigate endpoint.
	inv := admin.mustJSON("GET", "/api/v1/hosts/"+hostID+"/investigate?from="+itoa(now-3600000)+"&to="+itoa(now), nil, 200)
	lines := inv["summary"].([]any)
	if len(lines) < 2 {
		t.Fatalf("investigate summary lines = %d", len(lines))
	}
	// Briefing endpoint.
	br := admin.mustJSON("GET", "/api/v1/reports/briefing?host="+hostID, nil, 200)
	if br["greeting"] == "" || br["text"] == "" {
		t.Fatalf("briefing = %v", br)
	}
	// Backup creation via API.
	bk := admin.mustJSON("POST", "/api/v1/backups", nil, 201)["backup"].(map[string]any)
	path := bk["path"].(string)
	if err := store.ValidateBackup(path); err != nil {
		t.Fatalf("backup validation: %v", err)
	}
	list := admin.mustJSON("GET", "/api/v1/backups", nil, 200)["backups"].([]any)
	if len(list) < 1 {
		t.Fatal("backup not listed")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func itoa(n int64) string {
	// simple integer formatting without importing strconv in callers
	return strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(time.UnixMilli(0).Format(""), "", ""), "", "")) + formatInt(n)
}

func formatInt(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [24]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
