-- BlackBox schema extensions (pre-release). Adds fleet sync outbox, recorder
-- credentials, operational monitoring tables and constraints required by the
-- implementation. All times are UTC Unix milliseconds.

ALTER TABLE metric_rollups ADD COLUMN last_ts INTEGER NOT NULL DEFAULT 0;

ALTER TABLE log_entries ADD COLUMN container_id TEXT NOT NULL DEFAULT '';
CREATE INDEX log_entries_container_ts ON log_entries(host_id, container_id, ts DESC);

ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

CREATE TABLE recovery_codes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id TEXT NOT NULL,
  code_hash TEXT NOT NULL,
  used_at INTEGER
);
CREATE INDEX recovery_codes_user ON recovery_codes(user_id);

ALTER TABLE notifications ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notifications ADD COLUMN next_attempt_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notifications ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notifications ADD COLUMN severity TEXT NOT NULL DEFAULT 'warning';
ALTER TABLE notifications ADD COLUMN host_id TEXT NOT NULL DEFAULT '';
CREATE INDEX notifications_pending ON notifications(status, next_attempt_at);

ALTER TABLE container_snapshots ADD COLUMN image_id TEXT NOT NULL DEFAULT '';
ALTER TABLE container_snapshots ADD COLUMN cpu_limit REAL NOT NULL DEFAULT 0;
ALTER TABLE container_snapshots ADD COLUMN restart_policy TEXT NOT NULL DEFAULT '';

ALTER TABLE fleet_members ADD COLUMN member_kind TEXT NOT NULL DEFAULT 'full'; -- full, recorder-only

CREATE INDEX incidents_dedupe_active ON incidents(host_id, dedupe_key)
  WHERE dedupe_key != '' AND status IN ('detected','active','recovering');
CREATE INDEX ingest_receipts_received ON ingest_receipts(received_at);

ALTER TABLE incident_evidence ADD COLUMN dedupe_key TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX incident_evidence_dedupe ON incident_evidence(incident_id, dedupe_key)
  WHERE dedupe_key != '';

-- Immutable member/recorder outbox. Payload bytes are retried verbatim.
CREATE TABLE sync_outbox (
  stream TEXT NOT NULL,
  seq INTEGER NOT NULL,
  batch_id TEXT NOT NULL UNIQUE,
  payload BLOB NOT NULL,
  priority INTEGER NOT NULL DEFAULT 0, -- higher = sent first
  status TEXT NOT NULL DEFAULT 'pending', -- pending, sending, failed, done
  attempts INTEGER NOT NULL DEFAULT 0,
  next_attempt_at INTEGER NOT NULL DEFAULT 0,
  last_error TEXT NOT NULL DEFAULT '',
  bytes INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (stream, seq)
) WITHOUT ROWID;
CREATE INDEX sync_outbox_ready ON sync_outbox(status, priority DESC, seq);

