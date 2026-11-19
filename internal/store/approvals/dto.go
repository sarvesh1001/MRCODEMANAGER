package approvals

import "github.com/google/uuid"

type ReviewRequest struct {
	Notes           *string `json:"notes,omitempty"`
	RejectionReason string  `json:"rejection_reason,omitempty"`
}

type ListFilter struct {
	Status       string
	RequestType  string
	AllowedTypes []string
	OwnOnly      bool
	ActorUserID  uuid.UUID
	Limit        int
	Offset       int
}

type ListResponse struct {
	Items       []*ApprovalRequest `json:"items"`
	Total       int64              `json:"total"`
	Limit       int                `json:"limit"`
	Offset      int                `json:"offset"`
	HasNext     bool               `json:"has_next"`
	HasPrevious bool               `json:"has_previous"`
}

type UpdateSettingsRequest struct {
	Timezone                *string  `json:"timezone,omitempty"`
	FYStartMonth            *int16   `json:"fy_start_month,omitempty"`
	ApprovalThresholdAmount *float64 `json:"approval_threshold_amount,omitempty"`
	ApprovalThresholdQty    *float64 `json:"approval_threshold_qty,omitempty"`
	ClearThresholdAmount    bool     `json:"clear_threshold_amount,omitempty"`
	ClearThresholdQty       bool     `json:"clear_threshold_qty,omitempty"`
}
