package model

// All timestamps are UTC Unix milliseconds. The recorder and server keep the
// observed timestamp separate from the time at which a record was received.

type Host struct {
	ID               string `json:"id"`
	InstallationID   string `json:"installation_id,omitempty"`
	Hostname         string `json:"hostname"`
	DisplayName      string `json:"display_name"`
	Description      string `json:"description,omitempty"`
	GroupName        string `json:"group_name,omitempty"`
	Location         string `json:"location,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	OS               string `json:"os,omitempty"`
	Kernel           string `json:"kernel,omitempty"`
	Arch             string `json:"arch,omitempty"`
	CPUModel         string `json:"cpu_model,omitempty"`
	Cores            int    `json:"cores,omitempty"`
	MemTotal         int64  `json:"mem_total,omitempty"`
	BootID           string `json:"boot_id,omitempty"`
	RecorderVersion  string `json:"recorder_version,omitempty"`
	SourceKind       string `json:"source_kind,omitempty"` // local, fleet-member, recorder-only
	Role             string `json:"role,omitempty"`        // local, member
	IsSelf           bool   `json:"is_self,omitempty"`
	SharingPaused    bool   `json:"sharing_paused,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
	LastHeartbeat    int64  `json:"last_heartbeat,omitempty"`
	LastObservation  int64  `json:"last_observation,omitempty"`
	ClockOffsetMs    int64  `json:"clock_offset_ms,omitempty"`
	// Connectivity is computed by the master: reporting, stale, unreachable, pending.
	Connectivity string `json:"connectivity,omitempty"`
	SoftwareVersion string `json:"software_version,omitempty"`
}

type HostSample struct {
	HostID       string   `json:"host_id,omitempty"`
	TS           int64    `json:"ts"`
	CPUPct       float64  `json:"cpu_pct"`
	CPUUser      float64  `json:"cpu_user"`
	CPUSystem    float64  `json:"cpu_system"`
	CPUIOWait    float64  `json:"cpu_iowait"`
	CPUSteal     float64  `json:"cpu_steal"`
	CPUFreqMHz   float64  `json:"cpu_freq_mhz,omitempty"`
	CorePcts     []float64 `json:"core_pcts,omitempty"`
	Load1        float64  `json:"load1"`
	Load5        float64  `json:"load5"`
	Load15       float64  `json:"load15"`
	MemTotal     int64    `json:"mem_total"`
	MemAvailable int64    `json:"mem_available"`
	MemUsed      int64    `json:"mem_used"`
	MemCached    int64    `json:"mem_cached,omitempty"`
	MemBuffers   int64    `json:"mem_buffers,omitempty"`
	SwapTotal    int64    `json:"swap_total"`
	SwapFree     int64    `json:"swap_free"`
	PressureCPU  float64  `json:"pressure_cpu"`
	PressureMem  float64  `json:"pressure_mem"`
	PressureIO   float64  `json:"pressure_io"`
	ProcCount    int      `json:"proc_count"`
	UptimeSec    int64    `json:"uptime_sec"`
	TempC        *float64 `json:"temp_c,omitempty"`
	DiskReadBps  float64  `json:"disk_read_bps"`
	DiskWriteBps float64  `json:"disk_write_bps"`
	DiskIOPS     float64  `json:"disk_iops"`
	DiskLatencyMs float64 `json:"disk_latency_ms"`
	NetRxBps     float64  `json:"net_rx_bps"`
	NetTxBps     float64  `json:"net_tx_bps"`
	DiskUsedPct  float64  `json:"disk_used_pct"`
	DiskFree     int64    `json:"disk_free_bytes"`
	Conntrack    int      `json:"conntrack,omitempty"`
	BootID       string   `json:"boot_id,omitempty"`
	Synthetic    bool     `json:"synthetic,omitempty"`
}

type FSSample struct {
	HostID      string  `json:"host_id,omitempty"`
	TS          int64   `json:"ts"`
	Mount       string  `json:"mount"`
	Device      string  `json:"device"`
	FSType      string  `json:"fs_type"`
	TotalBytes  int64   `json:"total_bytes"`
	UsedBytes   int64   `json:"used_bytes"`
	FreeBytes   int64   `json:"free_bytes"`
	UsedPct     float64 `json:"used_pct"`
	InodeTotal  int64   `json:"inode_total"`
	InodeUsed   int64   `json:"inode_used"`
	ReadOnly    bool    `json:"read_only"`
	Synthetic   bool    `json:"synthetic,omitempty"`
}

type NetSample struct {
	HostID    string  `json:"host_id,omitempty"`
	TS        int64   `json:"ts"`
	Interface string  `json:"interface"`
	RxBps     float64 `json:"rx_bps"`
	TxBps     float64 `json:"tx_bps"`
	RxPackets float64 `json:"rx_packets"`
	TxPackets float64 `json:"tx_packets"`
	RxErrors  int64   `json:"rx_errors"`
	TxErrors  int64   `json:"tx_errors"`
	RxDropped int64   `json:"rx_dropped"`
	TxDropped int64   `json:"tx_dropped"`
	Up        bool    `json:"up"`
	Synthetic bool    `json:"synthetic,omitempty"`
}

