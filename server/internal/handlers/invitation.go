package handlers

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/backup-saas/server/internal/models"
	"github.com/backup-saas/server/internal/services"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const invitationTTL = 7 * 24 * time.Hour

// InvitationHandler lets people join an organization. The invited person opens
// a one-time link and picks their own password, so an admin never knows it and
// can't create an account under somebody else's email address.
type InvitationHandler struct {
	db        *gorm.DB
	mailer    *services.Mailer
	publicURL string
	hosted    bool // see config.HostedMode
}

func NewInvitationHandler(db *gorm.DB, mailer *services.Mailer, publicURL string, hosted bool) *InvitationHandler {
	return &InvitationHandler{db: db, mailer: mailer, publicURL: publicURL, hosted: hosted}
}

// List returns the invitations that can still be accepted.
func (h *InvitationHandler) List(c *gin.Context) {
	var invites []models.Invitation
	if err := pendingInvitations(h.db, mustOrgID(c)).Order("created_at DESC").Find(&invites).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load invitations"})
		return
	}
	c.JSON(http.StatusOK, asArray(invites))
}

func pendingInvitations(db *gorm.DB, orgID uuid.UUID) *gorm.DB {
	return db.Model(&models.Invitation{}).
		Where("organization_id = ? AND accepted_at IS NULL AND expires_at > ?", orgID, time.Now())
}

