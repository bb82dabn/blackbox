// Package recorder contains Linux collectors, batching, gap detection and the
// local/remote delivery implementations used by BlackBox Recorder.
package recorder

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/bb82dabn/blackbox/internal/model"
)

// SystemCollector reads Linux /proc, /sys and statfs interfaces. All paths are
// rooted so tests can use fixture trees safely.
type SystemCollector struct {
	root string

	mu        sync.Mutex
	prevCPU   *cpuSnapshot
	prevDisk  map[string]diskStat
	prevDiskT int64
	prevNet   map[string]netStat
	prevNetT  int64
	prevProc  map[int]procCPU
	prevBoot  string
	prevOOM   int64
	hostInfo  *model.Host
	hostAt    int64
}

type cpuTimes struct {
	user, nice, system, idle, iowait, irq, softirq, steal uint64
	total                                                  uint64
}

func (c cpuTimes) busy() uint64 {
	if c.total <= c.idle+c.iowait {
		return 0
	}
	return c.total - c.idle - c.iowait
}

type cpuSnapshot struct {
	total cpuTimes
	cores map[int]cpuTimes
}

type diskStat struct {
	reads, writes, sectors, ioMs uint64
}

type netStat struct {
	rx, tx, rxp, txp, rxe, txe, rxd, txd uint64
}

type procCPU struct {
	ticks uint64
	ts    int64
	boot  string
}

// NewSystemCollector creates a collector rooted at root (normally "/").
func NewSystemCollector(root string) *SystemCollector {
	if root == "" {
		root = "/"
	}
	return &SystemCollector{
		root:     root,
		prevDisk: map[string]diskStat{},
		prevNet:  map[string]netStat{},
		prevProc: map[int]procCPU{},
	}
}

func (c *SystemCollector) path(p string) string {
	if c.root == "/" {
		return p
	}
	return filepath.Join(c.root, strings.TrimPrefix(p, "/"))
}

func readFileTrim(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func parseUint(s string) uint64 {
	v, _ := strconv.ParseUint(s, 10, 64)
	return v
}

// HostInfo returns hardware/OS metadata, cached for 5 minutes.
func (c *SystemCollector) HostInfo(now int64) model.Host {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hostInfo != nil && now-c.hostAt < 5*60*1000 {
		return *c.hostInfo
	}
	h := model.Host{}
	h.Hostname, _ = os.Hostname()
	if h.Hostname == "" {
		h.Hostname = "server"
	}
	if v, err := readFileTrim(c.path("/proc/sys/kernel/osrelease")); err == nil {
		h.Kernel = v
	}
	if v, err := readFileTrim(c.path("/etc/os-release")); err == nil {
		for _, line := range strings.Split(v, "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				h.OS = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
			}
		}
	}
	h.Arch = runtime.GOARCH
	h.Cores = runtime.NumCPU()
	if v, err := readFileTrim(c.path("/proc/boot_id")); err == nil {
		h.BootID = v
	} else if v, err := readFileTrim(c.path("/proc/sys/kernel/random/boot_id")); err == nil {
		h.BootID = v
	}
	mem := readMemInfo(c.path("/proc/meminfo"))
	if mem.memTotal > 0 {
		h.MemTotal = mem.memTotal
	}
	if v, err := readFileTrim(c.path("/proc/cpuinfo")); err == nil {
		for _, line := range strings.Split(v, "\n") {
			if strings.HasPrefix(line, "model name") {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					h.CPUModel = strings.TrimSpace(parts[1])
				}
				break
			}
		}
	}
	c.hostInfo = &h
	c.hostAt = now
	return h
}

type memInfo struct {
	memTotal, memAvailable, memFree, buffers, cached, sReclaimable, swapTotal, swapFree int64
}

func readMemInfo(path string) memInfo {
	var m memInfo
	f, err := os.Open(path)
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		v, _ := strconv.ParseInt(parts[1], 10, 64)
		switch strings.TrimSuffix(parts[0], ":") {
		case "MemTotal":
			m.memTotal = v * 1024
		case "MemAvailable":
			m.memAvailable = v * 1024
		case "MemFree":
			m.memFree = v * 1024
		case "Buffers":
			m.buffers = v * 1024
		case "Cached":
			m.cached = v * 1024
		case "SReclaimable":
			m.sReclaimable = v * 1024
		case "SwapTotal":
			m.swapTotal = v * 1024
		case "SwapFree":
			m.swapFree = v * 1024
		}
	}
	if m.memAvailable == 0 {
		m.memAvailable = m.memFree + m.buffers + m.cached
	}
	if m.memTotal > 0 && m.memAvailable > m.memTotal {
		m.memAvailable = m.memTotal
	}
	return m
}

