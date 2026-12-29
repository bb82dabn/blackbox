# Changelog

All notable changes to BlackBox are documented in this file. Format loosely
follows Keep a Changelog; versions follow semantic versioning once released.

## [Unreleased] — 0.1.0

Initial release candidate.

### Added

- **Core**: Go + Chi REST API, SQLite (WAL, pure-Go `modernc.org/sqlite`),
  embedded checksummed migrations, exclusive data-directory lock, single-writer
  pool + read-only reader pool, structured `slog` logging, graceful shutdown.
- **Recorder**: Linux collectors for CPU (aggregate/per-core/user/system/iowait/
  steal/frequency/load/PSI), memory/swap/PSI, temperature sensors, diskstats
  throughput/IOPS/latency, filesystems (capacity/inodes), network interfaces
  (bytes/packets/errors/drops/up), top-N process snapshots keyed by
  PID+start ticks+boot ID (no command lines/environments), OOM counter events,
  gap detection, opt-in file log tailing with redaction + checkpoints +
  rotation, optional systemd journal tailing, authorized service checks
  (HTTP/HTTPS/TCP/DNS/systemd/Docker health/TLS expiry), metadata-only change
  tracking (authorized paths, dpkg packages/kernels, systemd service states,
  reboots), read-only allowlisted Docker Engine API collector + event stream.
- **Standalone recorder binary** (`blackbox-recorder`) with bounded persistent
  SQLite outbox, uploader retries/backoff, recorder-token or Fleet
  recorder-only invitation enrollment, systemd unit.
- **Store**: idempotent batch ingest with `(source_id, stream, seq)` receipts +
  batch IDs, sequence conflict detection, host-ID rewriting, incremental 5s/60s/
  900s/3600s rollups, FTS5 log search with context, retention runner with
  storage ceiling emergency trimming, backup (`VACUUM INTO` + SHA-256) and
  validated restore, host identity persistence/migration helpers.
- **Analyzer**: deterministic detectors and sustained-threshold rules for CPU,
  memory, swap, per-mount disk, disk I/O, thermal, container restart loops/OOM/
  unhealthy/termination, network interface loss, service outages, TLS expiry,
  reboots, recording gaps, rapid log growth, process growth, host
  unreachability; correlation with cited evidence, transparent confidence,
  confirmed/likely/possible relations, operator cause feedback preservation,
  alert rules with duration/cooldown/repeat and recovery notifications.
- **Fleet**: master mode (enable under Settings → Fleet), single-use 10-minute
  invitations with verification phrases, pending enrollment approval, per-member
  revocable/rotatable credentials (hashed at rest), category policy (default
  health/metrics/containers/services/incidents/gaps; logs/processes/changes/
  paths opt-in), master-authoritative pause, outbox sync with backoff/jitter,
  heartbeats every 15s independent of replay, config polling, echo-free
  exactly-once replay via receipts, clock offset estimation, optional backfill
  (1h/24h/7d) honoring policy history and paused intervals, fleet overview
  cards/table/incident feed/constrained hosts/wallboard.
- **Notifications**: durable dispatcher with retries/backoff for in-app,
  Discord, generic webhook, ntfy, Gotify, Telegram and SMTP (STARTTLS); test
  sends; delivery history; maintenance windows; quiet-hours schedules
  (suppress info/notice/warning during a timezone-aware window; critical and
  emergency still delivered); admin secret masking.
- **Reports**: daily/weekly/monthly health, resource, storage, container,
  service, custom-range and incident reports; JSON/HTML/CSV/PDF; morning
  briefing derived from recorded data.
- **Frontend** (React + TypeScript + Vite + Tailwind + shadcn-style components +
  Lucide + uPlot + ECharts + TanStack Query/Table + Zustand), bundled into the Go
  binary:
  - Original orange flight-recorder/waveform logo; dark default + optional light
    theme; exact palette; Inter + JetBrains Mono bundled locally.
  - Collapsible sidebar with all 15 navigation sections, global search (⌘K),
    server selector, recording status, notification center, global time controls
    (LIVE/PAUSED/HISTORICAL/REPLAY/COMPARISON, presets, custom range, replay
    speeds 0.25x–300x, return to live) and shareable historical URLs.
  - Overview with health, recording status, uptime, workloads, metric cards
    (current/avg/peak/previous/sparkline/threshold), activity feed, active
    incidents, recent changes, resource consumers, recorder storage, mounts,
    recording gaps.
  - Time Machine: 15 synchronized timeline tracks (CPU, Memory, Swap, Storage,
    Disk I/O, Network, Processes, Containers, Services, System events, Changes,
    Logs, Incidents, Annotations, Recorder availability), vertical playhead,
    wheel zoom, click scrub, drag range selection, keyboard navigation,
    prev/next event and incident, zoom/fit/jump, expandable tracks, severity
    markers, hover tooltips, bookmarks/annotations, INVESTIGATE THIS PERIOD,
    playhead state panels (metrics, process rankings, containers/services, logs,
    incidents with export, before/after comparison), honest unavailable states.
  - Incidents list/detail with evidence→timeline jumps, causes with
    confirm/reject feedback, confidence explanation, troubleshooting steps,
    notes/resolution, ack/resolve/archive, exports.
  - Fleet dashboard, Servers, Containers detail, Processes, Storage explorer
    with treemap and projections, Network, Services, Logs explorer with saved
    searches/live tail/context/export, Changes, Alerts builder + channels +
    delivery history + maintenance windows, Reports, Settings (general,
    retention, Fleet, security/users/TOTP/audit, backups), 8-step setup wizard.
- **Demo mode**: isolated synthetic dataset (10 scenarios) with dedicated demo
  admin, separate data directory/compose profile, refused on databases with
  real hosts, every record labeled synthetic.
- **Tests**: Go unit/integration for store, analyzer, recorder, notify, report,
  secure, redact, app demo, server HTTP, and a 3-member fleet acceptance test;
  Vitest tests for time/DST/store; Playwright E2E suite (desktop + responsive)
  with screenshots.
- **Deployment/docs**: multi-stage Dockerfile (non-root), Compose with demo
  profile, systemd units, Nginx/NPM reverse proxy examples, CI + multi-arch
  release workflows (no auto-publish), OSS docs and templates.

### Known limitations (0.1.0)

- Escalation policies, scheduled report delivery, report scheduling,
  config-file content diff/redaction, Docker stdout/stderr log ingestion, and
  third-party integrations (Nginx Proxy Manager, Uptime Kuma, Portainer,
  Proxmox, Home Assistant, Unraid, TrueNAS, Grafana, Prometheus, Flightdeck)
  are not implemented; UI/schema hooks and docs only.
- Backfill job execution runs on the member device; the member's Settings →
  Fleet page creates backfill jobs, and the master receives normal idempotent
  batches (the master cannot command a member to backfill).
- No SMTP implicit-TLS (port 465) support; STARTTLS (587) only.
- Container default metrics depend on container mounts; full host process/root
  filesystem visibility is best achieved with the native recorder or advanced
  host bind mounts documented in the README.
- Resource budgets (recorder CPU/RAM, core idle RAM) are targets, not yet
  benchmarked across hardware.
