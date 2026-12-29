package model

// ServiceCheck defines an administrator-approved availability check.
type ServiceCheck struct {
	ID                   string `json:"id"`
	HostID               string `json:"host_id,omitempty"`
	Name                 string `json:"name"`
	Kind                 string `json:"kind"` // http, https, tcp, dns, systemd, docker_health, tls_expiry
	Target               string `json:"target"`
	IntervalSec          int    `json:"interval_sec"`
	TimeoutMs            int    `json:"timeout_ms"`
	ExpectedStatus       int    `json:"expected_status"`
	ResponseThresholdMs  int    `json:"response_threshold_ms"`
	Retries              int    `json:"retries"`
	Enabled              bool   `json:"enabled"`
	MaintenanceWindowID  string `json:"maintenance_window_id,omitempty"`
	CreatedAt            int64  `json:"created_at"`
	UpdatedAt            int64  `json:"updated_at"`
}

// ServiceCheckResult is one observation of a service check.
type ServiceCheckResult struct {
	ID              int64   `json:"id,omitempty"`
	CheckID         string  `json:"check_id"`
	HostID          string  `json:"host_id,omitempty"`
	TS              int64   `json:"ts"`
	OK              bool    `json:"ok"`
	LatencyMs       float64 `json:"latency_ms"`
	StatusCode      int     `json:"status_code,omitempty"`
	Error           string  `json:"error,omitempty"`
	CertExpiryTS    int64   `json:"cert_expiry_ts,omitempty"`
	Synthetic       bool    `json:"synthetic,omitempty"`
}

// ServiceDependency is an administrator-defined relationship between services.
type ServiceDependency struct {
	ID              string `json:"id"`
	SourceService   string `json:"source_service"`
	TargetService   string `json:"target_service"`
	SourceHostID    string `json:"source_host_id,omitempty"`
	TargetHostID    string `json:"target_host_id,omitempty"`
	Description     string `json:"description,omitempty"`
	CreatedAt       int64  `json:"created_at"`
}

// DirectoryConfig authorizes directory size monitoring for one path.
type DirectoryConfig struct {
	ID          string `json:"id"`
	HostID      string `json:"host_id,omitempty"`
	Path        string `json:"path"`
	MaxDepth    int    `json:"max_depth"`
	IntervalSec int    `json:"interval_sec"`
	Enabled     bool   `json:"enabled"`
	CreatedAt   int64  `json:"created_at"`
}

// DirectoryUsage is one authorized directory scan observation.
type DirectoryUsage struct {
	HostID     string         `json:"host_id,omitempty"`
	TS         int64          `json:"ts"`
	Path       string         `json:"path"`
	Bytes      int64          `json:"bytes"`
	FileCount  int64          `json:"file_count"`
	Dirs       []DirectoryStat `json:"dirs,omitempty"`
}