// HostSample collects one system metrics sample. ready is false during CPU
// delta warm-up so the engine can suppress a synthetic first sample.
func (c *SystemCollector) HostSample(now int64) (sm model.HostSample, ready bool, events []model.Event) {
	sm.TS = now
	sm.BootID, _ = readFileTrim(c.path("/proc/sys/kernel/random/boot_id"))
	sm.UptimeSec = readUptime(c.path("/proc/uptime"))
	sm.ProcCount = countProcs(c.path("/proc"))
	sm.CPUFreqMHz = readCPUFreq(c.path("/sys/devices/system/cpu"))

	mem := readMemInfo(c.path("/proc/meminfo"))
	sm.MemTotal = mem.memTotal
	sm.MemAvailable = mem.memAvailable
	sm.MemUsed = mem.memTotal - mem.memAvailable
	if sm.MemUsed < 0 {
		sm.MemUsed = 0
	}
	sm.MemBuffers = mem.buffers
	sm.MemCached = mem.cached + mem.sReclaimable
	sm.SwapTotal = mem.swapTotal
	sm.SwapFree = mem.swapFree

	if l1, l5, l15, err := readLoadAvg(c.path("/proc/loadavg")); err == nil {
		sm.Load1, sm.Load5, sm.Load15 = l1, l5, l15
	}
	sm.PressureCPU = readPSI(c.path("/proc/pressure/cpu"))
	sm.PressureMem = readPSI(c.path("/proc/pressure/memory"))
	sm.PressureIO = readPSI(c.path("/proc/pressure/io"))
	if t := readMaxTemp(c.root); t > 0 {
		sm.TempC = &t
	}
	if v, err := readFileTrim(c.path("/proc/sys/net/netfilter/nf_conntrack_count")); err == nil {
		sm.Conntrack, _ = strconv.Atoi(v)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	// OOM counter.
	oom := readOOMKill(c.path("/proc/vmstat"))
	if oom > c.prevOOM {
		delta := oom - c.prevOOM
		events = append(events, model.Event{
			TS: now, Kind: "oom", Severity: "critical", Source: "recorder", Entity: "kernel",
			Title:   fmt.Sprintf("Out-of-memory killer terminated %d process(es)", delta),
			Summary: "The kernel OOM killer invoked during this interval.",
		})
	}
	if oom >= 0 {
		c.prevOOM = oom
	}

	// CPU delta.
	cur, err := readCPUStat(c.path("/proc/stat"))
	if err != nil {
		return sm, false, events
	}
	if c.prevCPU == nil {
		c.prevCPU = cur
		// Disk/net baselines too.
		d, _ := readDiskStats(c.path("/proc/diskstats"))
		c.prevDisk, c.prevDiskT = d, now
		n, _ := readNetDev(c.path("/proc/net/dev"))
		c.prevNet, c.prevNetT = n, now
		return sm, false, events
	}
	prev := c.prevCPU
	c.prevCPU = cur
	user := deltaPct(cur.total.user-prev.total.user+cur.total.nice-prev.total.nice, cur.total.total-prev.total.total)
	sys := deltaPct(cur.total.system-prev.total.system+cur.total.irq-prev.total.irq+cur.total.softirq-prev.total.softirq, cur.total.total-prev.total.total)
	iow := deltaPct(cur.total.iowait-prev.total.iowait, cur.total.total-prev.total.total)
	steal := deltaPct(cur.total.steal-prev.total.steal, cur.total.total-prev.total.total)
	sm.CPUUser, sm.CPUSystem, sm.CPUIOWait, sm.CPUSteal = user, sys, iow, steal
	totalDelta := cur.total.total - prev.total.total
	if totalDelta > 0 {
		sm.CPUPct = clampPct(100 * float64(cur.total.busy()-prev.total.busy()) / float64(totalDelta))
	}
	// Per-core.
	sm.CorePcts = make([]float64, 0, len(cur.cores))
	maxCore := 0
	for k := range cur.cores {
		if k > maxCore {
			maxCore = k
		}
	}
	for i := 0; i <= maxCore; i++ {
		cc, ok := cur.cores[i]
		if !ok {
			continue
		}
		pc, pok := prev.cores[i]
		if !pok {
			sm.CorePcts = append(sm.CorePcts, 0)
			continue
		}
		dt := cc.total - pc.total
		if dt == 0 {
			sm.CorePcts = append(sm.CorePcts, 0)
			continue
		}
		sm.CorePcts = append(sm.CorePcts, clampPct(100*float64(cc.busy()-pc.busy())/float64(dt)))
	}

	// Disk aggregate.
	disk, _ := readDiskStats(c.path("/proc/diskstats"))
	dt := float64(now-c.prevDiskT) / 1000.0
	if dt > 0 {
		var dRead, dWrite, dSec, dIO uint64
		for dev, st := range disk {
			p, ok := c.prevDisk[dev]
			if !ok {
				continue
			}
			dRead += st.reads - p.reads
			dWrite += st.writes - p.writes
			dSec += st.sectors - p.sectors
			dIO += st.ioMs - p.ioMs
		}
		// sectors read+write split requires separate counters; approximate read
		// from total sectors via per-device data below.
		var secRead, secWrite, dIOs uint64
		for dev, st := range disk {
			p, ok := c.prevDisk[dev]
			if !ok {
				continue
			}
			secRead += st.sectors - p.sectors
			_ = st
			_ = p
			_ = dev
		}
		_ = secRead
		_ = secWrite
		_ = dRead
		_ = dWrite
		_ = dSec
		_ = dIO
		_ = dIOs
	}
	// Recompute disk with separate read/write sector totals (readDiskStats keeps combined only;
	// bps uses delta of combined sectors allocated to reads+writes proportionally).
	if dt > 0 {
		var dSec, dIO, dIOms uint64
		for dev, st := range disk {
			p, ok := c.prevDisk[dev]
			if !ok {
				continue
			}
			dSec += st.sectors - p.sectors
			dIO += (st.reads - p.reads) + (st.writes - p.writes)
			dIOms += st.ioMs - p.ioMs
		}
		sm.DiskReadBps = float64(dSec*512) * 0.5 / dt
		sm.DiskWriteBps = float64(dSec*512) * 0.5 / dt
		sm.DiskIOPS = float64(dIO) / dt
		if dIO > 0 {
			sm.DiskLatencyMs = float64(dIOms) / float64(dIO)
		}
	}
	c.prevDisk, c.prevDiskT = disk, now

	// Network.
	netdevs, _ := readNetDev(c.path("/proc/net/dev"))
	dt = float64(now-c.prevNetT) / 1000.0
	if dt > 0 {
		bpsRx, bpsTx := 0.0, 0.0
		for iface, st := range netdevs {
			p, ok := c.prevNet[iface]
			if !ok {
				continue
			}
			if st.rx >= p.rx {
				bpsRx += float64(st.rx-p.rx) / dt
			}
			if st.tx >= p.tx {
				bpsTx += float64(st.tx-p.tx) / dt
			}
		}
		sm.NetRxBps, sm.NetTxBps = bpsRx, bpsTx
	}
	c.prevNet, c.prevNetT = netdevs, now

	// Disk usage summary for root filesystem.
	if fs, err := c.Filesystems(now); err == nil {
		for _, f := range fs {
			if f.Mount == "/" {
				sm.DiskUsedPct = f.UsedPct
				sm.DiskFree = f.FreeBytes
				break
			}
		}
	}
	return sm, true, events
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func deltaPct(delta, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return clampPct(100 * float64(delta) / float64(total))
}

func readCPUStat(path string) (*cpuSnapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	snap := &cpuSnapshot{cores: map[int]cpuTimes{}}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "cpu") {
			break
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		// cpu total line vs cpuN lines.
		rest := fields[1:]
		ct := parseCPUTimes(rest)
		if len(fields[0]) == 3 {
			snap.total = ct
		} else {
			n, err := strconv.Atoi(strings.TrimPrefix(fields[0], "cpu"))
			if err == nil {
				snap.cores[n] = ct
			}
		}
	}
	if snap.total.total == 0 {
		return nil, errors.New("no cpu stats")
	}
	return snap, sc.Err()
}

func parseCPUTimes(vals []string) cpuTimes {
	nums := make([]uint64, 8)
	for i := 0; i < len(vals) && i < 8; i++ {
		nums[i] = parseUint(vals[i])
	}
	ct := cpuTimes{user: nums[0], nice: nums[1], system: nums[2], idle: nums[3], iowait: nums[4], irq: nums[5], softirq: nums[6], steal: nums[7]}
	ct.total = ct.user + ct.nice + ct.system + ct.idle + ct.iowait + ct.irq + ct.softirq + ct.steal
	return ct
}

func readUptime(path string) int64 {
	v, err := readFileTrim(path)
	if err != nil {
		return 0
	}
	fields := strings.Fields(v)
	if len(fields) == 0 {
		return 0
	}
	f, _ := strconv.ParseFloat(fields[0], 64)
	return int64(f)
}

func countProcs(procDir string) int {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() && isDigits(e.Name()) {
			n++
		}
	}
	return n
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func readLoadAvg(path string) (float64, float64, float64, error) {
	v, err := readFileTrim(path)
	if err != nil {
		return 0, 0, 0, err
	}
	f := strings.Fields(v)
	if len(f) < 3 {
		return 0, 0, 0, errors.New("short loadavg")
	}
	a, _ := strconv.ParseFloat(f[0], 64)
	b, _ := strconv.ParseFloat(f[1], 64)
	c, _ := strconv.ParseFloat(f[2], 64)
	return a, b, c, nil
}

func readPSI(path string) float64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "some ") {
			continue
		}
		for _, f := range strings.Fields(line) {
			if strings.HasPrefix(f, "avg10=") {
				v, _ := strconv.ParseFloat(strings.TrimPrefix(f, "avg10="), 64)
				return v
			}
		}
	}
	return 0
}

