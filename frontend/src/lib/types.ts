export interface User {
  id: string
  username: string
  display_name: string
  role: 'admin' | 'operator' | 'viewer' | string
  disabled?: boolean
  totp_enabled?: boolean
  hosts?: string[]
  groups?: string[]
  created_at?: number
  updated_at?: number
  last_login_at?: number
}

export interface Host {
  id: string
  installation_id?: string
  hostname: string
  display_name: string
  description?: string
  group_name?: string
  location?: string
  tags?: string[]
  os?: string
  kernel?: string
  arch?: string
  cpu_model?: string
  cores?: number
  mem_total?: number
  boot_id?: string
  recorder_version?: string
  source_kind?: string
  role?: string
  is_self?: boolean
  sharing_paused?: boolean
  clock_offset_ms?: number
  software_version?: string
  created_at: number
  updated_at: number
  last_heartbeat?: number
  last_observation?: number
  connectivity?: string
}

export interface HostSample {
  host_id?: string
  ts: number
  cpu_pct: number
  cpu_user: number
  cpu_system: number
  cpu_iowait: number
  cpu_steal: number
  cpu_freq_mhz?: number
  core_pcts?: number[]
  load1: number
  load5: number
  load15: number
  mem_total: number
  mem_available: number
  mem_used: number
  mem_cached?: number
  mem_buffers?: number
  swap_total: number
  swap_free: number
  pressure_cpu: number
  pressure_mem: number
  pressure_io: number
  proc_count: number
  uptime_sec: number
  temp_c?: number
  disk_read_bps: number
  disk_write_bps: number
  disk_iops: number
  disk_latency_ms: number
  net_rx_bps: number
  net_tx_bps: number
  disk_used_pct: number
  disk_free_bytes: number
  conntrack?: number
  boot_id?: string
  synthetic?: boolean
}

export interface FSSample {
  host_id?: string
  ts: number
  mount: string
  device: string
  fs_type: string
  total_bytes: number
  used_bytes: number
  free_bytes: number
  used_pct: number
  inode_total: number
  inode_used: number
  read_only: boolean
  synthetic?: boolean
}

export interface NetSample {
  host_id?: string
  ts: number
  interface: string
  rx_bps: number
  tx_bps: number
  rx_packets: number
  tx_packets: number
  rx_errors: number
  tx_errors: number
  rx_dropped: number
  tx_dropped: number
  up: boolean
}

export interface ProcessSample {
  host_id?: string
  ts: number
  boot_id: string
  pid: number
  ppid: number
  start_ticks: number
  name: string
  state: string
  cpu_pct: number
  rss_bytes: number
  io_read_bytes: number
  io_write_bytes: number
  container_id?: string
  service?: string
  synthetic?: boolean
}

export interface ContainerSnapshot {
  host_id?: string
  ts: number
  container_id: string
  name: string
  image: string
  state: string
  health?: string
  exit_code: number
  restart_count: number
  cpu_pct: number
  mem_bytes: number
  mem_limit: number
  net_rx_bytes: number
  net_tx_bytes: number
  block_read_bytes: number
  block_write_bytes: number
  oom_killed: boolean
  compose_project?: string
  ports?: string
  image_id?: string
  cpu_limit?: number
  restart_policy?: string
  synthetic?: boolean
}

export interface ContainerEvent {
  host_id?: string
  ts: number
  container_id: string
  name: string
  action: string
  image?: string
  exit_code?: number
  severity: string
  summary: string
  synthetic?: boolean
}

export interface Event {
  id: string
  host_id?: string
  ts: number
  received_at?: number
  kind: string
  severity: string
  source: string
  entity?: string
  title: string
  summary?: string
  data?: Record<string, any>
  incident_id?: string
  synthetic?: boolean
}

export interface Change {
  id?: number
  host_id?: string
  ts: number
  kind: string
  entity: string
  summary: string
  before?: string
  after?: string
  severity: string
  source?: string
  synthetic?: boolean
}

export interface Gap {
  id?: number
  host_id?: string
  start_ts: number
  end_ts: number
  source: string
  reason: string
  expected_samples?: number
  observed_samples?: number
}

export interface Evidence {
  id?: number
  kind: string
  ts: number
  label: string
  detail: string
  ref_id?: string
  observed: boolean
  relation?: string
}

