package stocktake

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrSessionNotFound     = apperr.NotFound("STOCK_TAKE_NOT_FOUND", "stock take session not found")
	ErrSessionNotOpen      = apperr.Conflict("STOCK_TAKE_NOT_OPEN", "stock take session is no longer open for editing")
	ErrSessionNotSubmitted = apperr.Conflict("STOCK_TAKE_NOT_SUBMITTED", "stock take session must be in submitted status")
	ErrEmptySession        = apperr.Validation("STOCK_TAKE_EMPTY", "at least one counted line is required before submitting")
	ErrFeatureNotInPlan    = apperr.Forbidden("FEATURE_NOT_IN_PLAN", "stock take is not available on your current plan")
)
