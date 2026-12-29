# Security Policy

## Reporting a vulnerability

Please report suspected vulnerabilities privately via GitHub Security Advisories
for `bb82dabn/blackbox` rather than opening a public issue. Include the affected
version, reproduction steps and impact. Do not include real credentials or
production data.

## Security model

- **Local-first, no telemetry.** BlackBox makes no outbound network requests
  except: (a) member-to-master Fleet sync to the URL you configure, (b) explicit
  service health checks you configure, (c) optional notification destinations
  you configure, and (d) Docker Engine API calls over the local Unix socket when
  Docker monitoring is enabled.
- **Authentication.** Passwords use Argon2id (`golang.org/x/crypto/argon2`).
  Sessions use random 256-bit tokens; only their SHA-256 hash is stored in the
  database. Cookies are HttpOnly and SameSite=Lax; set `BLACKBOX_SESSION_SECURE=true`
  behind HTTPS. Unsafe requests require the per-session CSRF token and a
  same-origin Origin/Referer. Login attempts are rate limited in memory.
- **Authorization.** Roles: `admin`, `operator`, `viewer`. Non-admin users only
  see hosts in their explicit host scopes and group scopes; an empty scope means
  no hosts. Scoping is enforced on list endpoints, host endpoints, logs, search,
  reports/exports, SSE streams and Fleet member views.
- **Secrets at rest.** TOTP secrets, member credentials and notification channel
  configuration may contain secrets; the local secret key lives in
  `data/secret.key` (0600) separate from the SQLite database (0640). Back up
  the key separately and keep the data directory restricted.
- **Setup.** A one-time first-run setup token is written to `data/setup.token`
  (0600) and logged locally; it is consumed by the setup wizard and cannot be
  reused. There are no default passwords; the demo environment is isolated in
  its own database/volume and clearly labeled.
- **Recorder isolation.** The recorder is read-only. It never executes
  remediation commands. Docker monitoring uses an explicit allowlist of GET
  endpoints; there is no Docker API proxy exposed to the dashboard, and
  environment variables/secret mounts are never collected. Raw command lines
  and environments are not collected.
- **Redaction.** Credentials, authorization headers, API keys, tokens, URLs with
  passwords, JWTs and private keys are redacted before log persistence and again
  at ingest. Redaction is pattern-based defense in depth, not a guarantee for
  arbitrary custom formats; configure log source exclusions and opt-in carefully.
- **Fleet.** Members initiate outbound HTTPS (plain HTTP only for loopback).
  Master URLs must use HTTPS for remote hosts. Invitations are single-use and
  expire after 10 minutes; invitation codes and credentials are stored hashed;
  credentials can be rotated and revoked immediately. Member credentials only
  permit batch/heartbeat/config for their approved host and default sharing
  excludes logs, processes, paths and change details. Master-side policy is
  authoritative.
- **Backups.** `blackbox backup` and the API use SQLite `VACUUM INTO` with a
  SHA-256 checksum; `blackbox restore` verifies SQLite integrity, writes a
  `.before-restore` rollback copy and refuses to run while the server holds the
  data directory lock.

## Supported versions

Pre-1.0: only the latest `main` branch is supported with security fixes.

## Scope

Out of scope: vulnerabilities requiring a compromised host/root, issues caused
by exposing BlackBox directly to the internet without TLS, and missing features
documented as known limitations in `docs/PROGRESS.md`.
