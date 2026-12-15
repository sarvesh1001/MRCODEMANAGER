package bom

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func RegisterRoutes(r chi.Router, h *Handler, locChecker auth.LocationAccessChecker) {
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireLocationAccess(locChecker))

		// BOM Recipes & ATP Calculator
		r.With(auth.RequirePermission(auth.PermStoreBOMView)).
			Get("/bom", h.ListBOMs)
		r.With(auth.RequirePermission(auth.PermStoreBOMView)).
			Get("/bom/{id}", h.GetBOM)
		r.With(auth.RequirePermission(auth.PermStoreBOMManage)).
			Post("/bom", h.CreateBOM)
		r.With(auth.RequirePermission(auth.PermStoreBOMManage)).
			Patch("/bom/{id}", h.UpdateBOM)
		r.With(auth.RequirePermission(auth.PermStoreBOMManage)).
			Delete("/bom/{id}", h.DeleteBOM)

		r.With(auth.RequirePermission(auth.PermStoreBOMView)).
			Post("/bom/calculate", h.CalculateATP)
		r.With(auth.RequireAnyPermission(auth.PermStoreBOMView, auth.PermStoreItemView)).
			Get("/bom/stock-availability", h.ListStockAvailability)

		// Production Holds
		r.With(auth.RequireAnyPermission(auth.PermStoreBOMView, auth.PermStoreProductionManage)).
			Get("/production/holds", h.ListHolds)
		r.With(auth.RequirePermission(auth.PermStoreProductionManage)).
			Post("/production/holds", h.CreateHold)
		r.With(auth.RequirePermission(auth.PermStoreProductionManage)).
			Post("/production/holds/{id}/release", h.ReleaseHold)

		// Line Production Runs ("Start Prod Today", Output Entry, Owner Resolution)
		r.With(auth.RequireAnyPermission(auth.PermStoreBOMView, auth.PermStoreProductionManage, auth.PermStoreOutputView)).
			Get("/production/runs", h.ListRuns)
		r.With(auth.RequirePermission(auth.PermStoreProductionManage)).
			Post("/production/runs", h.StartRun)
		r.With(auth.RequirePermission(auth.PermStoreProductionManage)).
			Post("/production/runs/{id}/materials", h.AddRunMaterial)
		r.With(auth.RequirePermission(auth.PermStoreProductionManage)).
			Post("/production/runs/{id}/output", h.RecordRunOutput)
		r.With(auth.RequirePermission(auth.PermStoreProductionResolve)).
			Post("/production/runs/{id}/resolve", h.ResolveRun)
	})
}