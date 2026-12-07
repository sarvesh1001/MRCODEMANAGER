package companies

import (
	"time"

	"github.com/google/uuid"
)

type Company struct {
	ID           int64      `json:"id"`
	CompanyUUID  uuid.UUID  `json:"company_uuid"`
	Name         string     `json:"name"`
	Slug         string     `json:"slug"`
	GSTIN        *string    `json:"gstin,omitempty"`
	Status       string     `json:"status"`
	Plan         string     `json:"plan"`
	TrialEndsAt  *time.Time `json:"trial_ends_at,omitempty"`
	ContactName  *string    `json:"contact_name,omitempty"`
	ContactPhone *string    `json:"contact_phone,omitempty"`
	ContactEmail *string    `json:"contact_email,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	CreatedBy    *string    `json:"-"`

	// NEW — set from companies cache, populated by subscription state changes
	SubscriptionStatus string     `json:"subscription_status,omitempty"`
	CurrentPeriodEnd   *time.Time `json:"current_period_end,omitempty"`

	// Aggregates
	LocationCount int `json:"location_count"`
	RoleCount     int `json:"role_count"`
	UserCount     int `json:"user_count"`

	OwnerUserReused bool `json:"owner_user_reused,omitempty"`
}

type CompanyLocation struct {
	ID         int64     `json:"id"`
	CompanyID  int64     `json:"company_id"`
	Name       string    `json:"name"`
	BranchCode *string   `json:"branch_code,omitempty"`
	Code       *string   `json:"code,omitempty"`
	Type       string    `json:"type"`
	Address    *string   `json:"address,omitempty"`
	City       *string   `json:"city,omitempty"`
	State      *string   `json:"state,omitempty"`
	Pincode    *string   `json:"pincode,omitempty"`
	IsDefault  bool      `json:"is_default"`
	Active     bool      `json:"active"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type CompanyUserRow struct {
	UserID               uuid.UUID
	Username             string
	FullName             string
	FullNameEncrypted    []byte
	FullNameEncryptedDEK *string
	FullNameKeyID        *uuid.UUID
	PhoneEncrypted       []byte
	PhoneEncryptedDEK    *string
	PhoneKeyID           *uuid.UUID
	RoleName             string
	IsActive             bool
	LastLogin            *time.Time
	JoinedAt             time.Time
}
