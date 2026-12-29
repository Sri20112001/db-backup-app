package handlers

import (
	"net/http"

	"github.com/backup-saas/server/internal/models"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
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

type createMemberRequest struct {
	Email string            `json:"email" binding:"required"`
	Name  string            `json:"name"`
	Role  models.MemberRole `json:"role" binding:"required"`
}

func (h *UserHandler) InviteMember(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	var req createMemberRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Enforce user limit
	var org models.Organization
	if err := h.db.First(&org, orgID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "org not found"})
		return
	}
	var currentCount int64
	h.db.Model(&models.OrganizationMember{}).Where("organization_id = ?", orgID).Count(&currentCount)
	if int(currentCount) >= org.UserLimit {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "organization user limit reached"})
		return
	}

	actor := models.MemberRole(c.GetString("member_role"))
	if req.Role == models.RoleOwner && actor != models.RoleOwner {
		c.JSON(http.StatusForbidden, gin.H{"error": "only an owner can grant the owner role"})
		return
	}

	// Members are added by existing accounts only. Creating an account here
	// would let an admin choose the password for an email address they do not
	// control, and so claim that person's account before they sign up.
	var user models.User
	if err := h.db.Where("email = ?", req.Email).First(&user).Error; err != nil {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "that person must create an account before they can be added"})
		return
	}

	// Check not already a member
	var existing int64
	h.db.Model(&models.OrganizationMember{}).
		Where("organization_id = ? AND user_id = ?", orgID, user.ID).Count(&existing)
	if existing > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "user already a member"})
		return
	}

	member := models.OrganizationMember{
		OrganizationID: orgID,
		UserID:         user.ID,
		Role:           req.Role,
	}
	h.db.Create(&member)
	c.JSON(http.StatusCreated, gin.H{
		"user_id": user.ID,
		"email":   user.Email,
		"role":    member.Role,
	})
}

// UpdateRole changes a member's role.
func (h *UserHandler) UpdateRole(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	memberID, err := uuid.Parse(c.Param("user_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user_id"})
		return
	}

	var req struct {
		Role models.MemberRole `json:"role" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !h.canManageMember(c, orgID, memberID, req.Role) {
		return
	}

	result := h.db.Model(&models.OrganizationMember{}).
		Where("organization_id = ? AND user_id = ?", orgID, memberID).
		Update("role", req.Role)
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "member not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"role": req.Role})
}

// RemoveMember removes a user from the org.
func (h *UserHandler) RemoveMember(c *gin.Context) {
	orgID := c.MustGet("org_id").(uuid.UUID)
	memberID, err := uuid.Parse(c.Param("user_id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid user_id"})
		return
	}
	if !h.canManageMember(c, orgID, memberID, "") {
		return
	}
	h.db.Where("organization_id = ? AND user_id = ?", orgID, memberID).
		Delete(&models.OrganizationMember{})
	c.JSON(http.StatusNoContent, nil)
}

// canManageMember enforces who may change whom. Admins cannot change an owner,
// cannot make anyone an owner, and cannot change their own role. newRole is
// empty when the action is a removal. It writes the error response when refusing.
func (h *UserHandler) canManageMember(c *gin.Context, orgID, memberID uuid.UUID, newRole models.MemberRole) bool {
	actor := models.MemberRole(c.GetString("member_role"))
	if actor == models.RoleOwner {
		return true
	}
	if c.GetString("user_id") == memberID.String() {
		c.JSON(http.StatusForbidden, gin.H{"error": "you cannot change your own membership"})
		return false
	}
	if newRole == models.RoleOwner {
		c.JSON(http.StatusForbidden, gin.H{"error": "only an owner can grant the owner role"})
		return false
	}
	var target models.OrganizationMember
	if err := h.db.Where("organization_id = ? AND user_id = ?", orgID, memberID).First(&target).Error; err == nil && target.Role == models.RoleOwner {
		c.JSON(http.StatusForbidden, gin.H{"error": "only an owner can change an owner"})
		return false
	}
	return true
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
