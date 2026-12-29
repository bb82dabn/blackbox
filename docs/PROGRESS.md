# BlackBox Development Progress

Last updated: 2026-12-29 (environment: Linux 8 cores, Go 1.27.5, Node 22.22, npm 10.9, Chromium/Chrome system binary; **no Docker CLI/daemon** installed).

This document records what is implemented, what has been verified by automated
tests or live runs, what remains, and known limitations. Capabilities are not
claimed complete until implemented and verified as described below.

## Verification summary

| Check | Command | Result |
|---|---|---|
| Go build (all packages + binaries) | `go build ./...`, `go build ./cmd/blackbox`, `go build ./cmd/blackbox-recorder` | **PASS** |
| Go vet | `go vet ./...` | **PASS** (clean) |
| Go tests (full suite) | `go test ./...` | **PASS** — store, analyzer, fleet (~15s), server, recorder (incl. standalone pipeline), notify, report, secure, redact, app demo, cmd/blackbox CLI backup/restore |
| Go race detector | `go test -race -count=1 ./internal/store ./internal/analyzer ./internal/server ./internal/recorder ./internal/notify ./internal/report ./internal/app` | **PASS** (all packages, incl. 30s app demo test) |
| Frontend typecheck | `cd frontend && npm run typecheck` | **PASS** |
| Frontend unit tests | `cd frontend && npm test` | **PASS** — 17 tests (time presets/round-trip/DST America/New_York, formatting, global time store/playback/compare) |
| Frontend production build | `cd frontend && npm run build` | **PASS** (embedded into Go binary; Vite chunk-size warning only) |
| Browser E2E (isolated demo + fresh install) | `./scripts/e2e.sh` | **PASS** — 9/9: 7 desktop (incl. first-run setup wizard on a fresh non-demo server) + tablet responsive + mobile responsive (24.4s) |
| Demo seed | `blackbox demo-seed -data-dir <demo dir>` | **PASS** — ~1.3s, 721 samples, 9 incidents, 1000 service results, 15 timeline tracks |
| Live backend smoke | `blackbox serve` + curl setup/login/overview | **PASS** — real host metrics recorded by embedded recorder |

### Browser E2E coverage (`./scripts/e2e.sh`, fresh isolated demo, system Chrome)

1. Login with demo account; Overview shows demo banner, real recorded synthetic
   metrics, health/recording/storage/activity feed; screenshot saved.
2. Time Machine: 15 tracks render; click-scrub switches to historical and updates
   URL; bookmark saved and shown; INVESTIGATE THIS PERIOD modal with recorded
   incidents; replay mode starts/pauses; keyboard ArrowRight moves playhead;
   screenshot saved.
3. Incidents: open "Filesystem / nearly full"; causes/evidence/steps displayed;
   confirm cause feedback persists; clicking evidence jumps to Time Machine at
   that timestamp.
4. Storage explorer: filesystems, authorized directory growth, exhaustion
   projections, ECharts treemap; screenshot saved.
5. All navigation pages render with recorded data (Processes, Containers,
   Network, Services, Logs, Changes, Alerts, Reports, Servers) — executed on
   desktop, tablet (820×1180) and mobile (390×844).
6. First-run setup wizard on a separate fresh non-demo server: setup token →
   administrator account → installation name → recording mode → integrations →
   retention → notifications skipped → recorder connectivity verified with a
   real sample → live dashboard (no demo banner, real installation name);
   screenshot saved.
7. Settings → Fleet: enable master mode, generate invitation (single-use code
   shown), Fleet appears in navigation, Fleet dashboard shows summary
   denominators, host card, combined incident feed; screenshot saved.

Screenshots written by the suite: `docs/screenshots/{overview,time-machine,time-machine-investigate,incident-detail,storage,fleet,settings-fleet,setup-complete}.png`.

### Notable automated backend coverage

- `internal/store`: migrations (idempotent, lock conflict, checksum), password
  hashing/secret box, ingest idempotency/conflict/log redaction, rollups with
  late/out-of-order samples and duplicate retry, fleet enrollment/sharing
  filtering, retention (active incidents preserved), incident dedupe/evidence/
  feedback preservation/recurrence.
