package recorder

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
)

// ChecksRunner executes administrator-approved availability checks.
type ChecksRunner struct {
	opts   Options
	docker *DockerCollector
	env    Env
	log    *slog.Logger
	mu     sync.Mutex
	next   map[string]int64
	checks []model.ServiceCheck
	lastRefresh int64
}

func NewChecksRunner(opts Options, docker *DockerCollector, env Env, logger *slog.Logger) *ChecksRunner {
	return &ChecksRunner{opts: opts, docker: docker, env: env, log: logger, next: map[string]int64{}}
}

// Tick runs checks whose interval has elapsed and returns their results.
func (r *ChecksRunner) Tick(ctx context.Context, nowMS int64, hostID string) []model.ServiceCheckResult {
	if r.env == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if nowMS-r.lastRefresh > 30_000 || r.lastRefresh == 0 {
		cs, err := r.env.ListServiceChecks(ctx, hostID)
		if err == nil {
			r.checks = cs
			r.lastRefresh = nowMS
		}
	}
	var out []model.ServiceCheckResult
	for _, c := range r.checks {
		if !c.Enabled {
			continue
		}
		if due, ok := r.next[c.ID]; ok && nowMS < due {
			continue
		}
		interval := int64(c.IntervalSec) * 1000
		if interval < 1000 {
			interval = 30_000
		}
		r.next[c.ID] = nowMS + interval
		res := r.runOne(ctx, c, nowMS)
		res.HostID = hostID
		out = append(out, res)
	}
	return out
}

func (r *ChecksRunner) runOne(ctx context.Context, c model.ServiceCheck, nowMS int64) model.ServiceCheckResult {
	attempts := c.Retries
	if attempts <= 0 {
		attempts = 1
	}
	var last model.ServiceCheckResult
	for i := 0; i < attempts; i++ {
		last = r.perform(ctx, c, nowMS)
		if last.OK {
			return last
		}
		if i+1 < attempts {
			select {
			case <-ctx.Done():
				return last
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	return last
}

func (r *ChecksRunner) perform(ctx context.Context, c model.ServiceCheck, nowMS int64) model.ServiceCheckResult {
	timeout := time.Duration(c.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	res := model.ServiceCheckResult{CheckID: c.ID, TS: nowMS}
	switch c.Kind {
	case "http", "https", "tls_expiry":
		return r.checkHTTP(ctx, c, timeout, res)
	case "tcp":
		start := time.Now()
		d := net.Dialer{Timeout: timeout}
		conn, err := d.DialContext(ctx, "tcp", c.Target)
		res.LatencyMs = float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			res.Error = trimErr(err)
			return res
		}
		_ = conn.Close()
		res.OK = true
		return r.threshold(c, res)
	case "dns":
		start := time.Now()
		lctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		addrs, err := net.DefaultResolver.LookupHost(lctx, c.Target)
		res.LatencyMs = float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			res.Error = trimErr(err)
			return res
		}
		if len(addrs) == 0 {
			res.Error = "no records"
			return res
		}
		res.OK = true
		return r.threshold(c, res)
	case "systemd":
		start := time.Now()
		sctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		cmd := exec.CommandContext(sctx, "systemctl", "is-active", c.Target)
		out, err := cmd.Output()
		res.LatencyMs = float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil || strings.TrimSpace(string(out)) != "active" {
			res.Error = fmt.Sprintf("unit not active: %s", strings.TrimSpace(string(out)))
			return res
		}
		res.OK = true
		return r.threshold(c, res)
	case "docker_health":
		if r.docker == nil {
			res.Error = "docker integration unavailable"
			return res
		}
		ok, err := r.docker.Health(ctx, c.Target)
		if err != nil {
			res.Error = trimErr(err)
			return res
		}
		res.OK = ok
		if !ok {
			res.Error = "unhealthy"
		}
		return res
	default:
		res.Error = "unsupported check kind"
		return res
	}
}

func (r *ChecksRunner) threshold(c model.ServiceCheck, res model.ServiceCheckResult) model.ServiceCheckResult {
	if res.OK && c.ResponseThresholdMs > 0 && res.LatencyMs > float64(c.ResponseThresholdMs) {
		res.OK = false
		res.Error = fmt.Sprintf("response time %.0fms exceeded threshold %dms", res.LatencyMs, c.ResponseThresholdMs)
	}
	return res
}

func (r *ChecksRunner) checkHTTP(ctx context.Context, c model.ServiceCheck, timeout time.Duration, res model.ServiceCheckResult) model.ServiceCheckResult {
	raw := c.Target
	if c.Kind == "tls_expiry" && !strings.HasPrefix(raw, "https://") && !strings.HasPrefix(raw, "http://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		res.Error = "invalid URL"
		return res
	}
	// Only follow redirects to the same host and only to http/https.
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			if req.URL.Host != u.Host || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
				return errors.New("redirect to unapproved destination")
			}
			return nil
		},
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
			DialContext:     (&net.Dialer{Timeout: timeout}).DialContext,
		},
	}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		res.Error = trimErr(err)
		return res
	}
	req.Header.Set("User-Agent", "BlackBox-Checks/1")
	resp, err := client.Do(req)
	res.LatencyMs = float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		res.Error = trimErr(err)
		return res
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	res.StatusCode = resp.StatusCode
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		res.CertExpiryTS = resp.TLS.PeerCertificates[0].NotAfter.UnixMilli()
	}
	if c.Kind == "tls_expiry" {
		if res.CertExpiryTS == 0 {
			res.Error = "no TLS certificate"
			return res
		}
		// Treat as OK while the certificate is valid; analyzer flags expiry.
		res.OK = true
		return res
	}
	want := c.ExpectedStatus
	if want <= 0 {
		res.OK = resp.StatusCode >= 200 && resp.StatusCode < 400
	} else {
		res.OK = resp.StatusCode == want
	}
	if !res.OK {
		res.Error = fmt.Sprintf("unexpected status %d", resp.StatusCode)
	}
	return r.threshold(c, res)
}

func trimErr(err error) string {
	s := err.Error()
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}
