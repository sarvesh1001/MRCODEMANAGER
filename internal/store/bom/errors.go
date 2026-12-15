package bom

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrBOMNotFound        = apperr.NotFound("BOM_NOT_FOUND", "bill of materials not found")
	ErrBOMDuplicate       = apperr.Conflict("BOM_DUPLICATE", "a BOM with this name already exists for this product")
	ErrBOMCycle           = apperr.Validation("BOM_CYCLE", "circular BOM dependency detected (an item cannot depend on itself)")
	ErrHoldNotFound       = apperr.NotFound("HOLD_NOT_FOUND", "production hold not found")
	ErrHoldNotActive      = apperr.Conflict("HOLD_NOT_ACTIVE", "this hold is already released or consumed")
	ErrRunNotFound        = apperr.NotFound("PRODUCTION_RUN_NOT_FOUND", "production run not found")
	ErrDuplicateBatch     = apperr.Conflict("DUPLICATE_BATCH_NO", "a production run with this batch_no already exists")
	ErrInsufficientAvail  = apperr.Conflict("INSUFFICIENT_AVAILABLE_STOCK", "insufficient unheld available stock in this godown")
	ErrOwnerOnlyResolve   = apperr.Forbidden("OWNER_ONLY_RESOLUTION", "only the company owner can resolve shortage or excess output highlights")
)