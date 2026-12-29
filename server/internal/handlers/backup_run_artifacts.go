package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Verify recomputes the SHA-256 of a COMPLETED run's stored file and
// compares it with the checksum the agent reported at upload time. Only
// LOCAL storage targets can be verified server-side (no S3/SMB client yet).
// A mismatch raises a VERIFY_FAILED alert + email; the run row is untouched.
func (h *BackupRunHandler) Verify(c *gin.Context) {
	orgID := mustOrgID(c)
	runID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	run, ok := loadOrgRecord[models.BackupRun](h.db, c, runID, orgID)
	if !ok {
		return
	}
	if run.Status != models.RunCompleted {
		c.JSON(http.StatusBadRequest, gin.H{"error": "only COMPLETED runs can be verified"})
		return
	}
	if run.Checksum == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "run has no recorded checksum"})
		return
	}
	var target models.StorageTarget
	if err := h.db.Where("id = ?", run.StorageTargetID).First(&target).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "storage target not found"})
		return
	}
	if target.Type != models.StorageLocal {
		c.JSON(http.StatusBadRequest, gin.H{"error": "verification is only supported for LOCAL storage targets"})
		return
	}
	if h.hosted {
		// The path names a file on the customer's machine, not on this server.
		c.JSON(http.StatusBadRequest, gin.H{"error": "local backups are verified by the agent when they are written; they can't be verified again from here"})
		return
	}
	if !services.StoragePathAllowed(h.db, run.StorageTargetID, run.StoragePath) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "stored file is outside the storage target directory"})
		return
	}
	sum, err := sha256File(run.StoragePath)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "could not read stored file: " + err.Error()})
		return
	}
	// Persist the outcome on the artifacts so retention/restore/UI share one
	// source of truth instead of re-deriving it per request.
	now := time.Now()
	if sum != strings.ToLower(run.Checksum) {
		h.db.Model(&models.BackupArtifact{}).Where("backup_run_id = ?", run.ID).
			Updates(map[string]interface{}{"verification_status": models.ArtifactVerifyFail, "verified_at": &now})
		jobID := run.BackupJobID
		services.RaiseAlert(h.db, h.mailer, services.AlertInput{
			OrgID:        run.OrganizationID,
			Type:         models.AlertVerifyFailed,
			Title:        "Backup verification failed",
			Message:      fmt.Sprintf("stored file hash mismatch for run %s (expected %s, got %s)", run.ID, run.Checksum, sum),
			BackupJobID:  &jobID,
			AgentID:      &run.AgentID,
			DedupKey:     "verify-failed:run:" + run.ID.String(),
			EmailSubject: "[VaultGuard] Backup verification failed",
			EmailBody: fmt.Sprintf("Stored file for run %s does not match its recorded checksum.\nExpected: %s\nActual:   %s\n\nTreat this recovery point as suspect until investigated.",
				run.ID, run.Checksum, sum),
		})
		c.JSON(http.StatusOK, gin.H{"match": false, "expected": run.Checksum, "actual": sum})
		return
	}
	h.db.Model(&models.BackupArtifact{}).Where("backup_run_id = ?", run.ID).
		Updates(map[string]interface{}{"verification_status": models.ArtifactVerified, "verified_at": &now})
	c.JSON(http.StatusOK, gin.H{"match": true, "checksum": sum})
}

