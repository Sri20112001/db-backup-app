package handlers

import (
	"net/http"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	"github.com/backup-saas/server/internal/services"
	pb "github.com/backup-saas/server/proto/agentpb"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type BackupRunHandler struct {
	db     *gorm.DB
	grpc   CommandDispatcher
	encKey []byte
	mailer *services.Mailer
	hosted bool // see config.HostedMode
}

func NewBackupRunHandler(db *gorm.DB, grpc CommandDispatcher, encKey []byte, mailer *services.Mailer, hosted bool) *BackupRunHandler {
	return &BackupRunHandler{db: db, grpc: grpc, encKey: encKey, mailer: mailer, hosted: hosted}
}

func (h *BackupRunHandler) List(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	p := parseListParams(c)

	query := h.db.Model(&models.BackupRun{}).Where("backup_runs.organization_id = ?", orgID)
	if jobID := c.Query("job_id"); jobID != "" {
		query = query.Where("backup_runs.backup_job_id = ?", jobID)
	}
	if status := c.Query("status"); status != "" {
		query = query.Where("backup_runs.status = ?", status)
	}
	// Parent job table, only when searching or sorting by job name: LEFT JOIN
	// so orphan rows are never dropped from a sorted list.
	if p.Search != "" || c.Query("sort") == "job" {
		query = query.Joins("LEFT JOIN backup_jobs ON backup_jobs.id = backup_runs.backup_job_id")
	}
	// Free-text search across the parent job name.
	if p.Search != "" {
		query = query.Where("LOWER(backup_jobs.name) LIKE LOWER(?)", "%"+escapeLike(p.Search)+"%")
	}

	var total int64
	query.Count(&total)

	// Sorting: allowlisted columns only — raw input is never interpolated.
	sortCol := p.sortColumn(c, map[string]string{
		"job":      "backup_jobs.name",
		"started":  "backup_runs.started_at",
		"duration": "backup_runs.duration_seconds",
		"uploaded": "backup_runs.bytes_uploaded",
		"created":  "backup_runs.created_at",
	}, "backup_runs.created_at")
	// Secondary key keeps pagination stable for ties (e.g. equal durations).
	query = query.Order(sortCol + " " + p.Order).Order("backup_runs.created_at DESC")

	var runs []models.BackupRun
	query.Preload("BackupJob").Limit(p.Limit).Offset(p.Offset).Find(&runs)
	h.fillAgentNames(runs)

	respondPaginated(c, asArray(runs), total, p)
}

func (h *BackupRunHandler) fillAgentNames(runs []models.BackupRun) {
	ids := make([]uuid.UUID, 0, len(runs))
	for _, r := range runs {
		ids = append(ids, r.AgentID)
	}
	if len(ids) == 0 {
		return
	}
	// Unscoped: history keeps naming agents that were removed later.
	var agents []models.Agent
	h.db.Unscoped().Select("id", "name").Where("id IN ?", ids).Find(&agents)
	names := make(map[uuid.UUID]string, len(agents))
	for _, a := range agents {
		names[a.ID] = a.Name
	}
	for i := range runs {
		runs[i].AgentName = names[runs[i].AgentID]
	}
}

func (h *BackupRunHandler) Get(c *gin.Context) {
	orgID := mustOrgID(c)
	runID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var run models.BackupRun
	if err := h.db.Preload("BackupJob").
		Where("id = ? AND organization_id = ?", runID, orgID).First(&run).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, run)
}

// Cancel requests cancellation. PENDING runs (unclaimed) flip to CANCELLED
// immediately; claimed runs get cancel_requested=true, which the agent
// honors at stage boundaries and reports as CANCELLED itself.
func (h *BackupRunHandler) Cancel(c *gin.Context) {
	orgID := mustOrgID(c)
	runID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	run, ok := loadOrgRecord[models.BackupRun](h.db, c, runID, orgID)
	if !ok {
		return
	}
	// Idempotent: an already-cancelled run reports success (double-clicks,
	// retried requests) instead of an error.
	if run.Status == models.RunCancelled {
		c.JSON(http.StatusOK, gin.H{"status": models.RunCancelled})
		return
	}
	if !models.CanTransition(run.Status, models.RunCancelled) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot cancel run in status: " + string(run.Status)})
		return
	}

	updates := map[string]interface{}{"cancel_requested": true}
	if run.Status == models.RunPending {
		updates["status"] = models.RunCancelled
	}
	h.db.Model(&run).Updates(updates)

	if run.Status == models.RunPending {
		publishRun(*run, models.RunCancelled, run.BytesRead, run.BytesCompressed, run.BytesUploaded, run.Checksum, run.ErrorMessage, run.StoragePath)
	} else {
		// Claimed run: nudge the live agent socket too so it aborts without
		// waiting for its next poll/progress round-trip.
		realtime.SendToAgent(realtime.DefaultHub, run.AgentID.String(), realtime.Event{
			Type:    realtime.TypeCancel,
			Payload: map[string]interface{}{"run_id": run.ID.String()},
		})
		publishRun(*run, run.Status, run.BytesRead, run.BytesCompressed, run.BytesUploaded, run.Checksum, run.ErrorMessage, run.StoragePath)
	}

	h.grpc.SendCommand(run.AgentID.String(), &pb.ServerCommand{
		Command: &pb.ServerCommand_CancelBackup{
			CancelBackup: &pb.CancelBackupCommand{RunId: run.ID.String()},
		},
	})

	writeAuditLog(h.db, c, run.OrganizationID, "BACKUP_CANCELLED", "backup_run", run.ID.String())

	c.JSON(http.StatusOK, gin.H{"status": models.RunCancelled})
}

func extractBearerToken(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if len(h) > 7 && h[:7] == "Bearer " {
		return h[7:]
	}
	return ""
}
