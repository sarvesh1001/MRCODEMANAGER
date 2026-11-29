package production

import (
	"time"

	"github.com/google/uuid"
)

type CreateOutputRequest struct {
	ClientUUID       *uuid.UUID `json:"uuid,omitempty"`
	LineID           uuid.UUID  `json:"line_id"`
	EntryDate        string     `json:"entry_date,omitempty"` // YYYY-MM-DD; defaults to company local today
	Shift            *string    `json:"shift,omitempty"`
	StyleCode        *string    `json:"style_code,omitempty"`
	BatchNo          *string    `json:"batch_no,omitempty"`
	QuantityProduced int        `json:"quantity_produced"`
	QuantityRejected int        `json:"quantity_rejected"`
	Notes            *string    `json:"notes,omitempty"`
	DeviceTimestamp  *time.Time `json:"device_timestamp,omitempty"`
}

type UpdateOutputRequest struct {
	QuantityProduced *int    `json:"quantity_produced,omitempty"`
	QuantityRejected *int    `json:"quantity_rejected,omitempty"`
	Notes            *string `json:"notes,omitempty"`
}

type ListFilter struct {
	LineID    *uuid.UUID
	From      *time.Time
	To        *time.Time
	Shift     string
	StyleCode string
	BatchNo   string
	Limit     int
	Offset    int
}

type ListResponse struct {
	Items         []*OutputEntry `json:"items"`
	TotalProduced int64          `json:"total_produced"`
	TotalRejected int64          `json:"total_rejected"`
	Total         int64          `json:"total"`
	Limit         int            `json:"limit"`
	Offset        int            `json:"offset"`
	HasNext       bool           `json:"has_next"`
	HasPrevious   bool           `json:"has_previous"`
}