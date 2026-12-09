package ledger

import (
	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
)

func RegisterRoutes(r chi.Router, h *Handler, locChecker auth.LocationAccessChecker) {
	r.Route("/stock", func(r chi.Router) {
		r.Use(auth.RequireLocationAccess(locChecker))

		r.With(auth.RequirePermission(auth.PermStoreItemView)).
			Get("/balance", h.ListBalances)
		r.With(auth.RequireAnyPermission(auth.PermStoreReorderView, auth.PermStoreItemView)).
			Get("/low-stock", h.ListLowStock)
		r.With(auth.RequireAnyPermission(auth.PermStoreReorderView, auth.PermStoreItemView)).
			Get("/reorder-rules", h.ListReorderRules)
		r.With(auth.RequirePermission(auth.PermStoreReorderManage)).
			Put("/reorder-rules", h.UpsertReorderRule)
		r.With(auth.RequireAnyPermission(auth.PermStoreIssueViewAll, auth.PermStoreIssueViewOwn)).
			Get("/transactions", h.ListTransactions)
		r.With(auth.RequireAnyPermission(auth.PermStoreReorderManage, auth.PermStoreAdjustmentCreate)).
			Delete("/balance/{id}", h.RemoveGodownItem)
		r.With(auth.RequirePermission(auth.PermStoreItemView)).
			Get("/items-search", h.SearchStockItems)
		r.With(auth.RequireAnyPermission(auth.PermStoreIssueViewAll, auth.PermStoreIssueViewOwn)).
			Get("/transactions/{id}", h.GetTransaction)
			r.With(auth.RequireAnyPermission(auth.PermStoreIssueViewAll, auth.PermStoreIssueViewOwn)).
			Post("/exports", h.CreateLedgerExport)
		r.With(auth.RequireAnyPermission(auth.PermStoreIssueViewAll, auth.PermStoreIssueViewOwn)).
			Get("/exports", h.ListLedgerExports)
		r.With(auth.RequireAnyPermission(auth.PermStoreIssueViewAll, auth.PermStoreIssueViewOwn)).
			Get("/exports/{jobID}", h.GetLedgerExport)
		r.With(auth.RequireAnyPermission(auth.PermStoreIssueViewAll, auth.PermStoreIssueViewOwn)).
			Get("/exports/{jobID}/download", h.DownloadLedgerExport)
		r.With(auth.RequirePermission(auth.PermStoreItemView)).
			Get("/balance/pdf", h.DownloadBalancesPDF)

		r.With(auth.RequireAnyPermission(auth.PermStoreAdjustmentCreate, auth.PermStoreReceiveCreate)).
			Post("/opening", h.Opening)
		r.With(auth.RequirePermission(auth.PermStoreReceiveCreate)).
			Post("/receive", h.Receive)
		r.With(auth.RequirePermission(auth.PermStoreIssueCreate)).
			Post("/issue", h.Issue)
		r.With(auth.RequirePermission(auth.PermStoreReturnCreate)).
			Post("/return", h.Return)
		r.With(auth.RequirePermission(auth.PermStoreAdjustmentCreate)).
			Post("/adjust", h.Adjust)
		r.With(auth.RequireAnyPermission(auth.PermStoreIssueCreate, auth.PermStoreAdjustmentCreate)).
			Post("/transfer", h.Transfer)
		r.With(auth.RequireAnyPermission(auth.PermStoreAdjustmentApprove, auth.PermStoreAdjustmentCreate)).
			Post("/transactions/{id}/reverse", h.Reverse)
	})
}
