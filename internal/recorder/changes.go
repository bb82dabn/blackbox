package recorder

import (
	"bufio"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
)

type fileMeta struct {
	mtime int64
	size  int64
	ino   uint64
}

// ChangeTracker records metadata-only configuration changes, package
// installations/upgrades, reboots and systemd service state transitions.
type ChangeTracker struct {
	root   string
	paths  []string
	log    *slog.Logger
	mu     sync.Mutex
	seen   map[string]fileMeta
	bootID string
	dpkgOffset int64
	dpkgStarted bool
	services map[string]string
	svcStarted bool
}

var defaultChangePaths = []string{
	"/etc/hosts", "/etc/fstab", "/etc/resolv.conf", "/etc/ssh/sshd_config",
	"/etc/docker/daemon.json", "/etc/systemd/system", "/etc/cron.d", "/etc/crontab",
}

func NewChangeTracker(root string, extra []string, logger *slog.Logger) *ChangeTracker {
	if root == "" {
		root = "/"
	}
	paths := append([]string{}, defaultChangePaths...)
	paths = append(paths, extra...)
	return &ChangeTracker{root: root, paths: uniqueStrings(paths), log: logger, seen: map[string]fileMeta{}, services: map[string]string{}}
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func (c *ChangeTracker) actual(p string) string {
	if c.root == "/" {
		return p
	}
	return filepath.Join(c.root, strings.TrimPrefix(p, "/"))
}

// Tick returns detected changes and important events since the last tick.
func (c *ChangeTracker) Tick(nowMS int64) ([]model.Change, []model.Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var changes []model.Change
	var events []model.Event

	// Reboot detection.
	bootID, _ := readFileTrim(c.actual("/proc/sys/kernel/random/boot_id"))
	if bootID != "" {
		if c.bootID != "" && bootID != c.bootID {
			changes = append(changes, model.Change{TS: nowMS, Kind: "reboot", Entity: "host", Summary: "System reboot detected", Severity: "warning", Source: "recorder"})
			events = append(events, model.Event{TS: nowMS, Kind: "system", Severity: "warning", Source: "recorder", Entity: "host", Title: "System reboot detected", Summary: "Kernel boot id changed"})
		}
		c.bootID = bootID
	}

	// Authorized path metadata (mtime/size/inode only; content is never stored).
	for _, p := range c.paths {
		real := c.actual(p)
		fi, err := os.Stat(real)
		if err != nil {
			// Detect deletion of a previously observed path.
			if _, ok := c.seen[p]; ok {
				delete(c.seen, p)
				changes = append(changes, model.Change{TS: nowMS, Kind: "file_removed", Entity: p, Summary: "Monitored path removed: " + p, Severity: "warning", Source: "recorder"})
			}
			continue
		}
		meta := fileMeta{mtime: fi.ModTime().UnixMilli(), size: fi.Size()}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			meta.ino = st.Ino
		}
		prev, ok := c.seen[p]
		c.seen[p] = meta
		if !ok {
			continue
		}
		if prev.mtime != meta.mtime || prev.size != meta.size || prev.ino != meta.ino {
			changes = append(changes, model.Change{TS: nowMS, Kind: "config_modified", Entity: p,
				Summary: "Configuration path modified: " + p, Severity: "notice", Source: "recorder", EntityID: p})
			events = append(events, model.Event{TS: nowMS, Kind: "change", Severity: "notice", Source: "recorder", Entity: p,
				Title: "Configuration modified: " + p, Summary: "Metadata change detected (mtime/size/inode)"})
		}
	}

	// Package changes (dpkg log tail).
	dchg, dev := c.tailDpkg(nowMS)
	changes = append(changes, dchg...)
	events = append(events, dev...)

	// Systemd service state transitions.
	schg := c.pollSystemd(nowMS)
	changes = append(changes, schg...)
	return changes, events
}

func (c *ChangeTracker) tailDpkg(nowMS int64) ([]model.Change, []model.Event) {
	path := c.actual("/var/log/dpkg.log")
	fi, err := os.Stat(path)
	if err != nil {
		return nil, nil
	}
	if !c.dpkgStarted {
		c.dpkgOffset = fi.Size()
		c.dpkgStarted = true
		return nil, nil
	}
	if fi.Size() < c.dpkgOffset {
		c.dpkgOffset = 0
	}
	if fi.Size() == c.dpkgOffset {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	if _, err := f.Seek(c.dpkgOffset, 0); err != nil {
		return nil, nil
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var changes []model.Change
	var events []model.Event
	const maxLines = 500
	n := 0
	for sc.Scan() && n < maxLines {
		n++
		line := sc.Text()
		c.dpkgOffset += int64(len(line)) + 1
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		// 2024-01-01 12:00:00 install pkg:arch <none> 1.2.3
		// 2024-01-01 12:00:00 upgrade pkg:arch 1.2.2 1.2.3
		action := fields[2]
		if action != "install" && action != "upgrade" && action != "remove" {
			continue
		}
		pkg := fields[3]
		kind := "package"
		severity := "notice"
		summary := "Package " + action + ": " + pkg
		if strings.HasPrefix(pkg, "linux-image") || strings.HasPrefix(pkg, "linux-headers") {
			kind = "kernel"
			summary = "Kernel package " + action + ": " + pkg
			severity = "warning"
		}
		if action == "upgrade" && len(fields) >= 6 {
			summary += " (" + fields[4] + " -> " + fields[5] + ")"
		}
		ch := model.Change{TS: nowMS, Kind: kind, Entity: pkg, Summary: summary, Severity: severity, Source: "dpkg"}
		changes = append(changes, ch)
		events = append(events, model.Event{TS: nowMS, Kind: "change", Severity: severity, Source: "dpkg", Entity: pkg, Title: summary})
	}
	return changes, events
}

func (c *ChangeTracker) pollSystemd(nowMS int64) []model.Change {
	if c.root != "/" {
		return nil
	}
	path, err := exec.LookPath("systemctl")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "list-units", "--type=service", "--all", "--no-legend", "--plain", "--no-pager").Output()
	if err != nil {
		return nil
	}
	cur := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		unit := fields[0]
		state := fields[3]
		cur[unit] = state
	}
	var changes []model.Change
	if !c.svcStarted {
		c.services = cur
		c.svcStarted = true
		return nil
	}
	for unit, state := range cur {
		if prev, ok := c.services[unit]; ok && prev != state {
			sev := "notice"
			if state == "failed" {
				sev = "warning"
			}
			changes = append(changes, model.Change{TS: nowMS, Kind: "service_state", Entity: unit,
				Summary: "Service " + unit + " changed: " + prev + " -> " + state, Severity: sev,
				Before: prev, After: state, Source: "systemd"})
		}
	}
	c.services = cur
	return changes
}
