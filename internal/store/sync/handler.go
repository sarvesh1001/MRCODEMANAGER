package sync

import (
	"encoding/json"
	"net/http"
	"time"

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

func (h *Handler) Snapshot(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	var updatedAfter *time.Time
	if v := r.URL.Query().Get("updated_after"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_UPDATED_AFTER", "updated_after must be RFC3339")
			return
		}
		updatedAfter = &t
	}
	snap, err := h.svc.GetSnapshot(r.Context(), actor, updatedAfter)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, snap)
}

func (h *Handler) EnqueueBatch(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	if lc.Mode != auth.LocationModeSingle || lc.LocationID <= 0 {
		h.Fail(w, ErrGodownRequired)
		return
	}

	var req BatchRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	resp, err := h.svc.EnqueueBatch(r.Context(), lc.LocationID, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.WriteJSON(w, http.StatusAccepted, map[string]any{"success": true, "data": resp})
}

func (h *Handler) GetBatch(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	b, err := h.svc.GetBatch(r.Context(), actor, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, b)
}

func (h *Handler) ListBatches(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	limit := h.QueryInt(r, "limit", 20)
	offset := h.QueryInt(r, "offset", 0)
	if limit <= 0 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}
	items, total, err := h.svc.ListBatches(r.Context(), actor, h.QueryString(r, "status", ""), limit, offset)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ListBatchesResponse{
		Items:       items,
		Total:       total,
		Limit:       limit,
		Offset:      offset,
		HasNext:     int64(offset+limit) < total,
		HasPrevious: offset > 0,
	})
}
