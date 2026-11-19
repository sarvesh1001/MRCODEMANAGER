package store

import (
	"time"

	"github.com/google/uuid"
)

type LocationGrant struct {
	LocationID  int64  `json:"location_id"`
	AccessLevel string `json:"access_level"` // "view" | "manage"
}

type Employee struct {
	UserID            uuid.UUID       `json:"user_id"`
	CompanyID         int64           `json:"company_id"`
	Username          string          `json:"username"`
	FullName          string          `json:"full_name"`
	Phone             string          `json:"phone,omitempty"`
	RoleID            uuid.UUID       `json:"role_id"`
	RoleName          string          `json:"role_name"`
	RoleLevel         int             `json:"role_level"`
	EmployeeCode      *string         `json:"employee_code,omitempty"`
	PrimaryLocationID *int64          `json:"primary_location_id,omitempty"`
	LocationScope     string          `json:"location_access_scope"`
	LocationGrants    []LocationGrant `json:"location_grants,omitempty"`
	IsActive          bool            `json:"is_active"`
	JoinedAt          time.Time       `json:"joined_at"`
	LastLogin         *time.Time      `json:"last_login,omitempty"`
}

type CompanyRole struct {
	RoleID       uuid.UUID `json:"role_id"`
	CompanyID    int64     `json:"company_id"`
	RoleName     string    `json:"role_name"`
	RoleLevel    int       `json:"role_level"`
	IsSystemRole bool      `json:"is_system_role"`
	Description  *string   `json:"description,omitempty"`
	Permissions  []string  `json:"permissions"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type Location struct {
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

type AccessibleLocation struct {
	Location
	AccessLevel string `json:"access_level"` // "view" | "manage"
}
