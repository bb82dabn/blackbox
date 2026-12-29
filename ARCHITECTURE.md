# Architecture

BlackBox is a self-hosted server flight recorder built around three components:

1. **Core** (`cmd/blackbox`, `internal/server`, `internal/store`, `internal/app`)
   — API, authentication, dashboard, SQLite storage, historical queries,
   analyzer, notifications, reports, retention, Fleet master or member.
2. **Recorder** (`internal/recorder`, optional `cmd/blackbox-recorder`) —
   Linux collectors, local buffering, gaps, service checks, log tailing,
   Docker allowlist, change detection.
3. **Analyzer** (`internal/analyzer`) — deterministic detectors, threshold alert
   rules, episode grouping, correlation/evidence, confidence explanations and
   recommended steps. No AI or external APIs.

## Component diagram

```
                       +-------------------------------------------+
  Browser  <--SSE/REST--|  Core: Chi HTTP API + embedded React UI    |
                       |  auth/CSRF/scopes, setup wizard, reports  |
                       +---------------------+---------------------+
                                             |
              +------------------------------+-----------------------------+
              |                              |                             |
     +--------v---------+          +---------v----------+        +---------v---------+
     |  Store (SQLite)  | <------> |  Embedded Recorder |        | Analyzer workers  |
     | WAL, single      |  commit  |  /proc /sys /statfs|  raw   | detectors, alert  |
     | writer + readers |          |  Docker allowlist  |-------->| rules, correlate, |
     | rollups, FTS5,   |          |  logs, checks,     |        | evidence, notify  |
     | retention, backup|          |  changes, gaps     |        +-------------------+
     +--------^---------+          +--------------------+
              |
              | idempotent HTTPS batches (Fleet / recorder tokens)
              |
     +--------+---------+     +--------------------+     +--------------------+
     | Full member #1   | ... | Full member #N     |     | Recorder-only node |
     | own Core + DB +  |     | own Core + DB +    |     | blackbox-recorder  |
     | recorder + sync  |     | recorder + sync    |     | local SQLite outbox|
     +------------------+     +--------------------+     +--------------------+
```

## Storage model

- SQLite in WAL mode, `synchronous=FULL`, pure-Go `modernc.org/sqlite`.
- One writer connection (`BEGIN IMMEDIATE`) serializes all mutations; a small
  read-only pool serves queries. An exclusive `flock` prevents two processes
  from writing the same data directory.
- Time-series: raw tables for host samples, filesystems, network, processes,
  container snapshots/events, service results, directory usage; incremental
  rollups at 5s/60s/900s/3600s in `metric_rollups` with a `last_ts` tie-breaker
  so late/out-of-order synced data stays correct.
- Logs: `log_entries` + FTS5 virtual table maintained by triggers; redaction is
  applied before persistence and again at ingest.
- Incidents: `incidents` + `incident_evidence` with active-episode dedupe by
  `(host_id, dedupe_key)` partial unique index and evidence dedupe keys.
- Auth: Argon2id password hashes; SHA-256-hashed session IDs; CSRF token stored
  in session and returned from `/api/auth/me`; roles + host/group scopes;
  audit log; encrypted TOTP secret + hashed single-use recovery codes.
- Fleet: `fleet_invitations` (hashed single-use codes, 10-minute expiry),
  `fleet_enrollments`, `fleet_members` (hashed credential, category policy,
  pause/revocation), `sync_outbox` (immutable payload bytes, assigned seq,
  priority, retry metadata), `ingest_receipts`, `backfill_jobs`,
  `sync_policy_history`, `sync_exclusions`.

## Ingest and idempotency

Batches are versioned envelopes (`v=1`) with a required `id`, `stream`, `seq`
and sections (`samples`, `filesystems`, `networks`, `processes`, `containers`,
`container_events`, `services`, `events`, `logs`, `changes`, `gaps`,
`incidents`, `directory_usage`, `heartbeat`, `host`).

Server transaction:

1. Authenticate token → source + authorized host (member credential, recorder
   token, or local embedded sink).
2. Validate shape outside the transaction; verify protocol version header.
3. Begin writer transaction; check `(source_id, stream, seq)` receipt.
   - Same batch ID → duplicate ack (no writes).
   - Different batch ID → `409` integrity conflict.
4. Insert receipt, filter sections by authorized categories, rewrite all host
   IDs to the authenticated host, insert rows (`INSERT OR IGNORE`/replace on
   natural keys), update rollups for actually inserted metrics, update liveness.
5. Commit, then acknowledge. Retry after lost acknowledgement is safe.
6. Master-authoritative pause: acknowledge without persisting observations.

Members persist immutable payloads in their local `sync_outbox`; retries send
the same bytes. Expired/rotated/revoked credentials fail immediately.

## Recorder

- **System**: `/proc/stat` deltas (warm-up suppresses fake first sample),
  per-core usage, `/proc/meminfo`, swap, `/proc/pressure/*`, load, uptime,
  thermal/hwmon, frequency, `/proc/diskstats` throughput/IOPS/latency,
  `/proc/net/dev` rates/errors/drops, `/proc/mounts` + statfs, conntrack,
  OOM kill deltas from `/proc/vmstat`.
