package recorder

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/redact"
)

type memCheckpoint struct {
	offset      int64
	inode       int64
	fingerprint string
}

// LogTailer performs opt-in log tailing with redaction and checkpoints.
type LogTailer struct {
	root       string
	configPaths []string
	env        Env
	log        *slog.Logger
	red        *redact.Redactor
	mu         sync.Mutex
	mem        map[string]memCheckpoint
	journal    bool
}

func NewLogTailer(root string, configPaths []string, env Env, logger *slog.Logger) *LogTailer {
	if root == "" {
		root = "/"
	}
	return &LogTailer{
		root:        root,
		configPaths: configPaths,
		env:         env,
		log:         logger,
		red:         redact.NewDefault(),
		mem:         map[string]memCheckpoint{},
	}
}

// SetJournal enables optional systemd journal ingestion.
func (l *LogTailer) SetJournal(enabled bool) { l.journal = enabled }

func (l *LogTailer) sources(ctx context.Context, hostID string) []model.LogSource {
	var out []model.LogSource
	if l.env != nil {
		ls, err := l.env.ListLogSources(ctx, hostID)
		if err == nil {
			for _, s := range ls {
				if s.Enabled {
					out = append(out, s)
				}
			}
		}
	}
	for _, p := range l.configPaths {
		name := filepath.Base(p)
		out = append(out, model.LogSource{ID: "config:" + p, Name: name, Kind: "file", Path: p, Enabled: true})
	}
	return out
}

