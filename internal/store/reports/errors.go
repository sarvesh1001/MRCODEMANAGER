package reports

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrFeatureNotInPlan = apperr.Forbidden("FEATURE_NOT_IN_PLAN", "this report is not available on your current subscription plan")
	ErrExportForbidden  = apperr.Forbidden("EXPORT_PERMISSION_DENIED", "store.report.export permission is required to export CSV")
)
