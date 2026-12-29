# Fleet guide

BlackBox Fleet lets independently installed BlackBox instances share selected observations with one master **without reinstalling or wiping history**. Standalone remains the default and works fully offline.

## Roles

- **Standalone**: default. Local users, recording, Time Machine, alerts and logins work without any network.
- **Master**: enabled by a local administrator under **Settings → Fleet → Enable master mode**. The master may monitor its own server or run as a hub with `BLACKBOX_RECORDER_ENABLED=false`. Its own host is never counted twice. In master mode, Fleet is the default landing page.
- **Member**: an existing full BlackBox installation that enters the master's HTTPS address and an invitation under **Settings → Fleet → Connect to master**. It keeps its own database, users, alert rules and Time Machine. The master can never broaden what the member shares.
- **Recorder-only**: the lightweight `blackbox-recorder` binary can enroll with an invitation directly; it appears clearly labeled as `recorder-only`.
- One master per member (release 1). Self-pairing, non-master invitations, replayed/expired invitations, unapproved ingest, revoked credentials and cloned installation identities are rejected.

## Pairing walkthrough

1. **Master**: Settings → Fleet → Generate invitation (single-use, expires in 10 minutes, note optional, verification phrase shown). Master URL is displayed. The invitation code is shown once — keep it out of URLs, analytics, request logs and shell history; delivery via QR encodes the same invitation.
2. **Member**: Settings → Fleet → Connect to master. Enter master HTTPS address and invitation code. Review destination and default shared categories, then request enrollment. No telemetry is sent yet.
3. **Master**: pending request appears under Settings → Fleet with proposed name, installation ID, fingerprint and the matching verification phrase (also shown to the member). Compare phrases, assign name/group and shared categories, approve (or reject).
4. **Member**: polls status; once approved, it stores its encrypted credential locally and starts sync. Both sides show connection status, first sync, last batch, sync lag/outbox stats and clock offset estimate.
5. Controls: Test connection happens through heartbeats/config; **Pause sharing**, **Resume**, **Rotate credential** (returns new token once; old stops immediately), **Revoke** (credential stops immediately), and **Disconnect** (member returns to standalone; local history kept). Removing a connection never deletes local history; purging master history is a separate explicit action (not automated).

## Network and data flow

- Members make **outbound HTTPS only** to the master (LAN, private VPN, or an HTTPS reverse proxy). No inbound member ports or browser-to-member connections are required. Plain HTTP is accepted only for loopback development; remote URLs must be HTTPS with verified certificates (configure a private CA in the host trust store; certificate verification is never disabled).
- Heartbeat every **15s** is independent of historical replay; SSE from master to browser uses 2s ticks in LIVE mode.
- Versioned batch ingestion (`v=1`) with `X-BlackBox-Protocol` handshake; mismatch returns HTTP 426 with both versions and a remediation hint.
- Every upload is bound to the authenticated member and its approved host ID; all record host IDs are rewritten. Server-side validation, 16 MB body limit, bounded queues and receipts enforce idempotence. Member credentials cannot read another host, sign in as a user, change Fleet settings or execute commands.
- Cursors are persisted per source/stream in the outbox; acknowledgements happen only after durable storage; retries resend identical bytes; late observations are accepted; original UTC event time is preserved separately from received time. Clock offset is an approximate one-way estimate and is shown, never applied to rewrite timestamps.
- Members recover from local history or their bounded persistent outbox with exponential backoff + jitter; current health has higher outbox priority than backfill. Gaps are shown if buffered data is dropped/expired. Intentionally paused intervals are recorded and excluded from automatic replay.
- Retention/downsampling and storage ceilings apply on the master; local recording continues during master outages.

## Sharing categories

Default shared categories: `health` (host metadata/heartbeat/system events), `metrics` (host, filesystem, network numeric samples), `containers` (status/stats/lifecycle), `services` (availability), `incidents` (redacted incident summaries/evidence), `gaps` (recording gaps).

Opt-in (member must explicitly enable; master filters authoritatively): `processes`, `logs` (still redacted), `changes`, `paths` (directory usage/authorized paths).

Raw logs, detailed process data, file paths and configuration contents stay local by default. The master cannot broaden these permissions. Pausing/member-side exclusion omits observations; because batches are filtered again on the master, old/legacy clients cannot leak excluded categories.

## Backfill

Members can backfill historical categories (previous hour, 24 hours, or 7 days) from local history through the durable outbox at lower priority. The UI shows estimated bytes, progress and cancellation. Backfill only uses categories allowed now **and** allowed across recorded policy history (previously excluded categories are never re-uploaded automatically); paused intervals are skipped; data older than local retention is unavailable. Backfill jobs run on the member device (the member's own BlackBox); the master receives them as normal idempotent batches and does not send notifications for historical events.

## Master dashboard

- Summary: reporting / stale (`> 45s` default = 3 missed heartbeats) / unreachable (`> 90s` default = 6 missed heartbeats) with denominators; active critical incidents; unhealthy containers; recording coverage (hosts with samples in the selected range). Hosts are never double-counted. Stale/unreachable hosts show last-known metrics with their age — an unreachable member is not proof of a crashed server.
- Switchable cards and sortable table (name, location, last contact, CPU/memory/disk, network, uptime, containers, incidents, 60-minute sparkline). Filters (search/tag/location/group) persist in the browser.
- Combined incident feed, most resource-constrained servers, full-screen read-only wallboard overlay.
- Drill-down selects the host locally and opens its centrally stored overview/history without another login.
- Fleet Time Machine: one shared playhead; compare hosts at a timestamp; see Fleet section in the Time Machine comparison mode.
- Cross-host service dependencies (Services → Dependencies) feed outage correlation (e.g. DB down on host A → app errors on host B → proxy errors on host C), always labeled as observed/likely correlation, never proven causation.
- Local alerting stays active if the master fails; notification routing is local/configured destinations; repeated notifications are suppressed during backfill.

## Recovery playbook

### Master unavailable

Members continue recording locally and buffering shared batches. When the master returns, sync resumes automatically with backoff; duplicate retries are deduplicated. If a buffer overflowed, a gap/error is recorded and local history covers the outage. Replay/backfill can be triggered after recovery subject to policy and retention.

### Moving the master

1. Backup the master database + `secret.key` (`docs/BACKUP_RESTORE.md`).
2. Install BlackBox on the new host, restore the backup and key, configure the same `BLACKBOX_BASE_URL`/HTTPS address.
3. Members keep their credentials; once the new master is reachable at the same address, sync resumes. If the address changes, update members' connect target by re-enrolling (member settings) or DNS/reverse-proxy cutover. Re-enrollment requires a new invitation and approval.

### TLS / firewall troubleshooting

- Verify member can reach master: `curl -v https://blackbox.example.com/healthz`.
- Check certificate chain/CA trust on the member host (system trust store); never disable TLS verification.
- Allow outbound TCP 443 from member to master only; no inbound member firewall rules are needed.
- Check clock offsets shown in Fleet settings; large offsets are flagged but never rewrite data.
- Invitations expire after 10 minutes; generate a new one and restart enrollment.
- If a member shows unreachable, check the member process, network path and reverse proxy; history remains available on the master.

## Limits (0.1.0)

- One master per member; no nested masters or circular links.
- Backfill execution is member-side; master UI shows member management, invitations, policies and Fleet view; member device runs the backfill worker.
- Wallboard is an authenticated full-screen view of the Fleet page (read-only interactions); dedicated wallboard accounts use the viewer role with scoped hosts.