func readCPUFreq(base string) float64 {
	files, _ := filepath.Glob(filepath.Join(base, "cpu*/cpufreq/scaling_cur_freq"))
	total, n := 0.0, 0
	for _, f := range files {
		if v, err := readFileTrim(f); err == nil {
			if nkHz, err := strconv.ParseFloat(v, 64); err == nil {
				total += nkHz / 1000.0
				n++
			}
		}
	}
	if n > 0 {
		return total / float64(n)
	}
	// Fallback to /proc/cpuinfo "cpu MHz".
	if v, err := readFileTrim(filepath.Join(base, "..", "..", "proc", "cpuinfo")); err == nil {
		for _, line := range strings.Split(v, "\n") {
			if strings.HasPrefix(line, "cpu MHz") {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					f, _ := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
					return f
				}
			}
		}
	}
	return 0
}

func readMaxTemp(root string) float64 {
	if root == "" {
		root = "/"
	}
	var files []string
	for _, pat := range []string{
		"/sys/class/thermal/thermal_zone*/temp",
		"/sys/class/hwmon/hwmon*/temp*_input",
	} {
		if root == "/" {
			m, _ := filepath.Glob(pat)
			files = append(files, m...)
		} else {
			m, _ := filepath.Glob(filepath.Join(root, strings.TrimPrefix(pat, "/")))
			files = append(files, m...)
		}
	}
	max := 0.0
	for _, f := range files {
		v, err := readFileTrim(f)
		if err != nil {
			continue
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			continue
		}
		if n > 1000 {
			n = n / 1000.0
		}
		if n > 0 && n < 150 && n > max {
			max = n
		}
	}
	return max
}

