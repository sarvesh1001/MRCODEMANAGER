package production

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrOutputNotFound       = apperr.NotFound("OUTPUT_ENTRY_NOT_FOUND", "production output entry not found")
	ErrLineNotFound         = apperr.NotFound("LINE_NOT_FOUND", "cost center / production line not found or inactive")
	ErrDuplicateOutputEntry = apperr.Conflict("DUPLICATE_OUTPUT_ENTRY", "output entry already exists for this line, date, shift, and style_code")
)