export interface Cause {
  label: string
  relation: string
  confidence: number
  explanation: string
  factors?: string[]
  feedback?: string
}

export interface Incident {
  id: string
  host_id: string
  origin_host_id?: string
  title: string
  category: string
  description: string
  severity: string
  status: string
  start_ts: number
  end_ts?: number
  detected_ts: number
  updated_ts: number
  duration_ms: number
  confidence: number
  confidence_explanation?: string
  causes?: Cause[]
  recommended_steps?: string[]
  affected_containers?: string[]
  affected_services?: string[]
  affected_processes?: string[]
  evidence?: Evidence[]
  notes?: string
  resolution_notes?: string
  acknowledged_at?: number
  acknowledged_by?: string
  archived_at?: number
  historical_count?: number
  rule_id?: string
  group_id?: string
  synthetic?: boolean
  host_name?: string
}

export interface Annotation {
  id?: number
  host_id: string
  ts: number
  label: string
  note?: string
  created_by?: string
  created_at?: number
  kind?: string
}

export interface SeriesPoint {
  ts: number
  avg: number
  last: number
  min: number
  max: number
  count: number
}

export interface SeriesResult {
  metric: string
  entity?: string
  resolution_sec: number
  points: SeriesPoint[]
  from: number
  to: number
}

export interface ServiceCheck {
  id: string
  host_id?: string
  name: string
  kind: string
  target: string
  interval_sec: number
  timeout_ms: number
  expected_status: number
  response_threshold_ms: number
  retries: number
  enabled: boolean
  maintenance_window_id?: string
  created_at?: number
  updated_at?: number
}

export interface ServiceState {
  check: ServiceCheck
  has_result: boolean
  last_ts?: number
  ok: boolean
  latency_ms?: number
  status_code?: number
  error?: string
  cert_expiry_ts?: number
  samples_24h: number
  uptime_24h: number
}

export interface ServiceDependency {
  id: string
  source_service: string
  target_service: string
  source_host_id?: string
  target_host_id?: string
  description?: string
  created_at?: number
}

export interface LogEntry {
  id?: number
  host_id?: string
  ts: number
  source: string
  container_id?: string
  severity: string
  message: string
  redacted?: boolean
  synthetic?: boolean
}

export interface AlertRule {
  id?: string
  name: string
  host_id?: string
  metric: string
  operator: string
  threshold: number
  duration_sec: number
  severity: string
  category: string
  title_template?: string
  enabled: boolean
  cooldown_sec: number
  created_by?: string
  created_at?: number
  updated_at?: number
}

export interface NotificationChannel {
  id?: string
  name: string
  type: string
  config?: Record<string, any>
  enabled: boolean
  min_severity: string
  created_at?: number
  updated_at?: number
}

export interface Notification {
  id?: number
  incident_id?: string
  host_id?: string
  channel_id?: string
  channel_name?: string
  status: string
  error?: string
  title: string
  body?: string
  severity?: string
  attempts?: number
  created_at: number
  delivered_at?: number
}

export interface MaintenanceWindow {
  id?: string
  name: string
  host_id?: string
  starts_at: number
  ends_at: number
  suppress_notifications: boolean
}

export interface FleetInvitation {
  id: string
  code?: string
  created_by?: string
  created_at: number
  expires_at: number
  used_at?: number
  verification_phrase?: string
  note?: string
}

export interface FleetEnrollment {
  id: string
  installation_id: string
  host_id: string
  hostname: string
  name: string
  proposed_group?: string
  fingerprint: string
  verification_phrase: string
  status: string
  created_at: number
}

export interface FleetMember {
  id: string
  installation_id: string
  host_id: string
  name: string
  group_name?: string
  credential_prefix?: string
  status: string
  paused: boolean
  member_kind?: string
  shared_categories: string[]
  protocol_version: number
  member_version?: string
  approved_at?: number
  first_sync_at?: number
  last_batch_at?: number
  last_seen_at?: number
  clock_offset_ms?: number
  host_name?: string
  connectivity?: string
}

export interface BackfillJob {
  id: string
  host_id?: string
  from_ts: number
  to_ts: number
  categories: string[]
  status: string
  estimated_bytes: number
  transferred_bytes: number
  total_batches: number
  sent_batches: number
  error?: string
  created_at: number
  updated_at: number
}

