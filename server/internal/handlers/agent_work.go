package handlers

import (
	"net/http"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// AgentWorkHandler serves the HTTP polling protocol used by the backup agent:
// agents discover work via GET /api/agent/runs|restores and claim it via
// POST /api/agent/runs|restores/:id/claim. All endpoints use agent-token auth
// (X-Agent-ID header + Bearer token), not user JWT: the AgentAuth middleware
// checks it and leaves the agent in the request context.
type AgentWorkHandler struct {
	db     *gorm.DB
	encKey []byte
}

func NewAgentWorkHandler(db *gorm.DB, encKey []byte) *AgentWorkHandler {
	return &AgentWorkHandler{db: db, encKey: encKey}
}

// touch records a heartbeat so the health monitor (3-minute staleness
// threshold) does not flap polling agents OFFLINE. Polling agents have no
// gRPC stream, so this is their only liveness signal. An OFFLINE → ONLINE
// flip is broadcast so dashboards update instantly.
func (h *AgentWorkHandler) touch(agent *models.Agent) {
	wasOffline := agent.Status != models.AgentOnline
	now := time.Now()
	h.db.Model(agent).Updates(map[string]interface{}{
		"status":       models.AgentOnline,
		"last_seen_at": &now,
	})
	if wasOffline {
		agent.Status = models.AgentOnline
		publishPresence(*agent)
	}
}

// --- Backup runs ---

type agentRunDTO struct {
	ID          uuid.UUID `json:"id"`
	BackupJobID uuid.UUID `json:"backup_job_id"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

type agentJobConfigDTO struct {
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
	ExportFormat    string `json:"export_format"`
	// Connection carries decrypted DB credentials for database jobs that
	// reference a saved connection. Delivered per-claim over HTTPS (same
	// pattern as storage credentials); never persisted on the agent.
	// Nil for filesystem jobs and legacy jobs without a connection.
	Connection *agentConnectionDTO `json:"connection,omitempty"`
	StorageType     string `json:"storage_type"`
	StorageBucket   string `json:"storage_bucket"`
	StorageRegion   string `json:"storage_region"`
	StorageEndpoint string `json:"storage_endpoint"`
	StoragePath     string `json:"storage_path"`
	// Storage is the self-contained provider config: type + addressing +
	// credentials. Decrypted server-side, delivered per-claim (over HTTPS
	// in production) so agents never call storage-target APIs. Credentials
	// are populated for S3 targets only.
	Storage agentStorageConfigDTO `json:"storage"`
}

// agentStorageConfigDTO mirrors the agent's StorageConfig. Flat Storage*
// fields above are kept for older agents; new agents read Storage.
type agentStorageConfigDTO struct {
	Type         string `json:"type"`
	Path         string `json:"path,omitempty"`
	Bucket       string `json:"bucket,omitempty"`
	Region       string `json:"region,omitempty"`
	Endpoint     string `json:"endpoint,omitempty"`
	UsePathStyle bool   `json:"use_path_style,omitempty"`
	AccessKey    string `json:"access_key,omitempty"`
	SecretKey    string `json:"secret_key,omitempty"`
}

// agentConnectionDTO mirrors the agent's ConnectionConfig: per-claim
// decrypted credentials. The password field exists ONLY in this claim
// payload — it is never stored in backup job records or logs.
type agentConnectionDTO struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func buildAgentConnectionDTO(conn *models.DatabaseConnection, encKey []byte) *agentConnectionDTO {
	if conn == nil {
		return nil
	}
	pw, err := decrypt(encKey, conn.EncryptedPassword)
	if err != nil {
		return nil
	}
	return &agentConnectionDTO{
		ID:       conn.ID.String(),
		Type:     string(conn.Type),
		Host:     conn.Host,
		Port:     conn.Port,
		Username: conn.Username,
		Password: pw,
	}
}

// connectionFor resolves a job's saved connection into a claim-ready config,
// decrypting the password in memory only. Returns nil when the job has no
// connection (filesystem / legacy jobs).
func connectionFor(job models.BackupJob, encKey []byte) *agentConnectionDTO {
	if job.ConnectionID == nil || job.Connection == nil || job.Connection.ID != *job.ConnectionID {
		return nil
	}
	return buildAgentConnectionDTO(job.Connection, encKey)
}

// storageTargets loads the targets the given runs were created for, keyed by
// target ID. Deleted targets are absent.
func (h *AgentWorkHandler) storageTargets(runs ...models.BackupRun) map[uuid.UUID]models.StorageTarget {
	ids := make([]uuid.UUID, len(runs))
	for i, r := range runs {
		ids[i] = r.StorageTargetID
	}
	out := make(map[uuid.UUID]models.StorageTarget, len(ids))
	if len(ids) == 0 {
		return out
	}
	var targets []models.StorageTarget
	h.db.Where("id IN ?", ids).Find(&targets)
	for _, t := range targets {
		out[t.ID] = t
	}
	return out
}

// storageForRun returns the target a run was created for. A job can be moved
// to another target afterwards; its existing backups stay where they were
// written. Falls back to the job's target when the original was deleted.
//
// A target of another organization yields an empty one, which the agent
// rejects: its credentials must never leave that organization, even if a job
// referring to it was saved by an older release.
func storageForRun(run models.BackupRun, targets map[uuid.UUID]models.StorageTarget) models.StorageTarget {
	target, ok := targets[run.StorageTargetID]
	if !ok {
		target = run.BackupJob.StorageTarget
	}
	if target.OrganizationID != run.OrganizationID {
		return models.StorageTarget{}
	}
	return target
}

// storageConfigFor resolves a target into a claim-ready config, unwrapping
// credentials only for providers that need the agent to present them (S3).
func storageConfigFor(target models.StorageTarget, encKey []byte) agentStorageConfigDTO {
	cfg := agentStorageConfigDTO{
		Type:         string(target.Type),
		Path:         target.Path,
		Bucket:       target.Bucket,
		Region:       target.Region,
		Endpoint:     target.Endpoint,
		UsePathStyle: target.UsePathStyle,
	}
	if target.Type == models.StorageS3 {
		if ak, err := decrypt(encKey, target.EncryptedAccessKey); err == nil {
			cfg.AccessKey = ak
		}
		if sk, err := decrypt(encKey, target.EncryptedSecretKey); err == nil {
			cfg.SecretKey = sk
		}
	}
	return cfg
}

// PendingRuns lists PENDING runs assigned to the calling agent, oldest first.
func (h *AgentWorkHandler) PendingRuns(c *gin.Context) {
	agent := c.MustGet("agent").(*models.Agent)
	h.touch(agent)

	var runs []models.BackupRun
	h.db.Where("agent_id = ? AND organization_id = ? AND status = ?", agent.ID, agent.OrganizationID, models.RunPending).
		Order("created_at ASC").Find(&runs)

	out := make([]agentRunDTO, 0, len(runs))
	for _, r := range runs {
		out = append(out, agentRunDTO{
			ID:          r.ID,
			BackupJobID: r.BackupJobID,
			Status:      string(r.Status),
			CreatedAt:   r.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, out)
}

// ClaimRun atomically moves a PENDING run to RUNNING and returns it with the
// full job config the agent needs to execute. Returns 409 if the run is
// already claimed (or otherwise not PENDING), 404 if it is not ours.
func (h *AgentWorkHandler) ClaimRun(c *gin.Context) {
	agent := c.MustGet("agent").(*models.Agent)
	h.touch(agent)

	runID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	now := time.Now()
	res := h.db.Model(&models.BackupRun{}).
		Where("id = ? AND agent_id = ? AND organization_id = ? AND status = ?", runID, agent.ID, agent.OrganizationID, models.RunPending).
		Updates(map[string]interface{}{"status": models.RunRunning, "started_at": &now})
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "claim failed"})
		return
	}
	if res.RowsAffected == 0 {
		var run models.BackupRun
		if err := h.db.Where("id = ? AND agent_id = ? AND organization_id = ?", runID, agent.ID, agent.OrganizationID).First(&run).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "run not found"})
			return
		}
		c.JSON(http.StatusConflict, gin.H{"error": "run already claimed"})
		return
	}

	var run models.BackupRun
	if err := h.db.Preload("BackupJob.StorageTarget").Preload("BackupJob.Connection").Preload("BackupJob.Policy").
		Where("id = ?", runID).First(&run).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load run"})
		return
	}
	publishRun(run, models.RunRunning, 0, 0, 0, "", "", "")

	storage := storageForRun(run, h.storageTargets(run))

	// Execution settings resolve policy-first so attached jobs run with
	// policy mode/encryption/retention; legacy jobs use inline settings.
	eff := models.EffectivePolicy(&run.BackupJob)

	connID := ""
	if run.BackupJob.ConnectionID != nil {
		connID = run.BackupJob.ConnectionID.String()
	}
	c.JSON(http.StatusOK, gin.H{
		"run": agentRunDTO{
			ID:          run.ID,
			BackupJobID: run.BackupJobID,
			Status:      string(run.Status),
			CreatedAt:   run.CreatedAt,
		},
		"cancel_requested": run.CancelRequested,
		"config": agentJobConfigDTO{
			JobID:           run.BackupJob.ID.String(),
			OrganizationID:  run.OrganizationID.String(),
			Name:            run.BackupJob.Name,
			SourceType:      string(run.BackupJob.SourceType),
			ConnectionID:    connID,
			SourcePath:      run.BackupJob.SourcePath,
			SourceDatabase:  run.BackupJob.SourceDatabase,
			IncludePatterns: run.BackupJob.IncludePatterns,
			ExcludePatterns: run.BackupJob.ExcludePatterns,
			Mode:            string(eff.Mode),
			Encrypted:       eff.Encrypted,
			RetentionDays:   eff.RetentionDays,
			ExportFormat:    run.BackupJob.ExportFormat,
			Connection:      connectionFor(run.BackupJob, h.encKey),
			StorageType:     string(storage.Type),
			StorageBucket:   storage.Bucket,
			StorageRegion:   storage.Region,
			StorageEndpoint: storage.Endpoint,
			StoragePath:     storage.Path,
			Storage:         storageConfigFor(storage, h.encKey),
		},
	})
}
