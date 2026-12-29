package models

import (
	"time"

	"github.com/google/uuid"
)

// --- Organization ---

type Organization struct {
	Base
	Name      string               `gorm:"not null" json:"name"`
	Slug      string               `gorm:"uniqueIndex;not null" json:"slug"`
	UserLimit int                  `gorm:"not null;default:10" json:"user_limit"`
	Users     []OrganizationMember `gorm:"foreignKey:OrganizationID" json:"-"`
}

// --- OrganizationMember ---

type MemberRole string

const (
	RoleOwner    MemberRole = "OWNER"
	RoleAdmin    MemberRole = "ADMIN"
	RoleOperator MemberRole = "OPERATOR"
	RoleViewer   MemberRole = "VIEWER"
)

// Valid reports whether r is one of the known roles.
func (r MemberRole) Valid() bool {
	switch r {
	case RoleOwner, RoleAdmin, RoleOperator, RoleViewer:
		return true
	}
	return false
}

type OrganizationMember struct {
	Base
	OrganizationID uuid.UUID    `gorm:"type:uuid;not null;index" json:"organization_id"`
	UserID         uuid.UUID    `gorm:"type:uuid;not null;index" json:"user_id"`
	Role           MemberRole   `gorm:"not null;default:'VIEWER'" json:"role"`
	Organization   Organization `gorm:"foreignKey:OrganizationID" json:"-"`
	User           User         `gorm:"foreignKey:UserID" json:"user,omitempty"`
}

// --- Invitation ---

// Invitation is a pending seat in an organization. Only the hash of its
// one-time token is stored.
type Invitation struct {
	Base
	OrganizationID uuid.UUID    `gorm:"type:uuid;not null;index" json:"organization_id"`
	Email          string       `gorm:"not null" json:"email"`
	Role           MemberRole   `gorm:"not null" json:"role"`
	TokenHash      string       `gorm:"uniqueIndex;not null" json:"-"`
	ExpiresAt      time.Time    `gorm:"not null" json:"expires_at"`
	AcceptedAt     *time.Time   `json:"-"`
	InvitedBy      *uuid.UUID   `gorm:"type:uuid" json:"-"`
	Organization   Organization `gorm:"foreignKey:OrganizationID" json:"-"`
}

// --- AuditLog ---

type AuditLog struct {
	Base
	OrganizationID uuid.UUID `gorm:"type:uuid;not null;index" json:"organization_id"`
	UserID         uuid.UUID `gorm:"type:uuid;not null;index" json:"user_id"`
	Action         string    `gorm:"not null" json:"action"`
	Resource       string    `json:"resource"`
	ResourceID     string    `json:"resource_id"`
	IPAddress      string    `json:"ip_address"`
}
