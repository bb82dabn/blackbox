# Backup and restore

## What needs backing up

- **Database** (`data/blackbox.db`): all historical observations, incidents,
  users/sessions, settings, Fleet memberships, outbox/buffer state.
- **Secret key** (`data/secret.key`, mode 0600): encrypts TOTP secrets and Fleet
  member credentials. Keep it in a separate secure location from the database
  backup. Losing it does not corrupt historical metrics, but encrypted secrets
  become unrecoverable (members would need credential rotation; TOTP reset).
- **Recorder buffer/token** (standalone recorder): `recorder-buffer.db` and
  `recorder.token` in the recorder data directory. These are optional; after
  restart the recorder re-establishes from its token file.

## Create a backup

### UI or API (server running)

Settings → Backups → **Create backup now**, or:

```bash
POST /api/v1/backups     # admin session + CSRF token
GET  /api/v1/backups
```

Backups are written to `data/backups/blackbox-YYYYMMDD-HHMMSS.db` with mode
0640 using SQLite `VACUUM INTO` for a consistent snapshot, plus a SHA-256
checksum recorded in the database metadata.

### CLI (server stopped)

```bash
blackbox backup -out /secure/backups/blackbox-$(date +%F).db
```

The CLI acquires the data-directory lock; if the server is running, use the API
or stop the server first.

### Raw file copy (cold backup)

If the server is stopped, copying `data/blackbox.db` (and any `-wal`/`-shm`
files) is safe. Prefer the `VACUUM INTO` path above for a single clean file.

## Restore

1. Stop BlackBox (required — the CLI refuses to restore while the lock is held).
2. Run:
   ```bash
   blackbox restore -in /secure/backups/blackbox-2026-01-01.db
   ```
3. The command:
   - verifies the SQLite file header;
   - opens the backup read-only and runs `PRAGMA integrity_check` (must be `ok`);
   - copies the current database to `blackbox.db.before-restore` as a rollback;
   - atomically replaces the database and removes `-wal`/`-shm` sidecars.
4. Restore `secret.key` from your separate secure copy if the original was lost
   (same key required to decrypt stored secrets).
5. Start BlackBox and verify hosts, incidents, Time Machine and Settings.

## Tested behavior

Automated tests cover `VACUUM INTO` backup creation, checksum metadata,
validation/integrity checks, and restoring a master backup into a fresh store
(see `internal/server/server_test.go`, `internal/store/store_test.go`,
`internal/fleet/fleet_integration_test.go`).

## Encryption and offsite copies

BlackBox does not encrypt database backups itself; store backups on encrypted
storage and restrict access — monitoring data can contain sensitive topology,
service names, redacted log lines and incident details. Never place the secret
key in the same untrusted location as the database backup.
