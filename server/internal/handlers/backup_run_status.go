package handlers

import (
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// UpdateStatus is called by the agent to update run progress/status.
// Auth is handled by AgentAuth middleware; agent is read from context.
func (h *BackupRunHandler) UpdateStatus(c *gin.Context) {
	agent := c.MustGet("agent").(*models.Agent)

	runID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	var req struct {
		Status          models.BackupRunStatus `json:"status"`
		BytesRead       int64                  `json:"bytes_read"`
		BytesCompressed int64                  `json:"bytes_compressed"`
		BytesUploaded   int64                  `json:"bytes_uploaded"`
		ErrorMessage    string                 `json:"error_message"`
		StoragePath     string                 `json:"storage_path"`
		Checksum        string                 `json:"checksum"`
		// DataKey is the base64 per-backup AES-256 data key, sent once by the
		// agent on completion of an encrypted backup. It is envelope-encrypted
		// with the server ENCRYPTION_KEY before storage.
		DataKey string `json:"data_key"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Counters are agent-reported telemetry: negatives are never valid and
	// would corrupt duration/size baselines and the dashboard.
	if req.BytesRead < 0 || req.BytesCompressed < 0 || req.BytesUploaded < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "byte counters must be >= 0"})
		return
	}

	var run models.BackupRun
	if err := h.db.Where("id = ? AND agent_id = ?", runID, agent.ID).First(&run).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "run not found"})
		return
	}

	if !models.CanTransition(run.Status, req.Status) {
		// Same-status progress reports (e.g. RUNNING → RUNNING heartbeats)
		// are idempotent, but only while the run is still active: a
		// terminal run must never accept counter writes (COMPLETED →
		// COMPLETED would silently mutate a sealed record).
		if req.Status == run.Status {
			switch run.Status {
			case models.RunRunning, models.RunUploading, models.RunVerifying:
				h.db.Model(&run).Updates(map[string]interface{}{
					"bytes_read":       req.BytesRead,
					"bytes_compressed": req.BytesCompressed,
					"bytes_uploaded":   req.BytesUploaded,
				})
				publishRun(run, req.Status, req.BytesRead, req.BytesCompressed, req.BytesUploaded, run.Checksum, run.ErrorMessage, run.StoragePath)
				c.JSON(http.StatusOK, gin.H{"updated": true})
				return
			default:
				// Terminal same-status reports (e.g. retried COMPLETED report)
				// are idempotent echos — return 200 without mutating counters.
				c.JSON(http.StatusOK, gin.H{"updated": true})
				return
			}
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid status transition: " + string(run.Status) + " → " + string(req.Status)})
		return
	}

	// Validate reported storage_path is within the configured storage target directory.
	if req.StoragePath != "" {
		var target models.StorageTarget
		if err := h.db.Where("id = ?", run.StorageTargetID).First(&target).Error; err == nil && target.Path != "" {
			clean := filepath.Clean(req.StoragePath)
			base := filepath.Clean(target.Path)
			if !strings.HasPrefix(clean, base+string(filepath.Separator)) && clean != base {
				c.JSON(http.StatusBadRequest, gin.H{"error": "storage_path is outside the configured storage target directory"})
				return
			}
		}
	}

	updates := map[string]interface{}{
		"status":           req.Status,
		"bytes_read":       req.BytesRead,
		"bytes_compressed": req.BytesCompressed,
		"bytes_uploaded":   req.BytesUploaded,
		"error_message":    req.ErrorMessage,
		"storage_path":     req.StoragePath,
		"checksum":         req.Checksum,
	}
	if req.Status == models.RunCompleted || req.Status == models.RunFailed {
		now := time.Now()
		updates["completed_at"] = &now
		run.CompletedAt = &now
		if run.StartedAt != nil {
			run.DurationSeconds = int64(now.Sub(*run.StartedAt).Seconds())
			updates["duration_seconds"] = run.DurationSeconds
		}
	}
	if req.DataKey != "" {
		wrapped, err := encrypt(h.encKey, req.DataKey)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to store data key"})
			return
		}
		updates["data_key_encrypted"] = wrapped
	}

	// Atomic state transition: only update if the current DB status still
	// matches what we read above, preventing a race between two concurrent
	// status reports from the same agent.
	res := h.db.Model(&models.BackupRun{}).
		Where("id = ? AND status = ?", run.ID, run.Status).
		Updates(updates)
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update failed"})
		return
	}
	if res.RowsAffected == 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "run status changed concurrently, please retry"})
		return
	}

	// Re-read: a Cancel may have landed concurrently with this report.
	var fresh models.BackupRun
	h.db.Select("cancel_requested").Where("id = ?", run.ID).First(&fresh)
	publishRun(run, req.Status, req.BytesRead, req.BytesCompressed, req.BytesUploaded, req.Checksum, req.ErrorMessage, req.StoragePath)

	// COMPLETED is only reported by the agent after its own HEAD/size/sha256
	// verification of the stored object (see agent runner). That makes the
	// run's artifacts verified-by-construction: record it so retention,
	// restore eligibility, and the UI can rely on persisted state instead
	// of inferring it.
	if req.Status == models.RunCompleted {
		now := time.Now()
		h.db.Model(&models.BackupArtifact{}).
			Where("backup_run_id = ? AND verification_status = ?", run.ID, models.ArtifactUnverified).
			Updates(map[string]interface{}{"verification_status": models.ArtifactVerified, "verified_at": &now})
		// A successful run clears any open "backup missed" alert for the job.
		services.ResolveAlerts(h.db, run.OrganizationID, models.AlertBackupMissed,
			"backup-missed:"+run.BackupJobID.String())
	}

	// First FAILED report for a run raises an alert + email. Terminal states
	// never transition out, so exactly one FAILED report exists per run —
	// and the dedup key coalesces a duplicate gRPC event for the same run.
	if req.Status == models.RunFailed {
		var job models.BackupJob
		jobName := run.BackupJobID.String()
		if err := h.db.Where("id = ?", run.BackupJobID).First(&job).Error; err == nil {
			jobName = job.Name
		}
		// Classify the failure so the UI can show a structured error category.
		category := classifyFailure(req.ErrorMessage)
		h.db.Model(&models.BackupRun{}).Where("id = ?", run.ID).Update("failure_category", category)

		agentID := agent.ID
		jobID := run.BackupJobID
		services.RaiseAlert(h.db, h.mailer, services.AlertInput{
			OrgID:        run.OrganizationID,
			Type:         models.AlertBackupFailed,
			Title:        "Backup Failed: " + jobName,
			Message:      req.ErrorMessage,
			BackupJobID:  &jobID,
			AgentID:      &agentID,
			DedupKey:     "backup-failed:run:" + run.ID.String(),
			EmailSubject: "[VaultGuard] Backup Failed: " + jobName,
			EmailBody:    "Backup job " + jobName + " failed on agent " + agent.Name + ":\n\n" + req.ErrorMessage,
		})
		// Disk-full is both a run failure and a storage-capacity signal:
		// raise STORAGE_LOW too so the storage filter/chip is not dead.
		if category == "DISK_FULL" {
			services.RaiseAlert(h.db, h.mailer, services.AlertInput{
				OrgID:        run.OrganizationID,
				Type:         models.AlertStorageLow,
				Title:        "Storage Low: " + jobName,
				Message:      "Backup failed because storage is full: " + req.ErrorMessage,
				BackupJobID:  &jobID,
				AgentID:      &agentID,
				DedupKey:     "storage-low:job:" + jobID.String(),
				EmailSubject: "[VaultGuard] Storage Low: " + jobName,
				EmailBody:    "A backup for job " + jobName + " failed because the storage target is full:\n\n" + req.ErrorMessage,
			})
		}
	}

	c.JSON(http.StatusOK, gin.H{"updated": true, "cancel_requested": fresh.CancelRequested})
}

// classifyFailure maps a free-text error message to a structured category
// so the dashboard can display actionable error types instead of raw strings.
func classifyFailure(msg string) string {
	m := strings.ToLower(msg)
	switch {
	case strings.Contains(m, "authentication") || strings.Contains(m, "password") ||
		strings.Contains(m, "permission denied") || strings.Contains(m, "access denied") ||
		strings.Contains(m, "invalid credentials"):
		return "AUTH_ERROR"
	case strings.Contains(m, "no space left") || strings.Contains(m, "disk full") ||
		strings.Contains(m, "not enough space"):
		return "DISK_FULL"
	case strings.Contains(m, "connection refused") || strings.Contains(m, "no such host") ||
		strings.Contains(m, "network") || strings.Contains(m, "dial tcp") ||
		strings.Contains(m, "i/o timeout"):
		return "NETWORK_ERROR"
	case strings.Contains(m, "s3") || strings.Contains(m, "bucket") ||
		strings.Contains(m, "storage") || strings.Contains(m, "upload"):
		return "STORAGE_ERROR"
	case strings.Contains(m, "timeout") || strings.Contains(m, "deadline exceeded") ||
		strings.Contains(m, "context deadline"):
		return "TIMEOUT"
	case strings.Contains(m, "encrypt") || strings.Contains(m, "decrypt") ||
		strings.Contains(m, "data key"):
		return "ENCRYPTION_ERROR"
	case strings.Contains(m, "cancelled") || strings.Contains(m, "canceled"):
		return "CANCELLED"
	case strings.Contains(m, "source") || strings.Contains(m, "pg_dump") ||
		strings.Contains(m, "mongodump") || strings.Contains(m, "backup database"):
		return "SOURCE_ERROR"
	case strings.Contains(m, "verification") || strings.Contains(m, "checksum") ||
		strings.Contains(m, "hash mismatch"):
		return "VERIFICATION_ERROR"
	default:
		return "UNKNOWN"
	}
}
