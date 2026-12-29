package model

import (
	"errors"
	"fmt"
	"strings"
)

// Category names used for fleet sharing policy and validation.
const (
	CatHealth     = "health"
	CatMetrics    = "metrics"
	CatContainers = "containers"
	CatServices   = "services"
	CatIncidents  = "incidents"
	CatGaps       = "gaps"
	CatProcesses  = "processes"
	CatLogs       = "logs"
	CatChanges    = "changes"
	CatPaths      = "paths"
)

// AllCategories lists every shareable category.
var AllCategories = []string{CatHealth, CatMetrics, CatContainers, CatServices, CatIncidents, CatGaps, CatProcesses, CatLogs, CatChanges, CatPaths}

// DefaultSharedCategories are enabled for new fleet members. Raw logs,
// processes, paths and change details remain local unless explicitly opted in.
var DefaultSharedCategories = []string{CatHealth, CatMetrics, CatContainers, CatServices, CatIncidents, CatGaps}

// NormalizeCategories validates and deduplicates a category list.
func NormalizeCategories(cats []string) ([]string, error) {
	valid := map[string]bool{}
	for _, c := range AllCategories {
		valid[c] = true
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(cats))
	for _, c := range cats {
		c = strings.TrimSpace(strings.ToLower(c))
		if !valid[c] {
			return nil, fmt.Errorf("unknown category %q", c)
		}
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out, nil
}

// BatchLimits bound a single observation batch.
const (
	MaxBatchSamples     = 20000
	MaxBatchEvents      = 5000
	MaxBatchLogs        = 10000
	MaxBatchProcesses   = 20000
	MaxBatchContainers  = 5000
	MaxBatchChanges     = 2000
	MaxBatchGaps        = 1000
	MaxBatchIncidents   = 500
	MaxBatchStringBytes = 8192
)

// Validate performs structural validation of a batch envelope. It does not
// check authentication, policy membership or timestamps against server time.
func (b *Batch) Validate() error {
	if b == nil {
		return errors.New("batch is nil")
	}
	if b.Version != ProtocolVersion {
		return fmt.Errorf("unsupported protocol version %d", b.Version)
	}
	if strings.TrimSpace(b.ID) == "" {
		return errors.New("batch id is required")
	}
	if len(b.ID) > 128 {
		return errors.New("batch id too long")
	}
	if strings.TrimSpace(b.Stream) == "" {
		return errors.New("batch stream is required")
	}
	if len(b.Stream) > 128 {
		return errors.New("batch stream too long")
	}
	if b.Seq < 0 {
		return errors.New("batch sequence must be non-negative")
	}
	if len(b.Samples) > MaxBatchSamples {
		return fmt.Errorf("too many samples (%d > %d)", len(b.Samples), MaxBatchSamples)
	}
	if len(b.Filesystems) > MaxBatchSamples || len(b.Networks) > MaxBatchSamples {
		return errors.New("too many filesystem/network samples")
	}
	if len(b.Processes) > MaxBatchProcesses {
		return errors.New("too many process samples")
	}
	if len(b.Containers) > MaxBatchContainers || len(b.ContainerEv) > MaxBatchContainers {
		return errors.New("too many container records")
	}
	if len(b.Events) > MaxBatchEvents || len(b.Changes) > MaxBatchChanges || len(b.Gaps) > MaxBatchGaps || len(b.Incidents) > MaxBatchIncidents || len(b.Logs) > MaxBatchLogs {
		return errors.New("batch section exceeds limit")
	}
	for i, s := range b.Samples {
		if s.TS <= 0 {
			return fmt.Errorf("sample[%d]: ts required", i)
		}
	}
	for i, l := range b.Logs {
		if l.TS <= 0 {
			return fmt.Errorf("log[%d]: ts required", i)
		}
		if len(l.Message) > MaxBatchStringBytes*8 {
			return fmt.Errorf("log[%d]: message too long", i)
		}
	}
	for i, e := range b.Events {
		if e.TS <= 0 || strings.TrimSpace(e.Title) == "" {
			return fmt.Errorf("event[%d]: ts and title required", i)
		}
		if e.Severity != "" && !ValidSeverity(e.Severity) {
			return fmt.Errorf("event[%d]: invalid severity %q", i, e.Severity)
		}
	}
	for i, c := range b.Changes {
		if c.TS <= 0 || strings.TrimSpace(c.Summary) == "" {
			return fmt.Errorf("change[%d]: ts and summary required", i)
		}
	}
	if b.Heartbeat != nil && b.Heartbeat.SentAt < 0 {
		return errors.New("heartbeat sent_at invalid")
	}
	return nil
}

// ContentCategories returns the categories actually present in the batch.
func (b *Batch) ContentCategories() []string {
	var cats []string
	add := func(cond bool, c string) {
		if cond {
			cats = append(cats, c)
		}
	}
	add(b.Host != nil || b.Heartbeat != nil, CatHealth)
	add(len(b.Samples) > 0 || len(b.Filesystems) > 0 || len(b.Networks) > 0, CatMetrics)
	add(len(b.Containers) > 0 || len(b.ContainerEv) > 0, CatContainers)
	add(len(b.ServiceResults) > 0, CatServices)
	add(len(b.Incidents) > 0, CatIncidents)
	add(len(b.Gaps) > 0, CatGaps)
	add(len(b.Processes) > 0, CatProcesses)
	add(len(b.Logs) > 0, CatLogs)
	add(len(b.Changes) > 0, CatChanges)
	return cats
}

// FilterAllowed strips every section whose category is not allowed and
// rewrites host ids to the authenticated host. It returns a new batch.
func (b *Batch) FilterAllowed(allowed map[string]bool, hostID string) Batch {
	out := Batch{
		Version: b.Version,
		ID:      b.ID,
		Stream:  b.Stream,
		Seq:     b.Seq,
		SentAt:  b.SentAt,
	}
	if allowed[CatHealth] {
		out.Host = b.Host
		out.Heartbeat = b.Heartbeat
		out.Events = append([]Event(nil), b.Events...)
		for i := range out.Events {
			out.Events[i].HostID = hostID
		}
	}
	if allowed[CatMetrics] {
		out.Samples = append([]HostSample(nil), b.Samples...)
		for i := range out.Samples {
			out.Samples[i].HostID = hostID
		}
		out.Filesystems = append([]FSSample(nil), b.Filesystems...)
		for i := range out.Filesystems {
			out.Filesystems[i].HostID = hostID
		}
		out.Networks = append([]NetSample(nil), b.Networks...)
		for i := range out.Networks {
			out.Networks[i].HostID = hostID
		}
	}
	if allowed[CatProcesses] {
		out.Processes = append([]ProcessSample(nil), b.Processes...)
		for i := range out.Processes {
			out.Processes[i].HostID = hostID
		}
	}
	if allowed[CatContainers] {
		out.Containers = append([]ContainerSnapshot(nil), b.Containers...)
		for i := range out.Containers {
			out.Containers[i].HostID = hostID
		}
		out.ContainerEv = append([]ContainerEvent(nil), b.ContainerEv...)
		for i := range out.ContainerEv {
			out.ContainerEv[i].HostID = hostID
		}
	}
	if allowed[CatServices] {
		out.ServiceResults = append([]ServiceCheckResult(nil), b.ServiceResults...)
		for i := range out.ServiceResults {
			out.ServiceResults[i].HostID = hostID
		}
	}
	if allowed[CatIncidents] {
		out.Incidents = append([]Incident(nil), b.Incidents...)
		for i := range out.Incidents {
			out.Incidents[i].HostID = hostID
			out.Incidents[i].OriginHostID = hostID
		}
	}
	if allowed[CatGaps] {
		out.Gaps = append([]Gap(nil), b.Gaps...)
		for i := range out.Gaps {
			out.Gaps[i].HostID = hostID
		}
	}
	if allowed[CatLogs] {
		out.Logs = append([]LogEntry(nil), b.Logs...)
		for i := range out.Logs {
			out.Logs[i].HostID = hostID
		}
	}
	if allowed[CatChanges] {
		out.Changes = append([]Change(nil), b.Changes...)
		for i := range out.Changes {
			out.Changes[i].HostID = hostID
		}
	}
	if allowed[CatPaths] {
		out.DirectoryUsage = append([]DirectoryUsage(nil), b.DirectoryUsage...)
		for i := range out.DirectoryUsage {
			out.DirectoryUsage[i].HostID = hostID
		}
	}
	// Host records embedded in shared batches must always refer to the
	// authenticated host, never a caller-chosen id.
	if out.Host != nil {
		h := *out.Host
		h.ID = hostID
		out.Host = &h
	}
	return out
}
