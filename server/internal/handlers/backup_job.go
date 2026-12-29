package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	pb "github.com/backup-saas/server/proto/agentpb"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// CommandDispatcher is satisfied by grpcserver.Server.
type CommandDispatcher interface {
	SendCommand(agentID string, cmd *pb.ServerCommand) bool
}

type BackupJobHandler struct {
	db   *gorm.DB
	grpc CommandDispatcher
}

func NewBackupJobHandler(db *gorm.DB, grpc CommandDispatcher) *BackupJobHandler {
	return &BackupJobHandler{db: db, grpc: grpc}
}

type createJobRequest struct {
	AgentID          string                  `json:"agent_id" binding:"required"`
	StorageTargetID  string                  `json:"storage_target_id" binding:"required"`
	Name             string                  `json:"name" binding:"required"`
	SourceType       models.BackupSourceType `json:"source_type" binding:"required"`
	ConnectionID     string                  `json:"connection_id"`
	SourcePath       string                  `json:"source_path"`
	SourceDatabase   string                  `json:"source_database"`
	IncludePatterns  string                  `json:"include_patterns"`
	ExcludePatterns  string                  `json:"exclude_patterns"`
	Mode             models.BackupMode       `json:"mode"`
	Encrypted        bool                    `json:"encrypted"`
	RetentionDays    int                     `json:"retention_days"`
	// ExportFormat is only meaningful for MONGODB jobs; anything else is
	// rejected. Empty defaults to ARCHIVE.
	ExportFormat     string                  `json:"export_format"`
	CronExpr         string                  `json:"cron_expr"`
	Timezone         string                  `json:"timezone"`
	// PolicyID optionally attaches a BackupPolicy (how to back up). Empty =
	// job-inline settings (backward compatible, no migration needed).
	PolicyID         string                  `json:"policy_id"`
	SLATargetMinutes int                     `json:"sla_target_minutes"`
	RPOTargetMinutes int                     `json:"rpo_target_minutes"`
	RTOTargetMinutes int                     `json:"rto_target_minutes"`
}

// updateJobRequest is createJobRequest with the clearable fields as pointers,
// so an omitted field (leave unchanged) can be told apart from an explicit
// empty value (detach the policy, remove the schedule, drop the target).
type updateJobRequest struct {
	createJobRequest
	PolicyID         *string `json:"policy_id"`
	CronExpr         *string `json:"cron_expr"`
	SLATargetMinutes *int    `json:"sla_target_minutes"`
	RPOTargetMinutes *int    `json:"rpo_target_minutes"`
	RTOTargetMinutes *int    `json:"rto_target_minutes"`
}

// validateSchedule rejects what the scheduler could not run. It skips an
// expression it cannot parse, and treats an unknown timezone as UTC, so
// without this check a typo saves fine and the backup never fires on time.
func validateSchedule(cronExpr, timezone string) error {
	if strings.TrimSpace(cronExpr) == "" {
		return nil
	}
	if _, err := cronParser.Parse(cronExpr); err != nil {
		return fmt.Errorf("invalid schedule: %v", err)
	}
	if timezone != "" {
		if _, err := time.LoadLocation(timezone); err != nil {
			return fmt.Errorf("unknown timezone %q", timezone)
		}
	}
	return nil
}

// normalizeExportFormat validates the MongoDB export shape. Empty defaults
// to ARCHIVE; other source types must leave it empty.
func normalizeExportFormat(sourceType models.BackupSourceType, raw string) (string, error) {
	format := strings.ToUpper(strings.TrimSpace(raw))
	if format == "" {
		format = "ARCHIVE"
	}
	if sourceType == models.SourceMongo {
		switch format {
		case "ARCHIVE", "JSON", "CSV":
			return format, nil
		default:
			return "", fmt.Errorf("export_format must be ARCHIVE, JSON, or CSV")
		}
	}
	if raw != "" {
		return "", fmt.Errorf("export_format only applies to MONGODB jobs")
	}
	return format, nil
}