type DirectoryStat struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// LogSource configures opt-in log ingestion.
type LogSource struct {
	ID               string `json:"id"`
	HostID           string `json:"host_id,omitempty"`
	Name             string `json:"name"`
	Kind             string `json:"kind"` // file, journal, docker
	Path             string `json:"path,omitempty"`
	ContainerID      string `json:"container_id,omitempty"`
	Enabled          bool   `json:"enabled"`
	RedactionProfile string `json:"redaction_profile,omitempty"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
}

// AlertRule describes a threshold rule.
type AlertRule struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	HostID        string  `json:"host_id,omitempty"`
	Metric        string  `json:"metric"`
	Operator      string  `json:"operator"`
	Threshold     float64 `json:"threshold"`
	DurationSec   int     `json:"duration_sec"`
	Severity      string  `json:"severity"`
	Category      string  `json:"category"`
	TitleTemplate string  `json:"title_template,omitempty"`
	Enabled       bool    `json:"enabled"`
	CooldownSec   int     `json:"cooldown_sec"`
	RepeatSec     int     `json:"repeat_sec,omitempty"`
	QuietHours    string  `json:"quiet_hours,omitempty"`
	CreatedBy     string  `json:"created_by,omitempty"`
	CreatedAt     int64   `json:"created_at"`
	UpdatedAt     int64   `json:"updated_at"`
}

// NotificationChannel is a configured delivery destination.
type NotificationChannel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"` // inapp, discord, webhook, smtp, ntfy, gotify, telegram
	Config      map[string]any `json:"config,omitempty"`
	Enabled     bool   `json:"enabled"`
	MinSeverity string `json:"min_severity"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
}

// Notification is a queued or delivered notification.
type Notification struct {
	ID            int64  `json:"id,omitempty"`
	IncidentID    string `json:"incident_id,omitempty"`
	HostID        string `json:"host_id,omitempty"`
	ChannelID     string `json:"channel_id,omitempty"`
	ChannelName   string `json:"channel_name,omitempty"`
	Status        string `json:"status"` // pending, sent, failed
	Error         string `json:"error,omitempty"`
	Title         string `json:"title"`
	Body          string `json:"body,omitempty"`
	Severity      string `json:"severity,omitempty"`
	Attempts      int    `json:"attempts,omitempty"`
	NextAttemptAt int64  `json:"next_attempt_at,omitempty"`
	CreatedAt     int64  `json:"created_at"`
	DeliveredAt   int64  `json:"delivered_at,omitempty"`
	DedupeKey     string `json:"dedupe_key,omitempty"`
}

// MaintenanceWindow suppresses notifications and incident churn for a range.
type MaintenanceWindow struct {
	ID                    string `json:"id"`
	Name                  string `json:"name"`
	HostID                string `json:"host_id,omitempty"`
	StartsAt              int64  `json:"starts_at"`
	EndsAt                int64  `json:"ends_at"`
	SuppressNotifications bool   `json:"suppress_notifications"`
	CreatedAt             int64  `json:"created_at"`
}

// FleetInvitation is an admin-created single-use enrollment code.
type FleetInvitation struct {
	ID                 string `json:"id"`
	Code               string `json:"code,omitempty"` // set only on creation response
	CreatedBy          string `json:"created_by,omitempty"`
	CreatedAt          int64  `json:"created_at"`
	ExpiresAt          int64  `json:"expires_at"`
	UsedAt             *int64 `json:"used_at,omitempty"`
	VerificationPhrase string `json:"verification_phrase,omitempty"`
	Note               string `json:"note,omitempty"`
}

// FleetEnrollment is a pending or decided member pairing request.
type FleetEnrollment struct {
	ID                 string `json:"id"`
	InvitationID       string `json:"invitation_id,omitempty"`
	InstallationID     string `json:"installation_id"`
	HostID             string `json:"host_id"`
	Hostname           string `json:"hostname"`
	Name               string `json:"name"`
	ProposedGroup      string `json:"proposed_group,omitempty"`
	Fingerprint        string `json:"fingerprint"`
	VerificationPhrase string `json:"verification_phrase"`
	Status             string `json:"status"` // pending, approved, rejected, cancelled
	MemberKind         string `json:"member_kind,omitempty"`
	CreatedAt          int64  `json:"created_at"`
	DecidedAt          *int64 `json:"decided_at,omitempty"`
	DecidedBy          string `json:"decided_by,omitempty"`
	DecidedNote        string `json:"decided_note,omitempty"`
}

// FleetMember is an approved member installation linked to a master.
type FleetMember struct {
	ID                  string   `json:"id"`
	InstallationID      string   `json:"installation_id"`
	HostID              string   `json:"host_id"`
	EnrollmentID        string   `json:"enrollment_id,omitempty"`
	Name                string   `json:"name"`
	GroupName           string   `json:"group_name,omitempty"`
	CredentialPrefix    string   `json:"credential_prefix,omitempty"`
	Status              string   `json:"status"` // active, revoked
	Paused              bool     `json:"paused"`
	MemberKind          string   `json:"member_kind,omitempty"`
	SharedCategories    []string `json:"shared_categories"`
	ProtocolVersion     int      `json:"protocol_version"`
	MemberVersion       string   `json:"member_version,omitempty"`
	ApprovedAt          int64    `json:"approved_at,omitempty"`
	FirstSyncAt         int64    `json:"first_sync_at,omitempty"`
	LastBatchAt         int64    `json:"last_batch_at,omitempty"`
	LastSeenAt          int64    `json:"last_seen_at,omitempty"`
	ClockOffsetMs       int64    `json:"clock_offset_ms,omitempty"`
	CreatedAt           int64    `json:"created_at,omitempty"`
	RevokedAt           *int64   `json:"revoked_at,omitempty"`
	HostName            string   `json:"host_name,omitempty"`
	Connectivity        string   `json:"connectivity,omitempty"`
}

// User is an authenticated administrator/operator/viewer.
type User struct {
	ID          string   `json:"id"`
	Username    string   `json:"username"`
	DisplayName string   `json:"display_name"`
	Role        string   `json:"role"` // admin, operator, viewer
	Disabled    bool     `json:"disabled"`
	TOTPEnabled bool     `json:"totp_enabled"`
	CreatedAt   int64    `json:"created_at"`
	UpdatedAt   int64    `json:"updated_at"`
	LastLoginAt int64    `json:"last_login_at,omitempty"`
	Hosts       []string `json:"hosts,omitempty"`
	Groups      []string `json:"groups,omitempty"`
}

// Incident status constants. Acknowledgement is tracked separately via
// AcknowledgedAt/AcknowledgedBy, never as a lifecycle status.
const (
	IncidentDetected   = "detected"
	IncidentActive     = "active"
	IncidentRecovering = "recovering"
	IncidentResolved   = "resolved"
	IncidentArchived   = "archived"
)

// IsTerminalIncidentStatus reports whether no new evidence should reopen the
// episode under the same dedupe key.
func IsTerminalIncidentStatus(s string) bool {
	return s == IncidentResolved || s == IncidentArchived
}

// BackfillJob tracks an optional initial member history upload.
type BackfillJob struct {
	ID               string   `json:"id"`
	HostID           string   `json:"host_id,omitempty"`
	FromTS           int64    `json:"from_ts"`
	ToTS             int64    `json:"to_ts"`
	Categories       []string `json:"categories"`
	Status           string   `json:"status"`
	EstimatedBytes   int64    `json:"estimated_bytes"`
	TransferredBytes int64    `json:"transferred_bytes"`
	TotalBatches     int      `json:"total_batches"`
	SentBatches      int      `json:"sent_batches"`
	Error            string   `json:"error,omitempty"`
	CreatedAt        int64    `json:"created_at"`
	UpdatedAt        int64    `json:"updated_at"`
}

// DisplayNameOr returns the best human label for a host.
func (h Host) DisplayNameOr() string {
	if h.DisplayName != "" {
		return h.DisplayName
	}
	if h.Hostname != "" {
		return h.Hostname
	}
	return h.ID
}

// QuietHours suppresses non-critical notifications during a local time range.
type QuietHours struct {
	ID          string `json:"id"`
	UserID      string `json:"user_id,omitempty"`
	StartMinute int    `json:"start_minute"`
	EndMinute   int    `json:"end_minute"`
	Timezone    string `json:"timezone"`
	Enabled     bool   `json:"enabled"`
}