- `internal/analyzer`: CPU saturation lifecycle + process cause, disk+backup
  correlation (no proven causation), container restart loop/image-change cause,
  alert rule duration/cooldown/recovery, service outage dependency correlation.
- `internal/server`: setup token single-use, login rate limit, CSRF, session
  reload token, role/host/group scope isolation across overview/logs/series/
  incidents/reports export/SSE, annotations/incident workflow permissions,
  recorder token ingest + protocol mismatch (426) + duplicate/conflict, full
  fleet HTTP enroll/approve/ingest/pause/rotate/revoke flow, spoofed host-ID
  rewrite, default category stripping (logs/processes never reach master),
  report exports JSON/HTML/CSV/PDF, investigate, briefing, backup API.
- `internal/fleet` (`TestFleetAcceptanceCore`): real master HTTP server + three
  independent member stores + sync/backfill workers: matching hostnames, master
  local recording not double counted, host isolation, per-member sync, lost-ack
  retry exactly-once, master outage recording + recovery once-only, pause
  privacy (member stops enqueueing; omitted data absent after resume), backfill
  metrics uploaded while excluded `logs` category not uploaded, revoke stops new
  data and keeps history, backup/validate/restore contains all hosts, retention
  preserves incident summaries.
- `internal/recorder`: `/proc` fixture collectors (warm-up, CPU/mem/network/disk
  deltas, PSI, OOM, processes identity/container mapping), log tailing/redaction/
  partial lines/rotation, checks runner success/failure/redirect/retry/interval,
  bounded outbox + uploader status mapping, engine batch flush, and a full
  standalone pipeline test (engine → SQLite outbox → HTTP uploader with bearer +
  protocol headers → mock core → outbox drained, no duplicate batch IDs).
- `cmd/blackbox`: CLI backup + restore round-trip test (VACUUM INTO backup,
  integrity validation, refusal while lock held, `.before-restore` rollback
  copy, restoration verified by mutated data revert, invalid/missing file
  rejection).
- Quiet hours: store CRUD/timezone/wrap-around tests and analyzer notification
  suppression test (warning suppressed in quiet window; critical/emergency
  delivered; warning resumes outside window).
- `internal/notify`: webhook payload/secret/delivery, disabled channel never
  called, failure retry metadata, Discord/ntfy/Gotify/in-app test sends.
- `internal/report`: health/resource/storage/service/container sections, JSON/
  HTML/CSV/PDF rendering, incident report evidence/causes/steps, briefing from
  data and honest "no incidents" state.
- `internal/app`: demo data is synthetic/labeled, idempotent, has evidence/
  causes for all seeded scenarios, and refuses to seed over a real host.
- `internal/secure` / `internal/redact`: TOTP validation/skew, secret box key
  handling, verification phrases, credential patterns + safe-line false
  positives + truncation flag fix.

## Performance measurements

Short-duration idle measurements on the development host (8 logical CPUs, Linux
6.x, Go 1.27.5), after 12 seconds runtime with embedded recorder collecting the
real host:

| Process | RSS (VmRSS) | Avg CPU (`ps %cpu`) | Target |
|---|---|---|---|
| Core + embedded recorder (`blackbox serve`) | **25,224 kB (~24.6 MiB)** | **0.6%** | core idle < 150 MB, recorder idle CPU < 1% |
| Standalone recorder (`blackbox-recorder`, uploads failing/backoff) | **19,312 kB (~18.9 MiB)** | **0.4%** | recorder memory < 50 MB |

These are short-duration engineering observations, not exhaustive benchmarks
across hardware/load/hosts; exclude page cache/SQLite WAL growth under heavy
retention. No long-duration soak or Raspberry Pi measurement has been run.

## Technical decisions

- SQLite (pure-Go `modernc.org/sqlite`), WAL, single writer + read pool,
  data-directory `flock`, `VACUUM INTO` backups. Schema is append-only after the
  first release; pre-release 0001+0002 are embedded with checksum checks.
- Time-series rollups updated incrementally inside ingest transactions for all
  inserted metrics at 5s/60s/900s/3600s; server chooses resolution by range.
