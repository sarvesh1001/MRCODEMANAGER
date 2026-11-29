package production

import (
	"time"

	"github.com/google/uuid"
)

type OutputEntry struct {
	ID               uuid.UUID `json:"id"`
	CompanyID        int64     `json:"company_id"`
	LineID           uuid.UUID `json:"line_id"`
	LineName         string    `json:"line_name,omitempty"`
	EntryDate        string    `json:"entry_date"` // YYYY-MM-DD
	Shift            *string   `json:"shift,omitempty"`
	StyleCode        *string   `json:"style_code,omitempty"`
	BatchNo          *string   `json:"batch_no,omitempty"`
	QuantityProduced int       `json:"quantity_produced"`
	QuantityRejected int       `json:"quantity_rejected"`
	Notes            *string   `json:"notes,omitempty"`
	EnteredBy        uuid.UUID `json:"entered_by"`
	EnteredByName    string    `json:"entered_by_name,omitempty"`
	DeviceID         *string   `json:"device_id,omitempty"`
	DeviceTimestamp  time.Time `json:"device_timestamp"`
	ServerTimestamp  time.Time `json:"server_timestamp"`
	UUID             uuid.UUID `json:"uuid"`
	CreatedAt        time.Time `json:"created_at"`
}

type BatchChoice struct {
	BatchNo          string    `json:"batch_no"`
	LastActivityAt   time.Time `json:"last_activity_at"`
	ItemsCount       int       `json:"items_count"`
	TotalIssuedValue float64   `json:"total_issued_value"`
	TotalProduced    int64     `json:"total_produced"`
}