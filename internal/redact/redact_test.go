package redact

import (
	"strings"
	"testing"
)

func TestDefaultRedactionRules(t *testing.T) {
	r := NewDefault()
	cases := []struct {
		name, in, mustNotContain string
	}{
		{"password kv", `connecting with password=hunter2secret`, "hunter2secret"},
		{"json password", `{"password":"s3cr3t-value","user":"bob"}`, "s3cr3t-value"},
		{"authorization bearer", `Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payloadvalue.signaturevalue`, "payloadvalue"},
		{"url credentials", `https://admin:topsecretpass@db.example.com:5432/app`, "topsecretpass"},
		{"query token", `GET /api?token=abc123secretkey&x=1`, "abc123secretkey"},
		{"api key", `api_key=sk-live-0123456789abcdef`, "sk-live-0123456789abcdef"},
		{"aws key", `AKIAIOSFODNN7EXAMPLE`, "AKIAIOSFODNN7EXAMPLE"},
		{"github token", `token=ghp_abcdefghijklmnopqrstuvwxyz0123456789`, "ghp_abcdefghijklmnopqrstuvwxyz0123456789"},
		{"slack token", `xoxb-1234567890-abcdefghij`, "xoxb-1234567890-abcdefghij"},
		{"jwt", `eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.abcdefghijklmnopqrstuvwxyz`, "eyJzdWIiOiIxMjM0NTY3ODkwIn0"},
		{"private key", "-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----", "MIIEowIBAAKCAQEA"},
		{"cookie", `Cookie: session=abcdef123456; theme=dark`, "abcdef123456"},
		{"x-api-key header", `X-API-Key: mysecretapikeyvalue`, "mysecretapikeyvalue"},
		{"openai key", `sk-abcdefghijklmnopqrstuvwxyz123456`, "sk-abcdefghijklmnopqrstuvwxyz123456"},
	}
	for _, c := range cases {
		out, changed := r.RedactLine(c.in)
		if !changed {
			t.Errorf("%s: expected redaction for %q", c.name, c.in)
		}
		if strings.Contains(out, c.mustNotContain) {
			t.Errorf("%s: secret leaked in %q", c.name, out)
		}
		if !strings.Contains(out, Placeholder) && !strings.Contains(out, "******") && !strings.Contains(out, "hunter") {
			// Placeholder expected somewhere unless replaced by prefix.
			if !strings.Contains(out, "[REDACTED]") {
				t.Errorf("%s: missing placeholder: %q", c.name, out)
			}
		}
	}
}

func TestSafeLinesUnchanged(t *testing.T) {
	r := NewDefault()
	safe := []string{
		"2026-01-01T03:47:00Z backup completed successfully in 42 seconds",
		"systemd[1]: Started nginx.service.",
		"GET /healthz HTTP/1.1 200 2ms",
		"disk usage reached 91% on /srv/media",
	}
	for _, line := range safe {
		out, changed := r.RedactLine(line)
		if changed || out != line {
			t.Errorf("safe line modified: %q -> %q", line, out)
		}
	}
}

func TestRedactTextAndTruncation(t *testing.T) {
	r := NewDefault()
	in := "line one password=abc123secret\nline two ok"
	out, changed := r.RedactText(in)
	if !changed || strings.Contains(out, "abc123secret") || !strings.Contains(out, "line two ok") {
		t.Fatalf("multiline redaction failed: %q", out)
	}
	r2 := &Redactor{Rules: DefaultRules, MaxLine: 32}
	long, changed := r2.RedactLine(strings.Repeat("a", 100))
	if !changed || len(long) > 64 || !strings.Contains(long, "TRUNCATED") {
		t.Fatalf("truncation failed: len=%d %q", len(long), long)
	}
	disabled := NewDisabled()
	if out, changed := disabled.RedactLine("password=secretvalue"); changed || out != "password=secretvalue" {
		t.Fatal("disabled redactor modified input")
	}
}
