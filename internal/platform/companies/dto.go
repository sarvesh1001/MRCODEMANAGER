package companies

import (
	"time"

	"github.com/bhavikachhabra/mr-store-manager/internal/billing"
	"github.com/google/uuid"
)

// ─── Create ──────────────────────────────────────────────────

type CreateRequest struct {
	Name         string  `json:"name"`
	Slug         string  `json:"slug"`
	GSTIN        *string `json:"gstin,omitempty"`
	Plan         string  `json:"plan,omitempty"`
	TrialDays    int     `json:"trial_days,omitempty"`
	ContactName  *string `json:"contact_name,omitempty"`
	ContactPhone *string `json:"contact_phone,omitempty"`
	ContactEmail *string `json:"contact_email,omitempty"`

	Owner           CreateOwnerRequest     `json:"owner"`
	DefaultLocation *CreateLocationRequest `json:"default_location,omitempty"`
}

type CreateOwnerRequest struct {
	Username string `json:"username,omitempty"`
	FullName string `json:"full_name"`
	Phone    string `json:"phone"`
	Password string `json:"password,omitempty"`
}

type CreateLocationRequest struct {
	Name       string  `json:"name"`
	BranchCode *string `json:"branch_code,omitempty"`
	Code       *string `json:"code,omitempty"`
	Type       string  `json:"type"`
	Address    *string `json:"address,omitempty"`
	City       *string `json:"city,omitempty"`
	State      *string `json:"state,omitempty"`
	Pincode    *string `json:"pincode,omitempty"`
	IsDefault  bool    `json:"is_default"`
}

// ─── Update ──────────────────────────────────────────────────

type UpdateRequest struct {
	Name         *string    `json:"name,omitempty"`
	GSTIN        *string    `json:"gstin,omitempty"`
	Plan         *string    `json:"plan,omitempty"`
	TrialEndsAt  *time.Time `json:"trial_ends_at,omitempty"`
	ContactName  *string    `json:"contact_name,omitempty"`
	ContactPhone *string    `json:"contact_phone,omitempty"`
	ContactEmail *string    `json:"contact_email,omitempty"`
}

// ─── Status transition ───────────────────────────────────────

type TransitionStatusRequest struct {
	To     string  `json:"to"`
	Reason *string `json:"reason,omitempty"`
}

// ─── Response ────────────────────────────────────────────────

type Response struct {
	ID                 int64      `json:"id"`
	CompanyUUID        uuid.UUID  `json:"company_uuid"`
	Name               string     `json:"name"`
	Slug               string     `json:"slug"`
	GSTIN              *string    `json:"gstin,omitempty"`
	Status             string     `json:"status"`
	Plan               string     `json:"plan"`
	TrialEndsAt        *time.Time `json:"trial_ends_at,omitempty"`
	ContactName        *string    `json:"contact_name,omitempty"`
	ContactPhone       *string    `json:"contact_phone,omitempty"`
	ContactEmail       *string    `json:"contact_email,omitempty"`
	LocationCount      int        `json:"location_count"`
	RoleCount          int        `json:"role_count"`
	UserCount          int        `json:"user_count"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	SubscriptionStatus string     `json:"subscription_status,omitempty"`
	CurrentPeriodEnd   *time.Time `json:"current_period_end,omitempty"`
	// Response-only. Present only on Create responses (and idempotency replays).
	OwnerUserReused bool `json:"owner_user_reused,omitempty"`
}

type LocationResponse struct {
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

type ListFilter struct {
	Status *string
	Plan   *string
	Search string
	Limit  int
	Offset int
}

type ListResponse struct {
	Items       []Response `json:"items"`
	Total       int64      `json:"total"`
	Limit       int        `json:"limit"`
	Offset      int        `json:"offset"`
	HasNext     bool       `json:"has_next"`
	HasPrevious bool       `json:"has_previous"`
}

// ─── Mappers ─────────────────────────────────────────────────

func ToResponse(c *Company) Response {
	return Response{
		ID:                 c.ID,
		CompanyUUID:        c.CompanyUUID,
		Name:               c.Name,
		Slug:               c.Slug,
		GSTIN:              c.GSTIN,
		Status:             c.Status,
		Plan:               c.Plan,
		TrialEndsAt:        c.TrialEndsAt,
		ContactName:        c.ContactName,
		ContactPhone:       c.ContactPhone,
		ContactEmail:       c.ContactEmail,
		LocationCount:      c.LocationCount,
		RoleCount:          c.RoleCount,
		UserCount:          c.UserCount,
		CreatedAt:          c.CreatedAt,
		UpdatedAt:          c.UpdatedAt,
		OwnerUserReused:    c.OwnerUserReused,
		SubscriptionStatus: c.SubscriptionStatus,
		CurrentPeriodEnd:   c.CurrentPeriodEnd,
	}
}

func ToLocationResponse(l *CompanyLocation) LocationResponse {
	return LocationResponse{
		ID:         l.ID,
		CompanyID:  l.CompanyID,
		Name:       l.Name,
		BranchCode: l.BranchCode,
		Code:       l.Code,
		Type:       l.Type,
		Address:    l.Address,
		City:       l.City,
		State:      l.State,
		Pincode:    l.Pincode,
		IsDefault:  l.IsDefault,
		Active:     l.Active,
		CreatedAt:  l.CreatedAt,
		UpdatedAt:  l.UpdatedAt,
	}
}

// LimitsResponse is what GET /companies/{uuid}/limits returns.
type LimitsResponse struct {
	Plan                string           `json:"plan"`
	PlanName            string           `json:"plan_name"`
	MaxUsers            int              `json:"max_users"` // -1 = unlimited
	MaxLocations        int              `json:"max_locations"`
	MaxItems            int              `json:"max_items"`
	Usage               UsageResponse    `json:"usage"`
	Features            billing.Features `json:"features"`
	IsUsersOverride     bool             `json:"is_users_override"`
	IsLocationsOverride bool             `json:"is_locations_override"`
	IsItemsOverride     bool             `json:"is_items_override"`
}

type UsageResponse struct {
	Users     int64 `json:"users"`
	Locations int64 `json:"locations"`
	Items     int64 `json:"items"`
}

type ResetOwnerPasswordRequest struct {
	NewPassword        string `json:"new_password"`
	MustChangePassword *bool  `json:"must_change_password,omitempty"`
}

type UpdateLimitsRequest struct {
	MaxUsersOverride       *int   `json:"max_users_override,omitempty"`
	MaxLocationsOverride   *int   `json:"max_locations_override,omitempty"`
	MaxItemsOverride       *int   `json:"max_items_override,omitempty"`
	ClearUsersOverride     bool   `json:"clear_users_override,omitempty"`
	ClearLocationsOverride bool   `json:"clear_locations_override,omitempty"`
	ClearItemsOverride     bool   `json:"clear_items_override,omitempty"`
	Reason                 string `json:"reason,omitempty"`
}

// ─── Company Users ───────────────────────────────────────────

type CompanyUserResponse struct {
	UserID    uuid.UUID  `json:"user_id"`
	Username  string     `json:"username"`
	FullName  string     `json:"full_name"`
	Phone     string     `json:"phone"`
	RoleName  string     `json:"role_name"`
	IsActive  bool       `json:"is_active"`
	LastLogin *time.Time `json:"last_login,omitempty"`
	JoinedAt  time.Time  `json:"joined_at"`
}

type UpdateCompanyUserRequest struct {
	Username *string `json:"username,omitempty"`
	FullName *string `json:"full_name,omitempty"`
	Phone    *string `json:"phone,omitempty"`
}
