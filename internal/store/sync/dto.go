package sync

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/bhavikachhabra/mr-store-manager/internal/store/stocktake"
)

type BatchOpInput struct {
	Seq             int             `json:"seq"`
	OpType          string          `json:"op_type"`
	ClientTxnID     uuid.UUID       `json:"client_txn_id"`
	DeviceTimestamp *time.Time      `json:"device_timestamp,omitempty"`
	Payload         json.RawMessage `json:"payload"`
}

type BatchRequest struct {
	ClientBatchID uuid.UUID      `json:"client_batch_id"`
	Operations    []BatchOpInput `json:"operations"`
}

type BatchAcceptedResponse struct {
	Batch       *SyncBatch `json:"batch"`
	PollAfterMs int        `json:"poll_after_ms"`
}

type StockTakeSyncPayload struct {
	Notes           *string               `json:"notes,omitempty"`
	PreloadItems    bool                  `json:"preload_items,omitempty"`
	Lines           []stocktake.LineInput `json:"lines"`
	Submit          bool                  `json:"submit"`
	DeviceTimestamp *time.Time            `json:"device_timestamp,omitempty"`
}

type ListBatchesResponse struct {
	Items       []*SyncBatch `json:"items"`
	Total       int64        `json:"total"`
	Limit       int          `json:"limit"`
	Offset      int          `json:"offset"`
	HasNext     bool         `json:"has_next"`
	HasPrevious bool         `json:"has_previous"`
}
