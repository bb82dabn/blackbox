package notify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

type captured struct {
	path   string
	body   string
	header http.Header
}

func newNotifyEnv(t *testing.T) (*store.Store, *Dispatcher, *httptest.Server, func() []captured, func(bool)) {
	t.Helper()
	st, err := store.Open(context.Background(), store.Options{Path: filepath.Join(t.TempDir(), "n.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	var mu sync.Mutex
	var reqs []captured
	failMode := false
	var failMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, captured{path: r.URL.Path, body: string(b), header: r.Header.Clone()})
		mu.Unlock()
		failMu.Lock()
		f := failMode
		failMu.Unlock()
		if f || r.URL.Path == "/fail" {
			w.WriteHeader(500)
			_, _ = w.Write([]byte("server error"))
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	d := NewDispatcher(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	getReqs := func() []captured { mu.Lock(); defer mu.Unlock(); return append([]captured(nil), reqs...)}
	setFail := func(f bool) { failMu.Lock(); failMode = f; failMu.Unlock() }
	return st, d, srv, getReqs, setFail
}

func TestWebhookDeliveryDisabledAndRetry(t *testing.T) {
	ctx := context.Background()
	st, d, srv, getReqs, _ := newNotifyEnv(t)
	ch := model.NotificationChannel{Name: "Ops", Type: "webhook", Config: map[string]any{"url": srv.URL + "/hook", "secret": "s3cret"}, Enabled: true, MinSeverity: "warning"}
	if err := st.CreateChannel(ctx, &ch); err != nil {
		t.Fatal(err)
	}
	n := &model.Notification{ChannelID: ch.ID, ChannelName: ch.Name, Title: "Disk full", Body: "Disk reached 99%", Severity: "critical", IncidentID: "inc-1"}
	if err := st.EnqueueNotification(ctx, n); err != nil {
		t.Fatal(err)
	}
	due, err := st.DueNotifications(ctx, time.Now().UTC().UnixMilli()+1000, 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %d err=%v", len(due), err)
	}
	d.deliver(ctx, due[0])
	reqs := getReqs()
	if len(reqs) != 1 || reqs[0].path != "/hook" {
		t.Fatalf("requests = %+v", reqs)
	}
	if reqs[0].header.Get("X-BlackBox-Secret") != "s3cret" {
		t.Fatalf("secret header = %q", reqs[0].header.Get("X-BlackBox-Secret"))
	}
	var payload map[string]any
	_ = json.Unmarshal([]byte(reqs[0].body), &payload)
	if payload["title"] != "Disk full" || payload["severity"] != "critical" || payload["source"] != "blackbox" {
		t.Fatalf("webhook payload = %+v", payload)
	}
	list, _ := st.ListNotifications(ctx, 10)
	if len(list) != 1 || list[0].Status != "sent" || list[0].DeliveredAt == 0 {
		t.Fatalf("notification after send = %+v", list)
	}

	// Disabled channel: never called, marked failed.
	disabled := model.NotificationChannel{Name: "Off", Type: "webhook", Config: map[string]any{"url": srv.URL + "/disabled"}, Enabled: false, MinSeverity: "warning"}
	if err := st.CreateChannel(ctx, &disabled); err != nil {
		t.Fatal(err)
	}
	chNotif := &model.Notification{ChannelID: disabled.ID, ChannelName: disabled.Name, Title: "Should not send", Severity: "warning"}
	_ = st.EnqueueNotification(ctx, chNotif)
	before := len(getReqs())
	d.deliver(ctx, *chNotif)
	if len(getReqs()) != before {
		t.Fatal("disabled channel received an HTTP request")
	}
	after, _ := st.ListNotifications(ctx, 10)
	found := false
	for _, x := range after {
		if x.ID == chNotif.ID {
			found = true
			if x.Status != "failed" || !strings.Contains(x.Error, "disabled") {
				t.Fatalf("disabled notification = %+v", x)
			}
		}
	}
	if !found {
		t.Fatal("disabled notification missing from history")
	}

	// Failing destination: marked failed with attempts and future retry.
	failing := model.NotificationChannel{Name: "Fail", Type: "webhook", Config: map[string]any{"url": srv.URL + "/fail"}, Enabled: true, MinSeverity: "warning"}
	if err := st.CreateChannel(ctx, &failing); err != nil {
		t.Fatal(err)
	}
	fn := &model.Notification{ChannelID: failing.ID, ChannelName: failing.Name, Title: "Fails", Severity: "warning"}
	_ = st.EnqueueNotification(ctx, fn)
	d.deliver(ctx, *fn)
	list, _ = st.ListNotifications(ctx, 10)
	for _, x := range list {
		if x.ID == fn.ID {
			if x.Status != "failed" || x.Attempts != 1 || x.NextAttemptAt <= time.Now().UTC().UnixMilli() || !strings.Contains(x.Error, "500") {
				t.Fatalf("failed notification = %+v", x)
			}
		}
	}
}

func TestChannelTypesSendTest(t *testing.T) {
	ctx := context.Background()
	st, d, srv, getReqs, _ := newNotifyEnv(t)
	mk := func(name, typ string, cfg map[string]any) model.NotificationChannel {
		ch := model.NotificationChannel{Name: name, Type: typ, Config: cfg, Enabled: true, MinSeverity: "warning"}
		if err := st.CreateChannel(ctx, &ch); err != nil {
			t.Fatal(err)
		}
		return ch
	}
	discord := mk("discord", "discord", map[string]any{"url": srv.URL + "/discord"})
	if err := d.SendTest(ctx, discord.ID); err != nil {
		t.Fatalf("discord test: %v", err)
	}
	ntfy := mk("ntfy", "ntfy", map[string]any{"url": srv.URL + "/ntfy", "token": "ntfy-token"})
	if err := d.SendTest(ctx, ntfy.ID); err != nil {
		t.Fatalf("ntfy test: %v", err)
	}
	gotify := mk("gotify", "gotify", map[string]any{"url": srv.URL + "/gotify", "token": "gotify-token"})
	if err := d.SendTest(ctx, gotify.ID); err != nil {
		t.Fatalf("gotify test: %v", err)
	}
	inapp := mk("inapp", "inapp", map[string]any{})
	if err := d.SendTest(ctx, inapp.ID); err != nil {
		t.Fatalf("inapp test: %v", err)
	}
	// Validation errors for incomplete config produce errors, not panics.
	_ = d.SendTest(ctx, "nonexistent")
	reqs := getReqs()
	byPath := map[string]captured{}
	for _, r := range reqs {
		byPath[r.path] = r
	}
	if c, ok := byPath["/discord"]; !ok || !strings.Contains(c.body, "BlackBox test notification") {
		t.Fatalf("discord request = %+v", c)
	}
	if c, ok := byPath["/ntfy"]; !ok || c.header.Get("Authorization") != "Bearer ntfy-token" || c.header.Get("Title") == "" {
		t.Fatalf("ntfy request = %+v", c)
	}
	if c, ok := byPath["/gotify/message"]; !ok || c.header.Get("X-Gotify-Key") != "gotify-token" {
		t.Fatalf("gotify request = %+v", c)
	}
	if len(reqs) != 3 {
		t.Fatalf("expected 3 external requests (inapp sends none), got %d", len(reqs))
	}
}
