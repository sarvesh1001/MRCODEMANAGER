
package store

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func (h *Handler) RegisterRoutes(r chi.Router, locChecker auth.LocationAccessChecker) {
	// Company-wide user/role/location management (no X-Location-ID header required).
	r.Get("/my-locations", h.MyLocations)

	r.With(auth.RequirePermission(auth.PermStoreGodownView)).
		Get("/locations", h.ListLocations)
	r.With(auth.RequirePermission(auth.PermStoreGodownManage)).
		Post("/locations", h.CreateLocation)

	// Bulk location and employee imports.
	r.With(auth.RequirePermission(auth.PermStoreGodownManage)).
		Post("/locations/bulk", h.BulkImportLocations)
	r.With(auth.RequirePermission(auth.PermStoreUserManage)).
		Post("/users/bulk", h.BulkImportEmployees)

	// Bulk category, vendor, item and stock imports.
	r.With(auth.RequirePermission(auth.PermStoreCategoryManage)).
		Post("/categories/bulk", h.BulkImportCategories)
	r.With(auth.RequirePermission(auth.PermStoreVendorManage)).
		Post("/vendors/bulk", h.BulkImportVendors)
	r.With(auth.RequirePermission(auth.PermStoreItemCreate)).
		Post("/items/bulk", h.BulkImportItems)
	r.With(auth.RequireAnyPermission(
		auth.PermStoreReceiveCreate,
		auth.PermStoreIssueCreate,
		auth.PermStoreAdjustmentCreate,
	)).
		Post("/stock/bulk", h.BulkImportStock)

	// Bulk setup job tracking.
	r.Get("/bulk-setup", h.ListBulkSetupJobs)
	r.Get("/bulk-setup/{jobID}", h.GetBulkSetupJob)

	// Role management.
	r.With(auth.RequirePermission(auth.PermStoreUserView)).
		Get("/roles", h.ListRoles)
	r.With(auth.RequirePermission(auth.PermStoreUserManage)).
		Post("/roles", h.CreateRole)
	r.With(auth.RequirePermission(auth.PermStoreUserManage)).
		Patch("/roles/{roleID}/permissions", h.UpdateRolePermissions)

	// Employee management.
	r.With(auth.RequirePermission(auth.PermStoreUserView)).
		Get("/users", h.ListEmployees)
	r.With(auth.RequirePermission(auth.PermStoreUserManage)).
		Post("/users", h.CreateEmployee)
	r.With(auth.RequirePermission(auth.PermStoreUserManage)).
		Patch("/users/{userID}", h.UpdateEmployee)
	r.With(auth.RequirePermission(auth.PermStoreUserManage)).
		Post("/users/{userID}/reset-password", h.ResetEmployeePassword)

	// Location updates.
	r.With(auth.RequirePermission(auth.PermStoreGodownManage)).
		Patch("/locations/{locationID}", h.UpdateLocation)

	// Location-scoped store operations (enforces X-Location-ID + view/manage access).
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireLocationAccess(locChecker))

		r.Get("/context", h.GetLocationContext)
		r.Post("/context", h.GetLocationContext)
	})
}
