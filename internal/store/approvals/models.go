package approvals

import (
	"time"

	"github.com/google/uuid"
)

const (
	ReqLargeIssue = "large_issue"
	ReqAdjustment = "adjustment"
	ReqStockTake  = "stock_take"

	RefStockTransaction = "stock_transaction"
	RefStockTakeSession = "stock_take_session"

	StatusPending   = "pending"
	StatusApproved  = "approved"
	StatusRejected  = "rejected"
	StatusCancelled = "cancelled"
)

type ApprovalRequest struct {
	ID              uuid.UUID  `json:"id"`
	CompanyID       int64      `json:"company_id"`
	RequestType     string     `json:"request_type"`
	ReferenceType   string     `json:"reference_type"`
	ReferenceID     uuid.UUID  `json:"reference_id"`
	RequestedBy     uuid.UUID  `json:"requested_by"`
	RequestedByName string     `json:"requested_by_name,omitempty"`
	RequestedAt     time.Time  `json:"requested_at"`
	Status          string     `json:"status"`
	ReviewedBy      *uuid.UUID `json:"reviewed_by,omitempty"`
	ReviewedByName  *string    `json:"reviewed_by_name,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	RejectionReason *string    `json:"rejection_reason,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	UpdatedAt       time.Time  `json:"updated_at"`

	// Enriched metadata from referenced transaction or stock take session
	GodownID   *int64   `json:"godown_id,omitempty"`
	GodownName *string  `json:"godown_name,omitempty"`
	ItemName   *string  `json:"item_name,omitempty"`
	Quantity   *float64 `json:"quantity,omitempty"`
	Value      *float64 `json:"value,omitempty"`
}

type CompanySettings struct {
	CompanyID               int64     `json:"company_id"`
	Timezone                string    `json:"timezone"`
	Currency                string    `json:"currency"`
	Locale                  string    `json:"locale"`
	FYStartMonth            int16     `json:"fy_start_month"`
	ApprovalThresholdAmount *float64  `json:"approval_threshold_amount,omitempty"`
	ApprovalThresholdQty    *float64  `json:"approval_threshold_qty,omitempty"`
	UpdatedAt               time.Time `json:"updated_at"`
}
