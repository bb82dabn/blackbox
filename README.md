# BLACKBOX
## Rewind your server.

**Find out what happened at 3:47 AM without spending your morning digging through logs.**

BlackBox is a self-hosted, local-first **server flight recorder**. It continuously records Linux system activity, process snapshots, containers, services, logs and changes; reconstructs incidents; and lets you scrub through history like a video timeline to understand *why* something went wrong.

No cloud services. No subscriptions. No AI required. No telemetry. One Go binary with an embedded React dashboard and a pure-Go SQLite database.

[Linux beta downloads](https://github.com/bb82dabn/blackbox/releases) · [Installation](docs/INSTALL.md) · [Fleet setup](docs/FLEET.md)

![BlackBox Overview](docs/screenshots/overview.png)

## Why BlackBox?

- **Rewind any moment.** A 15-track, DAW-style Time Machine with a synchronized playhead: CPU, memory, swap, storage, disk I/O, network, processes, containers, services, events, changes, logs, incidents, bookmarks and recorder availability. Live, paused, historical, replay (0.25×–300×) and comparison modes with shareable authenticated URLs.
- **Evidence-based incident analysis.** Deterministic detectors and correlation explain *what* happened and *what likely contributed*, always citing recorded evidence with confidence and relation (`confirmed`, `likely`, `possible`). Confirm or reject suggested causes; BlackBox never claims correlation is proven causation and never runs remediation commands.
- **Answer real questions.** What was consuming the most memory at 2:17 AM yesterday? What filled the disk? Why did this container restart? What changed before the site went down? Has this happened before? When did it start?
- **Honest history.** It never fabricates process activity between snapshots. Unavailable metrics and recording gaps are shown explicitly, with sampling resolution and nearest-sample timestamps. Top-N process snapshots use boot ID + PID + start ticks to survive PID reuse; command lines and environments are not collected.
- **Fleet when you need it.** Existing standalone installations can optionally pair with one master without reinstalling or wiping history. Members keep their own database, logins, alert rules and Time Machine, initiate outbound HTTPS only, and share selected categories. Invitations are single-use and expire in 10 minutes; credentials are revocable/rotatable; pause excludes intervals from replay; backfill never re-uploads excluded categories. The master serves history from its own store even when members are offline.
- **Designed for low-power servers.** Pure-Go recorder binary for AMD64/ARM64 with no Python/Node runtime, bounded persistent local buffer, and automatic downsampling/retention with a configurable cleanup threshold. Cleanup runs periodically. Leave free space for new samples and backups.

## Screenshots

[Open the full screenshot gallery](docs/screenshots/) · Select any image to view it at full size.

| Time Machine | Investigation summary |
|---|---|
| ![Time Machine showing synchronized server metrics](docs/screenshots/time-machine.png) | ![Investigation summary for a selected time range](docs/screenshots/time-machine-investigate.png) |

| Incident evidence and causes | Storage explorer |
|---|---|
| ![Incident details with supporting evidence](docs/screenshots/incident-detail.png) | ![Filesystem usage and storage growth](docs/screenshots/storage.png) |

| Fleet dashboard | Fleet settings |
|---|---|
| ![Fleet health and combined incident feed](docs/screenshots/fleet.png) | ![Creating a test invitation on the Fleet master](docs/screenshots/settings-fleet.png) |

### First launch after setup

![Live dashboard after completing the setup wizard](docs/screenshots/setup-complete.png)

*Playwright captured these views in isolated tests. The first-launch view uses a fresh installation. The other views use synthetic demo data.*

## Quick installation

[Try the demo with synthetic data](#isolated-demo-synthetic-data-only) or install the regular server below.

```bash
git clone https://github.com/bb82dabn/blackbox.git
cd blackbox
docker compose up -d
```

**Monitoring the host:** Compose runs the dashboard and recorder inside a container. Its process list and filesystem view are limited to what the container can see. For host-level recording, [install the native Linux recorder](docs/RECORDER.md). Docker container monitoring requires separate [socket configuration](docs/INSTALL.md#container-limitations).

Open **http://localhost:7070** (bound to loopback by default). On first startup BlackBox generates a one-time setup token, prints it to the container log and writes it to `/data/setup.token`:

```bash
docker compose logs blackbox | grep -i "setup"
```

Use the token in the 8-step setup wizard: create the administrator account, name the installation, choose local/remote recording, optionally enable integrations, configure retention and storage limits, optionally add a notification destination, verify recorder connectivity, and open the live dashboard.

### Isolated demo (synthetic data only)

To try BlackBox without starting the regular server, clone the repository and run this command from its root. Skip the regular installation steps above.

```bash
docker compose up -d blackbox-demo
```

Open [the local demo](http://localhost:7071) and sign in with `demo` / `demo-blackbox-123` (default credentials). The recorder is disabled. Open Time Machine and select a time range around a spike to investigate it.

To stop just the demo and keep its data, run `docker compose stop blackbox-demo`.

The demo runs in a separate volume/data directory with an explicitly labeled synthetic dataset (10 historical scenarios) and refuses to seed a database containing real hosts. It is never enabled in normal installations.

### Build from source

Requirements: Go (see `go.mod`), Node.js 22+, npm. Docker is optional.

```bash
make build          # builds frontend into internal/webui/dist, then Go binaries in ./bin
./bin/blackbox serve -data-dir ./data
```

Native binaries: `./bin/blackbox` (core + embedded recorder) and `./bin/blackbox-recorder` (standalone lightweight collector).

## Architecture

Three components, two binaries:

| Component | Role |
|---|---|
| **BlackBox Core** (`blackbox`) | HTTP API, authentication/CSRF/scopes, embedded dashboard, SQLite storage, historical queries, analyzer workers, notifications, reports, retention, Fleet master/member, optional embedded recorder. |
| **BlackBox Recorder** (`blackbox-recorder` or embedded) | Read-only Linux collectors, Docker allowlist client, service checks, redacted opt-in log tailing, change tracking, gap detection, bounded local buffer with retry. |
| **BlackBox Analyzer** (inside Core) | Deterministic detectors, threshold alert rules, episode grouping, correlation and evidence, confidence explanations, recommended steps. |

See [ARCHITECTURE.md](ARCHITECTURE.md) for the storage model, ingest idempotency, worker lifecycle and Fleet protocol.

## Supported platforms

- **Core**: Linux, macOS and Windows (Go cross-platform; SQLite via pure-Go `modernc.org/sqlite`, no cgo).
- **Recorder collectors**: Linux-first (`/proc`, `/sys`, statfs, optional Docker Engine socket). Built for **AMD64** and **ARM64**.
- **Frontend**: modern evergreen browsers (React 18, ES2022).

## Resource requirements

Suggested minimum for a small home server / Raspberry Pi / modest VPS:

- Core: 1 vCPU, 64–128 MB RAM available, a few MB to a few GB of disk depending on retention and host count.
- Recorder: very small footprint; targets are recorder idle CPU below 1%, recorder RSS below 50 MB, core idle RSS below 150 MB.

These are **engineering targets**, not guarantees; measured results and methodology are tracked in [docs/PROGRESS.md](docs/PROGRESS.md). Defaults: metrics every 5s, containers 10s, processes 15s, filesystems 60s, services 30s; retention raw 7d, 1-minute 30d, 15-minute 180d, hourly 365d, logs 7d, processes 7d, incidents 365d.

## Privacy and security model

- **Local-first and offline-capable**: no external telemetry, no hidden outbound calls, no cloud accounts.
- **Auth**: Argon2id passwords, hashed session tokens in HttpOnly/SameSite cookies, per-session CSRF protection + origin checks, login rate limiting, roles (`admin`, `operator`, `viewer`) with host and group scopes enforced across APIs, searches, exports and SSE; optional TOTP with hashed single-use recovery codes; authentication audit trail.
- **Sensitive data**: credentials, headers, API keys, tokens, URL passwords, JWTs and private keys are redacted before log persistence (and again at ingest); raw logs are opt-in; config-file monitoring is **metadata only** by default; Docker env vars/secrets are never collected; process command lines/environments are never collected.
- **Least privilege**: non-root container, read-only root filesystem, all capabilities dropped, loopback binding by default; Docker socket access is optional and only uses read-only allowlisted GET calls (the dashboard never proxies Docker).
- **Fleet**: HTTPS required for remote masters (plain HTTP only for loopback), hashed stored credentials/invitation codes, single-use 10-minute invitations, verification phrases, immediate revocation/rotation, master-authoritative category policy.
- **Backups**: consistent SQLite `VACUUM INTO` + SHA-256; restore verifies integrity and keeps a `.before-restore` rollback copy.

Report vulnerabilities privately — see [SECURITY.md](SECURITY.md).

## Configuration reference

See [the configuration defaults](internal/config/config.go) and [Compose settings](compose.yaml).

| Variable | Default | Purpose |
|---|---|---|
| `BLACKBOX_ADDR` | `127.0.0.1:7070` | Listen address (use `0.0.0.0:7070` inside containers) |
| `BLACKBOX_BASE_URL` | `http://<addr>` | Public URL for links/Fleet invitations |
| `BLACKBOX_DATA_DIR` | `./data` | DB, secret key, setup token, backups |
| `BLACKBOX_RECORDER_ENABLED` | `true` | Embedded local recorder |
| `BLACKBOX_ROOT` | `/` | Host root prefix for recorder collectors |
| `BLACKBOX_DOCKER_ENABLED` / `BLACKBOX_DOCKER_SOCKET` | `true` / `/var/run/docker.sock` | Optional read-only Docker monitoring |
| `BLACKBOX_LOG_PATHS` | empty | Opt-in log files (comma separated) |
| `BLACKBOX_JOURNAL_ENABLED` | `false` | Opt-in systemd journal tailing |
| `BLACKBOX_CHANGE_PATHS` | empty | Authorized config paths (metadata-only changes) |
| `BLACKBOX_SESSION_SECURE` | `false` | Set `true` behind HTTPS |
| `BLACKBOX_TRUSTED_PROXIES` | empty | Comma-separated proxy addresses for `X-Forwarded-For` |
| `BLACKBOX_DEMO` | `false` | Isolated demo mode (dedicated data dir name containing `demo`) |

Sample intervals and retention are configurable in the setup wizard and Settings → Retention & storage. Members configure master connections under Settings → Fleet.

## Native recorder

On any Linux host (no Python/Node required):

```bash
# Enroll as a recorder-only Fleet source (invitation from master Settings → Fleet)
blackbox-recorder -master https://blackbox.example.com -invite bbinv_... -name nas-01 -data-dir /var/lib/blackbox-recorder

# Or use a recorder token created under Servers → Recorder token
BLACKBOX_RECORDER_TOKEN=<token> blackbox-recorder -master https://blackbox.example.com -data-dir /var/lib/blackbox-recorder
```

The recorder buffers batches in a bounded SQLite outbox and retries exact bytes with exponential backoff after outages. See [docs/RECORDER.md](docs/RECORDER.md) and `deploy/systemd/`.

## Documentation

- [Architecture](ARCHITECTURE.md) · [Roadmap](ROADMAP.md) · [Progress & verified status](docs/PROGRESS.md)
- [Installation](docs/INSTALL.md) · [Upgrade](docs/UPGRADE.md) · [Backup & restore](docs/BACKUP_RESTORE.md)
- [API reference](docs/API.md) · [Troubleshooting](docs/TROUBLESHOOTING.md)
- [Native recorder](docs/RECORDER.md) · [Fleet guide](docs/FLEET.md) · [Reverse proxy / Nginx Proxy Manager](docs/REVERSE_PROXY.md)
- [Security policy](SECURITY.md) · [Contributing](CONTRIBUTING.md) · [Code of Conduct](CODE_OF_CONDUCT.md) · [Changelog](CHANGELOG.md)

## FAQ

**Does BlackBox need internet access?** No. It only makes outbound requests to hosts you explicitly configure (Fleet master, service checks, notification destinations).

**Does it use AI?** No. Analysis is deterministic. Optional local AI integration may come later but will never be required.

**Can I use it without Docker?** Yes. Build with `make build` and run `./bin/blackbox serve`, or install the binaries and use the provided systemd units.

**What does the master see from members?** Default shared categories are health, metrics, container/service status, redacted incident summaries, availability and recording gaps. Raw logs, detailed process data, file paths and config contents stay local unless the member explicitly opts in. The master cannot broaden permissions.

**What happens if the master is offline?** Members keep recording locally and buffer shared batches in a persistent outbox; live health is prioritized over backfill on reconnect; duplicate retries are deduplicated by receipts.

**Is my data redacted?** Common credentials/headers/tokens/keys/JWTs are redacted from logs before storage. Process cmdlines/envs and Docker env/secret mounts are never collected. Config-file monitoring stores metadata only by default.

**Can I restore a backup?** Yes: `blackbox restore -in backup.db` (server stopped) verifies SQLite integrity and keeps a rollback copy. See [docs/BACKUP_RESTORE.md](docs/BACKUP_RESTORE.md).

**What is not implemented yet?** Escalation policies, scheduled report delivery, config content diffs, Docker log ingestion, SMTP port 465, third-party integration adapters, and cross-hardware performance benchmarks. See [docs/PROGRESS.md](docs/PROGRESS.md) for the honest current list.

## License

MIT © 2026 Brian Bouchard — see [LICENSE](LICENSE).