func (h *BackupJobHandler) List(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	p := parseListParams(c)

	query := h.db.Model(&models.BackupJob{}).Where("backup_jobs.organization_id = ?", orgID)
	if sourceType := c.Query("source_type"); sourceType != "" {
		// MSSQL_SERVER is the canonical dashboard value; legacy rows may still
		// carry the old SQL_SERVER alias, so match both.
		if sourceType == string(models.SourceMssqlServer) {
			query = query.Where("backup_jobs.source_type IN ?",
				[]string{string(models.SourceMssqlServer), string(models.SourceSQLServer)})
		} else {
			query = query.Where("backup_jobs.source_type = ?", sourceType)
		}
	}
	if enabled := c.Query("enabled"); enabled == "true" || enabled == "false" {
		query = query.Where("backup_jobs.enabled = ?", enabled == "true")
	}
	if p.Search != "" {
		like := "%" + escapeLike(p.Search) + "%"
		query = query.Where("LOWER(backup_jobs.name) LIKE LOWER(?) OR LOWER(backup_jobs.source_path) LIKE LOWER(?)", like, like)
	}

	var total int64
	query.Count(&total)

	sortCol := p.sortColumn(c, map[string]string{
		"name":    "backup_jobs.name",
		"created": "backup_jobs.created_at",
		"updated": "backup_jobs.updated_at",
		"enabled": "backup_jobs.enabled",
	}, "backup_jobs.created_at")
	query = query.Order(sortCol + " " + p.Order).Order("backup_jobs.id " + p.Order)

	var jobs []models.BackupJob
	query.Preload("Schedule").Preload("Policy").Preload("Agent").Preload("StorageTarget").Preload("Connection").
		Limit(p.Limit).Offset(p.Offset).Find(&jobs)

	// Org-wide counts for the dashboard-style metric strip. These
	// intentionally ignore the active search/filter so the tiles stay stable.
	var enabledCount, disabledCount int64
	h.db.Model(&models.BackupJob{}).
		Where("backup_jobs.organization_id = ? AND backup_jobs.enabled = ?", orgID, true).Count(&enabledCount)
	h.db.Model(&models.BackupJob{}).
		Where("backup_jobs.organization_id = ? AND backup_jobs.enabled = ?", orgID, false).Count(&disabledCount)

	// Per-source totals power the source filter chips.
	type sourceRow struct {
		SourceType string
		Count      int64
	}
	var sourceRows []sourceRow
	h.db.Model(&models.BackupJob{}).
		Select("source_type, COUNT(*) AS count").
		Where("backup_jobs.organization_id = ?", orgID).
		Group("source_type").Scan(&sourceRows)

	// Jobs that need attention: the most recent run failed. A later success,
	// or a retry in progress, takes the job out of this count.
	var failedCount int64
	h.db.Model(&models.BackupJob{}).
		Where("backup_jobs.organization_id = ?", orgID).
		Where("(SELECT r.status FROM backup_runs r WHERE r.backup_job_id = backup_jobs.id AND r.deleted_at IS NULL ORDER BY r.created_at DESC LIMIT 1) = ?",
			models.RunFailed).
		Count(&failedCount)

	bySource := map[string]int64{}
	for _, r := range sourceRows {
		key := r.SourceType
		if key == string(models.SourceSQLServer) {
			key = string(models.SourceMssqlServer)
		}
		bySource[key] += r.Count
	}

	c.JSON(http.StatusOK, gin.H{
		"data":  asArray(jobs),
		"total": total,
		"page":  p.Page,
		"limit": p.Limit,
		"counts": gin.H{
			"total":     enabledCount + disabledCount,
			"enabled":   enabledCount,
			"disabled":  disabledCount,
			"failed":    failedCount,
			"by_source": bySource,
		},
	})
}

