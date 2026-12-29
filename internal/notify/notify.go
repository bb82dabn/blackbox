// Package notify delivers queued notifications to configured destinations
// with retries and at-least-once semantics. Network calls never run inside a
// database transaction.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/smtp"
	"strings"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/store"
)

type Dispatcher struct {
	st      *store.Store
	client  *http.Client
	log     *slog.Logger
	Poll    time.Duration
	Timeout time.Duration
}

func NewDispatcher(st *store.Store, logger *slog.Logger) *Dispatcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &Dispatcher{st: st, client: &http.Client{Timeout: 15 * time.Second}, log: logger, Poll: 5 * time.Second, Timeout: 15 * time.Second}
}

// Run polls for due notifications until ctx is cancelled.
func (d *Dispatcher) Run(ctx context.Context) error {
	t := time.NewTicker(d.Poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			now := time.Now().UTC().UnixMilli()
			due, err := d.st.DueNotifications(ctx, now, 20)
			if err != nil {
				d.log.Warn("notification poll failed", "error", err)
				continue
			}
			for _, n := range due {
				d.deliver(ctx, n)
			}
		}
	}
}

func (d *Dispatcher) deliver(ctx context.Context, n model.Notification) {
	ch, err := d.st.GetChannel(ctx, n.ChannelID)
	if err != nil {
		_ = d.st.MarkNotificationFailed(ctx, n.ID, "channel not found", time.Now().Add(24*time.Hour).UTC().UnixMilli())
		return
	}
	if !ch.Enabled {
		// Never send to disabled destinations; drop from retry cycle.
		_ = d.st.MarkNotificationFailed(ctx, n.ID, "channel disabled", time.Now().Add(24*time.Hour).UTC().UnixMilli())
		return
	}
	cctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	if err := send(cctx, d.client, ch, n.Title, n.Body, n.Severity, n.IncidentID); err != nil {
		attempt := n.Attempts + 1
		backoff := time.Minute << min(attempt, 5)
		if backoff > 30*time.Minute {
			backoff = 30 * time.Minute
		}
		next := time.Now().Add(backoff).UTC().UnixMilli()
		d.log.Warn("notification delivery failed", "id", n.ID, "channel", ch.Name, "type", ch.Type, "error", err)
		_ = d.st.MarkNotificationFailed(ctx, n.ID, truncateErr(err.Error()), next)
		return
	}
	if err := d.st.MarkNotificationSent(ctx, n.ID); err != nil {
		d.log.Warn("mark notification sent failed", "error", err)
	}
}

// SendTest sends a synthetic test message to the channel configuration. This
// is only invoked by an explicit administrator action.
func (d *Dispatcher) SendTest(ctx context.Context, channelID string) error {
	ch, err := d.st.GetChannel(ctx, channelID)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, d.Timeout)
	defer cancel()
	return send(cctx, d.client, ch, "BlackBox test notification", "This is a test notification from BlackBox. Your channel is configured correctly.", "info", "")
}

