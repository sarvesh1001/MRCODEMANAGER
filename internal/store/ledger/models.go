package ledger

import (
	"time"

	"github.com/google/uuid"
)

const (
	TxnOpening     = "opening"
	TxnReceipt     = "receipt"
	TxnIssue       = "issue"
	TxnReturn      = "return"
	TxnAdjustment  = "adjustment"
	TxnTransferOut = "transfer_out"
	TxnTransferIn  = "transfer_in"

	DirIn  = "in"
	DirOut = "out"
)

type StockTransaction struct {
	ID              uuid.UUID  `json:"id"`
	CompanyID       int64      `json:"company_id"`
	GodownID        int64      `json:"godown_id"`
	GodownName      string     `json:"godown_name,omitempty"`
	ItemID          uuid.UUID  `json:"item_id"`
	ItemName        string     `json:"item_name,omitempty"`
	TxnType         string     `json:"txn_type"`
	Direction       string     `json:"direction"`
	Quantity        float64    `json:"quantity"`
	UOM             string     `json:"uom"`
	Rate            *float64   `json:"rate,omitempty"`
	Value           *float64   `json:"value,omitempty"`
	IssuedToType    *string    `json:"issued_to_type,omitempty"`
	IssuedToID      *uuid.UUID `json:"issued_to_id,omitempty"`
	IssuedToName    *string    `json:"issued_to_name,omitempty"`
	CostCenterID    *uuid.UUID `json:"cost_center_id,omitempty"`
	CostCenterName  *string    `json:"cost_center_name,omitempty"`
	ReasonCode      *string    `json:"reason_code,omitempty"`
	BatchNo         *string    `json:"batch_no,omitempty"`
	ReferenceNo     *string    `json:"reference_no,omitempty"`
	PhotoURL        *string    `json:"photo_url,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	DeviceTimestamp time.Time  `json:"device_timestamp"`
	ServerTimestamp time.Time  `json:"server_timestamp"`
	UserID          uuid.UUID  `json:"user_id"`
	DeviceID        *string    `json:"device_id,omitempty"`
	ReversalOf      *uuid.UUID `json:"reversal_of,omitempty"`
	SyncStatus      string     `json:"sync_status"`
	CreatedAt       time.Time  `json:"created_at"`
}

type StockBalance struct {
	CompanyID    int64      `json:"company_id"`
	GodownID     int64      `json:"godown_id"`
	GodownName   string     `json:"godown_name"`
	BranchCode   *string    `json:"branch_code,omitempty"`
	GodownCode   *string    `json:"godown_code,omitempty"`
	ItemID       uuid.UUID  `json:"item_id"`
	ItemName     string     `json:"item_name"`
	BaseUOM      string     `json:"base_uom"`
	QRToken      string     `json:"qr_token"`
	QtyOnHand    float64    `json:"qty_on_hand"`
	ValueOnHand  float64    `json:"value_on_hand"`
	ReorderPoint float64    `json:"reorder_point"`
	MovingAvg    *float64   `json:"moving_avg_rate,omitempty"`
	IsLowStock   bool       `json:"is_low_stock"`
	LastTxnID    *uuid.UUID `json:"last_txn_id,omitempty"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type LowStockItem struct {
	GodownID            int64      `json:"godown_id"`
	GodownName          string     `json:"godown_name"`
	BranchCode          *string    `json:"branch_code,omitempty"`
	GodownCode          *string    `json:"godown_code,omitempty"`
	ItemID              uuid.UUID  `json:"item_id"`
	ItemName            string     `json:"item_name"`
	BaseUOM             string     `json:"base_uom"`
	QtyOnHand           float64    `json:"qty_on_hand"`
	ReorderPoint        float64    `json:"reorder_point"`
	Deficit             float64    `json:"deficit"`
	PreferredVendorID   *uuid.UUID `json:"preferred_vendor_id,omitempty"`
	PreferredVendorName *string    `json:"preferred_vendor_name,omitempty"`
	LastPurchaseRate    *float64   `json:"last_purchase_rate,omitempty"`
}

type TransferResult struct {
	Out *StockTransaction `json:"transfer_out"`
	In  *StockTransaction `json:"transfer_in"`
}
type ReorderRule struct {
	ID            uuid.UUID  `json:"id"`
	CompanyID     int64      `json:"company_id"`
	ItemID        uuid.UUID  `json:"item_id"`
	ItemName      string     `json:"item_name,omitempty"`
	GodownID      int64      `json:"godown_id"`
	GodownName    string     `json:"godown_name,omitempty"`
	ReorderPoint  float64    `json:"reorder_point"`
	MaxLevel      *float64   `json:"max_level,omitempty"`
	SafetyStock   *float64   `json:"safety_stock,omitempty"`
	LeadTimeDays  *int       `json:"lead_time_days,omitempty"`
	AlertEnabled  bool       `json:"alert_enabled"`
	LastAlertedAt *time.Time `json:"last_alerted_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}
