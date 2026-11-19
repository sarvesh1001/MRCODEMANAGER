package billing

import "github.com/bhavikachhabra/mr-store-manager/internal/apperr"

var (
	ErrCompanyNotFound      = apperr.NotFound("COMPANY_NOT_FOUND", "company not found")
	ErrPlanNotFound         = apperr.NotFound("PLAN_NOT_FOUND", "plan not found in catalog")
	ErrSubscriptionNotFound = apperr.NotFound("SUBSCRIPTION_NOT_FOUND", "subscription not found")
	ErrNoActiveSubscription = apperr.NotFound("NO_ACTIVE_SUBSCRIPTION", "company has no active subscription")
	ErrInvoiceNotFound      = apperr.NotFound("INVOICE_NOT_FOUND", "invoice not found")
	ErrPaymentNotFound      = apperr.NotFound("PAYMENT_NOT_FOUND", "payment not found")
	ErrCouponNotFound       = apperr.NotFound("COUPON_NOT_FOUND", "coupon not found")
	ErrWebhookEventNotFound = apperr.NotFound("WEBHOOK_EVENT_NOT_FOUND", "webhook event not found")

	ErrPlanInactive             = apperr.Conflict("PLAN_INACTIVE", "plan is no longer available")
	ErrAlreadyOnPlan            = apperr.Conflict("ALREADY_ON_PLAN", "company is already on this plan")
	ErrActiveSubscriptionExists = apperr.Conflict("ACTIVE_SUBSCRIPTION_EXISTS", "company already has an active subscription")
	ErrInvalidStatusTransition  = apperr.Validation("INVALID_STATUS_TRANSITION", "invalid subscription status transition")
	ErrCouponExhausted          = apperr.Conflict("COUPON_EXHAUSTED", "coupon has reached its redemption limit")
	ErrCouponExpired            = apperr.Validation("COUPON_EXPIRED", "coupon is not valid at this time")
	ErrCouponAlreadyRedeemed    = apperr.Conflict("COUPON_ALREADY_REDEEMED", "company has already redeemed this coupon")
	ErrCouponNotForPlan         = apperr.Validation("COUPON_NOT_FOR_PLAN", "coupon does not apply to this plan")

	ErrLocationLimitReached    = apperr.Conflict("LOCATION_LIMIT_REACHED", "location limit reached for current plan")
	ErrUserLimitReached        = apperr.Conflict("USER_LIMIT_REACHED", "user limit reached for current plan")
	ErrItemLimitReached        = apperr.Conflict("ITEM_LIMIT_REACHED", "item limit reached for current plan")
	ErrFeatureNotAvailable     = apperr.Forbidden("FEATURE_NOT_AVAILABLE", "feature not available on current plan")
	ErrDuplicatePayment        = apperr.Conflict("DUPLICATE_PAYMENT", "payment with this gateway reference already exists")
	ErrRefundExceedsPayment    = apperr.Validation("REFUND_EXCEEDS_PAYMENT", "refund amount exceeds remaining refundable balance")
	ErrPaymentNotRefundable    = apperr.Conflict("PAYMENT_NOT_REFUNDABLE", "only succeeded or partially refunded payments can be refunded")
	ErrInvoiceNotPayable       = apperr.Conflict("INVOICE_NOT_PAYABLE", "invoice cannot be paid in its current status")
	ErrInvoiceAlreadyPaid      = apperr.Conflict("INVOICE_ALREADY_PAID", "invoice is already paid")
	ErrCouponDuplicateCode     = apperr.Conflict("COUPON_DUPLICATE_CODE", "coupon code already exists")
	ErrCouponMinCycleNotMet    = apperr.Validation("COUPON_MIN_CYCLE_NOT_MET", "coupon requires a longer billing cycle")
	ErrInvalidWebhookSignature = apperr.Unauthorized("INVALID_WEBHOOK_SIGNATURE", "invalid webhook signature")
)
