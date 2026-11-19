package audit

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrLogNotFound = apperr.NotFound("AUDIT_LOG_NOT_FOUND", "audit log entry not found")
)
