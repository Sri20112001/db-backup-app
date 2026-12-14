package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/realtime"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// StreamDisconnector is satisfied by grpcserver.Server.
type StreamDisconnector interface {
	DisconnectAgent(agentID string)
}

type AgentHandler struct {
	db   *gorm.DB
	grpc StreamDisconnector
}

func NewAgentHandler(db *gorm.DB, grpc StreamDisconnector) *AgentHandler {
	return &AgentHandler{db: db, grpc: grpc}
}

func (h *AgentHandler) List(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	p := parseListParams(c)

	query := h.db.Model(&models.Agent{}).Where("agents.organization_id = ?", orgID)
	if status := c.Query("status"); status != "" {
		query = query.Where("agents.status = ?", status)
	}
	// Lifecycle is derived (revoked/pending/online/offline). Filtering has to
	// mirror Agent.Lifecycle() in SQL so the count and page agree.
	switch c.Query("lifecycle") {
	case models.LifecycleRevoked:
		query = query.Where("agents.revoked_at IS NOT NULL")
	case models.LifecyclePending:
		query = query.Where("agents.revoked_at IS NULL AND agents.token_hash IS NULL")
	case models.LifecycleOnline:
		query = query.Where("agents.revoked_at IS NULL AND agents.token_hash IS NOT NULL AND agents.last_seen_at > ?",
			time.Now().Add(-models.OnlineThreshold))
	case models.LifecycleOffline:
		query = query.Where("agents.revoked_at IS NULL AND agents.token_hash IS NOT NULL AND (agents.last_seen_at IS NULL OR agents.last_seen_at <= ?)",
			time.Now().Add(-models.OnlineThreshold))
	}
	if p.Search != "" {
		like := "%" + escapeLike(p.Search) + "%"
		query = query.Where("LOWER(agents.name) LIKE LOWER(?) OR LOWER(agents.machine_name) LIKE LOWER(?)", like, like)
	}

	var total int64
	query.Count(&total)

	sortCol := p.sortColumn(c, map[string]string{
		"name":      "agents.name",
		"created":   "agents.created_at",
		"last_seen": "agents.last_seen_at",
		"status":    "agents.status",
	}, "agents.created_at")
	query = query.Order(sortCol + " " + p.Order).Order("agents.id " + p.Order)

	var agents []models.Agent
	query.Limit(p.Limit).Offset(p.Offset).Find(&agents)
	out := make([]gin.H, 0, len(agents))
	for _, a := range agents {
		out = append(out, agentWithLifecycle(a))
	}
	respondPaginated(c, out, total, p)
}

// GenerateRegistrationToken creates a one-time token the agent uses to register.
// The plaintext key is returned once; only its SHA-256 digest is stored.
func (h *AgentHandler) GenerateRegistrationToken(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)

	token := randomHex(32)
	keyHash := sha256Hex(token)
	agent := models.Agent{
		Base:            models.Base{ID: uuid.New()},
		OrganizationID:  orgID,
		Name:            "pending-" + randomHex(4),
		RegistrationKey: &keyHash,
		Status:          models.AgentOffline,
	}
	if err := h.db.Create(&agent).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create agent"})
		return
	}
	publishEntity(orgID.String(), realtime.TypeAgents, "token-created", agent.ID.String())
	c.JSON(http.StatusCreated, gin.H{
		"agent_id":         agent.ID,
		"registration_key": token,
	})
}

