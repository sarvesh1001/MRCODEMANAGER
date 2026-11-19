package billing

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
		Get("/plans", h.ListPlans)

	r.Route("/coupons", func(r chi.Router) {
		r.With(auth.RequirePermission(auth.PermPlatformBillingView)).
			Get("/", h.ListCoupons)
		r.With(auth.RequirePermission(auth.PermPlatformBillingManage)).
			Post("/", h.CreateCoupon)
	})

	r.Route("/companies/{companyUUID}/subscription", func(r chi.Router) {
		r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
			Get("/", h.GetActive)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
			Get("/history", h.ListHistory)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
			Get("/events", h.ListEvents)

		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Post("/change-plan", h.ChangePlan)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Post("/renew", h.Renew)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Post("/cancel", h.Cancel)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Post("/reactivate", h.Reactivate)
	})

	r.With(auth.RequirePermission(auth.PermPlatformBillingView)).
		Post("/companies/{companyUUID}/coupons/preview", h.PreviewCoupon)

	r.Route("/companies/{companyUUID}/invoices", func(r chi.Router) {
		r.With(auth.RequirePermission(auth.PermPlatformBillingView)).
			Get("/", h.ListInvoices)
		r.With(auth.RequirePermission(auth.PermPlatformBillingManage)).
			Post("/", h.CreateInvoice)
		r.With(auth.RequirePermission(auth.PermPlatformBillingView)).
			Get("/{invoiceID}", h.GetInvoice)
	})

	r.Route("/companies/{companyUUID}/payments", func(r chi.Router) {
		r.With(auth.RequirePermission(auth.PermPlatformBillingView)).
			Get("/", h.ListPayments)
		r.With(auth.RequirePermission(auth.PermPlatformBillingManage)).
			Post("/manual", h.RecordManualPayment)
		r.With(auth.RequirePermission(auth.PermPlatformBillingManage)).
			Post("/{paymentID}/refund", h.RefundPayment)
	})
}

// RegisterWebhookRoutes mounts unauthenticated gateway webhook endpoints
// (authenticated via HMAC signature instead of bearer token).
func (h *Handler) RegisterWebhookRoutes(r chi.Router) {
	r.Post("/webhooks/razorpay", h.RazorpayWebhook)
}