// sha256File streams a file into a hex digest without loading it.
func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// RegisterArtifact lets the agent record a backup artifact for a run.
// Idempotent on (backup_run_id, name): if the agent retries after a network
// timeout that arrived post-commit, the existing row is returned instead of
// duplicating the recovery point. Auth via AgentAuth middleware.
func (h *BackupRunHandler) RegisterArtifact(c *gin.Context) {
	agent := c.MustGet("agent").(*models.Agent)

	runID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid run id"})
		return
	}

	// Verify run belongs to this agent
	var run models.BackupRun
	if err := h.db.Where("id = ? AND agent_id = ?", runID, agent.ID).First(&run).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "run not found"})
		return
	}

	var req struct {
		Name        string `json:"name" binding:"required"`
		Size        int64  `json:"size"`
		Checksum    string `json:"checksum"`
		StoragePath string `json:"storage_path"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Size < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "size must be >= 0"})
		return
	}

	if !services.StoragePathAllowed(h.db, run.StorageTargetID, req.StoragePath) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "storage_path is outside the configured storage target directory"})
		return
	}

	artifact := models.BackupArtifact{
		Base:            models.Base{ID: uuid.New()},
		BackupRunID:     runID,
		Name:            req.Name,
		Size:            req.Size,
		Checksum:        req.Checksum,
		StoragePath:     req.StoragePath,
		StorageTargetID: run.StorageTargetID,
	}
	// Repeat registration (same run + name) returns the existing row: the
	// caller's retry after a lost response must not fork the artifact set.
	var existing models.BackupArtifact
	if err := h.db.Where("backup_run_id = ? AND name = ?", runID, req.Name).First(&existing).Error; err == nil {
		c.JSON(http.StatusOK, existing)
		return
	}
	if err := h.db.Create(&artifact).Error; err != nil {
		// Lost race with a concurrent duplicate: return the winner instead
		// of surfacing a constraint error (unique idx_artifacts_run_name).
		var winner models.BackupArtifact
		if herr := h.db.Where("backup_run_id = ? AND name = ?", runID, req.Name).First(&winner).Error; herr == nil {
			c.JSON(http.StatusOK, winner)
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to register artifact"})
		return
	}
	c.JSON(http.StatusCreated, artifact)
}

// RegisterChunk is idempotent: re-uploading chunk index N for the same artifact updates it.
// Auth is handled by AgentAuth middleware; agent is read from context.
func (h *BackupRunHandler) RegisterChunk(c *gin.Context) {
	agent := c.MustGet("agent").(*models.Agent)

	artifactID, err := uuid.Parse(c.Param("artifact_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid artifact_id"})
		return
	}

	// Verify artifact's run belongs to this agent
	var artifact models.BackupArtifact
	if err := h.db.First(&artifact, artifactID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "artifact not found"})
		return
	}
	var run models.BackupRun
	if err := h.db.Where("id = ? AND agent_id = ?", artifact.BackupRunID, agent.ID).First(&run).Error; err != nil {
		c.JSON(http.StatusForbidden, gin.H{"error": "access denied"})
		return
	}

	var req struct {
		Index       int    `json:"index"`
		Size        int64  `json:"size"`
		Checksum    string `json:"checksum"`
		StoragePath string `json:"storage_path"`
		Uploaded    bool   `json:"uploaded"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Index < 0 || req.Size < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "index and size must be >= 0"})
		return
	}

	// Reject if same (artifact_id, index) exists with a different checksum — data integrity protection.
	var existing models.BackupChunk
	if err := h.db.Where("artifact_id = ? AND index = ?", artifactID, req.Index).First(&existing).Error; err == nil {
		if existing.Checksum != req.Checksum {
			c.JSON(http.StatusConflict, gin.H{"error": "chunk already exists with a different checksum"})
			return
		}
		// Same checksum — idempotent success, return existing.
		c.JSON(http.StatusOK, existing)
		return
	}

	chunk := models.BackupChunk{
		Base:        models.Base{ID: uuid.New()},
		ArtifactID:  artifactID,
		Index:       req.Index,
		Size:        req.Size,
		Checksum:    req.Checksum,
		StoragePath: req.StoragePath,
		Uploaded:    req.Uploaded,
	}
	if err := h.db.Create(&chunk).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to register chunk"})
		return
	}
	c.JSON(http.StatusCreated, chunk)
}

// ListArtifacts returns all artifacts for a backup run.
func (h *BackupRunHandler) ListArtifacts(c *gin.Context) {
	orgID := mustOrgID(c)
	runID, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	if _, ok := loadOrgRecord[models.BackupRun](h.db, c, runID, orgID); !ok {
		return
	}
	var artifacts []models.BackupArtifact
	h.db.Where("backup_run_id = ?", runID).Find(&artifacts)
	c.JSON(http.StatusOK, asArray(artifacts))
}
