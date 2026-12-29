# Roadmap

BlackBox's defining goal: drag the timeline backward, watch server historical
state change, and understand why an incident happened. Features that do not
serve historical reconstruction, system health or incident investigation are
secondary.

Live progress, verified test results and known limitations are tracked in
[`docs/PROGRESS.md`](docs/PROGRESS.md).

## Shipped in 0.1.0 (see CHANGELOG)

- Phase 1 foundation: backend, SQLite/WAL, auth/CSRF/scopes, embedded
  migrations, native Go recorder, standalone recorder binary, local host
  identities, master/member pairing + live telemetry, Docker Compose, setup
  wizard, live Overview.
- Phase 2 flight recorder: historical storage with rollups, event/change/log
  ingestion, 15-track Time Machine, playhead snapshots, process history,
  playback controls, bookmarks/annotations, shareable historical URLs,
  comparison mode, retention + storage ceiling, Fleet playback/outage
  recovery/backfill.
- Phase 3 incident intelligence: deterministic detectors, alert rules,
  incident grouping/lifecycle, correlation with evidence, confidence
  explanations, cause feedback, historical replay, incident reports.
- Phase 4 extended monitoring: read-only Docker monitoring, storage explorer +
  treemap/projections, service checks/dependencies, network view, FTS5 log
  explorer, change tracking.
- Phase 5 operations: Fleet management/scoped access/quotas/revocation,
  notifications (in-app/Discord/webhook/ntfy/Gotify/Telegram/SMTP),
  backup/restore, user roles/scopes, TOTP, on-demand reports.
- Phase 6 polish: demo environment, automated Go/Vitest/Playwright tests,
  screenshots, Docker/systemd/reverse proxy docs, OSS files, CI + release
  workflows.

## Next

- Escalation policies, scheduled report delivery, report scheduling.
- Optional integration adapters (Nginx Proxy Manager, Uptime Kuma, Portainer,
  Proxmox, Home Assistant, Unraid, TrueNAS, Grafana/Prometheus exporter,
  Flightdeck) with read-only API credentials.
- Docker stdout/stderr log ingestion through the allowlisted collector;
  SMTP implicit TLS (465).
- Optional explicitly-enabled redacted config-file diffs for approved
  non-sensitive files.
- Backfill progress polling from the master (creation/execution is member-side
  and available in the member UI).
- Performance benchmarking/publication of measured resource budgets.
- Role/group management UI for Fleet group scopes; wallboard-specific tokens.
- Compressed historical archives beyond retention.

## Non-goals

- Automatic remediation or remote command execution.
- Continuous AI/cloud dependency for core analysis.
- Public inbound ports on members or browser-to-member direct connections.
- A generic chart collection disconnected from historical investigation.