// Register is called by the agent binary with the registration key.
// Legacy path (kept working): prefers the new enrollment flow for setup GUI.
func (h *AgentHandler) Register(c *gin.Context) {
	var req struct {
		RegistrationKey string `json:"registration_key" binding:"required"`
		Hostname        string `json:"hostname" binding:"required"`
		OS              string `json:"os"`
		Version         string `json:"version"`
		IPAddress       string `json:"ip_address"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var agent models.Agent
	if err := h.db.Where("registration_key = ?", sha256Hex(req.RegistrationKey)).First(&agent).Error; err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid registration key"})
		return
	}
	if agent.RevokedAt != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid registration key"})
		return
	}

	agentToken, tokenHash, err := mintAgentToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token generation failed"})
		return
	}
	updates := map[string]interface{}{
		"name":             req.Hostname,
		"token_hash":       tokenHash,
		"version":          req.Version,
		"status":           models.AgentOnline,
		"registration_key": nil,
	}
	h.db.Model(&agent).Updates(updates)

	// Create or update machine record
	machine := models.Machine{
		OrganizationID: agent.OrganizationID,
		AgentID:        agent.ID,
		Hostname:       req.Hostname,
		OS:             req.OS,
		IPAddress:      req.IPAddress,
	}
	h.db.Where("agent_id = ?", agent.ID).Assign(machine).FirstOrCreate(&machine)

	c.JSON(http.StatusOK, gin.H{
		"agent_id":    agent.ID,
		"agent_token": agentToken,
	})

	// Audit: agent registered
	userID, _ := uuid.Parse(c.GetString("user_id"))
	h.db.Create(&models.AuditLog{
		OrganizationID: agent.OrganizationID,
		UserID:         userID,
		Action:         "AGENT_REGISTERED",
		Resource:       "agent",
		ResourceID:     agent.ID.String(),
		IPAddress:      c.ClientIP(),
	})
}

func (h *AgentHandler) Get(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	agentID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var agent models.Agent
	if err := h.db.Where("id = ? AND organization_id = ?", agentID, orgID).First(&agent).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, agentWithLifecycle(agent))
}

func (h *AgentHandler) Delete(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	agentID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	if err := h.db.Where("id = ? AND organization_id = ?", agentID, orgID).Delete(&models.Agent{}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "delete failed"})
		return
	}
	publishEntity(orgID.String(), realtime.TypeAgents, "deleted", agentID.String())
	c.JSON(http.StatusNoContent, nil)
}

// Rename updates only the display name. The field whitelist is deliberate:
// identity, credentials, and lifecycle flags are never user-editable here.
func (h *AgentHandler) Rename(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	agentID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name must be 1-100 characters"})
		return
	}
	var agent models.Agent
	if err := h.db.Where("id = ? AND organization_id = ?", agentID, orgID).First(&agent).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	if err := h.db.Model(&agent).Update("name", name).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "rename failed"})
		return
	}
	h.db.Where("id = ?", agent.ID).First(&agent)
	publishEntity(orgID.String(), realtime.TypeAgents, "renamed", agent.ID.String())
	c.JSON(http.StatusOK, agentWithLifecycle(agent))
}

// RotateToken issues a new agent token, immediately invalidating the old one.
// Uses SELECT FOR UPDATE to serialize concurrent rotation requests.
// Disconnects any active gRPC stream so the old token cannot keep a stream alive.
func (h *AgentHandler) RotateToken(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	agentID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	newToken, tokenHash, err := mintAgentToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token generation failed"})
		return
	}

	var agent models.Agent
	txErr := h.db.Transaction(func(tx *gorm.DB) error {
		// Lock the row to serialize concurrent rotation requests
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND organization_id = ?", agentID, orgID).
			First(&agent).Error; err != nil {
			return err
		}
		if agent.RevokedAt != nil {
			return errAgentRevoked
		}
		now := time.Now()
		return tx.Model(&agent).Updates(map[string]interface{}{
			"token_hash":       tokenHash,
			"token_rotated_at": &now,
		}).Error
	})
	if txErr != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}

	// Disconnect any active gRPC stream — old token must not keep a stream alive
	h.grpc.DisconnectAgent(agent.ID.String())

	userID, _ := uuid.Parse(c.GetString("user_id"))
	h.db.Create(&models.AuditLog{
		OrganizationID: orgID,
		UserID:         userID,
		Action:         "AGENT_TOKEN_ROTATED",
		Resource:       "agent",
		ResourceID:     agent.ID.String(),
		IPAddress:      c.ClientIP(),
	})

	c.JSON(http.StatusOK, gin.H{
		"agent_id":    agent.ID,
		"agent_token": newToken, // shown once, never stored
	})
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
