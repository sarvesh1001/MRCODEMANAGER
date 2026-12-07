package catalog

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func RegisterRoutes(r chi.Router, refH *RefHandler, itemH *ItemHandler) {
	// Categories
	r.With(auth.RequirePermission(auth.PermStoreCategoryView)).
		Get("/categories", refH.ListCategories)
	r.With(auth.RequirePermission(auth.PermStoreCategoryManage)).
		Post("/categories", refH.CreateCategory)
	r.With(auth.RequirePermission(auth.PermStoreCategoryManage)).
		Patch("/categories/{id}", refH.UpdateCategory)

	// Vendors
	r.With(auth.RequirePermission(auth.PermStoreVendorView)).
		Get("/vendors", refH.ListVendors)
	r.With(auth.RequirePermission(auth.PermStoreVendorManage)).
		Post("/vendors", refH.CreateVendor)
	r.With(auth.RequirePermission(auth.PermStoreVendorManage)).
		Patch("/vendors/{id}", refH.UpdateVendor)
	r.With(auth.RequireAnyPermission(auth.PermStoreVendorView, auth.PermStoreItemView)).
		Get("/vendors/{id}/items", refH.ListVendorItems)

	// Cost Centers (departments / lines / machines / shifts)
	r.With(auth.RequirePermission(auth.PermStoreDepartmentView)).
		Get("/cost-centers", refH.ListCostCenters)
	r.With(auth.RequirePermission(auth.PermStoreDepartmentManage)).
		Post("/cost-centers", refH.CreateCostCenter)
	r.With(auth.RequirePermission(auth.PermStoreDepartmentManage)).
		Patch("/cost-centers/{id}", refH.UpdateCostCenter)

	// Persons (reads active company_employees; optionally filtered by ?godown_id=)
	r.With(auth.RequireAnyPermission(auth.PermStoreDepartmentView, auth.PermStoreIssueCreate, auth.PermStoreUserView)).
		Get("/persons", refH.ListPersons)

	// Items + QR scan + Item Vendors
	r.With(auth.RequirePermission(auth.PermStoreItemView)).
		Get("/items", itemH.List)
	r.With(auth.RequirePermission(auth.PermStoreItemCreate)).
		Post("/items", itemH.Create)
	r.With(auth.RequirePermission(auth.PermStoreItemView)).
		Get("/items/qr/{qrToken}", itemH.GetByQR)
	r.With(auth.RequirePermission(auth.PermStoreItemView)).
		Get("/items/{id}", itemH.GetByID)
	r.With(auth.RequirePermission(auth.PermStoreItemUpdate)).
		Patch("/items/{id}", itemH.Update)
	r.With(auth.RequirePermission(auth.PermStoreItemDelete)).
		Delete("/items/{id}", itemH.Delete)
	r.With(auth.RequireAnyPermission(auth.PermStoreItemUpdate, auth.PermStoreVendorManage)).
		Delete("/items/{id}/vendors/{vendorID}", itemH.DeleteItemVendor)
	r.With(auth.RequireAnyPermission(auth.PermStoreItemView, auth.PermStoreVendorView)).
		Get("/items/{id}/vendors", itemH.ListItemVendors)
	r.With(auth.RequireAnyPermission(auth.PermStoreItemUpdate, auth.PermStoreVendorManage)).
		Put("/items/{id}/vendors/{vendorID}", itemH.UpsertItemVendor)
}