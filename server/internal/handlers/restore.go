package handlers

import (
	"net/http"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	pb "github.com/backup-saas/server/proto/agentpb"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type RestoreHandler struct {
	db     *gorm.DB
	grpc   CommandDispatcher
	encKey []byte
}

func NewRestoreHandler(db *gorm.DB, grpc CommandDispatcher, encKey []byte) *RestoreHandler {
	return &RestoreHandler{db: db, grpc: grpc, encKey: encKey}
}

type createRestoreRequest struct {
	BackupRunID     string `json:"backup_run_id" binding:"required"`
	AgentID         string `json:"agent_id" binding:"required"`
	DestinationPath string `json:"destination_path"`
	TargetDatabase  string `json:"target_database"`
	// Confirmed must be true; forces the caller to explicitly acknowledge
	// that this operation will overwrite data at the destination.
	Confirmed bool `json:"confirmed" binding:"required"`
}

func (h *RestoreHandler) List(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	p := parseListParams(c)

	query := h.db.Model(&models.RestoreJob{}).Where("restore_jobs.organization_id = ?", orgID)
	if status := c.Query("status"); status != "" {
		query = query.Where("restore_jobs.status = ?", status)
	}
	if p.Search != "" {
		like := "%" + escapeLike(p.Search) + "%"
		// Restores are searched by destination or by the source backup job's
		// name, which lives two hops away (run -> job).
		query = query.
			Joins("LEFT JOIN backup_runs ON backup_runs.id = restore_jobs.backup_run_id").
			Joins("LEFT JOIN backup_jobs ON backup_jobs.id = backup_runs.backup_job_id").
			Where("LOWER(restore_jobs.destination_path) LIKE LOWER(?) OR LOWER(restore_jobs.target_database) LIKE LOWER(?) OR LOWER(backup_jobs.name) LIKE LOWER(?)",
				like, like, like)
	}

	var total int64
	query.Count(&total)

	sortCol := p.sortColumn(c, map[string]string{
		"created":  "restore_jobs.created_at",
		"started":  "restore_jobs.started_at",
		"duration": "restore_jobs.duration_seconds",
		"status":   "restore_jobs.status",
	}, "restore_jobs.created_at")
	query = query.Order(sortCol + " " + p.Order).Order("restore_jobs.id " + p.Order)

	var jobs []models.RestoreJob
	query.Preload("BackupRun").Preload("Connection").Limit(p.Limit).Offset(p.Offset).Find(&jobs)
	respondPaginated(c, asArray(jobs), total, p)
}

func (h *RestoreHandler) Create(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	var req createRestoreRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !req.Confirmed {
		c.JSON(http.StatusBadRequest, gin.H{"error": "confirmed must be true to proceed with restore"})
		return
	}

	runID, err := uuid.Parse(req.BackupRunID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid backup_run_id"})
		return
	}
	agentID, err := uuid.Parse(req.AgentID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid agent_id"})
		return
	}

	// The agent is part of the authorization boundary: a foreign agent ID
	// must not be smuggled in (claims would be inert, but fail fast here).
	var agent models.Agent
	if err := h.db.Where("id = ? AND organization_id = ?", agentID, orgID).First(&agent).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "agent not found in this organization"})
		return
	}

	var run models.BackupRun
	if err := h.db.Preload("BackupJob").Where("id = ? AND organization_id = ?", runID, orgID).First(&run).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "backup run not found"})
		return
	}

	// Only COMPLETED runs are restore candidates. Failed, partial, cancelled
	// or still-running backups must never become restore sources: they have
	// no trustworthy artifact to replay.
	if run.Status != models.RunCompleted {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only COMPLETED runs can be restored (status: " + string(run.Status) + ")"})
		return
	}

	// Database restores reuse the backup job's saved connection so the same
	// securely-stored credential is resolved agent-side. The restore must
	// run on the connection's agent (the host with database access).
	var connID *uuid.UUID
	if run.BackupJob.ConnectionID != nil {
		var conn models.DatabaseConnection
		if err := h.db.Where("id = ? AND organization_id = ?", *run.BackupJob.ConnectionID, orgID).First(&conn).Error; err == nil {
			if conn.AgentID != agentID {
				c.JSON(http.StatusBadRequest, gin.H{"error": "restore must run on the connection's agent"})
				return
			}
			connID = run.BackupJob.ConnectionID
		}
	}

	job := models.RestoreJob{
		Base:            models.Base{ID: uuid.New()},
		OrganizationID:  orgID,
		BackupRunID:     runID,
		AgentID:         agentID,
		ConnectionID:    connID,
		Status:          models.RestorePending,
		DestinationPath: req.DestinationPath,
		TargetDatabase:  req.TargetDatabase,
	}
	// Duplicate guard: a double-submitted restore (double-click, retried
	// request after a lost response) returns the live one instead of
	// queueing the same destructive operation twice.
	var live models.RestoreJob
	if err := h.db.Where("backup_run_id = ? AND agent_id = ? AND destination_path = ? AND target_database = ? AND status = ?",
		runID, agentID, req.DestinationPath, req.TargetDatabase, models.RestorePending).First(&live).Error; err == nil {
		c.JSON(http.StatusOK, live)
		return
	}
	// Lost-race safe insert (see partial unique idx_restores_pending_dedupe).
	if err := h.db.Create(&job).Error; err != nil {
		// Lost a concurrent duplicate race (partial unique on live
		// PENDING restores): return the winner instead of a constraint
		// error, mirroring the pre-check above.
		var winner models.RestoreJob
		if herr := h.db.Where("backup_run_id = ? AND agent_id = ? AND destination_path = ? AND target_database = ? AND status = ?",
			runID, agentID, req.DestinationPath, req.TargetDatabase, models.RestorePending).First(&winner).Error; herr == nil {
			c.JSON(http.StatusOK, winner)
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create restore"})
		return
	}
	publishEntity(orgID.String(), realtime.TypeRestores, "created", job.ID.String())

	// Dispatch to agent
	h.grpc.SendCommand(agentID.String(), &pb.ServerCommand{
		Command: &pb.ServerCommand_StartRestore{
			StartRestore: &pb.StartRestoreCommand{
				RestoreId:       job.ID.String(),
				BackupRunId:     runID.String(),
				DestinationPath: req.DestinationPath,
				TargetDatabase:  req.TargetDatabase,
			},
		},
	})

	c.JSON(http.StatusCreated, job)
}

