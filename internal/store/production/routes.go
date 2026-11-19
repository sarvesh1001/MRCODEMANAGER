package production

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func RegisterRoutes(r chi.Router, h *Handler) {
	r.Route("/production/output", func(r chi.Router) {
		r.With(auth.RequireAnyPermission(auth.PermStoreOutputView, auth.PermStoreOutputCreate)).
			Get("/", h.List)
		r.With(auth.RequireAnyPermission(auth.PermStoreOutputView, auth.PermStoreOutputCreate)).
			Get("/{id}", h.Get)
		r.With(auth.RequirePermission(auth.PermStoreOutputCreate)).
			Post("/", h.Create)
		r.With(auth.RequirePermission(auth.PermStoreOutputCreate)).
			Patch("/{id}", h.Update)
	})
}
