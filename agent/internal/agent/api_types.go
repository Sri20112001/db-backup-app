package agent

// JobConfig mirrors the server's agentJobConfigDTO.
type JobConfig struct {
	JobID           string `json:"job_id"`
	OrganizationID  string `json:"organization_id"`
	Name            string `json:"name"`
	SourceType      string `json:"source_type"`
	ConnectionID    string `json:"connection_id,omitempty"`
	SourcePath      string `json:"source_path"`
	SourceDatabase  string `json:"source_database"`
	IncludePatterns string `json:"include_patterns"`
	ExcludePatterns string `json:"exclude_patterns"`
	Mode            string `json:"mode"`
	Encrypted       bool   `json:"encrypted"`
	RetentionDays   int    `json:"retention_days"`
	// Connection carries per-claim decrypted DB credentials for jobs that
	// reference a saved connection. Cleared from memory after use; never
	// logged. Nil for filesystem / legacy jobs (env fallback applies).
	Connection      *ConnectionConfig `json:"connection,omitempty"`
	StorageType     string            `json:"storage_type"`
	StorageBucket   string            `json:"storage_bucket"`
	StorageRegion   string            `json:"storage_region"`
	StorageEndpoint string            `json:"storage_endpoint"`
	StoragePath     string            `json:"storage_path"`
	// Storage is the self-contained provider config (S3 credentials
	// included, decrypted server-side per claim). New code reads this;
	// the flat Storage* fields above stay for older servers.
	Storage StorageConfig `json:"storage"`
	// ExportFormat selects the MongoDB payload (ARCHIVE/JSON/CSV).
	ExportFormat string `json:"export_format"`
}

// ConnectionConfig mirrors the server's agentConnectionDTO: per-claim
// decrypted credentials for one saved connection.
type ConnectionConfig struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// StorageConfig mirrors the server's agentStorageConfigDTO.
type StorageConfig struct {
	Type         string `json:"type"`
	Path         string `json:"path"`
	Bucket       string `json:"bucket"`
	Region       string `json:"region"`
	Endpoint     string `json:"endpoint"`
	UsePathStyle bool   `json:"use_path_style"`
	AccessKey    string `json:"access_key"`
	SecretKey    string `json:"secret_key"`
}

type Run struct {
	ID          string `json:"id"`
	BackupJobID string `json:"backup_job_id"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
}

type ClaimRunResponse struct {
	Run             Run       `json:"run"`
	Config          JobConfig `json:"config"`
	CancelRequested bool      `json:"cancel_requested"`
}

type Restore struct {
	ID              string `json:"id"`
	BackupRunID     string `json:"backup_run_id"`
	DestinationPath string `json:"destination_path"`
	TargetDatabase  string `json:"target_database"`
	Status          string `json:"status"`
	StoragePath     string `json:"storage_path"`
	StorageType     string `json:"storage_type"`
	// Storage carries the provider config (S3 credentials included) so the
	// agent can download without extra calls.
	Storage StorageConfig `json:"storage"`
	// DataKey is the raw base64 data key for encrypted backups.
	DataKey string `json:"data_key"`
	// Connection carries per-claim decrypted DB credentials for database
	// restores (copied from the source backup job). Nil for filesystem /
	// legacy restores (env fallback applies). Cleared after use, never logged.
	Connection *ConnectionConfig `json:"connection,omitempty"`
	// SourceType/SourceDatabase identify what is being restored.
	SourceType     string `json:"source_type"`
	SourceDatabase string `json:"source_database"`
	// ExportFormat selects the MongoDB restore path (ARCHIVE/JSON/CSV).
	ExportFormat string `json:"export_format"`
	CreatedAt    string `json:"created_at"`
}

type registerResponse struct {
	AgentID    string `json:"agent_id"`
	AgentToken string `json:"agent_token"`
}

// EnrollRequest is the setup/agent enrollment payload. The enrollment token
// is single-use and short-lived; it is never logged and never appears in
// error strings.
type EnrollRequest struct {
	EnrollmentToken string `json:"enrollment_token"`
	MachineName     string `json:"machine_name"`
	Platform        string `json:"platform"`
	Architecture    string `json:"architecture"`
	AgentVersion    string `json:"agent_version"`
	Hostname        string `json:"hostname,omitempty"`
	OS              string `json:"os,omitempty"`
	IPAddress       string `json:"ip_address,omitempty"`
}

type enrollResponse struct {
	AgentID                  string `json:"agent_id"`
	AgentToken               string `json:"agent_token"`
	PollIntervalSeconds      int    `json:"poll_interval_seconds"`
	HeartbeatIntervalSeconds int    `json:"heartbeat_interval_seconds"`
}

type RunStatusUpdate struct {
	Status          string `json:"status"`
	BytesRead       int64  `json:"bytes_read,omitempty"`
	BytesCompressed int64  `json:"bytes_compressed,omitempty"`
	BytesUploaded   int64  `json:"bytes_uploaded,omitempty"`
	ErrorMessage    string `json:"error_message,omitempty"`
	StoragePath     string `json:"storage_path,omitempty"`
	Checksum        string `json:"checksum,omitempty"`
	// DataKey is the base64 per-backup AES-256 data key, sent once with the
	// completion report for encrypted backups.
	DataKey string `json:"data_key,omitempty"`
}

type ArtifactResponse struct {
	ID string `json:"id"`
}
