package ledger

import (
	"time"

	"github.com/google/uuid"
)

type ReceiveRequest struct {
	ClientTxnID     *uuid.UUID `json:"id,omitempty"` // optional client UUID for offline idempotency
	ItemID          uuid.UUID  `json:"item_id"`
	Quantity        float64    `json:"quantity"`
	UOM             string     `json:"uom,omitempty"` // defaults to item's base_uom
	Rate            *float64   `json:"rate,omitempty"`
	VendorID        *uuid.UUID `json:"vendor_id,omitempty"`
	ReferenceNo     *string    `json:"reference_no,omitempty"`
	InvoiceNo       *string    `json:"invoice_no,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	PhotoURL        *string    `json:"photo_url,omitempty"`
	DeviceTimestamp *time.Time `json:"device_timestamp,omitempty"`
}

type IssueRequest struct {
	ClientTxnID     *uuid.UUID `json:"id,omitempty"`
	ItemID          uuid.UUID  `json:"item_id"`
	Quantity        float64    `json:"quantity"`
	UOM             string     `json:"uom,omitempty"`  // accepts base_uom or issue_uom
	IssuedToType    string     `json:"issued_to_type"` // person|line|machine|department|shift|...
	IssuedToID      *uuid.UUID `json:"issued_to_id,omitempty"`
	BatchNo         *string    `json:"batch_no,omitempty"`
	ReferenceNo     *string    `json:"reference_no,omitempty"`
	InvoiceNo       *string    `json:"invoice_no,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	PhotoURL        *string    `json:"photo_url,omitempty"`
	DeviceTimestamp *time.Time `json:"device_timestamp,omitempty"`
	IssuedToName    *string    `json:"issued_to_name,omitempty"`
	CostCenterID    *uuid.UUID `json:"cost_center_id,omitempty"`
}

type ReturnRequest struct {
	ClientTxnID     *uuid.UUID `json:"id,omitempty"`
	ItemID          uuid.UUID  `json:"item_id"`
	Quantity        float64    `json:"quantity"`
	UOM             string     `json:"uom,omitempty"`
	IssuedToType    *string    `json:"issued_to_type,omitempty"`
	IssuedToID      *uuid.UUID `json:"issued_to_id,omitempty"`
	IssuedToName    *string    `json:"issued_to_name,omitempty"`
	ReasonCode      *string    `json:"reason_code,omitempty"`
	BatchNo         *string    `json:"batch_no,omitempty"`
	ReferenceNo     *string    `json:"reference_no,omitempty"`
	InvoiceNo       *string    `json:"invoice_no,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	DeviceTimestamp *time.Time `json:"device_timestamp,omitempty"`
	CostCenterID    *uuid.UUID `json:"cost_center_id,omitempty"`
}

type AdjustRequest struct {
	ClientTxnID     *uuid.UUID `json:"id,omitempty"`
	ItemID          uuid.UUID  `json:"item_id"`
	Direction       string     `json:"direction"` // "in" | "out"
	Quantity        float64    `json:"quantity"`
	UOM             string     `json:"uom,omitempty"`
	ReasonCode      string     `json:"reason_code"` // required by DB constraint
	ReferenceNo     *string    `json:"reference_no,omitempty"`
	InvoiceNo       *string    `json:"invoice_no,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	PhotoURL        *string    `json:"photo_url,omitempty"`
	DeviceTimestamp *time.Time `json:"device_timestamp,omitempty"`
}

type TransferRequest struct {
	ItemID          uuid.UUID  `json:"item_id"`
	ToGodownID      int64      `json:"to_godown_id"`
	Quantity        float64    `json:"quantity"`
	UOM             string     `json:"uom,omitempty"`
	ReferenceNo     *string    `json:"reference_no,omitempty"`
	InvoiceNo       *string    `json:"invoice_no,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	DeviceTimestamp *time.Time `json:"device_timestamp,omitempty"`
}

type UpsertReorderRuleRequest struct {
	ItemID       uuid.UUID `json:"item_id"`
	ReorderPoint float64   `json:"reorder_point"`
	MaxLevel     *float64  `json:"max_level,omitempty"`
	SafetyStock  *float64  `json:"safety_stock,omitempty"`
	LeadTimeDays *int      `json:"lead_time_days,omitempty"`
	AlertEnabled *bool     `json:"alert_enabled,omitempty"`
}

type ListTransactionsFilter struct {
	GodownID          *int64
	ItemID            *uuid.UUID
	FilterActorUserID *uuid.UUID
	FilterIssuedToID  *uuid.UUID
	TxnType           string
	BatchNo           string
	Search            string
	From              *time.Time
	To                *time.Time
	CursorTS          *time.Time
	CursorID          *uuid.UUID
	OwnOnly           bool
	ActorUserID       uuid.UUID
	OwnPersonID       *uuid.UUID
	Limit             int
	Offset            int
}

type StockItemSearchFilter struct {
	GodownID    *int64
	CategoryID  *uuid.UUID
	Search      string
	InStockOnly bool
	Limit       int
}

type ListTransactionsResponse struct {
	Items       []*StockTransaction `json:"items"`
	Total       int64               `json:"total"`
	Limit       int                 `json:"limit"`
	Offset      int                 `json:"offset"`
	HasNext     bool                `json:"has_next"`
	HasPrevious bool                `json:"has_previous"`
	NextCursor  string              `json:"next_cursor,omitempty"`
}