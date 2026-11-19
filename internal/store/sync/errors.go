package sync

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrBatchNotFound        = apperr.NotFound("SYNC_BATCH_NOT_FOUND", "sync batch not found")
	ErrInvalidBatchSize     = apperr.Validation("INVALID_BATCH_SIZE", "operations must contain between 1 and 100 items")
	ErrInvalidOpType        = apperr.Validation("INVALID_OP_TYPE", "unsupported sync op_type")
	ErrGodownRequired       = apperr.Validation("GODOWN_ID_REQUIRED", "X-Location-ID must be a specific godown ID (not ALL) for batch sync")
	ErrLocationAccessDenied = apperr.Forbidden("LOCATION_ACCESS_DENIED", "you do not have manage access to this godown")
)
