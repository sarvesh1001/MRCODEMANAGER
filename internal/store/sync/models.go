package sync

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	OpStockOpening     = "stock.opening"
	OpStockReceive     = "stock.receive"
	OpStockIssue       = "stock.issue"
	OpStockReturn      = "stock.return"
	OpStockAdjust      = "stock.adjust"
	OpStockTransfer    = "stock.transfer"
	OpProductionOutput = "production.output"
	OpStockTakeSync    = "stock_take.sync"

	BatchQueued     = "queued"
	BatchProcessing = "processing"
	BatchCompleted  = "completed"
	BatchPartial    = "partial"
	BatchFailed     = "failed"

	ItemPending   = "pending"
	ItemSynced    = "synced"
	ItemDuplicate = "duplicate"
	ItemRejected  = "rejected"
)

type SyncBatch struct {
	ID             uuid.UUID        `json:"id"`
	CompanyID      int64            `json:"company_id"`
	GodownID       int64            `json:"godown_id"`
	UserID         uuid.UUID        `json:"user_id"`
	DeviceID       *string          `json:"device_id,omitempty"`
	ClientBatchID  uuid.UUID        `json:"client_batch_id"`
	Status         string           `json:"status"`
	TotalItems     int              `json:"total_items"`
	SyncedCount    int              `json:"synced_count"`
	DuplicateCount int              `json:"duplicate_count"`
	RejectedCount  int              `json:"rejected_count"`
	StartedAt      *time.Time       `json:"started_at,omitempty"`
	CompletedAt    *time.Time       `json:"completed_at,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
	UpdatedAt      time.Time        `json:"updated_at"`
	Items          []*SyncBatchItem `json:"items,omitempty"`
}

type SyncBatchItem struct {
	ID              uuid.UUID       `json:"id"`
	BatchID         uuid.UUID       `json:"batch_id"`
	CompanyID       int64           `json:"company_id"`
	Seq             int             `json:"seq"`
	OpType          string          `json:"op_type"`
	ClientTxnID     uuid.UUID       `json:"client_txn_id"`
	DeviceTimestamp time.Time       `json:"device_timestamp"`
	Payload         json.RawMessage `json:"payload,omitempty"`
	Status          string          `json:"status"`
	ResultID        *uuid.UUID      `json:"result_id,omitempty"`
	ErrorCode       *string         `json:"error_code,omitempty"`
	ErrorMessage    *string         `json:"error_message,omitempty"`
	ProcessedAt     *time.Time      `json:"processed_at,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
}

// ── Offline Bootstrap / Delta Snapshot Models ────────────────────────────────

type SnapshotActor struct {
	UserID            uuid.UUID `json:"user_id"`
	Username          string    `json:"username"`
	RoleName          string    `json:"role_name"`
	CompanyUUID       uuid.UUID `json:"company_uuid"`
	PrimaryLocationID int64     `json:"primary_location_id"`
	LocationScope     string    `json:"location_scope"`
	Permissions       []string  `json:"permissions"`
}

type SnapshotSettings struct {
	Timezone                string   `json:"timezone"`
	Currency                string   `json:"currency"`
	Locale                  string   `json:"locale"`
	FYStartMonth            int16    `json:"fy_start_month"`
	ApprovalThresholdAmount *float64 `json:"approval_threshold_amount,omitempty"`
	ApprovalThresholdQty    *float64 `json:"approval_threshold_qty,omitempty"`
}

type SnapshotLocation struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	BranchCode  *string `json:"branch_code,omitempty"`
	Code        *string `json:"code,omitempty"`
	Type        string  `json:"type"`
	IsDefault   bool    `json:"is_default"`
	AccessLevel string  `json:"access_level"`
}