// Create invites someone. Inviting the same address again replaces the earlier
// link. The link itself is returned only on self-hosted servers: whoever holds
// it can claim the address, so in hosted mode it must reach the mailbox alone.
func (h *InvitationHandler) Create(c *gin.Context) {
	orgID := mustOrgID(c)
	var req struct {
		Email string            `json:"email" binding:"required"`
		Role  models.MemberRole `json:"role" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	email := strings.TrimSpace(req.Email)
	if !req.Role.Valid() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "role must be OWNER, ADMIN, OPERATOR or VIEWER"})
		return
	}
	if req.Role == models.RoleOwner && !callerIsOwner(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "only an owner can invite another owner"})
		return
	}
	addr, addrErr := mail.ParseAddress(email)
	isEmail := addrErr == nil && addr.Address == email
	if email == "" || (h.hosted && !isEmail) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "enter a valid email address"})
		return
	}
	canEmail := isEmail && h.mailer.Enabled() && h.publicURL != ""
	if h.hosted && !canEmail {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "invitations need email, which is not set up on this server"})
		return
	}

	var org models.Organization
	if err := h.db.First(&org, orgID).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "org not found"})
		return
	}
	var already int64
	h.db.Model(&models.OrganizationMember{}).
		Joins("JOIN users ON users.id = organization_members.user_id").
		Where("organization_members.organization_id = ? AND users.email = ?", orgID, email).Count(&already)
	if already > 0 {
		c.JSON(http.StatusConflict, gin.H{"error": "user already a member"})
		return
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token generation failed"})
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	inviter, _ := uuid.Parse(c.GetString("user_id"))
	invite := models.Invitation{
		OrganizationID: orgID,
		Email:          email,
		Role:           req.Role,
		TokenHash:      hashToken(token),
		ExpiresAt:      time.Now().Add(invitationTTL),
		InvitedBy:      &inviter,
	}
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("organization_id = ? AND email = ? AND accepted_at IS NULL", orgID, email).
			Delete(&models.Invitation{}).Error; err != nil {
			return err
		}
		var members, pending int64
		if err := tx.Model(&models.OrganizationMember{}).Where("organization_id = ?", orgID).Count(&members).Error; err != nil {
			return err
		}
		if err := pendingInvitations(tx, orgID).Count(&pending).Error; err != nil {
			return err
		}
		if int(members+pending) >= org.UserLimit {
			return errUserLimit
		}
		return tx.Create(&invite).Error
	})
	if errors.Is(err, errUserLimit) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "organization user limit reached (pending invitations count too)"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create invitation"})
		return
	}

	emailed := false
	if canEmail {
		// The token sits after "#", which browsers never send to a server, so
		// it stays out of access logs.
		body := fmt.Sprintf("You have been invited to join %s on VaultGuard.\n\nOpen this link to accept:\n%s/invite#%s\n\n"+
			"The link works once and expires in 7 days. If you did not expect it, ignore this email.", org.Name, h.publicURL, token)
		if err := h.mailer.Send([]string{email}, "Join "+org.Name+" on VaultGuard", body); err != nil {
			log.Warn().Err(err).Str("org_id", orgID.String()).Msg("invitation: email failed")
			if h.hosted {
				h.db.Delete(&invite)
				c.JSON(http.StatusBadGateway, gin.H{"error": "the invitation email could not be sent, please try again"})
				return
			}
		} else {
			emailed = true
		}
	}
	res := gin.H{"id": invite.ID, "email": email, "role": invite.Role, "expires_at": invite.ExpiresAt, "emailed": emailed}
	if !h.hosted {
		res["token"] = token
	}
	c.JSON(http.StatusCreated, res)
}

// Revoke makes a pending invitation unusable.
func (h *InvitationHandler) Revoke(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	res := h.db.Where("id = ? AND organization_id = ? AND accepted_at IS NULL", id, mustOrgID(c)).Delete(&models.Invitation{})
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to revoke invitation"})
		return
	}
	if res.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "invitation not found"})
		return
	}
	c.JSON(http.StatusNoContent, nil)
}

var (
	errUserLimit      = errors.New("user limit reached")
	errInviteInvalid  = errors.New("this invitation is no longer valid; ask for a new one")
	errAlreadyMember  = errors.New("you are already a member of this organization")
	errWrongPassword  = errors.New("incorrect password for this account")
	errNameIsRequired = errors.New("name is required")
)

func openInvitation(db *gorm.DB, token string) (*models.Invitation, error) {
	var invite models.Invitation
	err := db.Preload("Organization").
		Where("token_hash = ? AND accepted_at IS NULL AND expires_at > ?", hashToken(token), time.Now()).
		First(&invite).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errInviteInvalid
		}
		return nil, err
	}
	return &invite, nil
}

// Lookup tells the holder of a link what it is for. Public, POST so the token
// stays out of URLs.
func (h *InvitationHandler) Lookup(c *gin.Context) {
	var req struct {
		Token string `json:"token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	invite, err := openInvitation(h.db, req.Token)
	if err != nil {
		respondInviteError(c, err)
		return
	}
	var accounts int64
	h.db.Model(&models.User{}).Where("email = ?", invite.Email).Count(&accounts)
	c.JSON(http.StatusOK, gin.H{
		"organization": invite.Organization.Name,
		"email":        invite.Email,
		"role":         invite.Role,
		"has_account":  accounts > 0,
	})
}

// Accept joins the organization. Someone who already has an account proves it
// with their password; everyone else sets one here. Public.
func (h *InvitationHandler) Accept(c *gin.Context) {
	var req struct {
		Token    string `json:"token" binding:"required"`
		Name     string `json:"name"`
		Password string `json:"password" binding:"required,min=8,max=72"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var invite *models.Invitation
	var user models.User
	err := h.db.Transaction(func(tx *gorm.DB) error {
		var err error
		if invite, err = openInvitation(tx.Clauses(clause.Locking{Strength: "UPDATE"}), req.Token); err != nil {
			return err
		}
		// Serializes accepts, so two of them can't both take the last seat.
		var org models.Organization
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&org, invite.OrganizationID).Error; err != nil {
			return err
		}

		switch err := tx.Where("email = ?", invite.Email).First(&user).Error; {
		case err == nil:
			if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)) != nil {
				return errWrongPassword
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
			name := strings.TrimSpace(req.Name)
			if name == "" {
				return errNameIsRequired
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
			if err != nil {
				return err
			}
			user = models.User{Email: invite.Email, Name: name, PasswordHash: string(hash)}
			if err := tx.Create(&user).Error; err != nil {
				return err
			}
		default:
			return err
		}

		var existing, members int64
		if err := tx.Model(&models.OrganizationMember{}).
			Where("organization_id = ? AND user_id = ?", org.ID, user.ID).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return errAlreadyMember
		}
		if err := tx.Model(&models.OrganizationMember{}).Where("organization_id = ?", org.ID).Count(&members).Error; err != nil {
			return err
		}
		if int(members) >= org.UserLimit {
			return errUserLimit
		}
		if err := tx.Create(&models.OrganizationMember{OrganizationID: org.ID, UserID: user.ID, Role: invite.Role}).Error; err != nil {
			return err
		}
		return tx.Model(&models.Invitation{}).Where("id = ?", invite.ID).Update("accepted_at", time.Now()).Error
	})
	if err != nil {
		respondInviteError(c, err)
		return
	}
	h.db.Create(&models.AuditLog{
		OrganizationID: invite.OrganizationID, UserID: user.ID, Action: "INVITATION_ACCEPTED",
		Resource: "invitations", ResourceID: invite.ID.String(), IPAddress: c.ClientIP(),
	})
	c.JSON(http.StatusOK, gin.H{"email": user.Email, "organization_id": invite.OrganizationID})
}

func respondInviteError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errInviteInvalid):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, errAlreadyMember):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, errUserLimit):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": "this organization has reached its user limit"})
	case errors.Is(err, errWrongPassword), errors.Is(err, errNameIsRequired):
		// 400, not 401: clients treat 401 as an expired session.
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		log.Error().Err(err).Msg("invitation: request failed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "something went wrong, please try again"})
	}
}