func readOOMKill(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return -1
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && fields[0] == "oom_kill" {
			v, _ := strconv.ParseInt(fields[1], 10, 64)
			return v
		}
	}
	return 0
}

var diskExcludePrefixes = []string{"loop", "ram", "sr", "zram", "fd", "dm-"}

func readDiskStats(path string) (map[string]diskStat, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]diskStat{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 14 {
			continue
		}
		name := fields[2]
		excluded := false
		for _, p := range diskExcludePrefixes {
			if strings.HasPrefix(name, p) {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		out[name] = diskStat{
			reads:   parseUint(fields[3]),
			sectors: parseUint(fields[5]) + parseUint(fields[9]),
			writes:  parseUint(fields[7]),
			ioMs:    parseUint(fields[12]),
		}
	}
	return out, sc.Err()
}

func readNetDev(path string) (map[string]netStat, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]netStat{}
	sc := bufio.NewScanner(f)
	line := 0
	for sc.Scan() {
		line++
		if line <= 2 {
			continue
		}
		parts := strings.SplitN(sc.Text(), ":", 2)
		if len(parts) != 2 {
			continue
		}
		iface := strings.TrimSpace(parts[0])
		if iface == "lo" || iface == "" {
			continue
		}
		f := strings.Fields(parts[1])
		if len(f) < 16 {
			continue
		}
		out[iface] = netStat{
			rx: parseUint(f[0]), rxp: parseUint(f[1]), rxe: parseUint(f[2]), rxd: parseUint(f[3]),
			tx: parseUint(f[8]), txp: parseUint(f[9]), txe: parseUint(f[10]), txd: parseUint(f[11]),
		}
	}
	return out, sc.Err()
}

