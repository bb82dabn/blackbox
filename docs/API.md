# API reference (v0.1.0)

Base URL: `http://127.0.0.1:7070`. JSON everywhere. All timestamps are UTC Unix
milliseconds. Responses use `{"error": "...", "status": N}` for failures.

## Authentication

Browser dashboard sessions use the `bb_session` HttpOnly cookie (SameSite=Lax;
`Secure` when `BLACKBOX_SESSION_SECURE=true` or TLS directly on the server).
Unsafe methods (`POST/PUT/PATCH/DELETE`) require header `X-CSRF-Token` matching
the token returned by login or `GET /api/auth/me`, and a same-origin
`Origin`/`Referer` when present. Token-authenticated ingest endpoints use
`Authorization: Bearer <token>` instead of cookies/CSRF and require
`X-BlackBox-Protocol: 1` for ingest/config/heartbeat (mismatch returns `426`
with server/client protocol + action).

- `POST /api/setup/init` — `{setup_token, username, password, installation_name}`; only before any admin exists; consumes token; returns user + csrf token + session cookie.
- `GET /api/setup/status` — `{needs_setup, setup_complete, installation_name, version, fleet_mode, base_url}`.
- `POST /api/auth/login` — `{username, password, totp_code?, recovery_code?}`; rate limited (10 failures/15 min); returns `{user, csrf_token}`.
- `GET /api/auth/me` — `{authenticated, user?, csrf_token?, needs_setup, setup_complete, fleet_mode, version, installation_name}`.
- `POST /api/auth/logout`
- `POST /api/auth/totp/setup` → `{secret, otpauth_url}`; `POST /api/auth/totp/enable {code}` → `{recovery_codes}`; `POST /api/auth/totp/disable {password}`.
- `POST /api/auth/password` — `{current_password, new_password}`; signs out all sessions.

Roles: `admin` (everything), `operator` (read + incident workflow + annotations), `viewer` (read-only). Non-admin access is restricted to explicit host IDs and host groups; empty scope means no hosts. Scoping applies to all endpoints, exports, search and SSE.

## Setup wizard (authenticated admin)

- `GET /api/setup/state`
- `POST /api/setup/step` — `{installation_name, recording_mode, integrations, retention}`
- `POST /api/setup/complete`

## Users, settings, backups (admin unless noted)

- `GET/POST /api/v1/users`; `PATCH/DELETE /api/v1/users/{id}`; `PUT /api/v1/users/{id}/scopes` (`{hosts, groups}`)
- `GET /api/v1/audit?limit=`
- `GET /api/v1/settings` (any authenticated); `PUT /api/v1/settings` (admin) — `{installation_name, recording_mode, stale_after_sec, unreachable_after_sec, retention}`
- `GET /api/v1/storage/usage`; `GET /api/v1/storage/retention-preview` (admin)
- `GET/POST /api/v1/backups` (admin)

## Hosts and historical data

All under `/api/v1/hosts/{id}/` (host scope enforced, 404 if unauthorized):

- `GET /api/v1/hosts` (scoped list), `GET/PATCH /api/v1/hosts/{id}`
- `GET overview?at=` — snapshot summary: sample, processes, containers/services summaries, active incidents, recent changes, activity, filesystems, networks, gaps, storage usage/retention.
- `GET snapshot?ts=` — complete state at or before `ts`: sample, processes (nearest snapshot ts), containers, services, incidents active at ts, events/changes ±window, logs ±60s, gaps, filesystems, networks. No interpolation.
- `GET series?metric=a,b&entity=&from=&to=&res=` — server-side rollup aggregation; auto resolution 5s/60s/900s/3600s; returns `{series:[...]}` for multiple metrics or one `SeriesResult`.
- `GET timeline?from=&to=` — tracks descriptors, metric series markers (`events`, `changes`, `gaps`, `container_events`, `incidents`, `annotations`, `service_checks`, `service_results`), resolution metadata.
- `GET investigate?from=&to=` — deterministic summary lines of incidents/events/changes/gaps/metric peaks/top process/containers/annotations.
- `GET processes?ts=&sort=cpu|rss|name|pid&limit=`
- `GET containers?ts=&from=&to=`; `GET containers/{container_id}?from=&to=` — snapshots, events, logs, related incidents.
- `GET storage?ts=&from=&to=` — filesystems, directory usage, projections (linear estimate + note), latest directories.
- `GET network?ts=&from=&to=`; `GET services?ts=`
- `GET events?from=&to=&limit=`; `GET changes?from=&to=&kind=&limit=`; `GET gaps?from=&to=`
- `GET logs?from=&to=&q=&severity=&source=&container=&limit=&order=&before_id=&after_id=` (FTS5)
- `GET/POST /api/v1/hosts/{id}/annotations`; `DELETE /api/v1/hosts/{id}/annotations/{aid}`
- `GET/POST /api/v1/hosts/{id}/recorders` (admin; token shown once)