type ProcessSample struct {
	HostID        string  `json:"host_id,omitempty"`
	TS            int64   `json:"ts"`
	BootID        string  `json:"boot_id"`
	PID           int     `json:"pid"`
	PPID          int     `json:"ppid"`
	StartTicks    uint64  `json:"start_ticks"`
	Name          string  `json:"name"`
	State         string  `json:"state"`
	CPUPct        float64 `json:"cpu_pct"`
	RSSBytes      int64   `json:"rss_bytes"`
	IOReadBytes   int64   `json:"io_read_bytes"`
	IOWriteBytes  int64   `json:"io_write_bytes"`
	ContainerID   string  `json:"container_id,omitempty"`
	Service       string  `json:"service,omitempty"`
	Synthetic     bool    `json:"synthetic,omitempty"`
}

type ContainerSnapshot struct {
	HostID       string  `json:"host_id,omitempty"`
	TS           int64   `json:"ts"`
	ContainerID  string  `json:"container_id"`
	Name         string  `json:"name"`
	Image        string  `json:"image"`
	State        string  `json:"state"`
	Health       string  `json:"health,omitempty"`
	ExitCode     int     `json:"exit_code"`
	RestartCount int     `json:"restart_count"`
	CPUPct       float64 `json:"cpu_pct"`
	MemBytes     int64   `json:"mem_bytes"`
	MemLimit     int64   `json:"mem_limit"`
	NetRxBytes   int64   `json:"net_rx_bytes"`
	NetTxBytes   int64   `json:"net_tx_bytes"`
	BlockRead    int64   `json:"block_read_bytes"`
	BlockWrite   int64   `json:"block_write_bytes"`
	OOMKilled    bool    `json:"oom_killed"`
	ComposeProj  string  `json:"compose_project,omitempty"`
	Ports        string  `json:"ports,omitempty"`
	ImageID      string  `json:"image_id,omitempty"`
	CPULimit     float64 `json:"cpu_limit,omitempty"`
	RestartPolicy string `json:"restart_policy,omitempty"`
	Synthetic    bool    `json:"synthetic,omitempty"`
}

type Event struct {
	ID         string `json:"id"`
	HostID     string `json:"host_id,omitempty"`
	TS         int64  `json:"ts"`
	ReceivedAt int64  `json:"received_at,omitempty"`
	Kind       string `json:"kind"`
	Severity   string `json:"severity"` // info, notice, warning, critical, emergency
	Source     string `json:"source"`
	Entity     string `json:"entity,omitempty"`
	Title      string `json:"title"`
	Summary    string `json:"summary,omitempty"`
	Data       map[string]any `json:"data,omitempty"`
	IncidentID string `json:"incident_id,omitempty"`
	Synthetic  bool   `json:"synthetic,omitempty"`
}

type Gap struct {
	ID       int64  `json:"id,omitempty"`
	HostID   string `json:"host_id,omitempty"`
	StartTS  int64  `json:"start_ts"`
	EndTS    int64  `json:"end_ts"`
	Source   string `json:"source"`
	Reason   string `json:"reason"`
	Expected int    `json:"expected_samples,omitempty"`
	Observed int    `json:"observed_samples,omitempty"`
}

type Evidence struct {
	ID       int64  `json:"id,omitempty"`
	Kind     string `json:"kind"` // metric, event, log, change, process, container, gap
	TS       int64  `json:"ts"`
	Label    string `json:"label"`
	Detail   string `json:"detail"`
	RefID    string `json:"ref_id,omitempty"`
	Observed bool   `json:"observed"` // confirmed observation vs inferred condition
	Relation string `json:"relation,omitempty"` // confirmed, likely, possible, unrelated, insufficient
}

type Cause struct {
	Label      string `json:"label"`
	Relation   string `json:"relation"` // likely, possible, insufficient
	Confidence int    `json:"confidence"` // 0-100
	Explanation string `json:"explanation"`
	Factors    []string `json:"factors,omitempty"`
	Feedback   string `json:"feedback,omitempty"` // confirmed, rejected, ""
}

