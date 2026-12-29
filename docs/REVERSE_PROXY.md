# Reverse proxy, TLS and remote access

BlackBox binds to `127.0.0.1:7070` by default. For remote access, terminate TLS
at a reverse proxy on the same host. Never expose plain HTTP BlackBox directly
to an untrusted network.

When running behind HTTPS, set on BlackBox:

```bash
BLACKBOX_BASE_URL=https://blackbox.example.com
BLACKBOX_SESSION_SECURE=true
BLACKBOX_TRUSTED_PROXIES=127.0.0.1
```

`BLACKBOX_TRUSTED_PROXIES` controls whether `X-Forwarded-For` is trusted for
client IPs (audit log / rate limiting). Only include your proxy addresses.

## Nginx Proxy Manager (NPM)

1. Point DNS `blackbox.example.com` at your NPM host and create a Proxy Host:
   - **Domain Names**: `blackbox.example.com`
   - **Scheme**: `http`
   - **Forward Hostname / IP**: `127.0.0.1` (or the BlackBox container name on the same Docker network)
   - **Forward Port**: `7070`
   - Enable **Block Common Exploits**
   - Enable **Websockets Support** (helpful for proxied connections; SSE is HTTP streaming)
   - Enable **Cache Assets** = off for `/api` (NPM doesn't cache by default; do not cache API)
2. **SSL** tab: request a Let's Encrypt certificate (or upload your cert),
   enable **Force SSL**, **HTTP/2 Support**, **HSTS Enabled**.
3. **Advanced** tab (important for Server-Sent Events `/api/v1/stream` and large batch uploads):

```nginx
client_max_body_size 16m;
proxy_buffering off;
proxy_cache off;
proxy_read_timeout 3600s;
proxy_send_timeout 3600s;
proxy_http_version 1.1;
proxy_set_header Host $host;
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header X-Forwarded-Proto $scheme;
gzip off;
```

4. Save. Verify `https://blackbox.example.com/healthz` returns `{"status":"ok"}`.
5. Update BlackBox env (`BLACKBOX_BASE_URL`, `BLACKBOX_SESSION_SECURE=true`,
   `BLACKBOX_TRUSTED_PROXIES` to NPM's address) and restart. If BlackBox runs
   in Docker behind NPM on another container, put both on the same user-defined
   Docker network and forward to the container name/port; keep BlackBox's
   published port on `127.0.0.1` only.

A ready-to-adapt Nginx config is in `deploy/nginx/blackbox.conf`.

### Fleet members and TLS

- Members require **HTTPS** to reach the master's public URL
  (`https://blackbox.example.com`) — plain HTTP is only allowed for loopback.
- Use publicly trusted certificates (Let's Encrypt) or install a private CA
  certificate into each member host's system trust store. Certificate
  verification is never disabled by BlackBox.
- Members only need outbound TCP 443; no inbound ports or port forwarding on
  member hosts.
- Alternatively, connect over a private VPN (WireGuard/Tailscale) and use an
  HTTPS name/private CA; if you temporarily use `http://127.0.0.1:PORT` through
  an SSH tunnel, that is loopback and allowed.

## Private-network example

- Master: Docker Compose on a home server, bound `127.0.0.1:7070`, fronted by
  NPM + Let's Encrypt for `blackbox.home.example` or a private CA name.
- Members: full BlackBox instances or `blackbox-recorder` binaries in remote
  locations/VPN peers; each initiates outbound HTTPS to the master.
- Firewall: allow outbound 443 from members → master; allow 443 inbound only on
  the proxy; keep 7070 loopback-only; block direct access to member dashboards
  if not wanted (members can stay loopback-bound with no inbound exposure).

## Security checklist

- TLS only, HSTS, redirect HTTP → HTTPS.
- Keep `BLACKBOX_SESSION_SECURE=true` behind HTTPS.
- Don't expose `/data` or backups via the proxy.
- Do not put invitation codes or tokens in URLs; they are POST bodies/headers.
- Restrict admin access; use viewer/operator accounts for day-to-day users.
- Keep proxy and BlackBox updated; monitor the audit log.