- Idempotency keys: `(source_id, stream, seq)` receipt + batch `id`; conflict →
  409; duplicate → 200 duplicate ack; host IDs always rewritten from auth;
  master pause acknowledges without writing.
- Member outbox stores immutable marshaled payloads with assigned sequence;
  current health priority > backfill; backoff+jitter; at-least-once with
  server-side exactly-once storage via receipts.
- Analyzer is deterministic; 5s rollup sustained checks; causes carry relation,
  confidence, explanation, factors; operator feedback preserved by cause label.
- Frontend uses one global Zustand time context; all data queries parameterized
  by time window/anchor; URL state for shareable historical views; uPlot for
  time series; custom canvas for Time Machine tracks; ECharts for treemap;
  TanStack Table for Fleet; dark default + light CSS-variable theme; local
  Inter/JetBrains Mono fonts; SPA embedded via `go:embed`.
- Demo mode strictly isolated: dedicated data-dir name check in CLI,
  `BLACKBOX_DEMO=true`, refuses databases with real hosts, synthetic labels on
  every seeded record, fixed demo admin, recorder disabled.

## Completed features

- Core server, SQLite store, migrations, auth/CSRF/roles/scopes/TOTP/audit,
  setup token + 8-step setup wizard + state APIs, embedded frontend, SSE live
  stream, structured logs, graceful shutdown, worker supervision.
- Linux recorder (system, FS, network, processes, OOM, thermal, gaps, changes,
  opt-in logs/journal, service checks, read-only Docker allowlist, buffer),
  standalone `blackbox-recorder` with enrollment/token flows.
- Time Machine (15 tracks, replay/scrub/zoom/selection/bookmarks/annotations/
  investigate/comparison/incident export/URL sharing), Overview, Incidents +
  evidence/cause feedback + reports, Processes, Containers detail, Storage +
  treemap/projections/directories, Network, Services + dependencies, Logs FTS +
  saved searches + live tail + context + redacted export + log sources,
  Changes, Alerts (rules/channels/history/maintenance), Reports + briefing,
  Settings (general/retention/fleet/security/backups), Servers, Fleet dashboard
  + wallboard + master/member pairing UI + member management + Fleet settings.
- Analyzer detectors/alert rules/correlation/notifications; quiet-hours
  schedules (timezone-aware, overnight wrap, suppress info/notice/warning;
  critical/emergency still delivered).
- Fleet enrollment/membership/sync/backfill/revocation/rotation/pause.
- Notifications dispatcher (in-app, Discord, webhook, ntfy, Gotify, Telegram,
  SMTP STARTTLS) with retries/history/test; quiet hours; maintenance windows.
- Member-side backfill job UI under Settings → Fleet (create/cancel/jobs +
  outbox status).
- Demo environment + 10 scenarios, support docs, Docker/systemd/nginx/CI/release
  workflow files, OSS project files.

## Definition of Done status (honest)

