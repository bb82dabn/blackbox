# Native recorder guide

`blackbox-recorder` is a lightweight Go collector for Linux (AMD64 and ARM64)
with no Python/Node.js requirement. It collects metrics locally, buffers them in
a bounded persistent SQLite outbox, and delivers immutable batches to a BlackBox
Core with retries/backoff. It works with a recorder token or as a Fleet
recorder-only source.

## Build

```bash
# AMD64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o blackbox-recorder ./cmd/blackbox-recorder
# ARM64
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o blackbox-recorder ./cmd/blackbox-recorder
```

Or use the multi-arch binary artifacts from the release workflow.

## Enroll

### Option A: recorder token

In the Core dashboard open **Servers → Recorder token**, create a token bound to
the host, and store it with mode 0600. The token can only ingest observations for
that host; it cannot read dashboards, change settings or execute commands.

```bash
sudo install -d -m 750 /var/lib/blackbox-recorder
sudo BLACKBOX_RECORDER_TOKEN=<token> ./blackbox-recorder \
  -master https://blackbox.example.com -data-dir /var/lib/blackbox-recorder
```

### Option B: Fleet recorder-only enrollment

On a master: Settings → Fleet → Generate invitation (10-minute single-use). Then:

```bash
./blackbox-recorder -master https://blackbox.example.com -invite bbinv_... \
  -name nas-01 -data-dir /var/lib/blackbox-recorder
```

The recorder prints a verification phrase and waits (sending **no telemetry**).
Compare the phrase with the pending request on the master, approve it, and the
recorder stores its credential in `data-dir/recorder.token` (0600) and begins
delivery. It appears in the master as a `recorder-only` member and is subject to
the same sharing-category policy (logs/processes/paths opt-in).

Plain HTTP master URLs are allowed only for loopback; remote masters require
HTTPS with a trusted certificate (never disable certificate verification). For a
private CA, configure the system trust store (`update-ca-certificates`) on the
recorder host.

## What it collects

- CPU: aggregate/per-core user/system/iowait/steal, frequency, load averages,
  pressure stall (PSI), warm-up suppression for first delta.
- Memory/swap: total/available/used/cached/buffers/swap, PSI, OOM kill deltas.
- Storage: mounted filesystems (capacity/inodes/read-only), disk throughput,
  IOPS, latency from `/proc/diskstats`.
- Network: interface up/down, bytes/packets/errors/dropped rates, conntrack.
- Hardware: hostname, OS, kernel, arch, CPU model, cores, memory, uptime,
  thermal/hwmon sensor max.
- Processes (top-N every 15s): name, PID/PPID, start ticks, boot ID, state,
  CPU%, RSS, read/write bytes, container ID from cgroup, systemd service hint.
  **No command lines or environment variables** are collected.
- Containers (optional): read-only allowlisted Docker Engine API GET calls
  (`/containers/json`, inspect, stats, `/events`); never env vars or secret
  mounts; no Docker API proxy is exposed to the UI.
- Service checks (optional, configured in Core UI): HTTP/HTTPS/TCP/DNS/systemd/
  Docker health/TLS expiry; approved destinations only, same-host redirect
  limit, timeouts/retries.
- Logs (opt-in): `BLACKBOX_LOG_PATHS` or configured Log sources (file or journal
  unit); tailed via checkpoints, rotation/truncation-safe, credential redaction
  before storage.
- Changes: metadata-only mtimes for `BLACKBOX_CHANGE_PATHS`, dpkg/kernel
  package events, systemd service transitions, boot ID changes.
- Gaps: missed/late collection or delivery failures recorded as explicit gaps.

## Configuration (environment)

| Variable | Default | Notes |
|---|---|---|
| `BLACKBOX_MASTER_URL` / `BLACKBOX_SERVER_URL` | — | Core base URL |
| `BLACKBOX_RECORDER_TOKEN` | read from `data-dir/recorder.token` | Token auth |
| `BLACKBOX_INVITATION_CODE` | — | Enroll as recorder-only source |
| `BLACKBOX_RECORDER_NAME` | hostname | Proposed display name |
| `BLACKBOX_RECORDER_DATA_DIR` | `./recorder-data` | Identity, token, buffer DB |
| `-root` flag | `/` | Root prefix for `/proc`, `/sys`, etc. |
| `BLACKBOX_SAMPLE_INTERVAL` | `5s` | System metrics |
| `BLACKBOX_PROCESS_INTERVAL` | `15s` | Process snapshots |
| `BLACKBOX_FS_INTERVAL` | `60s` | Filesystem usage |
| `BLACKBOX_CONTAINER_INTERVAL` | `10s` | Container stats |
| `BLACKBOX_FLUSH_INTERVAL` | `5s` | Batch flush cadence |
| `BLACKBOX_DOCKER_ENABLED` | `true` | Disable if socket absent |
| `BLACKBOX_DOCKER_SOCKET` | `/var/run/docker.sock` | Unix socket |
| `BLACKBOX_LOG_PATHS` | empty | Comma-separated authorized log files |
| `BLACKBOX_JOURNAL_ENABLED` | `false` | `journalctl` reader (requires binary/perms) |
| `BLACKBOX_CHANGE_PATHS` | empty | Comma-separated authorized config paths (metadata only) |

Default paths for metadata change tracking include `/etc/hosts`, `/etc/fstab`,
`/etc/resolv.conf`, `/etc/ssh/sshd_config`, `/etc/docker/daemon.json`,
`/etc/systemd/system`, `/etc/cron.d`, `/etc/crontab`.

## Buffer and delivery behavior

- Identity file `data-dir/identity.json` (0600) contains installation ID, host ID
  and hostname; preserved across restarts/upgrades.
- Outbox `recorder-buffer.db`: rows are immutable JSON payloads with monotonic
  stream sequence; bounded by 5,000 rows / 64 MB (oldest dropped under hard cap).
- Uploader uses exponential backoff + jitter on network/5xx/429; 409/422 are
  treated as permanent errors (dropped with error log) and 401/403 back off (the
  queue is kept for credential repair). Heartbeats are separate from historical
  replay on full members; recorder-only batches carry heartbeat/host info.
- Delivery is at-least-once with server-side idempotency (batches are
  deduplicated by receipt).

## systemd

See `deploy/systemd/blackbox-recorder.service` and `blackbox-recorder.env.example`.
Run as a dedicated non-root user; add it to the `docker` group if you enable
container monitoring:

```bash
sudo useradd --system --home /var/lib/blackbox-recorder --shell /usr/sbin/nologin blackbox-recorder
sudo usermod -aG docker blackbox-recorder
sudo install -d -o blackbox-recorder -g blackbox-recorder -m 750 /var/lib/blackbox-recorder
sudo install -m 0755 blackbox-recorder /usr/local/bin/
sudo install -m 0600 deploy/systemd/blackbox-recorder.env.example /etc/blackbox-recorder.env
# edit /etc/blackbox-recorder.env
sudo cp deploy/systemd/blackbox-recorder.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now blackbox-recorder
```

### Privileges & privacy

- Default reads `/proc`, `/sys`, statfs and optional `/var/run/docker.sock`.
- `/proc/<pid>/io` may be unreadable as non-root; values fall back to 0 rather
  than failing. Process list visibility can be restricted by `hidepid`; avoid
  running the recorder as root unless you require full process visibility and
  accept the security tradeoff. `NoNewPrivileges=true` is set in the unit.
- Command lines, environment variables, Docker env/secret mounts and config file
  contents are never collected.
- Log ingestion is opt-in and redacted before storage; review your log paths.
