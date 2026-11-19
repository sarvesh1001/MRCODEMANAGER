package reports

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func RegisterRoutes(r chi.Router, h *Handler, locChecker auth.LocationAccessChecker) {
	r.Route("/reports", func(r chi.Router) {
		r.Use(auth.RequireLocationAccess(locChecker))

		// #1 Leak / Shrinkage
		r.With(auth.RequireAnyPermission(auth.PermStoreReportLeak, auth.PermStoreConsumptionViewAll)).
			Get("/leak", h.Leak)
		// #2 Consumption Per Unit Produced
		r.With(auth.RequireAnyPermission(auth.PermStoreReportConsumptionPerUnit, auth.PermStoreConsumptionViewAll)).
			Get("/consumption-per-unit", h.ConsumptionPerUnit)
		// #3 Stock Valuation
		r.With(auth.RequireAnyPermission(auth.PermStoreConsumptionViewAll, auth.PermStoreItemView)).
			Get("/valuation", h.Valuation)
		// #4 Daily / Monthly Consumption
		r.With(auth.RequirePermission(auth.PermStoreConsumptionViewAll)).
			Get("/consumption", h.Consumption)
		// #5 Dead Stock
		r.With(auth.RequireAnyPermission(auth.PermStoreReportDeadstock, auth.PermStoreConsumptionViewAll)).
			Get("/deadstock", h.Deadstock)
		// #6 ABC Consumption
		r.With(auth.RequirePermission(auth.PermStoreConsumptionViewAll)).
			Get("/abc-consumption", h.ABCConsumption)
		// #7 Stock Movement Register
		r.With(auth.RequireAnyPermission(auth.PermStoreConsumptionViewAll, auth.PermStoreItemView)).
			Get("/stock-movement", h.StockMovement)
		// #8 Vendor Rate Comparison
		r.With(auth.RequireAnyPermission(auth.PermStoreVendorView, auth.PermStoreConsumptionViewAll)).
			Get("/vendor-comparison", h.VendorComparison)
		// #9 Reorder & Stock-Out Risk
		r.With(auth.RequireAnyPermission(auth.PermStoreReorderView, auth.PermStoreItemView)).
			Get("/reorder-status", h.ReorderStatus)
		// #10 Approvals Exception Report
		r.With(auth.RequireAnyPermission(
			auth.PermStoreIssueApprove, auth.PermStoreAdjustmentApprove,
			auth.PermStoreCountApprove, auth.PermStoreConsumptionViewAll,
		)).Get("/approvals", h.Approvals)

		// Person & Batch (BATCH-112) Reports + Missing-Price Honesty Audit
		r.With(auth.RequireAnyPermission(auth.PermStoreConsumptionViewAll, auth.PermStoreConsumptionViewOwn)).
			Get("/by-person", h.ByPerson)
		r.With(auth.RequireAnyPermission(auth.PermStoreConsumptionViewAll, auth.PermStoreIssueViewAll)).
			Get("/by-batch", h.ByBatch)
		r.With(auth.RequireAnyPermission(auth.PermStoreConsumptionViewAll, auth.PermStoreItemView)).
			Get("/missing-prices", h.MissingPrices)
	})
}
