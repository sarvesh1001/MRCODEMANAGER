package stocktake

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func RegisterRoutes(r chi.Router, h *Handler, locChecker auth.LocationAccessChecker) {
	r.Route("/stock-takes", func(r chi.Router) {
		r.Use(auth.RequireLocationAccess(locChecker))

		r.With(auth.RequireAnyPermission(auth.PermStoreCountViewOwn, auth.PermStoreCountApprove)).
			Get("/", h.List)
		r.With(auth.RequirePermission(auth.PermStoreCountCreate)).
			Post("/", h.Start)
		r.With(auth.RequireAnyPermission(auth.PermStoreCountViewOwn, auth.PermStoreCountApprove)).
			Get("/{id}", h.Get)
		r.With(auth.RequirePermission(auth.PermStoreCountCreate)).
			Put("/{id}/lines", h.UpsertLines)
		r.With(auth.RequirePermission(auth.PermStoreCountCreate)).
			Post("/{id}/submit", h.Submit)
		r.With(auth.RequirePermission(auth.PermStoreCountApprove)).
			Post("/{id}/approve", h.Approve)
		r.With(auth.RequirePermission(auth.PermStoreCountApprove)).
			Post("/{id}/reject", h.Reject)
	})
}
