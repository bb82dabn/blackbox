// Package redact removes common secrets from log lines before they are stored
// or transmitted. Patterns are conservative and deterministic; redaction is
// applied at collection time and again at ingest as defense in depth.
package redact

import (
	"regexp"
	"strings"
)

const Placeholder = "[REDACTED]"

// Rule is a named redaction pattern.
type Rule struct {
	Name        string
	Pattern     *regexp.Regexp
	Replacement string
}

// DefaultRules covers common credential shapes. They are intentionally
// generic and avoid matching ordinary prose/numbers.
var DefaultRules = []Rule{
	{"authorization", regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*)(bearer|basic|token|apikey)\s+[A-Za-z0-9._~+/=-]{6,}`), "${1}" + Placeholder},
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{10,}`), "Bearer " + Placeholder},
	{"basic-auth", regexp.MustCompile(`(?i)\bbasic\s+[A-Za-z0-9+/=]{10,}`), "Basic " + Placeholder},
	{"password-kv", regexp.MustCompile(`(?i)\b(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|client[_-]?secret|private[_-]?key|session[_-]?id)(\s*["']?\s*[:=]\s*["']?)([^\s"'&,;]{4,})`), "${1}${2}" + Placeholder},
	{"url-credentials", regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)([^/\s:@]+):([^/\s@]+)@`), "${1}${2}:" + Placeholder + "@"},
	{"query-secret", regexp.MustCompile(`(?i)([?&](?:token|key|secret|password|access_token|api_key|signature|sig)=)([^&\s"']+)`), "${1}" + Placeholder},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`), Placeholder},
	{"private-key", regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`), Placeholder},
	{"aws-key", regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`), Placeholder},
	{"github-token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})\b`), Placeholder},
	{"slack-token", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`), Placeholder},
	{"openai-key", regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`), Placeholder},
	{"cookie", regexp.MustCompile(`(?i)\b(cookie|set-cookie)\s*:\s*[^\r\n]+`), "${1}: " + Placeholder},
	{"email-header-auth", regexp.MustCompile(`(?i)\b(x-api-key|x-auth-token|proxy-authorization)\s*:\s*[^\r\n]+`), "${1}: " + Placeholder},
}

// Redactor applies an ordered set of rules with a per-line size bound.
type Redactor struct {
	Rules     []Rule
	MaxLine   int
	disabled  bool
}

// NewDefault returns a redactor with built-in rules.
func NewDefault() *Redactor {
	return &Redactor{Rules: DefaultRules, MaxLine: 64 * 1024}
}

// NewDisabled returns a pass-through redactor (used by tests only).
func NewDisabled() *Redactor {
	return &Redactor{disabled: true}
}

// RedactLine returns the redacted line and whether any replacement occurred.
func (r *Redactor) RedactLine(line string) (string, bool) {
	if r == nil || r.disabled {
		return line, false
	}
	changed := false
	if r.MaxLine > 0 && len(line) > r.MaxLine {
		// Bound extremely long lines but keep a marker so operators know.
		line = line[:r.MaxLine] + "…[TRUNCATED]"
		changed = true
	}
	out := line
	for _, rule := range r.Rules {
		next := rule.Pattern.ReplaceAllString(out, rule.Replacement)
		if next != out {
			changed = true
			out = next
		}
	}
	return out, changed
}

// RedactText redacts every line in a multi-line string.
func (r *Redactor) RedactText(text string) (string, bool) {
	if text == "" {
		return text, false
	}
	lines := strings.Split(text, "\n")
	changed := false
	for i, l := range lines {
		nl, c := r.RedactLine(l)
		lines[i] = nl
		changed = changed || c
	}
	return strings.Join(lines, "\n"), changed
}

// RedactString is a convenience wrapper using the default rules.
func RedactString(s string) (string, bool) {
	return NewDefault().RedactLine(s)
}
