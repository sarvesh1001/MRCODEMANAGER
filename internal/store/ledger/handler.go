package ledger

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"fmt"
	"github.com/google/uuid"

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

func (h *Handler) Opening(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req ReceiveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Opening(r.Context(), lc.LocationID, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) Receive(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req ReceiveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Receive(r.Context(), lc.LocationID, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) Issue(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req IssueRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Issue(r.Context(), lc.LocationID, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) Return(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req ReturnRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Return(r.Context(), lc.LocationID, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) Adjust(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req AdjustRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Adjust(r.Context(), lc.LocationID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) Transfer(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req TransferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Transfer(r.Context(), lc.LocationID, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) Reverse(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	out, err := h.svc.Reverse(r.Context(), lc.LocationID, id, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", out)
}

func (h *Handler) ListBalances(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	search := h.QueryString(r, "q", "")
	lowOnly := r.URL.Query().Get("low_only") == "true"
	items, err := h.svc.ListBalances(r.Context(), actor.CompanyID, godownPtr, search, lowOnly)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, items)
}

func (h *Handler) ListLowStock(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	items, err := h.svc.ListLowStock(r.Context(), actor.CompanyID, godownPtr)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, items)
}

func (h *Handler) ListReorderRules(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	rules, err := h.svc.ListReorderRules(r.Context(), actor.CompanyID, godownPtr, h.QueryUUIDPtr(r, "item_id"))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, rules)
}

func (h *Handler) UpsertReorderRule(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	var req UpsertReorderRuleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	rule, err := h.svc.UpsertReorderRule(r.Context(), lc.LocationID, req, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, rule)
}

func (h *Handler) ListTransactions(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}

	limit := h.QueryInt(r, "limit", 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := h.QueryInt(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	var fromPtr, toPtr *time.Time
	if v := r.URL.Query().Get("from"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_FROM", "from must be RFC3339")
			return
		}
		fromPtr = &t
	}
	if v := r.URL.Query().Get("to"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_TO", "to must be RFC3339")
			return
		}
		toPtr = &t
	}

	var cursorTS *time.Time
	var cursorID *uuid.UUID
	if rawCur := strings.TrimSpace(r.URL.Query().Get("cursor")); rawCur != "" {
		parts := strings.SplitN(rawCur, "|", 2)
		if len(parts) != 2 {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_CURSOR", "invalid cursor")
			return
		}
		ts, err := time.Parse(time.RFC3339Nano, parts[0])
		uid, uErr := uuid.Parse(parts[1])
		if err != nil || uErr != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_CURSOR", "invalid cursor")
			return
		}
		cursorTS = &ts
		cursorID = &uid
	}

	f := ListTransactionsFilter{
		GodownID:          godownPtr,
		ItemID:            h.QueryUUIDPtr(r, "item_id"),
		FilterActorUserID: h.QueryUUIDPtr(r, "actor_user_id"),
		FilterIssuedToID:  h.QueryUUIDPtr(r, "issued_to_id"),
		TxnType:           h.QueryString(r, "txn_type", ""),
		BatchNo:           h.QueryString(r, "batch_no", ""),
		Search:            h.QueryString(r, "q", ""),
		From:              fromPtr,
		To:                toPtr,
		CursorTS:          cursorTS,
		CursorID:          cursorID,
		Limit:             limit,
		Offset:            offset,
	}
	items, total, hasNext, err := h.svc.ListTransactions(r.Context(), actor, f)
	if err != nil {
		h.Fail(w, err)
		return
	}

	nextCursor := ""
	if hasNext && len(items) > 0 {
		last := items[len(items)-1]
		nextCursor = last.ServerTimestamp.UTC().Format(time.RFC3339Nano) + "|" + last.ID.String()
	}

	hasPrev := offset > 0
	if cursorTS != nil {
		hasPrev = true
	}

	h.Success(w, ListTransactionsResponse{
		Items:       items,
		Total:       total,
		Limit:       limit,
		Offset:      offset,
		HasNext:     hasNext,
		HasPrevious: hasPrev,
		NextCursor:  nextCursor,
	})
}
func (h *Handler) RemoveGodownItem(w http.ResponseWriter, r *http.Request) {
	lc, _ := auth.LocationContextFromContext(r.Context())
	id, ok := h.UUIDParam(w, r, "id")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	if err := h.svc.RemoveGodownItem(r.Context(), lc.LocationID, id, actor, h.ClientIP(r), h.UserAgent(r)); err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"removed": true})
}
func (h *Handler) GetTransaction(w http.ResponseWriter, r *http.Request) {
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
	detail, err := h.svc.GetTransactionDetail(r.Context(), actor, godownPtr, id)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, detail)
}

func (h *Handler) SearchStockItems(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		gid := lc.LocationID
		godownPtr = &gid
	}
	limit := h.QueryInt(r, "limit", 5)
	if limit <= 0 || limit > 5 {
		limit = 5
	}
	inStockOnly := r.URL.Query().Get("in_stock_only") == "true"

	items, err := h.svc.SearchStockItems(r.Context(), actor.CompanyID, StockItemSearchFilter{
		GodownID:    godownPtr,
		CategoryID:  h.QueryUUIDPtr(r, "category_id"),
		Search:      h.QueryString(r, "q", ""),
		InStockOnly: inStockOnly,
		Limit:       limit,
	})
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, items)
}

func (h *Handler) DownloadBalancesPDF(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	search := h.QueryString(r, "q", "")
	lowOnly := r.URL.Query().Get("low_only") == "true"

	pdfBytes, filename, err := h.svc.GenerateBalancesPDF(r.Context(), actor, godownPtr, search, lowOnly)
	if err != nil {
		h.Fail(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(pdfBytes)))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdfBytes)
}