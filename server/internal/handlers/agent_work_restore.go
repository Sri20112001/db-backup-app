package handlers

import (
	"net/http"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// --- Restores ---

type agentRestoreDTO struct {
	ID              uuid.UUID `json:"id"`
	BackupRunID     uuid.UUID `json:"backup_run_id"`
	DestinationPath string    `json:"destination_path"`
	TargetDatabase  string    `json:"target_database"`
	Status          string    `json:"status"`
	StoragePath     string    `json:"storage_path"`
	StorageType     string    `json:"storage_type"`
	// Storage carries the provider config (S3 credentials included) so the
	// agent can download the object without extra calls.
	Storage agentStorageConfigDTO `json:"storage"`
	// DataKey is the raw base64 data key for encrypted backups, unwrapped
	// with the server ENCRYPTION_KEY. Empty for unencrypted backups.
	DataKey string `json:"data_key,omitempty"`
	// Connection carries per-claim decrypted DB credentials for database
	// restores (copied from the source backup job). Nil for filesystem /
	// legacy restores (agent env fallback applies).
	Connection *agentConnectionDTO `json:"connection,omitempty"`
	// SourceType/SourceDatabase identify what is being restored.
	SourceType     string `json:"source_type"`
	SourceDatabase string `json:"source_database"`
	// ExportFormat selects the MongoDB restore path (ARCHIVE/JSON/CSV).
	ExportFormat string    `json:"export_format,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// connectionForRestore resolves restore credentials: the restore's own
// pinned connection first, falling back to the source backup job's
// connection (covers restores created before connection pinning).
func connectionForRestore(job models.RestoreJob, encKey []byte) *agentConnectionDTO {
	if job.ConnectionID != nil && job.Connection != nil && job.Connection.ID == *job.ConnectionID {
		if dto := buildAgentConnectionDTO(job.Connection, encKey); dto != nil && dto.Password != "" {
			return dto
		}
	}
	// Fallback: source job's connection via the backup run.
	if job.BackupRun.BackupJob.ConnectionID != nil && job.BackupRun.BackupJob.Connection != nil &&
		job.BackupRun.BackupJob.Connection.ID == *job.BackupRun.BackupJob.ConnectionID {
		return connectionFor(job.BackupRun.BackupJob, encKey)
	}
	return nil
}

func (h *AgentWorkHandler) toAgentRestoreDTO(job models.RestoreJob, targets map[uuid.UUID]models.StorageTarget) agentRestoreDTO {
	storage := storageForRun(job.BackupRun, targets)
	dto := agentRestoreDTO{
		ID:              job.ID,
		BackupRunID:     job.BackupRunID,
		DestinationPath: job.DestinationPath,
		TargetDatabase:  job.TargetDatabase,
		Status:          string(job.Status),
		StoragePath:     job.BackupRun.StoragePath,
		StorageType:     string(storage.Type),
		Storage:         storageConfigFor(storage, h.encKey),
		Connection:      connectionForRestore(job, h.encKey),
		SourceType:      string(job.BackupRun.BackupJob.SourceType),
		SourceDatabase:  job.BackupRun.BackupJob.SourceDatabase,
		ExportFormat:    job.BackupRun.BackupJob.ExportFormat,
		CreatedAt:       job.CreatedAt,
	}
	if job.BackupRun.DataKeyEncrypted != "" {
		if raw, err := decrypt(h.encKey, job.BackupRun.DataKeyEncrypted); err == nil {
			dto.DataKey = raw
		}
	}
	return dto
}

// PendingRestores lists PENDING restores assigned to the calling agent.
func (h *AgentWorkHandler) PendingRestores(c *gin.Context) {
	agent := c.MustGet("agent").(*models.Agent)
	h.touch(agent)

	var jobs []models.RestoreJob
	h.db.Preload("Connection").Preload("BackupRun.BackupJob.StorageTarget").Preload("BackupRun.BackupJob.Connection").
		Where("agent_id = ? AND status = ?", agent.ID, models.RestorePending).
		Order("created_at ASC").Find(&jobs)

	runs := make([]models.BackupRun, len(jobs))
	for i, j := range jobs {
		runs[i] = j.BackupRun
	}
	targets := h.storageTargets(runs...)
	out := make([]agentRestoreDTO, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, h.toAgentRestoreDTO(j, targets))
	}
	c.JSON(http.StatusOK, out)
}

// ClaimRestore atomically moves a PENDING restore to RUNNING. Returns 409 if
// already claimed, 404 if it is not ours.
func (h *AgentWorkHandler) ClaimRestore(c *gin.Context) {
	agent := c.MustGet("agent").(*models.Agent)
	h.touch(agent)

	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	now := time.Now()
	res := h.db.Model(&models.RestoreJob{}).
		Where("id = ? AND agent_id = ? AND status = ?", id, agent.ID, models.RestorePending).
		Updates(map[string]interface{}{"status": models.RestoreRunning, "started_at": &now})
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "claim failed"})
		return
	}
	if res.RowsAffected == 0 {
		var job models.RestoreJob
		if err := h.db.Where("id = ? AND agent_id = ?", id, agent.ID).First(&job).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "restore not found"})
			return
		}
		c.JSON(http.StatusConflict, gin.H{"error": "restore already claimed"})
		return
	}

	var job models.RestoreJob
	if err := h.db.Preload("Connection").Preload("BackupRun.BackupJob.StorageTarget").Preload("BackupRun.BackupJob.Connection").
		Where("id = ?", id).First(&job).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load restore"})
		return
	}
	c.JSON(http.StatusOK, h.toAgentRestoreDTO(job, h.storageTargets(job.BackupRun)))
}