func (h *BackupJobHandler) Create(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	var req createJobRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	agentID, err := uuid.Parse(req.AgentID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid agent_id"})
		return
	}
	storageID, err := uuid.Parse(req.StorageTargetID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid storage_target_id"})
		return
	}

	// The agent and storage must belong to this organization. Without this a
	// job could run on, or write to, another customer's machine or bucket.
	var ownAgent models.Agent
	if err := h.db.Where("id = ? AND organization_id = ? AND revoked_at IS NULL", agentID, orgID).First(&ownAgent).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent not found in this organization"})
		return
	}
	var ownTarget models.StorageTarget
	if err := h.db.Where("id = ? AND organization_id = ?", storageID, orgID).First(&ownTarget).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storage target not found in this organization"})
		return
	}

	mode := req.Mode
	if mode == "" {
		mode = models.ModeNormal
	}
	exportFormat, err := normalizeExportFormat(req.SourceType, req.ExportFormat)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := validateSchedule(req.CronExpr, req.Timezone); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	retDays := req.RetentionDays
	if retDays == 0 {
		retDays = 30
	}

	// Resolve optional connection reference: must belong to this org, and
	// database jobs should pin the same agent as the connection so the
	// agent that holds network access runs the backup.
	var connID *uuid.UUID
	if strings.TrimSpace(req.ConnectionID) != "" {
		parsed, err := uuid.Parse(req.ConnectionID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid connection_id"})
			return
		}
		var conn models.DatabaseConnection
		if err := h.db.Where("id = ? AND organization_id = ?", parsed, orgID).First(&conn).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "connection not found in this organization"})
			return
		}
		if isDatabaseSource(req.SourceType) && conn.AgentID != agentID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "connection belongs to a different agent; select the connection's agent"})
			return
		}
		connID = &parsed
	} else if isDatabaseSource(req.SourceType) && strings.TrimSpace(req.SourceDatabase) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "source_database is required for database jobs"})
		return
	}

	// Resolve optional policy reference: must belong to this org. Policies
	// are source-agnostic by design (how, not what), so no compat check.
	var policyID *uuid.UUID
	if strings.TrimSpace(req.PolicyID) != "" {
		parsed, err := uuid.Parse(req.PolicyID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid policy_id"})
			return
		}
		var policy models.BackupPolicy
		if err := h.db.Where("id = ? AND organization_id = ?", parsed, orgID).First(&policy).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "policy not found in this organization"})
			return
		}
		policyID = &parsed
	}

	job := models.BackupJob{
		Base:             models.Base{ID: uuid.New()},
		OrganizationID:   orgID,
		AgentID:          agentID,
		StorageTargetID:  storageID,
		PolicyID:         policyID,
		Name:             req.Name,
		SourceType:       req.SourceType,
		ConnectionID:     connID,
		SourcePath:       req.SourcePath,
		SourceDatabase:   req.SourceDatabase,
		IncludePatterns:  req.IncludePatterns,
		ExcludePatterns:  req.ExcludePatterns,
		Mode:             mode,
		Encrypted:        req.Encrypted,
		RetentionDays:    retDays,
		ExportFormat:     exportFormat,
		Enabled:          true,
		SLATargetMinutes: req.SLATargetMinutes,
		RPOTargetMinutes: req.RPOTargetMinutes,
		RTOTargetMinutes: req.RTOTargetMinutes,
	}
	if err := h.db.Create(&job).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "create failed"})
		return
	}

	if strings.TrimSpace(req.CronExpr) != "" {
		tz := req.Timezone
		if tz == "" {
			tz = "UTC"
		}
		h.db.Create(&models.BackupSchedule{
			BackupJobID: job.ID,
			CronExpr:    strings.TrimSpace(req.CronExpr),
			Timezone:    tz,
		})
	}

	h.db.Preload("Schedule").Preload("Policy").Preload("Agent").Preload("StorageTarget").Preload("Connection").First(&job, job.ID)
	publishEntity(orgID.String(), realtime.TypeJobs, "created", job.ID.String())
	c.JSON(http.StatusCreated, job)
}

func (h *BackupJobHandler) Get(c *gin.Context) {
	orgID := mustOrgID(c)
	jobID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var job models.BackupJob
	if err := h.db.Preload("Schedule").Preload("Policy").Preload("Agent").Preload("StorageTarget").Preload("Connection").
		Where("id = ? AND organization_id = ?", jobID, orgID).First(&job).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, job)
}

func isDatabaseSource(t models.BackupSourceType) bool {
	return t == models.SourcePostgres || t == models.SourceMongo ||
		t == models.SourceSQLServer || t == models.SourceMssqlServer
}