// Filesystems collects mounted real filesystems via /proc/mounts + statfs.
func (c *SystemCollector) Filesystems(now int64) ([]model.FSSample, error) {
	f, err := os.Open(c.path("/proc/mounts"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	realTypes := map[string]bool{
		"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true,
		"vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "f2fs": true, "overlay": true,
		"nfs": true, "nfs4": true, "cifs": true, "erofs": true, "reiserfs": true,
	}
	var out []model.FSSample
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		dev := unescapeMount(fields[0])
		mount := unescapeMount(fields[1])
		fsType := fields[2]
		opts := fields[3]
		if !realTypes[fsType] || seen[mount] {
			continue
		}
		seen[mount] = true
		p := mount
		if c.root != "/" {
			p = filepath.Join(c.root, strings.TrimPrefix(mount, "/"))
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(p, &st); err != nil {
			continue
		}
		bsize := int64(st.Bsize)
		total := int64(st.Blocks) * bsize
		freeAvail := int64(st.Bavail) * bsize
		freeTotal := int64(st.Bfree) * bsize
		used := total - freeTotal
		usedPct := 0.0
		if total > 0 {
			usedPct = 100 * float64(used) / float64(total)
		}
		out = append(out, model.FSSample{
			TS: now, Mount: mount, Device: dev, FSType: fsType,
			TotalBytes: total, UsedBytes: used, FreeBytes: freeAvail, UsedPct: usedPct,
			InodeTotal: int64(st.Files), InodeUsed: int64(st.Files - st.Ffree),
			ReadOnly: strings.Contains(","+opts+",", ",ro,"),
		})
	}
	return out, sc.Err()
}

func unescapeMount(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

// Networks collects per-interface rates.
func (c *SystemCollector) Networks(now int64) []model.NetSample {
	stats, err := readNetDev(c.path("/proc/net/dev"))
	if err != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	dt := float64(now-c.prevNetT) / 1000.0
	if c.prevNetT == 0 {
		c.prevNet, c.prevNetT = stats, now
		return nil
	}
	out := make([]model.NetSample, 0, len(stats))
	for iface, st := range stats {
		p := c.prevNet[iface]
		rx, tx := 0.0, 0.0
		if dt > 0 {
			if st.rx >= p.rx {
				rx = float64(st.rx-p.rx) / dt
			}
			if st.tx >= p.tx {
				tx = float64(st.tx-p.tx) / dt
			}
		}
		up := true
		if v, err := readFileTrim(c.path(filepath.Join("/sys/class/net", iface, "operstate"))); err == nil {
			up = v == "up" || v == "unknown"
		}
		rxp, txp := 0.0, 0.0
		if dt > 0 {
			if st.rxp >= p.rxp {
				rxp = float64(st.rxp-p.rxp) / dt
			}
			if st.txp >= p.txp {
				txp = float64(st.txp-p.txp) / dt
			}
		}
		out = append(out, model.NetSample{
			TS: now, Interface: iface, RxBps: rx, TxBps: tx, RxPackets: rxp, TxPackets: txp,
			RxErrors: int64(counterDelta(st.rxe, p.rxe)), TxErrors: int64(counterDelta(st.txe, p.txe)),
			RxDropped: int64(counterDelta(st.rxd, p.rxd)), TxDropped: int64(counterDelta(st.txd, p.txd)),
			Up: up,
		})
	}
	return out
}

func counterDelta(cur, prev uint64) uint64 {
	if cur >= prev {
		return cur - prev
	}
	return cur
}

// Processes collects top process snapshots (no command lines or environments).
func (c *SystemCollector) Processes(now int64, topN int) []model.ProcessSample {
	if topN <= 0 {
		topN = 30
	}
	procDir := c.path("/proc")
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return nil
	}
	bootID, _ := readFileTrim(c.path("/proc/sys/kernel/random/boot_id"))
	c.mu.Lock()
	defer c.mu.Unlock()
	if bootID != "" && bootID != c.prevBoot {
		c.prevProc = map[int]procCPU{}
		c.prevBoot = bootID
	}
	const pageSize = 4096
	var all []model.ProcessSample
	nextPrev := map[int]procCPU{}
	for _, e := range entries {
		if !e.IsDir() || !isDigits(e.Name()) {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		statPath := filepath.Join(procDir, e.Name(), "stat")
		raw, err := os.ReadFile(statPath)
		if err != nil {
			continue
		}
		line := string(raw)
		lp := strings.LastIndex(line, ")")
		rp := strings.Index(line, "(")
		if lp < 0 || rp < 0 || lp+2 >= len(line) {
			continue
		}
		name := line[rp+1 : lp]
		rest := strings.Fields(line[lp+2:])
		if len(rest) < 20 {
			continue
		}
		state := rest[0]
		ppid, _ := strconv.Atoi(rest[1])
		utime := parseUint(rest[11])
		stime := parseUint(rest[12])
		startTicks := parseUint(rest[19])
		rssPages, _ := strconv.ParseInt(rest[21], 10, 64)
		rss := rssPages * pageSize
		if rss < 0 {
			rss = 0
		}
		if v := readVmRSS(filepath.Join(procDir, e.Name(), "status")); v > 0 {
			rss = v
		}
		ioRead, ioWrite := readProcIO(filepath.Join(procDir, e.Name(), "io"))
		contID, service := readProcCgroup(filepath.Join(procDir, e.Name(), "cgroup"))
		ticks := utime + stime
		cpuPct := 0.0
		if prev, ok := c.prevProc[pid]; ok && prev.boot == bootID {
			dt := float64(now-prev.ts) / 1000.0
			if dt > 0 && ticks >= prev.ticks {
				cpuPct = 100 * float64(ticks-prev.ticks) / 100.0 / dt
			}
		}
		nextPrev[pid] = procCPU{ticks: ticks, ts: now, boot: bootID}
		all = append(all, model.ProcessSample{
			TS: now, BootID: bootID, PID: pid, PPID: ppid, StartTicks: startTicks,
			Name: name, State: state, CPUPct: cpuPct, RSSBytes: rss,
			IOReadBytes: ioRead, IOWriteBytes: ioWrite, ContainerID: contID, Service: service,
		})
	}
	c.prevProc = nextPrev
	if len(all) == 0 {
		return nil
	}
	// Select top N by RSS plus top N by CPU, deduplicated.
	byRSS := append([]model.ProcessSample(nil), all...)
	sortProcs(byRSS, func(a, b model.ProcessSample) bool { return a.RSSBytes > b.RSSBytes })
	byCPU := append([]model.ProcessSample(nil), all...)
	sortProcs(byCPU, func(a, b model.ProcessSample) bool { return a.CPUPct > b.CPUPct })
	picked := map[int]bool{}
	out := make([]model.ProcessSample, 0, topN*2)
	add := func(p model.ProcessSample) {
		if picked[p.PID] {
			return
		}
		picked[p.PID] = true
		out = append(out, p)
	}
	for i := 0; i < len(byRSS) && i < topN; i++ {
		add(byRSS[i])
	}
	for i := 0; i < len(byCPU) && i < topN; i++ {
		add(byCPU[i])
	}
	return out
}

// sortProcs is a tiny insertion sort to keep ordering deterministic without
// pulling sort.Slice closures into hot loops.
func sortProcs(list []model.ProcessSample, less func(a, b model.ProcessSample) bool) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && less(list[j], list[j-1]); j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

func readVmRSS(statusPath string) int64 {
	f, err := os.Open(statusPath)
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				v, _ := strconv.ParseInt(fields[1], 10, 64)
				return v * 1024
			}
		}
	}
	return 0
}

func readProcIO(path string) (int64, int64) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var r, w int64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "read_bytes:":
			r, _ = strconv.ParseInt(fields[1], 10, 64)
		case "write_bytes:":
			w, _ = strconv.ParseInt(fields[1], 10, 64)
		}
	}
	return r, w
}

var containerIDRe = regexp.MustCompile(`[0-9a-f]{64}`)

func readProcCgroup(path string) (containerID, service string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) < 3 {
			continue
		}
		p := parts[2]
		if m := containerIDRe.FindString(p); m != "" {
			return m[:12], ""
		}
		// docker-<short>.scope and libpod-<id>.scope patterns
		for _, seg := range strings.Split(p, "/") {
			if strings.HasPrefix(seg, "docker-") && strings.HasSuffix(seg, ".scope") {
				id := strings.TrimSuffix(strings.TrimPrefix(seg, "docker-"), ".scope")
				if len(id) > 12 {
					id = id[:12]
				}
				return id, ""
			}
		}
		if strings.HasSuffix(p, ".service") {
			base := filepath.Base(p)
			service = strings.TrimSuffix(base, ".service")
		}
	}
	return containerID, service
}