Global: `GET /api/v1/logs?host=`, `GET /api/v1/logs/context?host=&id=&before=&after=`, `GET /api/v1/changes?host=`, `GET /api/v1/events?host=`, `GET /api/v1/search?q=`, `GET /api/v1/stream?host=` (SSE; events `connected`, `tick` every 2s).

## Incidents, services, alerts, reports

- `GET /api/v1/incidents?host=&status=active|resolved|archived&severity=&from=&to=&limit=`
- `GET /api/v1/incidents/{id}` — includes evidence and causes.
- `PATCH /api/v1/incidents/{id}` — `{acknowledged, archived, status, notes, resolution_notes, cause_label, cause_feedback: confirmed|rejected|""}` (operator/admin).
- `GET /api/v1/incidents/{id}/report?format=json|html|csv|pdf`
- `GET/POST/PATCH/DELETE /api/v1/services[/{id}]` (admin writes), `GET /api/v1/services/{id}/results?from=&to=`
- `GET/POST/DELETE /api/v1/service-dependencies[/{id}]`
- `GET/POST/DELETE /api/v1/directories[/{id}]`, `GET/POST/DELETE /api/v1/log-sources[/{id}]` (file/journal; docker logs explicitly unsupported)
- Alert rules: `GET/POST/PATCH/DELETE /api/v1/alert-rules[/{id}]`
- Channels (admin): `GET/POST/PATCH/DELETE /api/v1/notification-channels[/{id}]`, `POST /api/v1/notification-channels/{id}/test`
- `GET /api/v1/notifications?limit=`
- Maintenance: `GET/POST/DELETE /api/v1/maintenance-windows[/{id}]`
- Reports: `GET /api/v1/reports?kind=&host=&from=&to=`, `GET /api/v1/reports/export?format=pdf|html|json|csv&kind=&host=&from=&to=`, `GET /api/v1/reports/briefing?host=&at=`

## Fleet master administration (authenticated)

- `GET /api/v1/fleet/overview?from=&to=&at=`; `GET /api/v1/fleet/members`
- `GET/PUT /api/v1/fleet/settings` (`{fleet_mode: standalone|master|member}`; member mode requires invitation connect)
- `GET/POST /api/v1/fleet/invitations` (admin; invitation code returned once; expires 10 minutes)
- `GET /api/v1/fleet/enrollments?status=`; `POST /api/v1/fleet/enrollments/{id}/approve` (`{name, group, shared_categories}`), `POST .../reject` (admin)
- `PATCH /api/v1/fleet/members/{id}` (`{paused, shared_categories}`), `POST .../rotate`, `POST .../revoke` (admin)
- `GET/POST /api/v1/fleet/backfill-jobs`, `POST /api/v1/fleet/backfill-jobs/{id}/cancel` (admin)
- `GET /api/v1/fleet/outbox?stream=fleet`
- Member-side connect: `POST /api/v1/fleet/connect` (`{master_url, invitation_code, name?, group?}`), `GET /api/v1/fleet/connect/status`, `POST /api/v1/fleet/disconnect`

## Fleet / recorder machine endpoints (bearer tokens, no cookies/CSRF)

- `POST /api/fleet/v1/enroll` — member enrollment begin with invitation (`invitation_code, installation_id, host_id, hostname, name, proposed_group, fingerprint, poll_secret_hash, credential_hash, credential_prefix, member_kind, member_version`). Returns `{id, status, verification_phrase, protocol_version}`. 403 expired/used; 409 already enrolled; 409 if not master.
- `GET /api/fleet/v1/enroll/{id}` — `Authorization: Bearer <poll secret>`; returns status/phrase.
- `POST /api/fleet/v1/batches` — `Authorization: Bearer <member credential>`; body is a `Batch` envelope. Default shared categories filter; host IDs rewritten; paused → ack without persisting; duplicate → `{ok:true, duplicate:true}`; seq conflict → 409; invalid → 422; revoked → 401 `credential revoked`.
- `POST /api/fleet/v1/heartbeat` — `{sent_at, version, hostname}`; returns `{ok, server_time, clock_offset_ms, paused, shared_categories, protocol_version, master_version}`.
- `GET /api/fleet/v1/config` — `{paused, revoked, shared_categories, host_id, master_time, protocol_version, master_version}`.
- `POST /api/recorder/v1/batches` — `Authorization: Bearer <recorder token>`; body is a `Batch` envelope; idempotent receipts; returns `BatchAck`.

### Batch envelope

```json
{
  "v": 1,
  "id": "unique-batch-id",
  "stream": "local|fleet|recorder",
  "seq": 42,
  "sent_at": 1798570000000,
  "host": { "hostname": "...", "os": "...", "...": "..." },
  "heartbeat": { "sent_at": 1798570000000, "version": "0.1.0", "hostname": "...", "sharing": "active" },
  "samples": [...], "filesystems": [...], "networks": [...], "processes": [...],
  "containers": [...], "container_events": [...], "events": [...], "logs": [...],
  "changes": [...], "gaps": [...], "incidents": [...], "service_results": [...],
  "directory_usage": [...]
}
```

`GET /healthz` and `GET /readyz` are public. Static dashboard is served for all
non-API paths with SPA fallback.