type SnapshotCategory struct {
	ID               uuid.UUID  `json:"id"`
	Name             string     `json:"name"`
	ParentID         *uuid.UUID `json:"parent_id,omitempty"`
	DefaultItemClass *string    `json:"default_item_class,omitempty"`
	DefaultIssueMode *string    `json:"default_issue_mode,omitempty"`
	DisplayOrder     int        `json:"display_order"`
	IsActive         bool       `json:"is_active"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type SnapshotVendor struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Phone     *string   `json:"phone,omitempty"`
	IsActive  bool      `json:"is_active"`
	UpdatedAt time.Time `json:"updated_at"`
}

type SnapshotCostCenter struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	Code         *string    `json:"code,omitempty"`
	Type         string     `json:"type"`
	ParentID     *uuid.UUID `json:"parent_id,omitempty"`
	DisplayOrder int        `json:"display_order"`
	IsActive     bool       `json:"is_active"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type SnapshotPerson struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	EmployeeCode *string    `json:"employee_code,omitempty"`
	CostCenterID *uuid.UUID `json:"cost_center_id,omitempty"`
	UserID       *uuid.UUID `json:"user_id,omitempty"`
	IsActive     bool       `json:"is_active"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type SnapshotItem struct {
	ID                   uuid.UUID  `json:"id"`
	QRToken              string     `json:"qr_token"`
	SKU                  *string    `json:"sku,omitempty"`
	Name                 string     `json:"name"`
	ShortName            *string    `json:"short_name,omitempty"`
	CategoryID           *uuid.UUID `json:"category_id,omitempty"`
	ItemClass            string     `json:"item_class"`
	DefaultIssueMode     string     `json:"default_issue_mode"`
	ItemType             string     `json:"item_type"`
	BaseUOM              string     `json:"base_uom"`
	IssueUOM             string     `json:"issue_uom"`
	ConversionFactor     float64    `json:"conversion_factor"`
	ReorderPoint         float64    `json:"reorder_point"`
	ApprovalThresholdQty *float64   `json:"approval_threshold_qty,omitempty"`
	PreferredVendorID    *uuid.UUID `json:"preferred_vendor_id,omitempty"`
	LastPurchaseRate     *float64   `json:"last_purchase_rate,omitempty"`
	MovingAvgRate        *float64   `json:"moving_avg_rate,omitempty"`
	DefaultQty           *float64   `json:"default_qty,omitempty"`
	PhotoURL             *string    `json:"photo_url,omitempty"`
	IsActive             bool       `json:"is_active"`
	UpdatedAt            time.Time  `json:"updated_at"`
}
type SnapshotReorderRule struct {
	ID           uuid.UUID `json:"id"`
	ItemID       uuid.UUID `json:"item_id"`
	GodownID     int64     `json:"godown_id"`
	ReorderPoint float64   `json:"reorder_point"`
	MaxLevel     *float64  `json:"max_level,omitempty"`
	SafetyStock  *float64  `json:"safety_stock,omitempty"`
	LeadTimeDays *int      `json:"lead_time_days,omitempty"`
	AlertEnabled bool      `json:"alert_enabled"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type SnapshotBalance struct {
	GodownID     int64     `json:"godown_id"`
	ItemID       uuid.UUID `json:"item_id"`
	QtyOnHand    float64   `json:"qty_on_hand"`
	ValueOnHand  float64   `json:"value_on_hand"`
	ReorderPoint float64   `json:"reorder_point"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type SnapshotResponse struct {
	ServerTime   time.Time             `json:"server_time"`
	IsDelta      bool                  `json:"is_delta"`
	Actor        SnapshotActor         `json:"actor"`
	Settings     SnapshotSettings      `json:"settings"`
	Locations    []SnapshotLocation    `json:"locations"`
	Categories   []SnapshotCategory    `json:"categories"`
	Vendors      []SnapshotVendor      `json:"vendors"`
	CostCenters  []SnapshotCostCenter  `json:"cost_centers"`
	Persons      []SnapshotPerson      `json:"persons"`
	Items        []SnapshotItem        `json:"items"`
	ReorderRules []SnapshotReorderRule `json:"reorder_rules"`
	Balances     []SnapshotBalance     `json:"balances"`
}
