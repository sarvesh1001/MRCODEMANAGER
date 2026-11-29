package production

import (
	"encoding/json"
	"net/http"
	"time"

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

	var fromPtr, toPtr *time.Time
	if v := r.URL.Query().Get("from"); v != "" {
		d, err := time.Parse("2006-01-02", v)
		if err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_FROM", "from must be YYYY-MM-DD")
			return
		}
		fromPtr = &d
	}
	if v := r.URL.Query().Get("to"); v != "" {
		d, err := time.Parse("2006-01-02", v)
		if err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_TO", "to must be YYYY-MM-DD")
			return
		}
		toPtr = &d
	}

	items, totalProd, totalRej, total, err := h.svc.List(r.Context(), actor.CompanyID, ListFilter{
		LineID:    h.QueryUUIDPtr(r, "line_id"),
		From:      fromPtr,
		To:        toPtr,
		Shift:     h.QueryString(r, "shift", ""),
		StyleCode: h.QueryString(r, "style_code", ""),
		BatchNo:   h.QueryString(r, "batch_no", ""),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ListResponse{
		Items:         items,
		TotalProduced: totalProd,
		TotalRejected: totalRej,
		Total:         total,
		Limit:         limit,
		Offset:        offset,
		HasNext:       int64(offset+limit) < total,
		HasPrevious:   offset > 0,
	})
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	e, err := h.svc.GetByID(r.Context(), actor.CompanyID, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, e)
}

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var req CreateOutputRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Create(r.Context(), req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req UpdateOutputRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Update(r.Context(), id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, out)
}

func (h *Handler) ListBatches(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	limit := h.QueryInt(r, "limit", 50)
	search := h.QueryString(r, "q", "")
	batches, err := h.svc.ListRecentBatches(r.Context(), actor.CompanyID, search, limit)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, batches)
}