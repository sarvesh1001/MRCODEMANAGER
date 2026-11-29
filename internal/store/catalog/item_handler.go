package catalog

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/handler"
)

type ItemHandler struct {
	*handler.Base
	svc *ItemService
}

func NewItemHandler(svc *ItemService) *ItemHandler {
	return &ItemHandler{Base: &handler.Base{}, svc: svc}
}

func (h *ItemHandler) List(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	limit := h.QueryInt(r, "limit", 50)
	offset := h.QueryInt(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	f := ListItemsFilter{
		Search:     h.QueryString(r, "q", ""),
		CategoryID: h.QueryUUIDPtr(r, "category_id"),
		ItemClass:  h.QueryString(r, "item_class", ""),
		ItemType:   h.QueryString(r, "item_type", ""),
		ActiveOnly: r.URL.Query().Get("active_only") != "false",
		Limit:      limit,
		Offset:     offset,
	}

	items, total, err := h.svc.List(r.Context(), actor.CompanyID, f)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ListItemsResponse{
		Items:       items,
		Total:       total,
		Limit:       limit,
		Offset:      offset,
		HasNext:     int64(offset+limit) < total,
		HasPrevious: offset > 0,
	})
}

func (h *ItemHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req CreateItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	it, err := h.svc.Create(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", it)
}

func (h *ItemHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	it, err := h.svc.GetByID(r.Context(), actor.CompanyID, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, it)
}

func (h *ItemHandler) GetByQR(w http.ResponseWriter, r *http.Request) {
	qrToken := chi.URLParam(r, "qrToken")
	actor := h.MustActor(r.Context())
	it, err := h.svc.GetByQR(r.Context(), actor.CompanyID, qrToken)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, it)
}

func (h *ItemHandler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req UpdateItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	it, err := h.svc.Update(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, it)
}

func (h *ItemHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	if err := h.svc.SoftDelete(r.Context(), id, actor, h.ClientIP(r), h.UserAgent(r)); err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"deleted": true, "id": id})
}

func (h *ItemHandler) ListItemVendors(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	vendors, err := h.svc.ListItemVendors(r.Context(), actor.CompanyID, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, vendors)
}

func (h *ItemHandler) UpsertItemVendor(w http.ResponseWriter, r *http.Request) {
	itemID, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	vendorID, ok := h.UUIDParam(w, r, "vendorID")
	if !ok {
		return
	}
	var req UpsertItemVendorRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	if err := h.svc.UpsertItemVendor(r.Context(), itemID, vendorID, req, actor); err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"updated": true})
}
func (h *ItemHandler) DeleteItemVendor(w http.ResponseWriter, r *http.Request) {
	itemID, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	vendorID, ok := h.UUIDParam(w, r, "vendorID")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	if err := h.svc.DeleteItemVendor(r.Context(), itemID, vendorID, actor); err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"deleted": true})
}