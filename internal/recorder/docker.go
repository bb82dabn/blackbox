package recorder

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bb82dabn/blackbox/internal/model"
)

// DockerCollector talks directly to the Docker Engine over its Unix socket
// using an explicit read-only allowlist of GET endpoints. The dashboard never
// receives a proxy to the Docker API.
type DockerCollector struct {
	socket string
	client *http.Client

	mu   sync.Mutex
	last map[string]model.ContainerSnapshot
}

func NewDockerCollector(socket string) (*DockerCollector, error) {
	if socket == "" {
		return nil, errors.New("docker socket not configured")
	}
	if fi, err := os.Stat(socket); err != nil {
		return nil, fmt.Errorf("docker socket unavailable: %w", err)
	} else if fi.IsDir() {
		return nil, errors.New("docker socket path is a directory")
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			return d.DialContext(ctx, "unix", socket)
		},
		DisableCompression: true,
	}
	return &DockerCollector{
		socket: socket,
		client: &http.Client{Transport: tr, Timeout: 10 * time.Second},
		last:   map[string]model.ContainerSnapshot{},
	}, nil
}

func (d *DockerCollector) get(ctx context.Context, path string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("docker api %s: status %d", path, resp.StatusCode)
	}
	if dst == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	return dec.Decode(dst)
}

type dockerContainerListItem struct {
	ID      string   `json:"Id"`
	Names   []string `json:"Names"`
	Image   string   `json:"Image"`
	ImageID string   `json:"ImageID"`
	State   string   `json:"State"`
	Status  string   `json:"Status"`
	Labels  map[string]string `json:"Labels"`
	Ports   []struct {
		PrivatePort int    `json:"PrivatePort"`
		PublicPort  int    `json:"PublicPort"`
		Type        string `json:"Type"`
		IP          string `json:"Ip"`
	} `json:"Ports"`
}

type dockerInspect struct {
	ID           string `json:"Id"`
	Name         string `json:"Name"`
	Image        string `json:"Image"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		ExitCode   int    `json:"ExitCode"`
		OOMKilled  bool   `json:"OOMKilled"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	HostConfig struct {
		Memory        int64  `json:"Memory"`
		NanoCpus      int64  `json:"NanoCpus"`
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
}

type dockerStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage  uint64   `json:"total_usage"`
			PercpuUsage []uint64 `json:"percpu_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     int    `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage    uint64 `json:"usage"`
		Limit    uint64 `json:"limit"`
		Stats    map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
	Networks map[string]struct {
		RxBytes uint64 `json:"rx_bytes"`
		TxBytes uint64 `json:"tx_bytes"`
	} `json:"networks"`
	BlkioStats struct {
		IoServiceBytesRecursive []struct {
			Op    string `json:"op"`
			Value uint64 `json:"value"`
		} `json:"io_service_bytes_recursive"`
	} `json:"blkio_stats"`
}