CREATE TABLE outbox_state (
  stream TEXT PRIMARY KEY,
  last_seq INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE recorder_sources (
  id TEXT PRIMARY KEY,
  host_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  token_hash TEXT NOT NULL UNIQUE,
  token_prefix TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT 'independent', -- embedded, independent, member
  revoked INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE backfill_jobs (
  id TEXT PRIMARY KEY,
  host_id TEXT NOT NULL DEFAULT '',
  from_ts INTEGER NOT NULL,
  to_ts INTEGER NOT NULL,
  categories_json TEXT NOT NULL DEFAULT '[]',
  status TEXT NOT NULL DEFAULT 'pending', -- pending, running, done, cancelled, failed
  estimated_bytes INTEGER NOT NULL DEFAULT 0,
  transferred_bytes INTEGER NOT NULL DEFAULT 0,
  total_batches INTEGER NOT NULL DEFAULT 0,
  sent_batches INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE sync_policy_history (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  categories_json TEXT NOT NULL,
  paused INTEGER NOT NULL DEFAULT 0,
  changed_at INTEGER NOT NULL
);

-- Durable alert rule evaluation state.
CREATE TABLE alert_state (
  rule_id TEXT NOT NULL,
  host_id TEXT NOT NULL,
  state TEXT NOT NULL DEFAULT 'ok', -- ok, pending, breaching, resolved
  first_breach_at INTEGER NOT NULL DEFAULT 0,
  last_eval_at INTEGER NOT NULL DEFAULT 0,
  last_value REAL NOT NULL DEFAULT 0,
  incident_id TEXT NOT NULL DEFAULT '',
  last_notified_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (rule_id, host_id)
) WITHOUT ROWID;

CREATE TABLE maintenance_windows (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL DEFAULT '',
  host_id TEXT NOT NULL DEFAULT '',
  starts_at INTEGER NOT NULL,
  ends_at INTEGER NOT NULL,
  suppress_notifications INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
);
CREATE INDEX maintenance_windows_range ON maintenance_windows(starts_at, ends_at);

CREATE TABLE quiet_hours (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL DEFAULT '',
  start_minute INTEGER NOT NULL DEFAULT 1320,
  end_minute INTEGER NOT NULL DEFAULT 420,
  timezone TEXT NOT NULL DEFAULT 'UTC',
  enabled INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE escalation_policies (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  steps_json TEXT NOT NULL DEFAULT '[]',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

-- Service availability checks.
CREATE TABLE service_checks (
  id TEXT PRIMARY KEY,
  host_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  kind TEXT NOT NULL, -- http, https, tcp, dns, systemd, docker_health, tls_expiry
  target TEXT NOT NULL,
  interval_sec INTEGER NOT NULL DEFAULT 30,
  timeout_ms INTEGER NOT NULL DEFAULT 5000,
  expected_status INTEGER NOT NULL DEFAULT 200,
  response_threshold_ms INTEGER NOT NULL DEFAULT 0,
  retries INTEGER NOT NULL DEFAULT 1,
  enabled INTEGER NOT NULL DEFAULT 1,
  maintenance_window_id TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE service_check_results (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  check_id TEXT NOT NULL,
  host_id TEXT NOT NULL DEFAULT '',
  ts INTEGER NOT NULL,
  ok INTEGER NOT NULL,
  latency_ms REAL NOT NULL DEFAULT 0,
  status_code INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  cert_expiry_ts INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX service_results_check_ts ON service_check_results(check_id, ts DESC);
CREATE INDEX service_results_host_ts ON service_check_results(host_id, ts DESC);

CREATE TABLE service_dependencies (
  id TEXT PRIMARY KEY,
  source_service TEXT NOT NULL,
  target_service TEXT NOT NULL,
  source_host_id TEXT NOT NULL DEFAULT '',
  target_host_id TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  UNIQUE(source_service, target_service, source_host_id, target_host_id)
);

-- Authorized directory monitoring.
CREATE TABLE directory_configs (
  id TEXT PRIMARY KEY,
  host_id TEXT NOT NULL DEFAULT '',
  path TEXT NOT NULL,
  max_depth INTEGER NOT NULL DEFAULT 2,
  interval_sec INTEGER NOT NULL DEFAULT 900,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL,
  UNIQUE(host_id, path)
);
CREATE TABLE directory_usage (
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  path TEXT NOT NULL,
  bytes INTEGER NOT NULL DEFAULT 0,
  file_count INTEGER NOT NULL DEFAULT 0,
  dirs_json TEXT NOT NULL DEFAULT '[]',
  PRIMARY KEY (host_id, ts, path)
) WITHOUT ROWID;
CREATE INDEX directory_usage_path_ts ON directory_usage(host_id, path, ts DESC);

-- Authorized log sources and checkpoints.
CREATE TABLE log_sources (
  id TEXT PRIMARY KEY,
  host_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT 'file', -- file, journal, docker
  path TEXT NOT NULL DEFAULT '',
  container_id TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1,
  redaction_profile TEXT NOT NULL DEFAULT 'default',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE log_checkpoints (
  source_id TEXT NOT NULL,
  offset INTEGER NOT NULL DEFAULT 0,
  inode INTEGER NOT NULL DEFAULT 0,
  fingerprint TEXT NOT NULL DEFAULT '',
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (source_id)
) WITHOUT ROWID;

ALTER TABLE changes ADD COLUMN entity_id TEXT NOT NULL DEFAULT '';

-- Group scopes for non-admin users (in addition to explicit host scopes).
CREATE TABLE user_group_scopes (
  user_id TEXT NOT NULL,
  group_name TEXT NOT NULL,
  PRIMARY KEY (user_id, group_name)
);

CREATE TABLE report_schedules (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  kind TEXT NOT NULL, -- daily, weekly, monthly, custom
  cron TEXT NOT NULL DEFAULT '',
  channels_json TEXT NOT NULL DEFAULT '[]',
  enabled INTEGER NOT NULL DEFAULT 1,
  last_run_at INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);

CREATE TABLE integration_configs (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  name TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 0,
  config_json TEXT NOT NULL DEFAULT '{}',
  last_check_at INTEGER NOT NULL DEFAULT 0,
  last_status TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE backup_metadata (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  path TEXT NOT NULL,
  size_bytes INTEGER NOT NULL DEFAULT 0,
  sha256 TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT ''
);

-- Record host uptime/gap and identity migration helper.
CREATE TABLE host_identity_aliases (
  old_host_id TEXT PRIMARY KEY,
  new_host_id TEXT NOT NULL,
  migrated_at INTEGER NOT NULL
);

-- Notice table for in-app events (also surfaced through notifications).
CREATE INDEX source_streams_seen ON source_streams(source_id, last_received_at);
