package approvals

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrApprovalNotFound    = apperr.NotFound("APPROVAL_NOT_FOUND", "approval request not found")
	ErrApprovalNotPending  = apperr.Conflict("APPROVAL_NOT_PENDING", "approval request is no longer pending")
	ErrApprovalPermDenied  = apperr.Forbidden("APPROVAL_PERMISSION_DENIED", "you do not have permission to review this approval type")
	ErrApprovalCancelOwner = apperr.Forbidden("APPROVAL_CANCEL_OWNER_ONLY", "only the requester can cancel a pending approval")
)
