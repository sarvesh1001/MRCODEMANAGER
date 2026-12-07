package reports

import (
	"net/http"
	"strings"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/handler"
)

type Handler struct {
	*handler.Base
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{Base: &handler.Base{}, svc: svc}
}

func (h *Handler) godownFilter(r *http.Request) *int64 {
	lc, _ := auth.LocationContextFromContext(r.Context())
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		return &id
	}
	return nil
}

func (h *Handler) wantsCSV(w http.ResponseWriter, r *http.Request, actor auth.Actor) (csvMode bool, allowed bool) {
	if strings.EqualFold(r.URL.Query().Get("format"), "csv") {
		if !actor.Mask.Has(auth.PermStoreReportExport) {
			h.Fail(w, ErrExportForbidden)
			return true, false
		}
		return true, true
	}
	return false, true
}

func (h *Handler) Leak(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.LeakReport(
		r.Context(), actor.CompanyID, h.godownFilter(r),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportLeakCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) ConsumptionPerUnit(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.ConsumptionPerUnitReport(
		r.Context(), actor.CompanyID, h.godownFilter(r), h.QueryUUIDPtr(r, "line_id"),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportConsumptionPerUnitCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) Valuation(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.ValuationReport(
		r.Context(), actor.CompanyID, h.godownFilter(r), h.QueryUUIDPtr(r, "category_id"),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportValuationCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) Consumption(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.ConsumptionReport(
		r.Context(), actor.CompanyID,
		h.QueryString(r, "granularity", "daily"),
		h.godownFilter(r),
		h.QueryUUIDPtr(r, "item_id"),
		h.QueryUUIDPtr(r, "cost_center_id"),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportConsumptionCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) Deadstock(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.DeadstockReport(
		r.Context(), actor.CompanyID, h.godownFilter(r), h.QueryInt(r, "days", 60),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportDeadstockCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) ABCConsumption(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.ABCConsumptionReport(
		r.Context(), actor.CompanyID, h.godownFilter(r),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportABCConsumptionCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) StockMovement(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.StockMovementReport(
		r.Context(), actor.CompanyID, h.godownFilter(r), h.QueryUUIDPtr(r, "item_id"),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportStockMovementCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) VendorComparison(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.VendorComparisonReport(
		r.Context(), actor.CompanyID, h.godownFilter(r), h.QueryUUIDPtr(r, "item_id"),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportVendorComparisonCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) ReorderStatus(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	alertsOnly := false
	if b := h.QueryBoolPtr(r, "alerts_only"); b != nil {
		alertsOnly = *b
	}
	rpt, err := h.svc.ReorderStatusReport(r.Context(), actor.CompanyID, h.godownFilter(r), alertsOnly)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportReorderStatusCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) Approvals(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.ApprovalsReport(
		r.Context(), actor.CompanyID, h.godownFilter(r),
		h.QueryString(r, "status", ""), h.QueryString(r, "request_type", ""),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportApprovalsCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) ByPerson(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.ByPersonReport(
		r.Context(), actor,
		h.QueryString(r, "granularity", "daily"),
		h.godownFilter(r),
		h.QueryUUIDPtr(r, "person_id"),
		h.QueryUUIDPtr(r, "cost_center_id"),
		h.QueryUUIDPtr(r, "item_id"),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportByPersonCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) ByBatch(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.ByBatchReport(
		r.Context(), actor.CompanyID, h.godownFilter(r), h.QueryUUIDPtr(r, "item_id"),
		h.QueryString(r, "batch_no", ""),
		h.QueryString(r, "from", ""), h.QueryString(r, "to", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportByBatchCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}

func (h *Handler) MissingPrices(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	isCSV, ok := h.wantsCSV(w, r, actor)
	if !ok {
		return
	}
	rpt, err := h.svc.MissingPricesReport(r.Context(), actor.CompanyID, h.godownFilter(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	if isCSV {
		ExportMissingPricesCSV(w, rpt)
		return
	}
	h.Success(w, rpt)
}
