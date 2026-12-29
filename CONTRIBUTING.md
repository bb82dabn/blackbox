# Contributing to BlackBox

Thanks for helping build BlackBox. The product's job is historical investigation:
recording what happened, reconstructing incidents and explaining why, without
cloud dependencies or fabricated data.

## Ground rules

- Never fabricate production data, placeholder UI, dead buttons or fake stats.
- Synthetic data is only allowed in the explicitly isolated demo environment and
  tests.
- Do not add automatic remediation/command execution or hidden outbound calls.
- Keep the core useful without optional integrations.
- Preserve existing routes, APIs, state management and auth unless a change is
  explicitly part of the work.

## Development setup

Requirements: Go (see `go.mod`), Node.js 22+, npm, gcc (optional for `-race`).

```bash
# Backend
go build ./...
go test ./...
go vet ./...

# Frontend
cd frontend
npm ci
npm run dev        # proxies /api to 127.0.0.1:7070
npm run typecheck
npm test
npm run build

# Full build with embedded UI
make build

# Browser E2E in an isolated synthetic demo environment
./scripts/e2e.sh
```

## Database migrations

SQL migrations are embedded from `migrations/`. Never edit an applied migration
in a released version; add `NNNN_description.sql`. Migrations run in a single
`BEGIN IMMEDIATE` transaction with checksum verification.

## Code layout

- `internal/model` — domain and wire types
- `internal/store` — all SQL, ingest/idempotency, rollups, retention, backups
- `internal/recorder` — Linux collectors, log tailing, checks, Docker allowlist
- `internal/analyzer` — deterministic detectors, correlation and troubleshooting
- `internal/fleet` — enrollment, sync worker, backfill
- `internal/server` — Chi HTTP API, auth/CSRF/scopes, SSE, setup wizard API
- `internal/report` — JSON/HTML/CSV/PDF reports and briefing
- `internal/notify` — notification dispatch and channels
- `internal/app` — composition root, workers, demo seeding
- `frontend/` — React + TypeScript + Vite + Tailwind (shadcn-style UI), uPlot,
  ECharts, TanStack Query/Table, Zustand

## Pull requests

- Keep changes focused; include tests for behavior changes.
- Update `docs/PROGRESS.md` / relevant docs when capabilities or limitations change.
- Run the checklist in `.github/PULL_REQUEST_TEMPLATE.md`.
- Be honest: don't mark something complete unless it has been implemented and
  verified.