export interface StorageUsage {
  db_path?: string
  db_bytes: number
  wal_bytes: number
  total_bytes: number
  row_counts: Record<string, number>
  ceiling_bytes?: number
  over_ceiling?: boolean
  retention_days: Record<string, number>
}

export interface DirectoryConfig {
  id: string
  host_id?: string
  path: string
  max_depth: number
  interval_sec: number
  enabled: boolean
}

export interface DirectoryUsage {
  host_id?: string
  ts: number
  path: string
  bytes: number
  file_count: number
  dirs?: { path: string; bytes: number }[]
}

export interface LogSource {
  id: string
  host_id?: string
  name: string
  kind: string
  path?: string
  container_id?: string
  enabled: boolean
  redaction_profile?: string
}

export interface SettingsResponse {
  installation_name: string
  recording_mode: string
  fleet_mode: string
  master_url?: string
  stale_after_sec: number
  unreachable_after_sec: number
  retention: RetentionDays
  setup_complete: boolean
  version: string
  data_dir: string
  base_url: string
  docker_enabled: boolean
  docker_available: boolean
  session_secure: boolean
}

export interface RetentionDays {
  raw_days: number
  one_min_days: number
  fifteen_min_days: number
  hourly_days: number
  logs_days: number
  processes_days: number
  incidents_days: number
  storage_ceiling_gb: number
}

export interface OverviewResponse {
  host: Host
  at: number
  live: boolean
  sample: HostSample | null
  has_data: boolean
  sample_age_ms: number
  processes: ProcessSample[]
  process_snapshot_ts: number
  containers: { total: number; running: number; stopped: number; unhealthy: number; items: ContainerSnapshot[] }
  services: { total: number; up: number; down: number; unknown: number; items: ServiceState[] }
  incidents: Incident[]
  recent_changes: Change[]
  activity: Event[]
  filesystems: FSSample[]
  networks: NetSample[]
  gaps: Gap[]
  storage_usage: StorageUsage
  retention_days: Record<string, number>
}

export interface SnapshotResponse {
  host_id: string
  ts: number
  sample: HostSample | null
  has_data: boolean
  process_snapshot_ts: number
  processes: ProcessSample[]
  containers: ContainerSnapshot[]
  services: ServiceState[]
  incidents: Incident[]
  events: Event[]
  changes: Change[]
  logs: LogEntry[]
  gaps: Gap[]
  filesystems: FSSample[]
  networks: NetSample[]
}

export interface TimelineTrack {
  id: string
  label: string
  unit: string
  metric?: string
  entity?: string
  color: string
  max?: number
  kind: string
}

export interface TimelineResponse {
  host_id: string
  from: number
  to: number
  tracks: TimelineTrack[]
  events: Event[]
  changes: Change[]
  gaps: Gap[]
  container_events: ContainerEvent[]
  incidents: Incident[]
  annotations: Annotation[]
  resolution: Record<string, number>
}

export interface FleetHostCard {
  host: Host
  latest_sample: HostSample | null
  sample_age_ms: number
  has_data: boolean
  cpu_pct: number
  mem_used_pct: number
  disk_used_pct: number
  net_rx_bps: number
  net_tx_bps: number
  uptime_sec: number
  containers_total: number
  containers_running: number
  containers_stopped: number
  containers_unhealthy: number
  active_incidents: number
  sparkline: number[]
}

export interface FleetOverview {
  summary: {
    hosts_total: number
    reporting: number
    stale: number
    unreachable: number
    pending: number
    active_critical: number
    unhealthy_containers: number
    coverage_hosts: number
    coverage_total: number
    coverage_pct: number
    generated_at: number
    from: number
    to: number
  }
  hosts: FleetHostCard[]
  incidents: Incident[]
  constrained: FleetHostCard[]
  fleet_mode: string
  stale_after_sec: number
  unreachable_after_sec: number
}

export interface Report {
  title: string
  kind: string
  generated_at: number
  from: number
  to: number
  hosts: Host[]
  summary: string[]
  metrics?: { metric: string; avg: number; max: number; min: number; points: number }[]
  incidents?: Incident[]
  incident?: Incident
  storage?: any[]
  services?: any[]
  containers?: any[]
  sections?: { title: string; lines: string[] }[]
}

export interface Briefing {
  greeting: string
  text: string
  lines: string[]
  generated_at: number
  from: number
  to: number
}