func (h *RestoreHandler) Get(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var job models.RestoreJob
	if err := h.db.Preload("BackupRun").Preload("Connection").
		Where("id = ? AND organization_id = ?", id, orgID).First(&job).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, job)
}

// UpdateStatus is called by the agent to update restore job progress.
// Auth is handled by AgentAuth middleware; agent is read from context.
func (h *RestoreHandler) UpdateStatus(c *gin.Context) {
	agent := c.MustGet("agent").(*models.Agent)

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	var req struct {
		Status       models.RestoreStatus `json:"status"`
		ErrorMessage string               `json:"error_message"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var job models.RestoreJob
	if err := h.db.Where("id = ? AND agent_id = ?", id, agent.ID).First(&job).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}

	// Terminal reports are idempotent: a retried COMPLETED/FAILED report
	// (lost response) echoes the recorded outcome instead of erroring.
	if req.Status == job.Status && (job.Status == models.RestoreCompleted || job.Status == models.RestoreFailed) {
		c.JSON(http.StatusOK, gin.H{"updated": true})
		return
	}
	if !models.CanRestoreTransition(job.Status, req.Status) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid restore transition: " + string(job.Status) + " → " + string(req.Status)})
		return
	}

	updates := map[string]interface{}{"status": req.Status}
	if req.ErrorMessage != "" {
		updates["error_message"] = req.ErrorMessage
	}
	if req.Status == models.RestoreRunning && job.StartedAt == nil {
		now := time.Now()
		updates["started_at"] = &now
	}
	if req.Status == models.RestoreCompleted || req.Status == models.RestoreFailed {
		now := time.Now()
		updates["completed_at"] = &now
		if job.StartedAt != nil {
			updates["duration_seconds"] = int64(now.Sub(*job.StartedAt).Seconds())
		}
	}

	h.db.Model(&models.RestoreJob{}).
		Where("id = ? AND agent_id = ? AND status = ?", id, agent.ID, job.Status).
		Updates(updates)
	publishEntity(agent.OrganizationID.String(), realtime.TypeRestores, "updated", id.String())

	c.JSON(http.StatusOK, gin.H{"updated": true})
}
