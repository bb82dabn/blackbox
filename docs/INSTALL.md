# Installation

## Docker Compose (recommended)

```bash
git clone https://github.com/bb82dabn/blackbox.git
cd blackbox
docker compose up -d
```

- UI/API: http://localhost:7070 (published only on `127.0.0.1` by default).
- Data lives in the named volume `blackbox_data` mounted at `/data`: SQLite DB,
  `secret.key`, one-time `setup.token`, backups.
- Find the first-run setup token in logs or in the data volume:

```bash
docker compose logs blackbox | grep -i setup
docker compose exec blackbox cat /data/setup.token
```

Open http://localhost:7070, follow the 8-step wizard. The setup token is single
use and removed on completion.

### Container limitations

The default container runs non-root with a read-only root filesystem, all
capabilities dropped and `no-new-privileges`. Some kernel counters can reflect the host, but the
process list and filesystem mounts reflect the container's view. Host networking
only changes network visibility.

For host process and filesystem monitoring, run the [native recorder](RECORDER.md)
on Linux with access to the resources you need. If using advanced bind mounts,
the recorder resolves `proc` and `sys` under `BLACKBOX_ROOT`. Check that both
exist under that same prefix. Compare a known host process and disk mount
against the dashboard before relying on recorded history.

The Docker socket is **not** mounted by default. To monitor containers, mount
`/var/run/docker.sock:/var/run/docker.sock:ro` and understand that the socket is
root-equivalent even though BlackBox only calls read-only GET endpoints.

### Demo profile

```bash
docker compose --profile demo up -d
# http://localhost:7071 — demo / demo-blackbox-123
```

Uses a separate volume `blackbox_demo_data`, sets `BLACKBOX_DEMO=true`, disables
the real recorder and seeds synthetic scenarios ending at seed time. Only sign
in with the demo account in this isolated environment.

## Native binaries

Requirements: Go matching `go.mod`, Node.js 22+ for the UI.

```bash
make build
sudo install -m 0755 bin/blackbox bin/blackbox-recorder /usr/local/bin/
sudo useradd --system --home /var/lib/blackbox --shell /usr/sbin/nologin blackbox
sudo install -d -o blackbox -g blackbox -m 750 /var/lib/blackbox
sudo cp deploy/systemd/blackbox.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now blackbox
```

Logs appear in `journalctl -u blackbox`; the first-run setup token is logged and
written to `/var/lib/blackbox/setup.token`.

For a dedicated Fleet hub without local recording:

```bash
sudo systemctl edit blackbox   # add Environment=BLACKBOX_RECORDER_ENABLED=false
```

## Configuration

Copy `.env.example` to `/etc/blackbox/blackbox.env` or configure your service
manager. Key choices:

- Bind loopback by default. For remote access, put a TLS reverse proxy in front
  (see `docs/REVERSE_PROXY.md`) and set `BLACKBOX_BASE_URL=https://…`,
  `BLACKBOX_SESSION_SECURE=true`, `BLACKBOX_TRUSTED_PROXIES=127.0.0.1`.
- Keep `data/secret.key` separate from database backups; it encrypts TOTP
  secrets and Fleet credentials.
- Enable log ingestion explicitly (`BLACKBOX_LOG_PATHS` / Log sources UI) and
  review the redaction notice.
- Install `blackbox-recorder` on other Linux hosts — see `docs/RECORDER.md`.

## First login and security notes

- No default passwords exist. The first administrator is created with the
  one-time setup token.
- Setup token is stored with mode 0600; do not expose it.
- After setup, enable TOTP under Settings → Security & users.
- For headless provisioning: `BLACKBOX_ADMIN_PASSWORD=... blackbox admin create -username admin -complete`.