| # | Capability | Status |
|---|---|---|
| 1 | Install from clean checkout | Native build verified; `Dockerfile`/`compose.yaml` written but **not executed** (no Docker in this environment). `docker compose up -d` flow not runtime-verified here. |
| 2 | Create administrator account | Verified: API/setup-token tests + full browser E2E of the 8-step setup wizard on a fresh non-demo server (screenshot saved). |
| 3 | Connect authorized Linux server | Embedded recorder live-verified; native collectors/engine/buffer/uploader unit-tested; standalone engine→outbox→HTTP uploader pipeline integration-tested against a mock core; standalone binary perf-smoked; full live binary-to-core token smoke not run (enrollment client covered via Fleet integration). |
| 4 | See actual live metrics | Verified (real host smoke + demo UI). |
| 5 | Record historical activity | Verified (store/tests/demo; embedded recorder). |
| 6 | Rewind to previous timestamp | Verified (E2E Time Machine historical mode, API snapshot tests). |
| 7 | Inspect historical process/container activity | Processes/Containers APIs + UI implemented and smoke-tested; container detail UI implemented (not E2E-interacted); process snapshot no-fabrication tested. |
| 8 | Identify recorded incident | Verified (analyzer tests + demo E2E list/detail). |
| 9 | Review evidence/suspected cause | Verified (E2E cause confirm + evidence jump; analyzer tests). |
| 10 | Replay incident on timeline | Replay mode + scrub + keyboard verified in E2E; incident "Replay on Time Machine" button implemented and routed but not clicked in E2E. |
| 11 | Export incident report | Server tests validate JSON/HTML/CSV/PDF content; UI export buttons implemented; browser download not exercised in E2E. |
| 12 | Configure storage retention | Retention persistence/preview/runner implemented and store/server tested; Settings UI implemented, not E2E-interacted. |
| 13 | Restart without losing history | Store reopen/lock tests + backup/restore tests verify durability; demo server restarts during development retained data. |
| 14 | Update without losing configuration | Idempotent checksummed migrations + host identity remap helper implemented; no real released-version upgrade tested (pre-release). |
| 15 | Restore verified backup | Verified: API backup/validation + restore-into-fresh-store tests and CLI `blackbox backup`/`blackbox restore` round-trip test (lock refusal, integrity check, rollback copy, mutated data reverted). |
| 16 | Link three installations, inspect from one master | Fleet integration test links 3 full member stores to real master HTTP; master Fleet page E2E tested with local demo host; **browser walkthrough with 3 live member installations not run**. |
| 17 | Replay one incident across hosts + master outage recovery | Master outage/recovery/dedupe verified in Go fleet integration; cross-host service dependency correlation verified in analyzer test; Fleet Time Machine UI supports comparison/shared playhead but cross-host browser replay not run. |
| 18 | Fleet acceptance tests (Section 12) | Substantially automated in Go tests (enrollment replay/expiry, unapproved, spoofed host IDs, revocation, viewer scope isolation incl. exports/APIs/SSE, pause privacy, outage dedupe, backfill exclusions, backup/restore, retention, matching hostnames, master local host). **Not automated/verified:** invalid TLS certificate rejection (requires test PKI), explicit clock-drift scenario via skewed batches, small-quota storage ceiling end-to-end, browser walkthrough with 4 live instances, screenshots from that environment (screenshots are from isolated demo). |

## Known limitations / outstanding

- Not implemented: escalation policies, scheduled report delivery, config-file
  content diff/redaction (metadata-only default), Docker stdout/stderr log
  ingestion, SMTP implicit TLS (465), third-party integration adapters (Nginx
  Proxy Manager, Uptime Kuma, Portainer, Proxmox, Home Assistant, Unraid,
  TrueNAS, Grafana, Prometheus, Flightdeck) beyond documented
  interfaces/guidance.
- Backfill job creation/execution runs on the member device (Settings → Fleet
  on the member; covered in Go test); the master cannot command a member to
  start a backfill and does not poll backfill progress.
- Demo dataset is fixed at seed time; after the 10-minute snapshot lookback,
  live pages needing recent filesystem/container/network snapshots should be
  used in historical mode/Time Machine. (Screenshots/E2E use a historical anchor
  inside the recorded demo window.)
- Docker Compose/Dockerfile and GitHub workflows could not be executed here
  (no Docker binary/daemon); they are authored but unverified at runtime.
- Reverse proxy configs are documented/examples, not integration-tested.
- SMTP/Telegram live delivery not exercised (SMTP needs a server; Telegram API
  is external and hard-coded); webhook/Discord/ntfy/Gotify/in-app dispatch and
  test sends are tested via local HTTP servers.
- Container default compose metrics are container-namespaced; full host
  process/filesystem coverage needs the native recorder or advanced host mounts
  documented in README/compose comments.
- No long-duration soak, Raspberry Pi, or large-fleet performance testing.
- Long-lived `blackbox serve` demo/test processes were started/stopped during
  development; no production services were touched.

## Skipped checks

- `docker build`, `docker compose up`, multi-arch image build (Docker absent).
- `npx playwright install` was unnecessary; E2E used system Chrome
  (`/usr/bin/google-chrome`). Tablet/mobile viewport projects ran; real device
  testing was not performed.
- No TLS/private-CA enrollment test (plain loopback HTTP used in tests).
- No real SMTP server test; no live Telegram test.
- No cross-release upgrade test (first release not yet tagged).
