package companies

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Route("/companies", func(r chi.Router) {
		// Collection
		r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
			Get("/", h.List)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyCreate)).
			Post("/", h.Create)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
			Get("/{companyUUID}/limits", h.GetLimits)

		// Single resource
		r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
			Get("/{companyUUID}", h.GetByUUID)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Patch("/{companyUUID}", h.Update)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Patch("/{companyUUID}/limits", h.UpdateLimits)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Post("/{companyUUID}/owner/reset-password", h.ResetOwnerPassword)

		// Sub-resources
		r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
			Get("/{companyUUID}/locations", h.ListLocations)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Post("/{companyUUID}/locations", h.CreateLocation)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyView)).
			Get("/{companyUUID}/users", h.ListUsers)
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Patch("/{companyUUID}/users/{userID}", h.UpdateUser)

		// Status transitions
		r.With(auth.RequirePermission(auth.PermPlatformCompanyUpdate)).
			Patch("/{companyUUID}/status", h.TransitionStatus)
	})
}