// CollectStats returns a snapshot of all containers (running and stopped) and
// any state-transition events detected between polls.
func (d *DockerCollector) CollectStats(ctx context.Context, nowMS int64) ([]model.ContainerSnapshot, []model.ContainerEvent, []model.Event) {
	var list []dockerContainerListItem
	if err := d.get(ctx, "/containers/json?all=true", &list); err != nil {
		return nil, nil, nil
	}
	var snaps []model.ContainerSnapshot
	var cev []model.ContainerEvent
	var sev []model.Event
	for _, item := range list {
		id := item.ID
		if len(id) > 12 {
			id = id[:12]
		}
		name := ""
		if len(item.Names) > 0 {
			name = strings.TrimPrefix(item.Names[0], "/")
		}
		var insp dockerInspect
		if err := d.get(ctx, "/containers/"+url.PathEscape(item.ID)+"/json", &insp); err != nil {
			continue
		}
		snap := model.ContainerSnapshot{
			TS: nowMS, ContainerID: id, Name: name, Image: item.Image, ImageID: item.ImageID,
			State: insp.State.Status, ExitCode: insp.State.ExitCode, RestartCount: insp.RestartCount,
			OOMKilled: insp.State.OOMKilled, ComposeProj: item.Labels["com.docker.compose.project"],
			MemLimit: insp.HostConfig.Memory, CPULimit: float64(insp.HostConfig.NanoCpus) / 1e9,
			RestartPolicy: insp.HostConfig.RestartPolicy.Name,
			Ports: formatPorts(item.Ports),
		}
		if snap.State == "" {
			snap.State = item.State
		}
		if insp.State.Health != nil {
			snap.Health = insp.State.Health.Status
		}
		if snap.MemLimit == 0 {
			snap.MemLimit = insp.HostConfig.Memory
		}
		if insp.State.Running {
			var st dockerStats
			if err := d.get(ctx, "/containers/"+url.PathEscape(item.ID)+"/stats?stream=false", &st); err == nil {
				cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage - st.PreCPUStats.CPUUsage.TotalUsage)
				sysDelta := float64(st.CPUStats.SystemCPUUsage - st.PreCPUStats.SystemCPUUsage)
				online := st.CPUStats.OnlineCPUs
				if online == 0 {
					online = len(st.CPUStats.CPUUsage.PercpuUsage)
				}
				if online == 0 {
					online = 1
				}
				if sysDelta > 0 && cpuDelta > 0 {
					snap.CPUPct = (cpuDelta / sysDelta) * float64(online) * 100
				}
				snap.MemBytes = int64(st.MemoryStats.Usage)
				if snap.MemLimit == 0 {
					snap.MemLimit = int64(st.MemoryStats.Limit)
				}
				for _, n := range st.Networks {
					snap.NetRxBytes += int64(n.RxBytes)
					snap.NetTxBytes += int64(n.TxBytes)
				}
				for _, b := range st.BlkioStats.IoServiceBytesRecursive {
					switch strings.ToLower(b.Op) {
					case "read":
						snap.BlockRead += int64(b.Value)
					case "write":
						snap.BlockWrite += int64(b.Value)
					}
				}
			}
		}
		snaps = append(snaps, snap)

		// State transition detection as a fallback when event streaming is
		// unavailable; duplicate actions are suppressed by primary key.
		d.mu.Lock()
		prev, hadPrev := d.last[id]
		d.last[id] = snap
		d.mu.Unlock()
		if hadPrev {
			if prev.State != snap.State {
				action := snap.State
				severity := "notice"
				summary := fmt.Sprintf("Container %s is %s", name, snap.State)
				if snap.State == "exited" || snap.State == "dead" {
					severity = "warning"
					if snap.OOMKilled {
						severity = "critical"
						summary = fmt.Sprintf("Container %s was OOM-killed (exit %d)", name, snap.ExitCode)
					} else {
						summary = fmt.Sprintf("Container %s stopped (exit %d)", name, snap.ExitCode)
					}
				} else if snap.State == "restarting" {
					severity = "warning"
				} else if snap.State == "running" && (prev.State == "exited" || prev.State == "dead" || prev.State == "restarting") {
					summary = fmt.Sprintf("Container %s started", name)
				}
				cev = append(cev, model.ContainerEvent{TS: nowMS, ContainerID: id, Name: name, Action: action,
					Image: snap.Image, ExitCode: snap.ExitCode, Severity: severity, Summary: summary})
				sev = append(sev, model.Event{TS: nowMS, Kind: "container", Severity: severity, Source: "docker",
					Entity: name, Title: summary, Summary: fmt.Sprintf("image=%s state=%s", snap.Image, snap.State)})
			}
			if prev.ImageID != "" && snap.ImageID != "" && prev.ImageID != snap.ImageID {
				cev = append(cev, model.ContainerEvent{TS: nowMS, ContainerID: id, Name: name, Action: "image_changed",
					Image: snap.Image, Severity: "notice", Summary: fmt.Sprintf("Container %s image changed to %s", name, snap.Image)})
				sev = append(sev, model.Event{TS: nowMS, Kind: "change", Severity: "notice", Source: "docker",
					Entity: name, Title: fmt.Sprintf("Docker image changed for %s", name),
					Summary: fmt.Sprintf("image=%s", snap.Image)})
			}
			if prev.Health != "" && snap.Health != "" && prev.Health != snap.Health {
				severity := "notice"
				if snap.Health == "unhealthy" {
					severity = "warning"
				}
				cev = append(cev, model.ContainerEvent{TS: nowMS, ContainerID: id, Name: name, Action: "health_" + snap.Health,
					Image: snap.Image, Severity: severity, Summary: fmt.Sprintf("Container %s health changed %s -> %s", name, prev.Health, snap.Health)})
			}
		}
	}
	return snaps, cev, sev
}