func (h *BackupJobHandler) Update(c *gin.Context) {
	orgID := mustOrgID(c)
	jobID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}

	job, ok := loadOrgRecord[models.BackupJob](h.db, c, jobID, orgID)
	if !ok {
		return
	}

	var req updateJobRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	agentID, err := uuid.Parse(req.AgentID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid agent_id"})
		return
	}
	if agentID != job.AgentID {
		var agent models.Agent
		if err := h.db.Where("id = ? AND organization_id = ? AND revoked_at IS NULL", agentID, orgID).First(&agent).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "agent not found in this organization"})
			return
		}
	}
	storageID, err := uuid.Parse(req.StorageTargetID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid storage_target_id"})
		return
	}
	if storageID != job.StorageTargetID {
		var target models.StorageTarget
		if err := h.db.Where("id = ? AND organization_id = ?", storageID, orgID).First(&target).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "storage target not found in this organization"})
			return
		}
	}
	if req.CronExpr != nil {
		if err := validateSchedule(*req.CronExpr, req.Timezone); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	exportFormat, err := normalizeExportFormat(job.SourceType, req.ExportFormat)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updates := map[string]interface{}{
		"agent_id":          agentID,
		"storage_target_id": storageID,
		"name":              req.Name,
		"source_path":       req.SourcePath,
		"source_database":   req.SourceDatabase,
		"include_patterns":  req.IncludePatterns,
		"exclude_patterns":  req.ExcludePatterns,
		"encrypted":         req.Encrypted,
		"export_format":     exportFormat,
	}
	if req.Mode != "" {
		updates["mode"] = req.Mode
	}
	if req.RetentionDays > 0 {
		updates["retention_days"] = req.RetentionDays
	}
	if req.SLATargetMinutes != nil {
		updates["sla_target_minutes"] = *req.SLATargetMinutes
	}
	if req.RPOTargetMinutes != nil {
		updates["rpo_target_minutes"] = *req.RPOTargetMinutes
	}
	if req.RTOTargetMinutes != nil {
		updates["rto_target_minutes"] = *req.RTOTargetMinutes
	}

	// Connection reassignment is optional; empty leaves it unchanged.
	connID := job.ConnectionID
	if strings.TrimSpace(req.ConnectionID) != "" {
		parsed, err := uuid.Parse(req.ConnectionID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid connection_id"})
			return
		}
		var conn models.DatabaseConnection
		if err := h.db.Where("id = ? AND organization_id = ?", parsed, orgID).First(&conn).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "connection not found in this organization"})
			return
		}
		updates["connection_id"] = parsed
		connID = &parsed
	}
	// Same rule as Create: a database job runs on its connection's agent.
	// Only checked when one of the two moves, so an older job that already
	// breaks the rule can still have its other settings edited.
	connChanged := connID != nil && (job.ConnectionID == nil || *connID != *job.ConnectionID)
	if connID != nil && isDatabaseSource(job.SourceType) && (connChanged || agentID != job.AgentID) {
		var conn models.DatabaseConnection
		if err := h.db.Where("id = ? AND organization_id = ?", *connID, orgID).First(&conn).Error; err == nil && conn.AgentID != agentID {
			c.JSON(http.StatusBadRequest, gin.H{"error": "connection belongs to a different agent; select the connection's agent"})
			return
		}
	}

	// Policy: omitted leaves it unchanged, "" detaches it (the job falls back
	// to its own settings), an id attaches it.
	if req.PolicyID != nil && strings.TrimSpace(*req.PolicyID) == "" {
		updates["policy_id"] = nil
	} else if req.PolicyID != nil {
		parsed, err := uuid.Parse(*req.PolicyID)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid policy_id"})
			return
		}
		var policy models.BackupPolicy
		if err := h.db.Where("id = ? AND organization_id = ?", parsed, orgID).First(&policy).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "policy not found in this organization"})
			return
		}
		updates["policy_id"] = parsed
	}

	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.BackupJob{}).Where("id = ?", job.ID).Updates(updates).Error; err != nil {
			return err
		}
		if req.CronExpr == nil {
			return nil
		}
		cronExpr := strings.TrimSpace(*req.CronExpr)
		if cronExpr == "" {
			// Hard delete: backup_job_id is unique, so a soft-deleted row
			// would block scheduling this job again later.
			return tx.Unscoped().Where("backup_job_id = ?", job.ID).Delete(&models.BackupSchedule{}).Error
		}
		tz := req.Timezone
		if tz == "" {
			tz = "UTC"
		}
		res := tx.Model(&models.BackupSchedule{}).Where("backup_job_id = ?", job.ID).
			Updates(map[string]interface{}{"cron_expr": cronExpr, "timezone": tz})
		if res.Error != nil || res.RowsAffected > 0 {
			return res.Error
		}
		return tx.Create(&models.BackupSchedule{BackupJobID: job.ID, CronExpr: cronExpr, Timezone: tz}).Error
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update failed"})
		return
	}

	var updated models.BackupJob
	if err := h.db.Preload("Schedule").Preload("Policy").Preload("Agent").Preload("StorageTarget").Preload("Connection").
		First(&updated, job.ID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "update failed"})
		return
	}
	publishEntity(orgID.String(), realtime.TypeJobs, "updated", job.ID.String())
	c.JSON(http.StatusOK, updated)
}

// Delete soft-deletes a backup job belonging to the organization.
func (h *BackupJobHandler) Delete(c *gin.Context) {
	orgID := mustOrgID(c)
	jobID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	h.db.Where("id = ? AND organization_id = ?", jobID, orgID).Delete(&models.BackupJob{})
	publishEntity(orgID.String(), realtime.TypeJobs, "deleted", jobID.String())
	c.JSON(http.StatusNoContent, nil)
}
