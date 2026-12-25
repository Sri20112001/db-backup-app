package handlers

import (
	"net/http"
	"strings"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// parseUUIDParam parses a URL path parameter as a UUID and writes a 400 JSON
// error on failure so handlers don't duplicate boilerplate parsing.
func parseUUIDParam(c *gin.Context, param string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param(param))
	if err != nil {
		msg := "invalid " + param
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return uuid.Nil, false
	}
	return id, true
}

// mustOrgID extracts the organization UUID placed on the context by OrgContext.
func mustOrgID(c *gin.Context) uuid.UUID {
	return c.MustGet("org_id").(uuid.UUID)
}

// loadOrgRecord fetches a single org-scoped record by ID and responds with 404
// if it does not exist in the caller's organization.
func loadOrgRecord[T any](db *gorm.DB, c *gin.Context, id, orgID uuid.UUID) (*T, bool) {
	var rec T
	if err := db.Where("id = ? AND organization_id = ?", id, orgID).First(&rec).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return nil, false
	}
	return &rec, true
}

// writeAuditLog records an audit trail entry for the current request user.
func writeAuditLog(db *gorm.DB, c *gin.Context, orgID uuid.UUID, action, resource, resourceID string) {
	userID, _ := uuid.Parse(c.GetString("user_id"))
	db.Create(&models.AuditLog{
		OrganizationID: orgID,
		UserID:         userID,
		Action:         action,
		Resource:       resource,
		ResourceID:     resourceID,
		IPAddress:      c.ClientIP(),
	})
}

// escapeLike escapes the LIKE wildcards in free-text search input so users
// can't (accidentally or deliberately) widen a match with % or _.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}

// asArray normalizes a nil slice to an empty one so JSON encodes [] instead
// of null. The frontend types every list as an array (e.g. Agent[]) and
// crashes on null (e.g. agents.length). GORM leaves slices nil when no rows
// match, so wrap every slice at the JSON boundary.
func asArray[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// publishRun broadcasts a backup-run change to dashboards of the run's org.
// Nil-hub safe (see realtime.DefaultHub).
func publishRun(run models.BackupRun, status models.BackupRunStatus, bytesRead, bytesCompressed, bytesUploaded int64, checksum, errorMessage, storagePath string) {
	payload := map[string]interface{}{
		"id":               run.ID.String(),
		"backup_job_id":    run.BackupJobID.String(),
		"agent_id":         run.AgentID.String(),
		"organization_id":  run.OrganizationID.String(),
		"status":           string(status),
		"bytes_read":       bytesRead,
		"bytes_compressed": bytesCompressed,
		"bytes_uploaded":   bytesUploaded,
		"checksum":         checksum,
		"error_message":    errorMessage,
		"storage_path":     storagePath,
	}
	// Timing travels with the event so live rows show it without a refetch.
	if run.StartedAt != nil {
		payload["started_at"] = run.StartedAt
	}
	if run.CompletedAt != nil {
		payload["completed_at"] = run.CompletedAt
		payload["duration_seconds"] = run.DurationSeconds
	}
	realtime.Publish(realtime.DefaultHub, run.OrganizationID.String(), realtime.Event{
		Type:    realtime.TypeRun,
		Payload: payload,
	})
}

// publishEntity broadcasts a collection-level change (jobs/restores/agents)
// so other operators' lists refresh.
func publishEntity(orgID string, eventType, action, id string) {
	realtime.Publish(realtime.DefaultHub, orgID, realtime.Event{
		Type:    eventType,
		Payload: map[string]interface{}{"action": action, "id": id},
	})
}

// publishPresence broadcasts an agent ONLINE/OFFLINE flip.
func publishPresence(agent models.Agent) {
	realtime.Publish(realtime.DefaultHub, agent.OrganizationID.String(), realtime.Event{
		Type: realtime.TypePresence,
		Payload: map[string]interface{}{
			"id":     agent.ID.String(),
			"name":   agent.Name,
			"status": string(agent.Status),
		},
	})
}
