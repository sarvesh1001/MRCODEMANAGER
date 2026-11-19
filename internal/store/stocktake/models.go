package stocktake

import (
	"time"

	"github.com/google/uuid"
)

const (
	StatusOpen      = "open"
	StatusSubmitted = "submitted"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
)

type StockTakeSession struct {
	ID              uuid.UUID        `json:"id"`
	CompanyID       int64            `json:"company_id"`
	GodownID        int64            `json:"godown_id"`
	GodownName      string           `json:"godown_name,omitempty"`
	StartedBy       uuid.UUID        `json:"started_by"`
	StartedByName   string           `json:"started_by_name,omitempty"`
	StartedAt       time.Time        `json:"started_at"`
	SubmittedAt     *time.Time       `json:"submitted_at,omitempty"`
	Status          string           `json:"status"`
	ApprovedBy      *uuid.UUID       `json:"approved_by,omitempty"`
	ApprovedAt      *time.Time       `json:"approved_at,omitempty"`
	RejectedBy      *uuid.UUID       `json:"rejected_by,omitempty"`
	RejectedAt      *time.Time       `json:"rejected_at,omitempty"`
	RejectionReason *string          `json:"rejection_reason,omitempty"`
	Notes           *string          `json:"notes,omitempty"`
	DeviceID        *string          `json:"device_id,omitempty"`
	DeviceTimestamp time.Time        `json:"device_timestamp"`
	ServerTimestamp time.Time        `json:"server_timestamp"`
	UUID            uuid.UUID        `json:"uuid"`
	CreatedAt       time.Time        `json:"created_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
	TotalItems      int              `json:"total_items"`
	VarianceItems   int              `json:"variance_items"`
	Lines           []*StockTakeLine `json:"lines,omitempty"`
}

type StockTakeLine struct {
	ID              uuid.UUID  `json:"id"`
	SessionID       uuid.UUID  `json:"session_id"`
	ItemID          uuid.UUID  `json:"item_id"`
	ItemName        string     `json:"item_name,omitempty"`
	BaseUOM         string     `json:"base_uom,omitempty"`
	ExpectedQty     float64    `json:"expected_qty"`
	CountedQty      float64    `json:"counted_qty"`
	VarianceQty     float64    `json:"variance_qty"`
	ReasonCode      *string    `json:"reason_code,omitempty"`
	PhotoURL        *string    `json:"photo_url,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	AdjustmentTxnID *uuid.UUID `json:"adjustment_txn_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}
