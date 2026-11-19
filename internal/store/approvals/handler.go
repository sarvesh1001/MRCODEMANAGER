package approvals

import (
	"encoding/json"
	"net/http"

	"github.com/bhavikachhabra/mr-store-manager/internal/handler"
)

type Handler struct {
	*handler.Base
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{Base: &handler.Base{}, svc: svc}
}

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	limit := h.QueryInt(r, "limit", 50)
	offset := h.QueryInt(r, "offset", 0)
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	f := ListFilter{
		Status:      h.QueryString(r, "status", ""),
		RequestType: h.QueryString(r, "request_type", ""),
		Limit:       limit,
		Offset:      offset,
	}
	items, total, err := h.svc.List(r.Context(), actor, f)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ListResponse{
		Items:       items,
		Total:       total,
		Limit:       limit,
		Offset:      offset,
		HasNext:     int64(offset+limit) < total,
		HasPrevious: offset > 0,
	})
}

func (h *Handler) GetByID(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	ar, err := h.svc.GetByID(r.Context(), actor, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ar)
}

func (h *Handler) Approve(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req ReviewRequest
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
			return
		}
	}
	actor := h.MustActor(r.Context())
	ar, err := h.svc.Approve(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ar)
}

func (h *Handler) Reject(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req ReviewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	ar, err := h.svc.Reject(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ar)
}

func (h *Handler) Cancel(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	ar, err := h.svc.Cancel(r.Context(), id, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ar)
}

func (h *Handler) GetSettings(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	cs, err := h.svc.GetSettings(r.Context(), actor.CompanyID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, cs)
}

func (h *Handler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req UpdateSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	cs, err := h.svc.UpdateSettings(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, cs)
}
