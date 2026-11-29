package catalog

import (
	"encoding/json"
	"net/http"

	"github.com/bhavikachhabra/mr-store-manager/internal/handler"
)

type RefHandler struct {
	*handler.Base
	svc *RefService
}

func NewRefHandler(svc *RefService) *RefHandler {
	return &RefHandler{Base: &handler.Base{}, svc: svc}
}

func (h *RefHandler) ListCategories(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	activeOnly := r.URL.Query().Get("active_only") != "false"
	items, err := h.svc.ListCategories(r.Context(), actor.CompanyID, activeOnly)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, items)
}

func (h *RefHandler) CreateCategory(w http.ResponseWriter, r *http.Request) {
	var req CreateCategoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.CreateCategory(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *RefHandler) UpdateCategory(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req UpdateCategoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.UpdateCategory(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}

func (h *RefHandler) ListVendors(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	activeOnly := r.URL.Query().Get("active_only") != "false"
	search := h.QueryString(r, "q", "")
	items, err := h.svc.ListVendors(r.Context(), actor.CompanyID, search, activeOnly)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, items)
}

func (h *RefHandler) CreateVendor(w http.ResponseWriter, r *http.Request) {
	var req CreateVendorRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.CreateVendor(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *RefHandler) UpdateVendor(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req UpdateVendorRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.UpdateVendor(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}

func (h *RefHandler) ListCostCenters(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	activeOnly := r.URL.Query().Get("active_only") != "false"
	ccType := h.QueryString(r, "type", "")
	items, err := h.svc.ListCostCenters(r.Context(), actor.CompanyID, ccType, activeOnly)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, items)
}

func (h *RefHandler) CreateCostCenter(w http.ResponseWriter, r *http.Request) {
	var req CreateCostCenterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.CreateCostCenter(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *RefHandler) UpdateCostCenter(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req UpdateCostCenterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.UpdateCostCenter(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}

func (h *RefHandler) ListPersons(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	activeOnly := r.URL.Query().Get("active_only") != "false"
	search := h.QueryString(r, "q", "")
	ccID := h.QueryUUIDPtr(r, "cost_center_id")
	items, err := h.svc.ListPersons(r.Context(), actor.CompanyID, search, ccID, activeOnly)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, items)
}

func (h *RefHandler) CreatePerson(w http.ResponseWriter, r *http.Request) {
	var req CreatePersonRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.CreatePerson(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *RefHandler) UpdatePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req UpdatePersonRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.UpdatePerson(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}
func (h *RefHandler) ListVendorItems(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	items, err := h.svc.ListVendorItems(r.Context(), actor.CompanyID, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, items)
}