package handlers

import (
	"net/http"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	pb "github.com/backup-saas/server/proto/agentpb"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// RunNow creates a PENDING run and dispatches RUN_BACKUP to the agent via gRPC.
func (h *BackupJobHandler) RunNow(c *gin.Context) {
	orgID := mustOrgID(c)
	jobID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	job, ok := loadOrgRecord[models.BackupJob](h.db, c, jobID, orgID)
	if !ok {
		return
	}

	// Same in-flight guard as the scheduler: a double-clicked Run Now (or a
	// retried request after a lost response) must not fork a second run
	// while one is already active. Cancel the live run first, then retry.
	var inflight int64
	h.db.Model(&models.BackupRun{}).
		Where("backup_job_id = ? AND status IN ?", job.ID,
			[]models.BackupRunStatus{
				models.RunPending, models.RunRunning,
				models.RunUploading, models.RunVerifying,
			}).
		Count(&inflight)
	if inflight > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "a run for this job is already in progress"})
		return
	}

	run := models.BackupRun{
		Base:            models.Base{ID: uuid.New()},
		OrganizationID:  orgID,
		BackupJobID:     job.ID,
		AgentID:         job.AgentID,
		StorageTargetID: job.StorageTargetID,
		Status:          models.RunPending,
		SourceType:      string(job.SourceType),
	}
	h.db.Create(&run)
	publishRun(run, models.RunPending, 0, 0, 0, "", "", "")

	// Dispatch to agent if connected
	h.grpc.SendCommand(job.AgentID.String(), &pb.ServerCommand{
		Command: &pb.ServerCommand_RunBackup{
			RunBackup: &pb.RunBackupCommand{
				RunId: run.ID.String(),
				JobId: job.ID.String(),
			},
		},
	})

	c.JSON(http.StatusCreated, run)
}

func (h *BackupJobHandler) Enable(c *gin.Context) {
	h.setEnabled(c, true)
}

func (h *BackupJobHandler) Disable(c *gin.Context) {
	h.setEnabled(c, false)
}

func (h *BackupJobHandler) setEnabled(c *gin.Context, enabled bool) {
	orgID := mustOrgID(c)
	jobID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	h.db.Model(&models.BackupJob{}).
		Where("id = ? AND organization_id = ?", jobID, orgID).
		Update("enabled", enabled)
	action := "disabled"
	if enabled {
		action = "enabled"
	}
	publishEntity(orgID.String(), realtime.TypeJobs, action, jobID.String())
	c.JSON(http.StatusOK, gin.H{"enabled": enabled})
}
