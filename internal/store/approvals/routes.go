package approvals

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func RegisterRoutes(r chi.Router, h *Handler) {
	r.Route("/approvals", func(r chi.Router) {
		r.Get("/", h.List)
		r.Get("/{id}", h.GetByID)
		r.With(auth.RequireAnyPermission(
			auth.PermStoreIssueApprove,
			auth.PermStoreAdjustmentApprove,
			auth.PermStoreCountApprove,
		)).Post("/{id}/approve", h.Approve)
		r.With(auth.RequireAnyPermission(
			auth.PermStoreIssueApprove,
			auth.PermStoreAdjustmentApprove,
			auth.PermStoreCountApprove,
		)).Post("/{id}/reject", h.Reject)
		r.Post("/{id}/cancel", h.Cancel)
	})

	r.With(auth.RequirePermission(auth.PermStoreSettingsView)).
		Get("/settings", h.GetSettings)
	r.With(auth.RequirePermission(auth.PermStoreSettingsManage)).
		Put("/settings", h.UpdateSettings)
}
