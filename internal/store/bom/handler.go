package bom

import (
	"encoding/json"
	"net/http"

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

func (h *Handler) ListBOMs(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	list, err := h.svc.ListBOMs(r.Context(), actor.CompanyID, h.QueryUUIDPtr(r, "product_item_id"))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, list)
}

func (h *Handler) GetBOM(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	b, err := h.svc.GetBOM(r.Context(), actor.CompanyID, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, b)
}

func (h *Handler) CreateBOM(w http.ResponseWriter, r *http.Request) {
	var req CreateBOMRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.CreateBOM(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) UpdateBOM(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req UpdateBOMRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.UpdateBOM(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}

func (h *Handler) DeleteBOM(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	f := false
	if _, err := h.svc.UpdateBOM(r.Context(), id, UpdateBOMRequest{IsActive: &f}, actor, h.ClientIP(r), h.UserAgent(r)); err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"deleted": true})
}

func (h *Handler) CalculateATP(w http.ResponseWriter, r *http.Request) {
	var req CalculateATPRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	res, err := h.svc.CalculateATP(r.Context(), actor.CompanyID, lc.LocationID, req)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, res)
}

func (h *Handler) ListStockAvailability(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	list, err := h.svc.ListStockAvailability(
		r.Context(), actor.CompanyID, godownPtr,
		h.QueryString(r, "q", ""), h.QueryString(r, "item_type", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, list)
}

func (h *Handler) ListHolds(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	list, err := h.svc.ListHolds(r.Context(), actor.CompanyID, godownPtr, h.QueryString(r, "status", "active"))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, list)
}

func (h *Handler) CreateHold(w http.ResponseWriter, r *http.Request) {
	var req CreateHoldRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	out, err := h.svc.CreateHold(r.Context(), lc.LocationID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) ReleaseHold(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.ReleaseHold(r.Context(), id, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}

func (h *Handler) ListRuns(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	list, err := h.svc.ListRuns(
		r.Context(), actor.CompanyID, godownPtr,
		h.QueryString(r, "yield_status", "all"),
		h.QueryString(r, "run_date", ""),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, list)
}

func (h *Handler) StartRun(w http.ResponseWriter, r *http.Request) {
	var req StartRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	out, err := h.svc.StartRun(r.Context(), lc.LocationID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) AddRunMaterial(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req AddRunMaterialRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.AddRunMaterial(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}

func (h *Handler) RecordRunOutput(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req RecordRunOutputRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.RecordRunOutput(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}

func (h *Handler) ResolveRun(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req ResolveRunRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.ResolveRun(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}