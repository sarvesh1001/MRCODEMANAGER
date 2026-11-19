package stocktake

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

func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	limit := h.QueryInt(r, "limit", 50)
	offset := h.QueryInt(r, "offset", 0)
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	items, total, err := h.svc.ListSessions(r.Context(), actor, ListFilter{
		GodownID: godownPtr,
		Status:   h.QueryString(r, "status", ""),
		Limit:    limit,
		Offset:   offset,
	})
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

func (h *Handler) Start(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req StartSessionRequest
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
			return
		}
	}
	actor := h.MustActor(r.Context())
	sess, err := h.svc.StartSession(r.Context(), lc.LocationID, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", sess)
}

func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		gid := lc.LocationID
		godownPtr = &gid
	}
	sess, err := h.svc.GetSession(r.Context(), actor, godownPtr, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, sess)
}

func (h *Handler) UpsertLines(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req UpsertLinesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	sess, err := h.svc.UpsertSessionLines(r.Context(), lc.LocationID, id, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, sess)
}

func (h *Handler) Submit(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req SubmitSessionRequest
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
			return
		}
	}
	actor := h.MustActor(r.Context())
	sess, err := h.svc.SubmitSession(r.Context(), lc.LocationID, id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, sess)
}

func (h *Handler) Approve(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	lc, _ := auth.LocationContextFromContext(r.Context())
	actor := h.MustActor(r.Context())
	sess, err := h.svc.ApproveSession(r.Context(), lc.LocationID, id, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, sess)
}

func (h *Handler) Reject(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req RejectSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	sess, err := h.svc.RejectSession(r.Context(), lc.LocationID, id, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, sess)
}