func (l *LogTailer) checkpoint(ctx context.Context, sourceID string) memCheckpoint {
	if l.env != nil {
		off, ino, fp, err := l.env.GetLogCheckpoint(ctx, sourceID)
		if err == nil {
			return memCheckpoint{offset: off, inode: ino, fingerprint: fp}
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.mem[sourceID]
}

func (l *LogTailer) saveCheckpoint(ctx context.Context, sourceID string, cp memCheckpoint) {
	if l.env != nil {
		_ = l.env.SetLogCheckpoint(ctx, sourceID, cp.offset, cp.inode, cp.fingerprint)
		return
	}
	l.mu.Lock()
	l.mem[sourceID] = cp
	l.mu.Unlock()
}

// Tick reads newly appended complete lines from all configured sources.
func (l *LogTailer) Tick(ctx context.Context, nowMS int64, hostID string) []model.LogEntry {
	var out []model.LogEntry
	for _, src := range l.sources(ctx, hostID) {
		switch src.Kind {
		case "file", "":
			out = append(out, l.tailFile(ctx, nowMS, src)...)
		case "journal":
			if l.journal && src.Path != "" {
				out = append(out, l.journalTick(ctx, nowMS, src)...)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

func (l *LogTailer) tailFile(ctx context.Context, nowMS int64, src model.LogSource) []model.LogEntry {
	path := src.Path
	if path == "" {
		return nil
	}
	actual := path
	if l.root != "/" && strings.HasPrefix(path, "/") {
		actual = filepath.Join(l.root, strings.TrimPrefix(path, "/"))
	}
	fi, err := os.Stat(actual)
	if err != nil || fi.IsDir() {
		return nil
	}
	inode := int64(0)
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		inode = int64(st.Ino)
	}
	cp := l.checkpoint(ctx, src.ID)
	if cp.inode == 0 && cp.offset == 0 && cp.fingerprint == "" {
		// First observation: start at end to avoid re-ingesting history.
		cp = memCheckpoint{offset: fi.Size(), inode: inode}
		l.saveCheckpoint(ctx, src.ID, cp)
		return nil
	}
	if inode != 0 && cp.inode != 0 && inode != cp.inode {
		// Rotated file: read new file from the beginning.
		cp.offset = 0
	}
	if fi.Size() < cp.offset {
		cp.offset = 0
	}
	if fi.Size() == cp.offset {
		cp.inode = inode
		l.saveCheckpoint(ctx, src.ID, cp)
		return nil
	}
	f, err := os.Open(actual)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(cp.offset, io.SeekStart); err != nil {
		return nil
	}
	const maxBytes = 256 * 1024
	const maxLines = 400
	buf := make([]byte, maxBytes)
	n, _ := f.Read(buf)
	if n <= 0 {
		return nil
	}
	chunk := buf[:n]
	lastNL := lastIndexByte(chunk, '\n')
	if lastNL < 0 {
		// Incomplete line longer than buffer or still being written; skip.
		return nil
	}
	complete := chunk[:lastNL+1]
	consumed := int64(lastNL + 1)
	cp.offset += consumed
	cp.inode = inode
	l.saveCheckpoint(ctx, src.ID, cp)

	var out []model.LogEntry
	lines := strings.Split(strings.TrimSuffix(string(complete), "\n"), "\n")
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	baseName := src.Name
	if baseName == "" {
		baseName = filepath.Base(path)
	}
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		red, changed := l.red.RedactLine(line)
		out = append(out, model.LogEntry{
			TS: nowMS, Source: baseName, ContainerID: src.ContainerID,
			Severity: detectSeverity(red), Message: red, Redacted: changed,
		})
	}
	return out
}

func lastIndexByte(b []byte, c byte) int {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] == c {
			return i
		}
	}
	return -1
}

func detectSeverity(line string) string {
	l := strings.ToLower(line)
	switch {
	case strings.Contains(l, " panic") || strings.HasPrefix(l, "panic:") || strings.Contains(l, "emergency") || strings.Contains(l, "fatal"):
		return "emergency"
	case strings.Contains(l, "error") || strings.Contains(l, "failed") || strings.Contains(l, "failure") || strings.Contains(l, "crit"):
		return "critical"
	case strings.Contains(l, "warn"):
		return "warning"
	case strings.Contains(l, "notice"):
		return "notice"
	default:
		return "info"
	}
}

func (l *LogTailer) journalTick(ctx context.Context, nowMS int64, src model.LogSource) []model.LogEntry {
	if _, err := exec.LookPath("journalctl"); err != nil {
		return nil
	}
	cp := l.checkpoint(ctx, src.ID)
	args := []string{"-o", "json", "--no-pager", "-n", "200"}
	if cp.fingerprint != "" {
		args = append(args, "--after-cursor", cp.fingerprint)
	}
	if src.Path != "" && src.Path != "*" {
		args = append(args, "-u", src.Path)
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "journalctl", args...)
	outBytes, err := cmd.Output()
	if err != nil {
		return nil
	}
	var entries []model.LogEntry
	cursor := cp.fingerprint
	sc := bufio.NewScanner(strings.NewReader(string(outBytes)))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var rec map[string]any
		if json.Unmarshal(sc.Bytes(), &rec) != nil {
			continue
		}
		msg, _ := rec["MESSAGE"].(string)
		if msg == "" {
			continue
		}
		ts := nowMS
		if s, ok := rec["__REALTIME_TIMESTAMP"].(string); ok {
			if us, err := parseInt64(s); err == nil && us > 0 {
				ts = us / 1000
			}
		}
		sev := "info"
		if s, ok := rec["PRIORITY"].(string); ok {
			switch s {
			case "0", "1", "2":
				sev = "emergency"
			case "3":
				sev = "critical"
			case "4":
				sev = "warning"
			case "5":
				sev = "notice"
			}
		}
		red, changed := l.red.RedactLine(msg)
		source := src.Name
		if source == "" {
			source = "journal"
		}
		if u, ok := rec["_SYSTEMD_UNIT"].(string); ok && u != "" {
			source = u
		}
		entries = append(entries, model.LogEntry{TS: ts, Source: source, Severity: sev, Message: red, Redacted: changed})
		if c, ok := rec["CURSOR"].(string); ok && c != "" {
			cursor = c
		}
	}
	if cursor != "" {
		cp.fingerprint = cursor
		l.saveCheckpoint(ctx, src.ID, cp)
	}
	return entries
}

func parseInt64(s string) (int64, error) {
	var n int64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, io.ErrUnexpectedEOF
		}
		n = n*10 + int64(s[i]-'0')
	}
	return n, nil
}
