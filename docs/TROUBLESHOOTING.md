# Troubleshooting

## Startup

**"data directory is in use by another BlackBox process"**
Only one process may write a data directory. Stop the other instance (or use a
different `BLACKBOX_DATA_DIR`). The lock is `blackbox.db.lock`.

**"migration NNNN checksum mismatch"**
The database was created by a different build of the same migration file. Use
the matching binary version or restore from backup. Never edit applied
migrations.

**No setup token / "setup already completed"**
The token file is consumed when the first administrator is created. If you have
no admin: stop BlackBox, create an admin via CLI
(`BLACKBOX_ADMIN_PASSWORD=... blackbox admin create -username admin -complete`),
or start with a fresh data directory for a new install. The setup token is
printed in logs and stored at `data/setup.token` (0600).

**Server won't bind**
Default address is `127.0.0.1:7070`; inside containers use
`BLACKBOX_ADDR=0.0.0.0:7070`. Check `blackbox` logs for the listen error.

## Dashboard / API

**401/403 on state-changing requests**
Sessions use HttpOnly cookies plus a per-session CSRF token. If you changed
`BLACKBOX_BASE_URL`/domain, sign in again. Ensure reverse proxy passes `Host`
and `X-Forwarded-Proto`; set `BLACKBOX_TRUSTED_PROXIES`. Behind HTTPS set
`BLACKBOX_SESSION_SECURE=true` so cookies are Secure; if you access via plain
HTTP while it's true, login cookies won't be stored.

**SSE/live updates stop behind a proxy**
Disable proxy buffering/caching and allow long-lived responses:
`proxy_buffering off; proxy_read_timeout 3600s; gzip off;`. See
`docs/REVERSE_PROXY.md`.

**Demo shows no filesystem/container data after some time**
The demo dataset is a fixed historical window ending at seed time. Use the Time
Machine or set a historical timestamp inside the recorded window (the demo is
for replay). For live monitoring run a normal install/recorder.

**Empty lists instead of an error**
Check that your user has host/group scopes assigned (Settings → Security &
users). Non-admin users with no scopes see no hosts by design.

## Recorder

**No metrics on the host**
- Check host connectivity in the selector; look at `data/blackbox.db` sample
  count or Overview. Embedded recorder can be disabled by
  `BLACKBOX_RECORDER_ENABLED=false` or recording mode `remote`.
- Container deployments: `/proc` inside the container is container-namespaced
  for processes; use the native recorder for full host process/filesystem
  visibility.
- Verify `BLACKBOX_ROOT` if using a host-root mount.
- In Docker, check logs for `data directory is in use` or permissions on `/data`
  (named volume recommended; bind mounts must be writable by UID 10001).

**Recorder gaps / "Host unreachable"**
Members keep local data and retry during master outages. Check network/TLS/clock,
member process health and outbox stats (`GET /api/v1/fleet/outbox` on member).
An unreachable state means no heartbeat/observation recently; it is not proof
the host crashed.

**Standalone recorder rejects batches / retries forever**
- `401` → token wrong/rotated/revoked; re-enroll or update token file.
- `403/422` → enrollment not approved or invalid payload (recorder logs reason).
- `409` → sequence conflict/integrity (should not occur with intact outbox;
  remove corrupted `recorder-buffer.db` after noting the gap).
- `426` → protocol version mismatch; upgrade recorder/core to matching versions.

**Docker monitoring unavailable**
Optional. Ensure `/var/run/docker.sock` is mounted and `BLACKBOX_DOCKER_ENABLED=true`.
BlackBox never calls write endpoints, but the socket itself is privileged — mount
only if you want container observability. For a non-root container, socket
permissions matter; a dedicated `blackbox-recorder` on the host is often safer.

**Logs not appearing**
Log ingestion is opt-in. Add approved files via Logs → Log sources or set
`BLACKBOX_LOG_PATHS` on the recorder; journal requires `BLACKBOX_JOURNAL_ENABLED=true`
and `journalctl` access. Check source checkpoints and that files are readable.

**Service checks failing unexpectedly**
Checks originate from the recorder host: verify DNS/network from that host,
timeouts/retries, expected status code, redirect policy (same host only), and
TLS trust. Maintenance windows suppress notifications without erasing results.

## Incidents & alerts

**No incidents for a known problem**
Detectors use defaults (CPU ≥ 90% for 60s, memory ≥ 90% for 60s, disk ≥ 90% for
60s, etc.) and alert rules require the configured duration. Check the global
time range includes the incident, the condition persisted long enough, and data
exists (gaps are reported as recorder_interruption). Use Alert rules for custom
thresholds.

**Notifications not sent**
Nothing is sent until you create and enable a channel and its minimum severity
is met. Check Alerts → Destinations enabled, Alerts → Delivery history for
attempts/error (e.g. webhook status code, SMTP auth/TLS), maintenance windows,
and that alerts are not suppressed. SMTP supports STARTTLS (port 587); port 465
implicit TLS is not implemented.

**Cause feedback disappeared**
Feedback is preserved by cause label when analysis reruns. If the detector
creates a new episode after resolution, feedback starts fresh for the new
incident.

## Retention / storage

**Disk usage not shrinking**
Retention/vacuum of SQLite does not immediately shrink the file; free pages are
reused. WAL may retain size until checkpoint. Emergency trimming triggers when
the configured storage ceiling is exceeded (Settings → Retention). Use
`GET /api/v1/storage/retention-preview` to preview deletions.

**Retention deleted data I expected to keep**
Retention windows are in days and run in the background (and after startup).
Incident summaries are preserved longer than raw data. Increase retention under
Settings → Retention & storage.

## Backup / restore

**Backup CLI says database in use**
Stop the server first or use Settings → Backups (API uses a consistent online
snapshot). `blackbox restore` refuses while the lock is held and verifies
`PRAGMA integrity_check`; it keeps `blackbox.db.before-restore`.

## Fleet

See `docs/FLEET.md` troubleshooting (TLS chain, outbound 443 only, invitation
expiry, clock offset, pause semantics, revocation/re-enrollment).

## Gathering diagnostics

- Server logs: `BLACKBOX_LOG_LEVEL=debug`, `BLACKBOX_LOG_FORMAT=text`.
- `GET /healthz`, `GET /readyz`, `GET /api/v1/settings`, `GET /api/v1/storage/usage`.
- Browser console/network (SSE `/api/v1/stream`).
- Do not share `data/secret.key`, setup tokens, recorder/member credentials or
  invitation codes.
