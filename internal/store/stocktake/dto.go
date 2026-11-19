package stocktake

import (
	"time"

	"github.com/google/uuid"
)

type StartSessionRequest struct {
	ClientUUID      *uuid.UUID `json:"uuid,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	PreloadItems    bool       `json:"preload_items,omitempty"`
	DeviceTimestamp *time.Time `json:"device_timestamp,omitempty"`
}

type LineInput struct {
	ItemID     uuid.UUID `json:"item_id"`
	CountedQty float64   `json:"counted_qty"`
	ReasonCode *string   `json:"reason_code,omitempty"`
	PhotoURL   *string   `json:"photo_url,omitempty"`
	Notes      *string   `json:"notes,omitempty"`
}

type UpsertLinesRequest struct {
	Lines []LineInput `json:"lines"`
}

type SubmitSessionRequest struct {
	Notes *string `json:"notes,omitempty"`
}

type RejectSessionRequest struct {
	RejectionReason string `json:"rejection_reason"`
}

type ListFilter struct {
	GodownID    *int64
	Status      string
	OwnOnly     bool
	ActorUserID uuid.UUID
	Limit       int
	Offset      int
}

type ListResponse struct {
	Items       []*StockTakeSession `json:"items"`
	Total       int64               `json:"total"`
	Limit       int                 `json:"limit"`
	Offset      int                 `json:"offset"`
	HasNext     bool                `json:"has_next"`
	HasPrevious bool                `json:"has_previous"`
}
