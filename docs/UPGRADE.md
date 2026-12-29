# Upgrade guide

BlackBox runs embedded, checksummed SQLite migrations on startup and refuses to
start if an applied migration file changed. Migrations run transactionally.

## Recommended procedure

1. **Create a backup** (UI Settings → Backups → Create backup now, or CLI with
   the server stopped):
   ```bash
   blackbox backup -out /path/to/backup-$(date +%F).db
   ```
   Also back up `data/secret.key` separately.
2. **Stop BlackBox** gracefully (`docker compose stop blackbox` or
   `systemctl stop blackbox`).
3. **Update**:
   - Docker Compose: `git pull` then `docker compose build && docker compose up -d`.
   - Native: `git pull && make build`, install binaries, restart service.
4. **Watch startup logs** for migration output and errors.
5. **Verify**: open the dashboard, check Settings (version), an existing
   incident and the Time Machine; confirm the recorder is reporting.

## Rollback

- Stop BlackBox.
- Restore the pre-upgrade backup:
  ```bash
  blackbox restore -in /path/to/backup.db
  ```
  The restore verifies SQLite integrity, writes `<db>.before-restore`, replaces
  the database and removes stale WAL/SHM files.
- Reinstall the previous binaries/images and start.

Because migrations are append-only after release, rolling back the binary
without restoring the database from before the upgrade is unsupported.

## Docker volume upgrades

```bash
docker compose pull   # if using a published image you built/allowed
docker compose up -d --build
```

If you bind-mount `./data:/data` as a host user instead of using the named
volume, ensure the host directory is writable by UID/GID `10001:10001`:

```bash
sudo chown -R 10001:10001 ./data
```

## Zero-loss behavior

- Local history in SQLite is preserved across binary restarts and upgrades.
- Fleet member identity (installation ID, host ID, sync outbox, enrollment
  credential) persists in the database/settings and survives restarts.
- Upgrading a standalone installation and enabling master mode under
  Settings → Fleet does not wipe or reinstall anything.