- **Processes**: top-N by RSS and CPU, identity = boot ID + PID + start ticks;
  name from `/proc/<pid>/stat`, RSS, I/O counters, state, parent, container ID
  from cgroup. Command lines and environments are not collected.
- **Docker**: optional; direct Unix-socket client using an explicit GET
  allowlist (`/containers/json`, inspect, stats, `/events`, health). The
  dashboard never receives a Docker API proxy; env/secrets are never read.
- **Logs**: opt-in file tailer with inode/offset checkpoints, rotation and
  truncation handling, partial-line safety, severity heuristics and redaction;
  optional journalctl adapter.
- **Checks**: HTTP/HTTPS/TCP/DNS/systemd/Docker health/TLS expiry with timeouts,
  retries, same-host redirect policy and response thresholds.
- **Changes**: metadata-only file path changes, dpkg/kernel package events,
  systemd service state transitions, reboot (boot ID), container image/state.
- **Gaps**: missed/delayed collection or failed delivery recorded as gap
  intervals; UI shows gaps on all Time Machine tracks.
- **Standalone recorder**: bounded SQLite outbox, retry/backoff/jitter, drops
  oldest payloads under hard cap (recorded as dropped), token or Fleet
  recorder-only enrollment.

## Analyzer

Detectors run on an interval using recently inserted series/events:

- Sustained threshold checks over 5s rollups (CPU ≥ 90% for 60s, memory ≥ 90%
  for 60s, swap ≥ 50% for 120s, filesystem ≥ 90% for 60s, IO pressure/latency,
  temperature ≥ 85°C).
- Event/state-based: OOM, container restart loops, non-zero exits/OOM kills,
  unhealthy containers, service check failures, TLS expiry < 14 days, network
  interface down, reboots, recording gaps, rapid log growth, process growth,
  member unreachability.
- User alert rules: metric/operator/threshold/duration/severity/cooldown with
  durable `alert_state`, pending → breaching → recovery and repeat reminders.

Correlation searches the preceding window for top resource consumers, recent
changes, backup-related logs, warning/critical events, service dependencies and
container changes. Each cause has relation (`confirmed`, `likely`, `possible`),
confidence and explanation; evidence items are recorded with timestamps and
relations and are clickable to the timeline. Operator confirm/reject feedback
is stored per cause label and preserved across reruns. BlackBox never executes
remediation.

## Frontend

React 18 + TypeScript + Vite + Tailwind (CSS variables for dark default and
optional light theme) + shadcn-style components + Lucide + uPlot (time series)
+ ECharts (treemap) + TanStack Query/Table + Zustand. Built assets are embedded
in the Go binary via `//go:embed all:dist`.

- Global time context store: LIVE / PAUSED / HISTORICAL / REPLAY / COMPARISON,
  presets, custom ranges, anchor, replay speeds (0.25x–300x), compare host/time,
  shareable URL parameters. Every time-aware query uses the context.
- SSE `/api/v1/stream?host=` delivers 2s ticks in LIVE mode (scoped auth).
- Time Machine: custom canvas track renderer (lines/areas/bars/markers/spans/
  gaps/hover), synchronized playhead, wheel zoom, drag scrub/selection, keyboard
  navigation, bookmarks/annotations, investigation summary, playhead snapshot
  panels. Server chooses 5s/60s/900s/3600s rollup resolution based on range and
  aggregates viewport queries; no process values are fabricated between
  snapshots.

## Fleet

- Master enable under Settings → Fleet (role stored locally); master may also
  record its own host (counted once) or run recorder-disabled as a hub.
- Invitations: single-use random code (hash stored), 10-minute expiry,
  verification phrase; enrollment request stores proposed identity, fingerprint,
  hashes of poll secret and credential; approval atomically creates member + host
  mapping; cloned installation/host identities are rejected with explicit
  re-enrollment.
- Sync: outbound HTTPS only from members; heartbeats every 15s; batch ingest
  versioned; config poll returns pause state and shared categories; member
  outbox delivers with exponential backoff + jitter and preserves current-health
  priority over backfill; clock offset is an approximate one-way estimate and
  timestamps are never rewritten.
- Sharing policy defaults: health, metrics, containers, services, incidents,
  gaps. Logs, processes, changes and directory paths are opt-in and enforced
  again on the master. Paused observations are excluded from both live sync and
  automatic backfill replay.
- Master dashboard: Fleet landing in master mode, summary denominators, cards +
  TanStack sortable table, filters, sparklines, stale/unreachable last-known
  age treatment, combined incident feed, most constrained servers, wallboard,
  centrally stored drill-down; cross-host service dependencies feed correlation.

## Background workers and lifecycle

`internal/app` supervises analyzer, notification dispatcher, retention/storage
emergency worker, embedded recorder, Fleet sync/backfill supervisor and HTTP
server. Shutdown: stop HTTP → cancel workers (recorder flushes final bounded
batch) → wait with timeout → close store last (WAL checkpoint). Worker panics
are recovered and logged.