func send(ctx context.Context, client *http.Client, ch model.NotificationChannel, title, body, severity, incidentID string) error {
	cfg := ch.Config
	str := func(k string) string {
		if cfg == nil {
			return ""
		}
		v, _ := cfg[k].(string)
		return strings.TrimSpace(v)
	}
	switch ch.Type {
	case "inapp":
		return nil
	case "discord":
		url := str("url")
		if url == "" {
			return fmt.Errorf("missing url")
		}
		content := title
		if body != "" {
			content += "\n" + body
		}
		if len(content) > 1900 {
			content = content[:1900] + "…"
		}
		payload := map[string]any{"content": content, "username": "BlackBox"}
		return postJSON(ctx, client, url, payload, nil)
	case "webhook":
		url := str("url")
		if url == "" {
			return fmt.Errorf("missing url")
		}
		payload := map[string]any{
			"source": "blackbox", "title": title, "body": body, "severity": severity,
			"incident_id": incidentID, "sent_at": time.Now().UTC().UnixMilli(),
		}
		headers := map[string]string{"User-Agent": "BlackBox-Notifications/1"}
		if s := str("secret"); s != "" {
			headers["X-BlackBox-Secret"] = s
		}
		return postJSON(ctx, client, url, payload, headers)
	case "ntfy":
		url := str("url")
		if url == "" {
			return fmt.Errorf("missing url")
		}
		headers := map[string]string{
			"Title": title, "Priority": ntfyPriority(severity), "Tags": "blackbox",
		}
		if t := str("token"); t != "" {
			headers["Authorization"] = "Bearer " + t
		}
		return postRaw(ctx, client, url, []byte(body), "text/plain; charset=utf-8", headers)
	case "gotify":
		url := strings.TrimRight(str("url"), "/")
		if url == "" {
			return fmt.Errorf("missing url")
		}
		headers := map[string]string{}
		if t := str("token"); t != "" {
			headers["X-Gotify-Key"] = t
		}
		payload := map[string]any{"title": title, "message": body, "priority": gotifyPriority(severity)}
		return postJSON(ctx, client, url+"/message", payload, headers)
	case "telegram":
		token := str("bot_token")
		chat := str("chat_id")
		if token == "" || chat == "" {
			return fmt.Errorf("missing telegram configuration")
		}
		text := "*" + escapeMarkdown(title) + "*\n" + body
		payload := map[string]any{"chat_id": chat, "text": text, "parse_mode": "Markdown", "disable_web_page_preview": true}
		// Never log this URL (it contains the bot token).
		return postJSON(ctx, client, "https://api.telegram.org/bot"+token+"/sendMessage", payload, nil)
	case "smtp":
		host := str("host")
		port := str("port")
		if port == "" {
			port = "587"
		}
		from := str("from")
		to := strings.Split(str("to"), ",")
		var recipients []string
		for _, r := range to {
			if r = strings.TrimSpace(r); r != "" {
				recipients = append(recipients, r)
			}
		}
		if host == "" || from == "" || len(recipients) == 0 {
			return fmt.Errorf("incomplete smtp configuration")
		}
		username := str("username")
		password := str("password")
		var auth smtp.Auth
		if username != "" {
			auth = smtp.PlainAuth("", username, password, host)
		}
		msg := []byte("From: " + from + "\r\nTo: " + strings.Join(recipients, ", ") + "\r\nSubject: [BlackBox] " + sanitizeHeader(title) +
			"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body + "\r\n")
		addr := host + ":" + port
		// smtp.SendMail has no context; run with deadline enforced via channel.
		done := make(chan error, 1)
		go func() { done <- smtp.SendMail(addr, auth, from, recipients, msg) }()
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	default:
		return fmt.Errorf("unsupported channel type %q", ch.Type)
	}
}

func postJSON(ctx context.Context, client *http.Client, url string, payload any, headers map[string]string) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return postRaw(ctx, client, url, b, "application/json", headers)
}

func postRaw(ctx context.Context, client *http.Client, url string, body []byte, contentType string, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "BlackBox-Notifications/1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("destination returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

func ntfyPriority(sev string) string {
	switch sev {
	case "emergency":
		return "5"
	case "critical":
		return "4"
	case "warning":
		return "3"
	case "notice":
		return "2"
	default:
		return "1"
	}
}

func gotifyPriority(sev string) int {
	switch sev {
	case "emergency":
		return 10
	case "critical":
		return 8
	case "warning":
		return 5
	case "notice":
		return 3
	default:
		return 1
	}
}

func escapeMarkdown(s string) string {
	r := strings.NewReplacer("_", "\\_", "*", "\\*", "[", "\\[", "`", "\\`")
	return r.Replace(s)
}

func sanitizeHeader(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func truncateErr(s string) string {
	if len(s) > 300 {
		return s[:300]
	}
	return s
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
