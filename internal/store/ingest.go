package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/bb82dabn/blackbox/internal/model"
	"github.com/bb82dabn/blackbox/internal/redact"
	"github.com/bb82dabn/blackbox/internal/secure"
)

// IngestRequest is an authenticated observation batch bound to a single host.
type IngestRequest struct {
	SourceID        string
	HostID          string
	Batch           model.Batch
	Allowed         map[string]bool // nil means all categories
	Kind            string          // local, member, recorder
	UpdateLiveness  bool
	AllowHostCreate bool
	Outbox          *OutboxPublish
}

// IngestResult describes what was durably accepted.
type IngestResult struct {
	BatchID     string         `json:"batch_id"`
	Stream      string         `json:"stream"`
	Seq         int64          `json:"seq"`
	Duplicate   bool           `json:"duplicate,omitempty"`
	ReceivedAt  int64          `json:"received_at"`
	HostID      string         `json:"host_id"`
	Accepted    map[string]int `json:"accepted,omitempty"`
	AllowedCats []string       `json:"allowed_categories,omitempty"`
}

// Ingest validates and atomically applies a batch, deduplicating by
// (source_id, stream, seq) and batch id. The caller must have authenticated
// the source and determined the authorized host id and allowed categories.
func (s *Store) Ingest(ctx context.Context, req IngestRequest) (IngestResult, error) {
	b := req.Batch
	if err := b.Validate(); err != nil {
		return IngestResult{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if req.SourceID == "" || req.HostID == "" {
		return IngestResult{}, fmt.Errorf("%w: source and host required", ErrValidation)
	}
	now := s.NowMS()
	if req.Allowed == nil {
		req.Allowed = allCategoriesSet()
	}
	// Structural/filtering happens before the transaction.
	filtered := b.FilterAllowed(req.Allowed, req.HostID)
	res := IngestResult{
		BatchID:    b.ID,
		Stream:     b.Stream,
		Seq:        b.Seq,
		HostID:     req.HostID,
		ReceivedAt: now,
		Accepted:   map[string]int{},
	}
	// Redact logs before persistence (defense in depth; recorder redacts too).
	red := redact.NewDefault()
	for i := range filtered.Logs {
		if filtered.Logs[i].Message == "" {
			continue
		}
		out, changed := red.RedactText(filtered.Logs[i].Message)
		filtered.Logs[i].Message = out
		if changed {
			filtered.Logs[i].Redacted = true
		}
	}

	err := s.withWriteTx(ctx, func(tx *sql.Tx) error {
		// Receipt check inside the transaction.
		var existingBatch string
		var existingAt int64
		err := tx.QueryRowContext(ctx, `SELECT batch_id, received_at FROM ingest_receipts WHERE source_id = ? AND stream = ? AND seq = ?`,
			req.SourceID, b.Stream, b.Seq).Scan(&existingBatch, &existingAt)
		if err == nil {
			if existingBatch == b.ID {
				res.Duplicate = true
				res.ReceivedAt = existingAt
				// Duplicate still refreshes source health.
				if err := touchSourceStreamTx(ctx, tx, req.SourceID, b.Stream, b.Seq, now); err != nil {
					return err
				}
				return nil
			}
			return fmt.Errorf("%w: sequence %d already used by a different batch", ErrConflict, b.Seq)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		// Verify host exists (or create for local bootstrap batches).
		var hostExists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM hosts WHERE id = ?`, req.HostID).Scan(&hostExists); err != nil {
			return err
		}
		if hostExists == 0 {
			if !req.AllowHostCreate {
				return fmt.Errorf("%w: unknown host", ErrForbidden)
			}
			h := filtered.Host
			if h == nil {
				h = &model.Host{ID: req.HostID}
			}
			hc := *h
			hc.ID = req.HostID
			if hc.InstallationID == "" {
				hc.InstallationID = req.HostID
			}
			hc.SourceKind = coalesce(req.Kind, hc.SourceKind, "local")
			hc.CreatedAt = now
			hc.UpdatedAt = now
			if err := upsertHostTx(ctx, tx, &hc); err != nil {
				return err
			}
		}

		// Insert receipt first; if anything below fails the transaction rolls
		// back including the receipt, so retries remain safe.
		if _, err := tx.ExecContext(ctx, `INSERT INTO ingest_receipts(source_id, stream, seq, batch_id, received_at) VALUES(?,?,?,?,?)`,
			req.SourceID, b.Stream, b.Seq, b.ID, now); err != nil {
			return err
		}
		if err := touchSourceStreamTx(ctx, tx, req.SourceID, b.Stream, b.Seq, now); err != nil {
			return err
		}

		if err := applyBatchTx(ctx, tx, req.HostID, &filtered, req, now, res.Accepted); err != nil {
			return err
		}
		if req.Outbox != nil {
			if _, err := enqueueOutboxTx(ctx, tx, *req.Outbox, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return IngestResult{}, err
	}
	return res, nil
}

func coalesce(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func touchSourceStreamTx(ctx context.Context, tx *sql.Tx, sourceID, stream string, seq, now int64) error {
	_, err := tx.ExecContext(ctx, `
INSERT INTO source_streams(source_id, stream, last_seq, last_received_at) VALUES(?,?,?,?)
ON CONFLICT(source_id, stream) DO UPDATE SET
  last_seq = CASE WHEN excluded.last_seq > last_seq THEN excluded.last_seq ELSE last_seq END,
  last_received_at = excluded.last_received_at`, sourceID, stream, seq, now)
	return err
}

func allCategoriesSet() map[string]bool {
	m := map[string]bool{}
	for _, c := range model.AllCategories {
		m[c] = true
	}
	return m
}

// applyBatchTx inserts every allowed section and updates rollups/liveness.
func applyBatchTx(ctx context.Context, tx *sql.Tx, hostID string, b *model.Batch, req IngestRequest, now int64, accepted map[string]int) error {
	lastTS := int64(0)

	if b.Host != nil {
		h := *b.Host
		h.ID = hostID
		if strings.TrimSpace(h.Hostname) == "" {
			h.Hostname = h.DisplayName
		}
		h.UpdatedAt = now
		if err := upsertHostTx(ctx, tx, &h); err != nil {
			return err
		}
		accepted["host"]++
	}

	// Samples
	sampleStmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO host_samples
(host_id, ts, cpu_pct, cpu_user, cpu_system, cpu_iowait, cpu_steal, cpu_freq_mhz, core_pcts_json,
 load1, load5, load15, mem_total, mem_available, mem_used, mem_cached, mem_buffers, swap_total, swap_free,
 pressure_cpu, pressure_mem, pressure_io, proc_count, uptime_sec, temp_c, disk_read_bps, disk_write_bps,
 disk_iops, disk_latency_ms, net_rx_bps, net_tx_bps, disk_used_pct, disk_free_bytes, conntrack, boot_id, synthetic, received_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer sampleStmt.Close()
	for i := range b.Samples {
		sm := &b.Samples[i]
		sm.HostID = hostID
		if sm.TS <= 0 {
			continue
		}
		cores, _ := json.Marshal(nonNilFloats(sm.CorePcts))
		var temp any
		if sm.TempC != nil {
			temp = *sm.TempC
		}
		r, err := sampleStmt.ExecContext(ctx, hostID, sm.TS, sm.CPUPct, sm.CPUUser, sm.CPUSystem, sm.CPUIOWait, sm.CPUSteal,
			sm.CPUFreqMHz, string(cores), sm.Load1, sm.Load5, sm.Load15, sm.MemTotal, sm.MemAvailable, sm.MemUsed,
			sm.MemCached, sm.MemBuffers, sm.SwapTotal, sm.SwapFree, sm.PressureCPU, sm.PressureMem, sm.PressureIO,
			sm.ProcCount, sm.UptimeSec, temp, sm.DiskReadBps, sm.DiskWriteBps, sm.DiskIOPS, sm.DiskLatencyMs,
			sm.NetRxBps, sm.NetTxBps, sm.DiskUsedPct, sm.DiskFree, sm.Conntrack, sm.BootID, boolInt(sm.Synthetic), now)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			accepted["samples"]++
			if sm.TS > lastTS {
				lastTS = sm.TS
			}
			if err := rollupHostSampleTx(ctx, tx, hostID, sm); err != nil {
				return err
			}
		}
	}

	// Filesystems
	fsStmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO fs_samples
(host_id, ts, mount, device, fs_type, total_bytes, used_bytes, free_bytes, used_pct, inode_total, inode_used, read_only, synthetic, received_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer fsStmt.Close()
	for i := range b.Filesystems {
		fs := &b.Filesystems[i]
		fs.HostID = hostID
		if fs.TS <= 0 || fs.Mount == "" {
			continue
		}
		r, err := fsStmt.ExecContext(ctx, hostID, fs.TS, fs.Mount, fs.Device, fs.FSType, fs.TotalBytes, fs.UsedBytes,
			fs.FreeBytes, fs.UsedPct, fs.InodeTotal, fs.InodeUsed, boolInt(fs.ReadOnly), boolInt(fs.Synthetic), now)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			accepted["filesystems"]++
			if fs.TS > lastTS {
				lastTS = fs.TS
			}
			if err := rollupFSMountTx(ctx, tx, hostID, fs); err != nil {
				return err
			}
		}
	}

	// Networks
	netStmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO net_samples
(host_id, ts, interface, rx_bps, tx_bps, rx_packets, tx_packets, rx_errors, tx_errors, rx_dropped, tx_dropped, up, synthetic, received_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer netStmt.Close()
	for i := range b.Networks {
		n := &b.Networks[i]
		n.HostID = hostID
		if n.TS <= 0 || n.Interface == "" {
			continue
		}
		r, err := netStmt.ExecContext(ctx, hostID, n.TS, n.Interface, n.RxBps, n.TxBps, n.RxPackets, n.TxPackets,
			n.RxErrors, n.TxErrors, n.RxDropped, n.TxDropped, boolInt(n.Up), 0, now)
		if err != nil {
			return err
		}
		if cnt, _ := r.RowsAffected(); cnt > 0 {
			accepted["networks"]++
			if n.TS > lastTS {
				lastTS = n.TS
			}
			if err := rollupNetTx(ctx, tx, hostID, n); err != nil {
				return err
			}
		}
	}

	// Processes
	procStmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO process_samples
(host_id, ts, boot_id, pid, ppid, start_ticks, name, state, cpu_pct, rss_bytes, io_read_bytes, io_write_bytes, container_id, service, synthetic, received_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer procStmt.Close()
	for i := range b.Processes {
		p := &b.Processes[i]
		p.HostID = hostID
		if p.TS <= 0 || p.PID <= 0 {
			continue
		}
		st := int64(p.StartTicks)
		if st < 0 {
			continue
		}
		if _, err := procStmt.ExecContext(ctx, hostID, p.TS, p.BootID, p.PID, p.PPID, st, p.Name, p.State,
			p.CPUPct, p.RSSBytes, p.IOReadBytes, p.IOWriteBytes, p.ContainerID, p.Service, boolInt(p.Synthetic), now); err != nil {
			return err
		}
		accepted["processes"]++
		if p.TS > lastTS {
			lastTS = p.TS
		}
	}

	// Containers
	contStmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO container_snapshots
(host_id, ts, container_id, name, image, state, health, exit_code, restart_count, cpu_pct, mem_bytes, mem_limit,
 net_rx_bytes, net_tx_bytes, block_read_bytes, block_write_bytes, oom_killed, compose_project, ports, synthetic, received_at,
 image_id, cpu_limit, restart_policy)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer contStmt.Close()
	for i := range b.Containers {
		c := &b.Containers[i]
		c.HostID = hostID
		if c.TS <= 0 || c.ContainerID == "" {
			continue
		}
		if _, err := contStmt.ExecContext(ctx, hostID, c.TS, c.ContainerID, c.Name, c.Image, c.State, c.Health,
			c.ExitCode, c.RestartCount, c.CPUPct, c.MemBytes, c.MemLimit, c.NetRxBytes, c.NetTxBytes, c.BlockRead,
			c.BlockWrite, boolInt(c.OOMKilled), c.ComposeProj, c.Ports, boolInt(c.Synthetic), now,
			c.ImageID, c.CPULimit, c.RestartPolicy); err != nil {
			return err
		}
		accepted["containers"]++
		if c.TS > lastTS {
			lastTS = c.TS
		}
		if err := rollupContainerTx(ctx, tx, hostID, c); err != nil {
			return err
		}
	}
	ceStmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO container_events
(host_id, ts, container_id, name, action, image, exit_code, severity, summary, synthetic, received_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer ceStmt.Close()
	for i := range b.ContainerEv {
		ce := &b.ContainerEv[i]
		ce.HostID = hostID
		if ce.TS <= 0 || ce.ContainerID == "" || ce.Action == "" {
			continue
		}
		if ce.Severity == "" {
			ce.Severity = "notice"
		}
		if _, err := ceStmt.ExecContext(ctx, hostID, ce.TS, ce.ContainerID, ce.Name, ce.Action, ce.Image, ce.ExitCode,
			ce.Severity, ce.Summary, boolInt(ce.Synthetic), now); err != nil {
			return err
		}
		accepted["container_events"]++
		if ce.TS > lastTS {
			lastTS = ce.TS
		}
	}

	// Events
	evStmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO events
(id, host_id, ts, received_at, kind, severity, source, entity, title, summary, data_json, incident_id, synthetic)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer evStmt.Close()
	for i := range b.Events {
		e := &b.Events[i]
		e.HostID = hostID
		if e.TS <= 0 || e.Title == "" {
			continue
		}
		if e.ID == "" {
			if id, err := secure.HexToken(12); err == nil {
				e.ID = id
			} else {
				return err
			}
		}
		if e.Severity == "" {
			e.Severity = "info"
		}
		if e.Kind == "" {
			e.Kind = "system"
		}
		data := "{}"
		if e.Data != nil {
			if bb, err := json.Marshal(e.Data); err == nil {
				data = string(bb)
			}
		}
		if _, err := evStmt.ExecContext(ctx, e.ID, hostID, e.TS, now, e.Kind, e.Severity, e.Source, e.Entity,
			e.Title, e.Summary, data, e.IncidentID, boolInt(e.Synthetic)); err != nil {
			return err
		}
		accepted["events"]++
		if e.TS > lastTS {
			lastTS = e.TS
		}
	}

	// Logs
	logStmt, err := tx.PrepareContext(ctx, `INSERT INTO log_entries
(host_id, ts, source, severity, message, redacted, synthetic, received_at, container_id)
VALUES (?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer logStmt.Close()
	for i := range b.Logs {
		l := &b.Logs[i]
		l.HostID = hostID
		if l.TS <= 0 || l.Message == "" {
			continue
		}
		if l.Severity == "" {
			l.Severity = "info"
		}
		if _, err := logStmt.ExecContext(ctx, hostID, l.TS, l.Source, l.Severity, l.Message, boolInt(l.Redacted), boolInt(l.Synthetic), now, l.ContainerID); err != nil {
			return err
		}
		accepted["logs"]++
		if l.TS > lastTS {
			lastTS = l.TS
		}
	}

	// Changes
	chStmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO changes
(host_id, ts, kind, entity, summary, before_text, after_text, severity, source, synthetic, entity_id)
VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer chStmt.Close()
	for i := range b.Changes {
		c := &b.Changes[i]
		c.HostID = hostID
		if c.TS <= 0 || c.Summary == "" {
			continue
		}
		if c.Severity == "" {
			c.Severity = "notice"
		}
		if c.Kind == "" {
			c.Kind = "change"
		}
		r, err := chStmt.ExecContext(ctx, hostID, c.TS, c.Kind, c.Entity, c.Summary, c.Before, c.After, c.Severity, c.Source, 0, "")
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			accepted["changes"]++
			if c.TS > lastTS {
				lastTS = c.TS
			}
		}
	}

	// Gaps
	gapStmt, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO gaps
(host_id, start_ts, end_ts, source, reason, expected_samples, observed_samples, synthetic)
VALUES (?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer gapStmt.Close()
	for i := range b.Gaps {
		g := &b.Gaps[i]
		g.HostID = hostID
		if g.StartTS <= 0 || g.EndTS < g.StartTS {
			continue
		}
		if g.Source == "" {
			g.Source = "recorder"
		}
		r, err := gapStmt.ExecContext(ctx, hostID, g.StartTS, g.EndTS, g.Source, g.Reason, g.Expected, g.Observed, 0)
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			accepted["gaps"]++
			if g.EndTS > lastTS {
				lastTS = g.EndTS
			}
		}
	}

	// Service check results
	srStmt, err := tx.PrepareContext(ctx, `INSERT INTO service_check_results
(check_id, host_id, ts, ok, latency_ms, status_code, error, cert_expiry_ts)
VALUES (?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer srStmt.Close()
	for i := range b.ServiceResults {
		r := &b.ServiceResults[i]
		r.HostID = hostID
		if r.CheckID == "" || r.TS <= 0 {
			continue
		}
		if _, err := srStmt.ExecContext(ctx, r.CheckID, hostID, r.TS, boolInt(r.OK), r.LatencyMs, r.StatusCode, r.Error, r.CertExpiryTS); err != nil {
			return err
		}
		accepted["service_results"]++
		if r.TS > lastTS {
			lastTS = r.TS
		}
	}

	// Directory usage
	duStmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO directory_usage
(host_id, ts, path, bytes, file_count, dirs_json) VALUES (?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer duStmt.Close()
	for i := range b.DirectoryUsage {
		d := &b.DirectoryUsage[i]
		d.HostID = hostID
		if d.Path == "" || d.TS <= 0 {
			continue
		}
		dirs, _ := json.Marshal(d.Dirs)
		if _, err := duStmt.ExecContext(ctx, hostID, d.TS, d.Path, d.Bytes, d.FileCount, string(dirs)); err != nil {
			return err
		}
		accepted["directory_usage"]++
		if d.TS > lastTS {
			lastTS = d.TS
		}
	}

	// Incidents pushed by a member (origin-owned).
	for i := range b.Incidents {
		inc := &b.Incidents[i]
		inc.HostID = hostID
		if inc.OriginHostID == "" {
			inc.OriginHostID = hostID
		}
		if err := upsertSyncedIncidentTx(ctx, tx, inc, hostID, now, accepted); err != nil {
			return err
		}
		if inc.StartTS > lastTS {
			lastTS = inc.StartTS
		}
	}

	// Liveness timestamps.
	if req.UpdateLiveness {
		hb := now
		if b.Heartbeat != nil && b.Heartbeat.SentAt > 0 {
			hb = b.Heartbeat.SentAt
			if hb > now+60_000 {
				hb = now
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET last_heartbeat = CASE WHEN last_heartbeat < ? THEN ? ELSE last_heartbeat END,
			last_observation = CASE WHEN last_observation < ? THEN ? ELSE last_observation END,
			updated_at = CASE WHEN updated_at < ? THEN ? ELSE updated_at END WHERE id = ?`,
			hb, hb, lastTS, lastTS, now, now, hostID); err != nil {
			return err
		}
	} else if lastTS > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE hosts SET last_observation = CASE WHEN last_observation < ? THEN ? ELSE last_observation END,
			updated_at = CASE WHEN updated_at < ? THEN ? ELSE updated_at END WHERE id = ?`,
			lastTS, lastTS, now, now, hostID); err != nil {
			return err
		}
	}
	return nil
}

func nonNilFloats(f []float64) []float64 {
	if f == nil {
		return []float64{}
	}
	return f
}

// upsertSyncedIncidentTx merges member-owned incident detection fields while
// preserving master workflow fields (ack, notes, archive). It is used by
// fleet sync only.
func upsertSyncedIncidentTx(ctx context.Context, tx *sql.Tx, inc *model.Incident, hostID string, now int64, accepted map[string]int) error {
	if inc.ID == "" {
		return nil
	}
	causes, _ := json.Marshal(nonNilCauses(inc.Causes))
	steps, _ := json.Marshal(nonNilStrings(inc.Steps))
	cont, _ := json.Marshal(nonNilStrings(inc.AffectedContainers))
	svc, _ := json.Marshal(nonNilStrings(inc.AffectedServices))
	proc, _ := json.Marshal(nonNilStrings(inc.AffectedProcesses))
	dedupe := "sync:" + inc.ID
	_, err := tx.ExecContext(ctx, `
INSERT INTO incidents (id, host_id, origin_host_id, title, category, description, severity, status, start_ts, end_ts,
 detected_ts, updated_ts, confidence, confidence_explanation, causes_json, steps_json, affected_containers_json,
 affected_services_json, affected_processes_json, notes, resolution_notes, acknowledged_at, acknowledged_by, archived_at,
 historical_count, rule_id, group_id, dedupe_key, synthetic, synced_updated_ts)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
 title=excluded.title, category=excluded.category, description=excluded.description,
 severity=excluded.severity, end_ts=excluded.end_ts,
 status=CASE WHEN incidents.status IN ('resolved','archived') AND excluded.status != 'resolved' THEN incidents.status ELSE excluded.status END,
 updated_ts=excluded.updated_ts, confidence=excluded.confidence, confidence_explanation=excluded.confidence_explanation,
 causes_json=CASE WHEN incidents.acknowledged_by != '' THEN incidents.causes_json ELSE excluded.causes_json END,
 steps_json=excluded.steps_json, affected_containers_json=excluded.affected_containers_json,
 affected_services_json=excluded.affected_services_json, affected_processes_json=excluded.affected_processes_json,
 historical_count=excluded.historical_count, rule_id=excluded.rule_id, group_id=excluded.group_id,
 dedupe_key=excluded.dedupe_key, synced_updated_ts=excluded.synced_updated_ts
WHERE excluded.updated_ts >= incidents.updated_ts`,
		inc.ID, hostID, hostID, inc.Title, inc.Category, inc.Description, coalesce(inc.Severity, "warning"), inc.Status,
		inc.StartTS, inc.EndTS, coalesceI64(inc.DetectedTS, now), inc.UpdatedTS, inc.Confidence, inc.ConfidenceExpl,
		string(causes), string(steps), string(cont), string(svc), string(proc), inc.Notes, inc.ResolutionNotes,
		inc.AcknowledgedAt, inc.AcknowledgedBy, inc.ArchivedAt, inc.HistoricalCount, inc.RuleID, inc.GroupID, dedupe,
		boolInt(inc.Synthetic), inc.UpdatedTS)
	if err != nil {
		return err
	}
	accepted["incidents"]++
	for _, ev := range inc.Evidence {
		key := fmt.Sprintf("%s:%d:%s", ev.Kind, ev.TS, ev.Label)
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO incident_evidence
(incident_id, kind, ts, label, detail, ref_id, observed, relation, dedupe_key)
VALUES (?,?,?,?,?,?,?,?,?)`, inc.ID, ev.Kind, ev.TS, ev.Label, ev.Detail, ev.RefID, boolInt(ev.Observed), ev.Relation, key); err != nil {
			return err
		}
	}
	return nil
}

func coalesceI64(v, def int64) int64 {
	if v == 0 {
		return def
	}
	return v
}

func nonNilCauses(c []model.Cause) []model.Cause {
	if c == nil {
		return []model.Cause{}
	}
	return c
}
