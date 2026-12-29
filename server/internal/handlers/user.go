package handlers

import (
	"errors"
	"net/http"

	"github.com/backup-saas/server/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UserHandler struct {
	db *gorm.DB
}

func NewUserHandler(db *gorm.DB) *UserHandler {
	return &UserHandler{db: db}
}

// ListMembers returns all members of the org with their roles.
func (h *UserHandler) ListMembers(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	var members []models.OrganizationMember
	h.db.Preload("User").Where("organization_id = ?", orgID).Find(&members)
	c.JSON(http.StatusOK, asArray(members))
}

// callerIsOwner reports whether the signed-in member owns the organization.
func callerIsOwner(c *gin.Context) bool {
	return models.MemberRole(c.GetString("member_role")) == models.RoleOwner
}

var (
	errOwnerOnly = errors.New("only an owner can change or remove an owner")
	errLastOwner = errors.New("the organization needs at least one owner; make someone else an owner first")
)

// changeMember loads a member and runs change on it, unless that would let a
// non-owner touch an owner or leave the organization without one. newRole is
// empty for a removal.
func (h *UserHandler) changeMember(c *gin.Context, newRole models.MemberRole, change func(tx *gorm.DB, m *models.OrganizationMember) error) bool {
	orgID := mustOrgID(c)
	memberID, ok := parseUUIDParam(c, "user_id")
	if !ok {
		return false
	}
	err := h.db.Transaction(func(tx *gorm.DB) error {
		// Locking the organization keeps two owners from demoting each other
		// at the same moment.
		var org models.Organization
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&org, orgID).Error; err != nil {
			return err
		}
		var m models.OrganizationMember
		if err := tx.Where("organization_id = ? AND user_id = ?", orgID, memberID).First(&m).Error; err != nil {
			return err
		}
		if (m.Role == models.RoleOwner || newRole == models.RoleOwner) && !callerIsOwner(c) {
			return errOwnerOnly
		}
		if m.Role == models.RoleOwner && newRole != models.RoleOwner {
			var owners int64
			if err := tx.Model(&models.OrganizationMember{}).
				Where("organization_id = ? AND role = ?", orgID, models.RoleOwner).Count(&owners).Error; err != nil {
				return err
			}
			if owners <= 1 {
				return errLastOwner
			}
		}
		return change(tx, &m)
	})
	switch {
	case err == nil:
		return true
	case errors.Is(err, errOwnerOnly):
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
	case errors.Is(err, errLastOwner):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "member not found"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update member"})
	}
	return false
}

// UpdateRole changes a member's role.
func (h *UserHandler) UpdateRole(c *gin.Context) {
	var req struct {
		Role models.MemberRole `json:"role" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !req.Role.Valid() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "role must be OWNER, ADMIN, OPERATOR or VIEWER"})
		return
	}
	if h.changeMember(c, req.Role, func(tx *gorm.DB, m *models.OrganizationMember) error {
		return tx.Model(m).Update("role", req.Role).Error
	}) {
		c.JSON(http.StatusOK, gin.H{"role": req.Role})
	}
}

// RemoveMember removes a user from the org.
func (h *UserHandler) RemoveMember(c *gin.Context) {
	if h.changeMember(c, "", func(tx *gorm.DB, m *models.OrganizationMember) error {
		return tx.Delete(m).Error
	}) {
		c.JSON(http.StatusNoContent, nil)
	}
}

// Me returns the current authenticated user's profile.
func (h *UserHandler) Me(c *gin.Context) {
	userID, _ := uuid.Parse(c.GetString("user_id"))
	var user models.User
	if err := h.db.First(&user, userID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":    user.ID,
		"email": user.Email,
		"name":  user.Name,
	})
}
