package notifications

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	TypeReorder         = "reorder"
	TypeStockOutRisk    = "stock_out_risk"
	TypeApprovalRequest = "approval_request"
	TypeApprovalResult  = "approval_result"
	TypeWeeklySummary   = "weekly_summary"
	TypeVarianceAlert   = "variance_alert"
	TypeExpiryAlert     = "expiry_alert"
	TypeSyncFailure     = "sync_failure"
	TypeItemIssued      = "item_issued"
	TypeBulkSetupResult = "bulk_setup_result"
	ChannelPush     = "push"
	ChannelInApp    = "in_app"
	ChannelWhatsApp = "whatsapp"
	ChannelSMS      = "sms"

	DeliveryPending = "pending"
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
)

type Notification struct {
	ID              uuid.UUID       `json:"id"`
	CompanyID       int64           `json:"company_id"`
	RecipientUserID *uuid.UUID      `json:"recipient_user_id,omitempty"`
	Type            string          `json:"type"`
	Title           string          `json:"title"`
	Body            string          `json:"body"`
	Payload         json.RawMessage `json:"payload"`
	IsRead          bool            `json:"is_read"`
	ReadAt          *time.Time      `json:"read_at,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
}
