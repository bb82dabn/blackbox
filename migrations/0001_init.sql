-- BlackBox schema v1. All times are UTC Unix milliseconds.

CREATE TABLE app_state (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE hosts (
  id TEXT PRIMARY KEY,
  installation_id TEXT NOT NULL,
  hostname TEXT NOT NULL DEFAULT '',
  display_name TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  group_name TEXT NOT NULL DEFAULT '',
  location TEXT NOT NULL DEFAULT '',
  tags_json TEXT NOT NULL DEFAULT '[]',
  os TEXT NOT NULL DEFAULT '',
  kernel TEXT NOT NULL DEFAULT '',
  arch TEXT NOT NULL DEFAULT '',
  cpu_model TEXT NOT NULL DEFAULT '',
  cores INTEGER NOT NULL DEFAULT 0,
  mem_total INTEGER NOT NULL DEFAULT 0,
  boot_id TEXT NOT NULL DEFAULT '',
  recorder_version TEXT NOT NULL DEFAULT '',
  source_kind TEXT NOT NULL DEFAULT 'local',
  role TEXT NOT NULL DEFAULT 'local',
  is_self INTEGER NOT NULL DEFAULT 0,
  sharing_paused INTEGER NOT NULL DEFAULT 0,
  clock_offset_ms INTEGER NOT NULL DEFAULT 0,
  software_version TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  last_heartbeat INTEGER NOT NULL DEFAULT 0,
  last_observation INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX hosts_installation ON hosts(installation_id);
CREATE INDEX hosts_last_seen ON hosts(last_heartbeat, last_observation);

CREATE TABLE host_samples (
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  cpu_pct REAL NOT NULL DEFAULT 0,
  cpu_user REAL NOT NULL DEFAULT 0,
  cpu_system REAL NOT NULL DEFAULT 0,
  cpu_iowait REAL NOT NULL DEFAULT 0,
  cpu_steal REAL NOT NULL DEFAULT 0,
  cpu_freq_mhz REAL NOT NULL DEFAULT 0,
  core_pcts_json TEXT NOT NULL DEFAULT '[]',
  load1 REAL NOT NULL DEFAULT 0,
  load5 REAL NOT NULL DEFAULT 0,
  load15 REAL NOT NULL DEFAULT 0,
  mem_total INTEGER NOT NULL DEFAULT 0,
  mem_available INTEGER NOT NULL DEFAULT 0,
  mem_used INTEGER NOT NULL DEFAULT 0,
  mem_cached INTEGER NOT NULL DEFAULT 0,
  mem_buffers INTEGER NOT NULL DEFAULT 0,
  swap_total INTEGER NOT NULL DEFAULT 0,
  swap_free INTEGER NOT NULL DEFAULT 0,
  pressure_cpu REAL NOT NULL DEFAULT 0,
  pressure_mem REAL NOT NULL DEFAULT 0,
  pressure_io REAL NOT NULL DEFAULT 0,
  proc_count INTEGER NOT NULL DEFAULT 0,
  uptime_sec INTEGER NOT NULL DEFAULT 0,
  temp_c REAL,
  disk_read_bps REAL NOT NULL DEFAULT 0,
  disk_write_bps REAL NOT NULL DEFAULT 0,
  disk_iops REAL NOT NULL DEFAULT 0,
  disk_latency_ms REAL NOT NULL DEFAULT 0,
  net_rx_bps REAL NOT NULL DEFAULT 0,
  net_tx_bps REAL NOT NULL DEFAULT 0,
  disk_used_pct REAL NOT NULL DEFAULT 0,
  disk_free_bytes INTEGER NOT NULL DEFAULT 0,
  conntrack INTEGER NOT NULL DEFAULT 0,
  boot_id TEXT NOT NULL DEFAULT '',
  synthetic INTEGER NOT NULL DEFAULT 0,
  received_at INTEGER NOT NULL,
  PRIMARY KEY (host_id, ts)
) WITHOUT ROWID;
CREATE INDEX host_samples_ts ON host_samples(ts);

CREATE TABLE fs_samples (
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  mount TEXT NOT NULL,
  device TEXT NOT NULL DEFAULT '',
  fs_type TEXT NOT NULL DEFAULT '',
  total_bytes INTEGER NOT NULL DEFAULT 0,
  used_bytes INTEGER NOT NULL DEFAULT 0,
  free_bytes INTEGER NOT NULL DEFAULT 0,
  used_pct REAL NOT NULL DEFAULT 0,
  inode_total INTEGER NOT NULL DEFAULT 0,
  inode_used INTEGER NOT NULL DEFAULT 0,
  read_only INTEGER NOT NULL DEFAULT 0,
  synthetic INTEGER NOT NULL DEFAULT 0,
  received_at INTEGER NOT NULL,
  PRIMARY KEY (host_id, ts, mount)
) WITHOUT ROWID;
CREATE INDEX fs_samples_ts ON fs_samples(ts);

CREATE TABLE net_samples (
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  interface TEXT NOT NULL,
  rx_bps REAL NOT NULL DEFAULT 0,
  tx_bps REAL NOT NULL DEFAULT 0,
  rx_packets REAL NOT NULL DEFAULT 0,
  tx_packets REAL NOT NULL DEFAULT 0,
  rx_errors INTEGER NOT NULL DEFAULT 0,
  tx_errors INTEGER NOT NULL DEFAULT 0,
  rx_dropped INTEGER NOT NULL DEFAULT 0,
  tx_dropped INTEGER NOT NULL DEFAULT 0,
  up INTEGER NOT NULL DEFAULT 1,
  synthetic INTEGER NOT NULL DEFAULT 0,
  received_at INTEGER NOT NULL,
  PRIMARY KEY (host_id, ts, interface)
) WITHOUT ROWID;
CREATE INDEX net_samples_ts ON net_samples(ts);

CREATE TABLE process_samples (
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  boot_id TEXT NOT NULL DEFAULT '',
  pid INTEGER NOT NULL,
  ppid INTEGER NOT NULL DEFAULT 0,
  start_ticks INTEGER NOT NULL DEFAULT 0,
  name TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT '',
  cpu_pct REAL NOT NULL DEFAULT 0,
  rss_bytes INTEGER NOT NULL DEFAULT 0,
  io_read_bytes INTEGER NOT NULL DEFAULT 0,
  io_write_bytes INTEGER NOT NULL DEFAULT 0,
  container_id TEXT NOT NULL DEFAULT '',
  service TEXT NOT NULL DEFAULT '',
  synthetic INTEGER NOT NULL DEFAULT 0,
  received_at INTEGER NOT NULL,
  PRIMARY KEY (host_id, ts, pid, start_ticks)
) WITHOUT ROWID;
CREATE INDEX process_samples_ts ON process_samples(host_id, ts);
CREATE INDEX process_samples_rss ON process_samples(host_id, ts, rss_bytes);

CREATE TABLE container_snapshots (
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  container_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  image TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL DEFAULT '',
  health TEXT NOT NULL DEFAULT '',
  exit_code INTEGER NOT NULL DEFAULT 0,
  restart_count INTEGER NOT NULL DEFAULT 0,
  cpu_pct REAL NOT NULL DEFAULT 0,
  mem_bytes INTEGER NOT NULL DEFAULT 0,
  mem_limit INTEGER NOT NULL DEFAULT 0,
  net_rx_bytes INTEGER NOT NULL DEFAULT 0,
  net_tx_bytes INTEGER NOT NULL DEFAULT 0,
  block_read_bytes INTEGER NOT NULL DEFAULT 0,
  block_write_bytes INTEGER NOT NULL DEFAULT 0,
  oom_killed INTEGER NOT NULL DEFAULT 0,
  compose_project TEXT NOT NULL DEFAULT '',
  ports TEXT NOT NULL DEFAULT '',
  synthetic INTEGER NOT NULL DEFAULT 0,
  received_at INTEGER NOT NULL,
  PRIMARY KEY (host_id, ts, container_id)
) WITHOUT ROWID;
CREATE INDEX container_snapshots_id ON container_snapshots(host_id, container_id, ts);

CREATE TABLE container_events (
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  container_id TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  image TEXT NOT NULL DEFAULT '',
  exit_code INTEGER NOT NULL DEFAULT 0,
  severity TEXT NOT NULL DEFAULT 'notice',
  summary TEXT NOT NULL DEFAULT '',
  synthetic INTEGER NOT NULL DEFAULT 0,
  received_at INTEGER NOT NULL,
  PRIMARY KEY (host_id, ts, container_id, action)
) WITHOUT ROWID;

CREATE TABLE events (
  id TEXT PRIMARY KEY,
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  received_at INTEGER NOT NULL,
  kind TEXT NOT NULL,
  severity TEXT NOT NULL DEFAULT 'info',
  source TEXT NOT NULL DEFAULT '',
  entity TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  data_json TEXT NOT NULL DEFAULT '{}',
  incident_id TEXT NOT NULL DEFAULT '',
  synthetic INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX events_host_ts ON events(host_id, ts DESC);
CREATE INDEX events_ts ON events(ts DESC);
CREATE INDEX events_incident ON events(incident_id);

CREATE TABLE gaps (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  host_id TEXT NOT NULL,
  start_ts INTEGER NOT NULL,
  end_ts INTEGER NOT NULL,
  source TEXT NOT NULL DEFAULT 'recorder',
  reason TEXT NOT NULL DEFAULT '',
  expected_samples INTEGER NOT NULL DEFAULT 0,
  observed_samples INTEGER NOT NULL DEFAULT 0,
  synthetic INTEGER NOT NULL DEFAULT 0,
  UNIQUE(host_id, start_ts, end_ts, source)
);
CREATE INDEX gaps_host_start ON gaps(host_id, start_ts);

CREATE TABLE log_entries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  source TEXT NOT NULL DEFAULT '',
  severity TEXT NOT NULL DEFAULT 'info',
  message TEXT NOT NULL,
  redacted INTEGER NOT NULL DEFAULT 0,
  synthetic INTEGER NOT NULL DEFAULT 0,
  received_at INTEGER NOT NULL
);
CREATE INDEX log_entries_host_ts ON log_entries(host_id, ts DESC);
CREATE INDEX log_entries_ts ON log_entries(ts DESC);

CREATE VIRTUAL TABLE log_fts USING fts5(message, content='log_entries', content_rowid='id');
CREATE TRIGGER log_entries_ai AFTER INSERT ON log_entries BEGIN
  INSERT INTO log_fts(rowid, message) VALUES (new.id, new.message);
END;
CREATE TRIGGER log_entries_ad AFTER DELETE ON log_entries BEGIN
  INSERT INTO log_fts(log_fts, rowid, message) VALUES('delete', old.id, old.message);
END;
CREATE TRIGGER log_entries_au AFTER UPDATE ON log_entries BEGIN
  INSERT INTO log_fts(log_fts, rowid, message) VALUES('delete', old.id, old.message);
  INSERT INTO log_fts(rowid, message) VALUES (new.id, new.message);
END;

CREATE TABLE changes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  kind TEXT NOT NULL,
  entity TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL,
  before_text TEXT NOT NULL DEFAULT '',
  after_text TEXT NOT NULL DEFAULT '',
  severity TEXT NOT NULL DEFAULT 'notice',
  source TEXT NOT NULL DEFAULT '',
  synthetic INTEGER NOT NULL DEFAULT 0,
  UNIQUE(host_id, ts, kind, entity, summary)
);
CREATE INDEX changes_host_ts ON changes(host_id, ts DESC);

CREATE TABLE incidents (
  id TEXT PRIMARY KEY,
  host_id TEXT NOT NULL,
  origin_host_id TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  category TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  severity TEXT NOT NULL,
  status TEXT NOT NULL,
  start_ts INTEGER NOT NULL,
  end_ts INTEGER,
  detected_ts INTEGER NOT NULL,
  updated_ts INTEGER NOT NULL,
  confidence INTEGER NOT NULL DEFAULT 0,
  confidence_explanation TEXT NOT NULL DEFAULT '',
  causes_json TEXT NOT NULL DEFAULT '[]',
  steps_json TEXT NOT NULL DEFAULT '[]',
  affected_containers_json TEXT NOT NULL DEFAULT '[]',
  affected_services_json TEXT NOT NULL DEFAULT '[]',
  affected_processes_json TEXT NOT NULL DEFAULT '[]',
  notes TEXT NOT NULL DEFAULT '',
  resolution_notes TEXT NOT NULL DEFAULT '',
  acknowledged_at INTEGER,
  acknowledged_by TEXT NOT NULL DEFAULT '',
  archived_at INTEGER,
  historical_count INTEGER NOT NULL DEFAULT 0,
  rule_id TEXT NOT NULL DEFAULT '',
  group_id TEXT NOT NULL DEFAULT '',
  dedupe_key TEXT NOT NULL DEFAULT '',
  synthetic INTEGER NOT NULL DEFAULT 0,
  synced_updated_ts INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX incidents_host_start ON incidents(host_id, start_ts DESC);
CREATE INDEX incidents_status ON incidents(status, severity, start_ts DESC);
CREATE INDEX incidents_dedupe ON incidents(host_id, dedupe_key, status);

CREATE TABLE incident_evidence (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  incident_id TEXT NOT NULL,
  kind TEXT NOT NULL,
  ts INTEGER NOT NULL,
  label TEXT NOT NULL,
  detail TEXT NOT NULL DEFAULT '',
  ref_id TEXT NOT NULL DEFAULT '',
  observed INTEGER NOT NULL DEFAULT 1,
  relation TEXT NOT NULL DEFAULT 'confirmed'
);
CREATE INDEX incident_evidence_incident ON incident_evidence(incident_id, ts);
CREATE INDEX incident_evidence_ref ON incident_evidence(incident_id, kind, ts);

CREATE TABLE annotations (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  host_id TEXT NOT NULL,
  ts INTEGER NOT NULL,
  label TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  kind TEXT NOT NULL DEFAULT 'bookmark'
);
CREATE INDEX annotations_host_ts ON annotations(host_id, ts);

CREATE TABLE saved_searches (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  query_json TEXT NOT NULL,
  created_by TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);

CREATE TABLE metric_rollups (
  host_id TEXT NOT NULL,
  metric TEXT NOT NULL,
  resolution_sec INTEGER NOT NULL,
  entity TEXT NOT NULL DEFAULT '',
  bucket_ts INTEGER NOT NULL,
  count INTEGER NOT NULL,
  sum REAL NOT NULL,
  min REAL NOT NULL,
  max REAL NOT NULL,
  last REAL NOT NULL,
  synthetic INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (host_id, metric, resolution_sec, entity, bucket_ts)
) WITHOUT ROWID;
CREATE INDEX metric_rollups_bucket ON metric_rollups(bucket_ts);

-- Authentication and authorization
CREATE TABLE users (
  id TEXT PRIMARY KEY,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  display_name TEXT NOT NULL DEFAULT '',
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'viewer',
  disabled INTEGER NOT NULL DEFAULT 0,
  totp_secret TEXT NOT NULL DEFAULT '',
  totp_enabled INTEGER NOT NULL DEFAULT 0,
  totp_recovery_hash TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  last_login_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE sessions (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  csrf_token TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions(user_id);
CREATE INDEX sessions_expiry ON sessions(expires_at);

CREATE TABLE user_host_scopes (
  user_id TEXT NOT NULL,
  host_id TEXT NOT NULL,
  PRIMARY KEY(user_id, host_id)
);

CREATE TABLE audit_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  actor TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  target TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  ip TEXT NOT NULL DEFAULT ''
);
CREATE INDEX audit_ts ON audit_log(ts DESC);

-- Local and fleet ingestion
CREATE TABLE ingest_receipts (
  source_id TEXT NOT NULL,
  stream TEXT NOT NULL,
  seq INTEGER NOT NULL,
  batch_id TEXT NOT NULL DEFAULT '',
  received_at INTEGER NOT NULL,
  PRIMARY KEY(source_id, stream, seq)
) WITHOUT ROWID;

CREATE TABLE source_streams (
  source_id TEXT NOT NULL,
  stream TEXT NOT NULL,
  last_seq INTEGER NOT NULL DEFAULT 0,
  last_received_at INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(source_id, stream)
);

CREATE TABLE fleet_invitations (
  id TEXT PRIMARY KEY,
  code_hash TEXT NOT NULL UNIQUE,
  created_by TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER,
  verification_phrase TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT ''
);

CREATE TABLE fleet_enrollments (
  id TEXT PRIMARY KEY,
  invitation_id TEXT NOT NULL,
  installation_id TEXT NOT NULL,
  host_id TEXT NOT NULL,
  hostname TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  proposed_group TEXT NOT NULL DEFAULT '',
  fingerprint TEXT NOT NULL,
  verification_phrase TEXT NOT NULL,
  poll_hash TEXT NOT NULL,
  credential_hash TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  created_at INTEGER NOT NULL,
  decided_at INTEGER,
  decided_by TEXT NOT NULL DEFAULT '',
  decided_note TEXT NOT NULL DEFAULT ''
);
CREATE INDEX fleet_enrollments_status ON fleet_enrollments(status, created_at DESC);

CREATE TABLE fleet_members (
  id TEXT PRIMARY KEY,
  installation_id TEXT NOT NULL UNIQUE,
  host_id TEXT NOT NULL UNIQUE,
  enrollment_id TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  group_name TEXT NOT NULL DEFAULT '',
  credential_hash TEXT NOT NULL UNIQUE,
  credential_prefix TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'active', -- active, revoked
  paused INTEGER NOT NULL DEFAULT 0,
  shared_categories_json TEXT NOT NULL DEFAULT '["health","metrics","incidents","gaps"]',
  protocol_version INTEGER NOT NULL DEFAULT 1,
  member_version TEXT NOT NULL DEFAULT '',
  approved_at INTEGER NOT NULL DEFAULT 0,
  first_sync_at INTEGER NOT NULL DEFAULT 0,
  last_batch_at INTEGER NOT NULL DEFAULT 0,
  last_seen_at INTEGER NOT NULL DEFAULT 0,
  clock_offset_ms INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  revoked_at INTEGER
);

CREATE TABLE sync_exclusions (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  host_id TEXT NOT NULL,
  start_ts INTEGER NOT NULL,
  end_ts INTEGER NOT NULL,
  reason TEXT NOT NULL DEFAULT 'paused',
  created_at INTEGER NOT NULL
);

-- Alerts and notifications
CREATE TABLE alert_rules (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  host_id TEXT NOT NULL DEFAULT '',
  metric TEXT NOT NULL,
  operator TEXT NOT NULL DEFAULT '<',
  threshold REAL NOT NULL,
  duration_sec INTEGER NOT NULL DEFAULT 300,
  severity TEXT NOT NULL DEFAULT 'warning',
  category TEXT NOT NULL DEFAULT 'threshold',
  title_template TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL DEFAULT 1,
  cooldown_sec INTEGER NOT NULL DEFAULT 3600,
  created_by TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE notification_channels (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  type TEXT NOT NULL,
  config_json TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  min_severity TEXT NOT NULL DEFAULT 'warning',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE notifications (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  incident_id TEXT NOT NULL DEFAULT '',
  channel_id TEXT NOT NULL DEFAULT '',
  channel_name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending',
  error TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  delivered_at INTEGER,
  dedupe_key TEXT NOT NULL DEFAULT ''
);
CREATE INDEX notifications_created ON notifications(created_at DESC);
CREATE INDEX notifications_incident ON notifications(incident_id);

CREATE TABLE notification_state (
  dedupe_key TEXT PRIMARY KEY,
  last_sent_at INTEGER NOT NULL
);
