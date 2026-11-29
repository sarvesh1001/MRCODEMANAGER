package catalog

import "github.com/google/uuid"

type CreateCategoryRequest struct {
	Name             string     `json:"name"`
	ParentID         *uuid.UUID `json:"parent_id,omitempty"`
	DefaultItemClass *string    `json:"default_item_class,omitempty"`
	DefaultIssueMode *string    `json:"default_issue_mode,omitempty"`
	DisplayOrder     *int       `json:"display_order,omitempty"`
}

type UpdateCategoryRequest struct {
	Name             *string    `json:"name,omitempty"`
	ParentID         *uuid.UUID `json:"parent_id,omitempty"`
	DefaultItemClass *string    `json:"default_item_class,omitempty"`
	DefaultIssueMode *string    `json:"default_issue_mode,omitempty"`
	DisplayOrder     *int       `json:"display_order,omitempty"`
	IsActive         *bool      `json:"is_active,omitempty"`
}

type CreateVendorRequest struct {
	Name    string  `json:"name"`
	Phone   *string `json:"phone,omitempty"`
	GSTIN   *string `json:"gstin,omitempty"`
	Address *string `json:"address,omitempty"`
}

type UpdateVendorRequest struct {
	Name     *string `json:"name,omitempty"`
	Phone    *string `json:"phone,omitempty"`
	GSTIN    *string `json:"gstin,omitempty"`
	Address  *string `json:"address,omitempty"`
	IsActive *bool   `json:"is_active,omitempty"`
}

type CreateCostCenterRequest struct {
	Name         string     `json:"name"`
	Code         *string    `json:"code,omitempty"`
	Type         string     `json:"type"` // department|line|machine|shift|office|maintenance
	ParentID     *uuid.UUID `json:"parent_id,omitempty"`
	DisplayOrder *int       `json:"display_order,omitempty"`
}

type UpdateCostCenterRequest struct {
	Name         *string    `json:"name,omitempty"`
	Code         *string    `json:"code,omitempty"`
	Type         *string    `json:"type,omitempty"`
	ParentID     *uuid.UUID `json:"parent_id,omitempty"`
	DisplayOrder *int       `json:"display_order,omitempty"`
	IsActive     *bool      `json:"is_active,omitempty"`
}

type CreatePersonRequest struct {
	Name         string     `json:"name"`
	EmployeeCode *string    `json:"employee_code,omitempty"`
	CostCenterID *uuid.UUID `json:"cost_center_id,omitempty"`
	UserID       *uuid.UUID `json:"user_id,omitempty"`
}

type UpdatePersonRequest struct {
	Name         *string    `json:"name,omitempty"`
	EmployeeCode *string    `json:"employee_code,omitempty"`
	CostCenterID *uuid.UUID `json:"cost_center_id,omitempty"`
	UserID       *uuid.UUID `json:"user_id,omitempty"`
	ClearUserID  bool       `json:"clear_user_id,omitempty"`
	IsActive     *bool      `json:"is_active,omitempty"`
}

type CreateItemRequest struct {
	Name               string     `json:"name"`
	BaseUOM            string     `json:"base_uom"`
	IssueUOM           string     `json:"issue_uom,omitempty"`
	ConversionFactor   *float64   `json:"conversion_factor,omitempty"`
	QRToken            string     `json:"qr_token,omitempty"`
	SKU                *string    `json:"sku,omitempty"`
	ShortName          *string    `json:"short_name,omitempty"`
	CategoryID         *uuid.UUID `json:"category_id,omitempty"`
	ItemClass          string     `json:"item_class,omitempty"`
	DefaultIssueMode   string     `json:"default_issue_mode,omitempty"`
	ItemType           string     `json:"item_type,omitempty"`
	GramsPerIssueUnit  *float64   `json:"grams_per_issue_unit,omitempty"`
	PiecesPerIssueUnit *int       `json:"pieces_per_issue_unit,omitempty"`
	ReorderPoint       *float64   `json:"reorder_point,omitempty"`
	MinLevel           *float64   `json:"min_level,omitempty"`
	MaxLevel           *float64   `json:"max_level,omitempty"`
	SafetyStock        *float64   `json:"safety_stock,omitempty"`
	LeadTimeDays       *int       `json:"lead_time_days,omitempty"`
	PreferredVendorID  *uuid.UUID `json:"preferred_vendor_id,omitempty"`
	LastPurchaseRate   *float64   `json:"last_purchase_rate,omitempty"`
	ShelfLifeDays      *int       `json:"shelf_life_days,omitempty"`
	DefaultQty         *float64   `json:"default_qty,omitempty"`
	PhotoURL           *string    `json:"photo_url,omitempty"`
	Notes              *string    `json:"notes,omitempty"`
	ApprovalThresholdQty *float64 `json:"approval_threshold_qty,omitempty"`

}

type UpdateItemRequest struct {
	SKU                *string    `json:"sku,omitempty"`
	Name               *string    `json:"name,omitempty"`
	ShortName          *string    `json:"short_name,omitempty"`
	CategoryID         *uuid.UUID `json:"category_id,omitempty"`
	ItemClass          *string    `json:"item_class,omitempty"`
	DefaultIssueMode   *string    `json:"default_issue_mode,omitempty"`
	ItemType           *string    `json:"item_type,omitempty"`
	BaseUOM            *string    `json:"base_uom,omitempty"`
	IssueUOM           *string    `json:"issue_uom,omitempty"`
	ConversionFactor   *float64   `json:"conversion_factor,omitempty"`
	GramsPerIssueUnit  *float64   `json:"grams_per_issue_unit,omitempty"`
	PiecesPerIssueUnit *int       `json:"pieces_per_issue_unit,omitempty"`
	ReorderPoint       *float64   `json:"reorder_point,omitempty"`
	MinLevel           *float64   `json:"min_level,omitempty"`
	MaxLevel           *float64   `json:"max_level,omitempty"`
	SafetyStock        *float64   `json:"safety_stock,omitempty"`
	LeadTimeDays       *int       `json:"lead_time_days,omitempty"`
	PreferredVendorID  *uuid.UUID `json:"preferred_vendor_id,omitempty"`
	LastPurchaseRate   *float64   `json:"last_purchase_rate,omitempty"`
	ShelfLifeDays      *int       `json:"shelf_life_days,omitempty"`
	DefaultQty         *float64   `json:"default_qty,omitempty"`
	PhotoURL           *string    `json:"photo_url,omitempty"`
	Notes              *string    `json:"notes,omitempty"`
	IsActive           *bool      `json:"is_active,omitempty"`
	ApprovalThresholdQty      *float64 `json:"approval_threshold_qty,omitempty"`
ClearApprovalThresholdQty bool     `json:"clear_approval_threshold_qty,omitempty"`

}

type UpsertItemVendorRequest struct {
	LastRate     *float64 `json:"last_rate,omitempty"`
	LeadTimeDays *int     `json:"lead_time_days,omitempty"`
	IsPreferred  bool     `json:"is_preferred"`
}

type ListItemsFilter struct {
	Search     string
	CategoryID *uuid.UUID
	ItemClass  string
	ItemType   string
	ActiveOnly bool
	Limit      int
	Offset     int
}

type ListItemsResponse struct {
	Items       []*Item `json:"items"`
	Total       int64   `json:"total"`
	Limit       int     `json:"limit"`
	Offset      int     `json:"offset"`
	HasNext     bool    `json:"has_next"`
	HasPrevious bool    `json:"has_previous"`
}
