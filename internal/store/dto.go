package store

import "github.com/google/uuid"

type CreateEmployeeRequest struct {
	Username          string          `json:"username,omitempty"`
	FullName          string          `json:"full_name"`
	Phone             string          `json:"phone"`
	Password          string          `json:"password,omitempty"`
	RoleID            uuid.UUID       `json:"role_id"`
	EmployeeCode      *string         `json:"employee_code,omitempty"`
	PrimaryLocationID *int64          `json:"primary_location_id,omitempty"`
	LocationScope     string          `json:"location_access_scope"` // "all" | "primary" | "selected"
	LocationGrants    []LocationGrant `json:"location_grants,omitempty"`
}

type UpdateEmployeeRequest struct {
	Username          *string         `json:"username,omitempty"`
	FullName          *string         `json:"full_name,omitempty"`
	Phone             *string         `json:"phone,omitempty"`
	RoleID            *uuid.UUID      `json:"role_id,omitempty"`
	EmployeeCode      *string         `json:"employee_code,omitempty"`
	IsActive          *bool           `json:"is_active,omitempty"`
	PrimaryLocationID *int64          `json:"primary_location_id,omitempty"`
	LocationScope     *string         `json:"location_access_scope,omitempty"`
	LocationGrants    []LocationGrant `json:"location_grants,omitempty"`
}
type ResetEmployeePasswordRequest struct {
	NewPassword        string `json:"new_password"`
	MustChangePassword *bool  `json:"must_change_password,omitempty"`
}

type CreateRoleRequest struct {
	RoleName    string   `json:"role_name"`
	RoleLevel   int      `json:"role_level"`
	Description *string  `json:"description,omitempty"`
	Permissions []string `json:"permissions"`
}

type UpdateRolePermissionsRequest struct {
	Permissions []string `json:"permissions"`
}

type CreateLocationRequest struct {
	Name       string  `json:"name"`
	BranchCode string  `json:"branch_code"`
	Code       string  `json:"code"`
	Type       string  `json:"type"`
	Address    *string `json:"address,omitempty"`
	City       *string `json:"city,omitempty"`
	State      *string `json:"state,omitempty"`
	Pincode    *string `json:"pincode,omitempty"`
}
type UpdateLocationRequest struct {
	Name       *string `json:"name,omitempty"`
	BranchCode *string `json:"branch_code,omitempty"`
	Code       *string `json:"code,omitempty"`
	Type       *string `json:"type,omitempty"`
	Address    *string `json:"address,omitempty"`
	City       *string `json:"city,omitempty"`
	State      *string `json:"state,omitempty"`
	Pincode    *string `json:"pincode,omitempty"`
	Active     *bool   `json:"active,omitempty"`
}