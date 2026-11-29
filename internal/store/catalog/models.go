package catalog

import (
	"time"

	"github.com/google/uuid"
)

type Category struct {
	ID               uuid.UUID  `json:"id"`
	CompanyID        int64      `json:"company_id"`
	Name             string     `json:"name"`
	ParentID         *uuid.UUID `json:"parent_id,omitempty"`
	DefaultItemClass *string    `json:"default_item_class,omitempty"`
	DefaultIssueMode *string    `json:"default_issue_mode,omitempty"`
	DisplayOrder     int        `json:"display_order"`
	IsActive         bool       `json:"is_active"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type Vendor struct {
	ID        uuid.UUID `json:"id"`
	CompanyID int64     `json:"company_id"`
	Name      string    `json:"name"`
	Phone     *string   `json:"phone,omitempty"`
	GSTIN     *string   `json:"gstin,omitempty"`
	Address   *string   `json:"address,omitempty"`
	IsActive  bool      `json:"is_active"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type CostCenter struct {
	ID           uuid.UUID  `json:"id"`
	CompanyID    int64      `json:"company_id"`
	Name         string     `json:"name"`
	Code         *string    `json:"code,omitempty"`
	Type         string     `json:"type"`
	ParentID     *uuid.UUID `json:"parent_id,omitempty"`
	DisplayOrder int        `json:"display_order"`
	IsActive     bool       `json:"is_active"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type Person struct {
	ID             uuid.UUID  `json:"id"`
	CompanyID      int64      `json:"company_id"`
	Name           string     `json:"name"`
	EmployeeCode   *string    `json:"employee_code,omitempty"`
	CostCenterID   *uuid.UUID `json:"cost_center_id,omitempty"`
	CostCenterName *string    `json:"cost_center_name,omitempty"`
	UserID         *uuid.UUID `json:"user_id,omitempty"`
	Username       *string    `json:"username,omitempty"`
	IsActive       bool       `json:"is_active"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type Item struct {
	ID                  uuid.UUID  `json:"id"`
	CompanyID           int64      `json:"company_id"`
	QRToken             string     `json:"qr_token"`
	SKU                 *string    `json:"sku,omitempty"`
	Name                string     `json:"name"`
	ShortName           *string    `json:"short_name,omitempty"`
	CategoryID          *uuid.UUID `json:"category_id,omitempty"`
	CategoryName        *string    `json:"category_name,omitempty"`
	ItemClass           string     `json:"item_class"`
	DefaultIssueMode    string     `json:"default_issue_mode"`
	ItemType            string     `json:"item_type"`
	BaseUOM             string     `json:"base_uom"`
	IssueUOM            string     `json:"issue_uom"`
	ConversionFactor    float64    `json:"conversion_factor"`
	GramsPerIssueUnit   *float64   `json:"grams_per_issue_unit,omitempty"`
	PiecesPerIssueUnit  *int       `json:"pieces_per_issue_unit,omitempty"`
	ReorderPoint        float64    `json:"reorder_point"`
	MinLevel            *float64   `json:"min_level,omitempty"`
	MaxLevel            *float64   `json:"max_level,omitempty"`
	SafetyStock         *float64   `json:"safety_stock,omitempty"`
	LeadTimeDays        *int       `json:"lead_time_days,omitempty"`
	PreferredVendorID   *uuid.UUID `json:"preferred_vendor_id,omitempty"`
	PreferredVendorName *string    `json:"preferred_vendor_name,omitempty"`
	LastPurchaseRate    *float64   `json:"last_purchase_rate,omitempty"`
	MovingAvgRate       *float64   `json:"moving_avg_rate,omitempty"`
	ShelfLifeDays       *int       `json:"shelf_life_days,omitempty"`
	DefaultQty          *float64   `json:"default_qty,omitempty"`
	PhotoURL            *string    `json:"photo_url,omitempty"`
	Notes               *string    `json:"notes,omitempty"`
	IsActive            bool       `json:"is_active"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	ApprovalThresholdQty *float64 `json:"approval_threshold_qty,omitempty"`

}

type ItemVendor struct {
	ItemID         uuid.UUID  `json:"item_id"`
	ItemName       string     `json:"item_name,omitempty"`
	BaseUOM        string     `json:"base_uom,omitempty"`
	VendorID       uuid.UUID  `json:"vendor_id"`
	VendorName     string     `json:"vendor_name,omitempty"`
	LastRate       *float64   `json:"last_rate,omitempty"`
	LastPurchaseAt *time.Time `json:"last_purchase_at,omitempty"`
	LeadTimeDays   *int       `json:"lead_time_days,omitempty"`
	IsPreferred    bool       `json:"is_preferred"`
}