func formatPorts(ports []struct {
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
	IP          string `json:"Ip"`
}) string {
	var parts []string
	for _, p := range ports {
		if p.PublicPort > 0 {
			parts = append(parts, fmt.Sprintf("%d->%d/%s", p.PublicPort, p.PrivatePort, p.Type))
		} else {
			parts = append(parts, fmt.Sprintf("%d/%s", p.PrivatePort, p.Type))
		}
	}
	return strings.Join(parts, ", ")
}

// Health returns whether a container's health check is healthy (or running if
// no health check is configured).
func (d *DockerCollector) Health(ctx context.Context, target string) (bool, error) {
	var insp dockerInspect
	if err := d.get(ctx, "/containers/"+url.PathEscape(target)+"/json", &insp); err != nil {
		return false, err
	}
	if !insp.State.Running {
		return false, nil
	}
	if insp.State.Health != nil {
		return insp.State.Health.Status == "healthy", nil
	}
	return true, nil
}

// RunEvents streams Docker container lifecycle events (read-only /events
// endpoint). Reconnects with backoff. Events are delivered to ch.
func (d *DockerCollector) RunEvents(ctx context.Context, ch chan<- ContainerEventMsg) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := d.streamEvents(ctx, ch)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
		} else {
			backoff = time.Second
		}
	}
}

type dockerEvent struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Time   int64  `json:"time"`
	TimeNano int64 `json:"timeNano"`
	Actor  struct {
		ID         string            `json:"ID"`
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
}

func (d *DockerCollector) streamEvents(ctx context.Context, ch chan<- ContainerEventMsg) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/events?filters="+url.QueryEscape(`{"type":["container"]}`), nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: d.client.Transport}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("docker events status %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var ev dockerEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Type != "container" {
			continue
		}
		action := strings.TrimPrefix(ev.Action, "exec_")
		// Ignore noisy exec/attach actions; keep lifecycle and health.
		switch action {
		case "create", "start", "stop", "die", "kill", "restart", "pause", "unpause", "destroy", "oom", "rename", "update", "health_status":
		default:
			continue
		}
		id := ev.Actor.ID
		if len(id) > 12 {
			id = id[:12]
		}
		name := ev.Actor.Attributes["name"]
		image := ev.Actor.Attributes["image"]
		ts := ev.TimeNano / 1_000_000
		if ts == 0 {
			ts = ev.Time * 1000
		}
		severity := "notice"
		summary := fmt.Sprintf("Container %s: %s", name, action)
		exitCode := 0
		if ec, ok := ev.Actor.Attributes["exitCode"]; ok {
			exitCode, _ = strconv.Atoi(ec)
		}
		switch action {
		case "die", "kill", "oom":
			severity = "warning"
			if action == "oom" {
				severity = "critical"
				summary = fmt.Sprintf("Container %s was OOM-killed", name)
			} else if exitCode != 0 {
				severity = "warning"
				summary = fmt.Sprintf("Container %s stopped (exit %d)", name, exitCode)
			}
		case "restart":
			severity = "warning"
			summary = fmt.Sprintf("Container %s restarted", name)
		case "health_status":
			severity = "warning"
			summary = fmt.Sprintf("Container %s health status changed: %s", name, ev.Action)
		case "start":
			summary = fmt.Sprintf("Container %s started", name)
		case "stop":
			summary = fmt.Sprintf("Container %s stopped", name)
		case "destroy":
			summary = fmt.Sprintf("Container %s removed", name)
		case "update":
			sub := ev.Actor.Attributes["image"]
			_ = sub
			severity = "notice"
			summary = fmt.Sprintf("Container %s configuration updated", name)
		}
		ce := model.ContainerEvent{TS: ts, ContainerID: id, Name: name, Action: action, Image: image,
			ExitCode: exitCode, Severity: severity, Summary: summary}
		var sys *model.Event
		if severity != "notice" || action == "start" || action == "stop" || action == "destroy" || action == "update" {
			se := model.Event{TS: ts, Kind: "container", Severity: severity, Source: "docker", Entity: name,
				Title: summary, Summary: fmt.Sprintf("action=%s image=%s", action, image)}
			sys = &se
		}
		msg := ContainerEventMsg{Event: ce, SysEvent: sys}
		select {
		case ch <- msg:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return sc.Err()
}

var _ = math.Max
