package ledger

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrItemNotFound        = apperr.NotFound("ITEM_NOT_FOUND", "item not found or inactive")
	ErrGodownNotFound      = apperr.NotFound("GODOWN_NOT_FOUND", "destination godown not found or inactive")
	ErrTransactionNotFound = apperr.NotFound("TRANSACTION_NOT_FOUND", "stock transaction not found")
	ErrInsufficientStock   = apperr.Conflict("INSUFFICIENT_STOCK", "insufficient stock available in this godown")
	ErrSameGodownTransfer  = apperr.Validation("SAME_GODOWN_TRANSFER", "source and destination godown must be different")
	ErrAlreadyReversed     = apperr.Conflict("ALREADY_REVERSED", "this transaction has already been reversed")
	ErrRecipientNotFound   = apperr.NotFound("RECIPIENT_NOT_FOUND", "issued_to recipient not found in this company")
	ErrInvalidUOM          = apperr.Validation("INVALID_UOM", "uom must match item's base_uom or issue_uom")
	ErrReturnExceedsIssued = apperr.Conflict("RETURN_EXCEEDS_ISSUED", "return quantity exceeds net issued quantity")
	ErrStockOnHold = apperr.Conflict("STOCK_ON_HOLD", "requested quantity exceeds unheld available stock in this godown")

)