type Incident struct {
	ID              string     `json:"id"`
	HostID          string     `json:"host_id"`
	OriginHostID    string     `json:"origin_host_id,omitempty"`
	Title           string     `json:"title"`
	Category        string     `json:"category"`
	Description     string     `json:"description"`
	Severity        string     `json:"severity"`
	Status          string     `json:"status"` // detected, active, recovering, resolved, acknowledged, archived
	StartTS         int64      `json:"start_ts"`
	EndTS           *int64     `json:"end_ts,omitempty"`
	DetectedTS      int64      `json:"detected_ts"`
	UpdatedTS       int64      `json:"updated_ts"`
	DurationMs      int64      `json:"duration_ms"`
	Confidence      int        `json:"confidence"`
	ConfidenceExpl  string     `json:"confidence_explanation,omitempty"`
	Causes          []Cause    `json:"causes,omitempty"`
	Steps           []string   `json:"recommended_steps,omitempty"`
	AffectedContainers []string `json:"affected_containers,omitempty"`
	AffectedServices   []string `json:"affected_services,omitempty"`
	AffectedProcesses  []string `json:"affected_processes,omitempty"`
	Evidence        []Evidence `json:"evidence,omitempty"`
	Notes           string     `json:"notes,omitempty"`
	ResolutionNotes string     `json:"resolution_notes,omitempty"`
	AcknowledgedAt  *int64     `json:"acknowledged_at,omitempty"`
	AcknowledgedBy  string     `json:"acknowledged_by,omitempty"`
	ArchivedAt      *int64     `json:"archived_at,omitempty"`
	HistoricalCount int        `json:"historical_count,omitempty"`
	RuleID          string     `json:"rule_id,omitempty"`
	GroupID         string     `json:"group_id,omitempty"`
	DedupeKey       string     `json:"-"`
	Synthetic       bool       `json:"synthetic,omitempty"`
	HostName        string     `json:"host_name,omitempty"`
}

type Annotation struct {
	ID        int64  `json:"id,omitempty"`
	HostID    string `json:"host_id"`
	TS        int64  `json:"ts"`
	Label     string `json:"label"`
	Note      string `json:"note,omitempty"`
	CreatedBy string `json:"created_by,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
	Kind      string `json:"kind,omitempty"` // bookmark, annotation
}

type LogEntry struct {
	ID          int64  `json:"id,omitempty"`
	HostID      string `json:"host_id,omitempty"`
	TS          int64  `json:"ts"`
	Source      string `json:"source"`
	ContainerID string `json:"container_id,omitempty"`
	Severity    string `json:"severity"`
	Message     string `json:"message"`
	Redacted    bool   `json:"redacted,omitempty"`
	Synthetic   bool   `json:"synthetic,omitempty"`
}

type Change struct {
	ID       int64  `json:"id,omitempty"`
	HostID   string `json:"host_id,omitempty"`
	TS       int64  `json:"ts"`
	Kind     string `json:"kind"`
	Entity   string `json:"entity"`
	Summary  string `json:"summary"`
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
	Severity string `json:"severity"`
	Source    string `json:"source,omitempty"`
	EntityID  string `json:"entity_id,omitempty"`
	Synthetic bool   `json:"synthetic,omitempty"`
}

// Batch is the versioned observation envelope used by both local ingest and
// member-to-master sync. HostID inside records is ignored by the server; the
// authenticated source determines the only host it may write to.
type Batch struct {
	Version      int                 `json:"v"`
	ID           string              `json:"id"`
	Stream       string              `json:"stream"`
	Seq          int64               `json:"seq"`
	SentAt       int64               `json:"sent_at"`
	Host         *Host               `json:"host,omitempty"`
	Samples      []HostSample        `json:"samples,omitempty"`
	Filesystems  []FSSample          `json:"filesystems,omitempty"`
	Networks     []NetSample         `json:"networks,omitempty"`
	Processes    []ProcessSample     `json:"processes,omitempty"`
	Containers   []ContainerSnapshot `json:"containers,omitempty"`
	ContainerEv  []ContainerEvent    `json:"container_events,omitempty"`
	Events       []Event             `json:"events,omitempty"`
	Logs         []LogEntry          `json:"logs,omitempty"`
	Changes      []Change            `json:"changes,omitempty"`
	Gaps         []Gap               `json:"gaps,omitempty"`
	Incidents    []Incident          `json:"incidents,omitempty"`
	ServiceResults []ServiceCheckResult `json:"service_results,omitempty"`
	DirectoryUsage []DirectoryUsage  `json:"directory_usage,omitempty"`
	Heartbeat    *Heartbeat          `json:"heartbeat,omitempty"`
}

type ContainerEvent struct {
	HostID       string `json:"host_id,omitempty"`
	TS           int64  `json:"ts"`
	ContainerID  string `json:"container_id"`
	Name         string `json:"name"`
	Action       string `json:"action"`
	Image        string `json:"image,omitempty"`
	ExitCode     int    `json:"exit_code,omitempty"`
	Severity     string `json:"severity"`
	Summary      string `json:"summary"`
	Synthetic    bool   `json:"synthetic,omitempty"`
}

type Heartbeat struct {
	SentAt    int64  `json:"sent_at"`
	Version   string `json:"version,omitempty"`
	Hostname  string `json:"hostname,omitempty"`
	Sharing   string `json:"sharing,omitempty"` // active, paused
}

type BatchAck struct {
	OK       bool   `json:"ok"`
	HostID   string `json:"host_id,omitempty"`
	Seq      int64  `json:"seq"`
	Received int64  `json:"received_at"`
	Duplicate bool  `json:"duplicate,omitempty"`
	Error    string `json:"error,omitempty"`
}

const ProtocolVersion = 1

var SeverityRank = map[string]int{
	"info": 0, "notice": 1, "warning": 2, "critical": 3, "emergency": 4,
}

func ValidSeverity(s string) bool {
	_, ok := SeverityRank[s]
	return ok
}
