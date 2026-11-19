package notifications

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
	unreadOnly := false
	if b := h.QueryBoolPtr(r, "unread_only"); b != nil {
		unreadOnly = *b
	}
	f := ListFilter{
		UnreadOnly: unreadOnly,
		Type:       h.QueryString(r, "type", ""),
		Limit:      h.QueryInt(r, "limit", 50),
		Offset:     h.QueryInt(r, "offset", 0),
	}
	resp, err := h.svc.List(r.Context(), actor, f)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, resp)
}

func (h *Handler) UnreadCount(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	count, err := h.svc.UnreadCount(r.Context(), actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"unread_count": count})
}

func (h *Handler) MarkRead(w http.ResponseWriter, r *http.Request) {
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	n, err := h.svc.MarkRead(r.Context(), actor, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, n)
}

func (h *Handler) MarkAllRead(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	updated, err := h.svc.MarkAllRead(r.Context(), actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"marked_read": updated})
}

func (h *Handler) RegisterPushToken(w http.ResponseWriter, r *http.Request) {
	var req RegisterPushTokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	if err := h.svc.RegisterPushToken(r.Context(), actor, req); err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"registered": true})
}
