package billing

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/handler"
)

type Handler struct {
	*handler.Base
	svc        *Service
	paySvc     *PaymentService
	couponSvc  *CouponService
	webhookSvc *RazorpayWebhookService
}

func NewHandler(
	svc *Service,
	paySvc *PaymentService,
	couponSvc *CouponService,
	webhookSvc *RazorpayWebhookService,
) *Handler {
	return &Handler{
		Base:       &handler.Base{},
		svc:        svc,
		paySvc:     paySvc,
		couponSvc:  couponSvc,
		webhookSvc: webhookSvc,
	}
}

func (h *Handler) ListPlans(w http.ResponseWriter, r *http.Request) {
	plans, err := h.svc.ListPlans(r.Context())
	if err != nil {
		h.Fail(w, err)
		return
	}
	out := make([]PlanResponse, len(plans))
	for i, p := range plans {
		out[i] = ToPlanResponse(p)
	}
	h.Success(w, out)
}

func (h *Handler) GetActive(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	sub, err := h.svc.GetActive(r.Context(), companyID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToSubscriptionResponse(sub))
}

func (h *Handler) ListHistory(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	subs, err := h.svc.ListByCompany(r.Context(), companyID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	items := make([]SubscriptionResponse, len(subs))
	for i, s := range subs {
		items[i] = ToSubscriptionResponse(s)
	}
	h.Success(w, ListSubscriptionsResponse{Items: items})
}

func (h *Handler) ListEvents(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	events, err := h.svc.ListEvents(r.Context(), companyID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	items := make([]EventResponse, len(events))
	for i, e := range events {
		items[i] = ToEventResponse(e)
	}
	h.Success(w, ListEventsResponse{Items: items})
}

func (h *Handler) ChangePlan(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}

	var req ChangePlanRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	if req.Plan == "" {
		h.FailMsg(w, http.StatusBadRequest, "MISSING_PLAN", "plan is required")
		return
	}

	actor := h.MustActor(r.Context())
	sub, err := h.svc.ChangePlan(
		r.Context(), companyID, PlanCode(req.Plan), actor,
		h.ClientIP(r), h.UserAgent(r),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToSubscriptionResponse(sub))
}

func (h *Handler) Renew(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}

	actor := h.MustActor(r.Context())
	sub, err := h.svc.Renew(
		r.Context(), companyID, actor,
		h.ClientIP(r), h.UserAgent(r),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToSubscriptionResponse(sub))
}

func (h *Handler) Cancel(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}

	var req CancelRequest
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
			return
		}
	}

	actor := h.MustActor(r.Context())
	sub, err := h.svc.Cancel(
		r.Context(), companyID, req.Immediate, req.Reason, actor,
		h.ClientIP(r), h.UserAgent(r),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToSubscriptionResponse(sub))
}

func (h *Handler) Reactivate(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}

	actor := h.MustActor(r.Context())
	sub, err := h.svc.Reactivate(
		r.Context(), companyID, actor,
		h.ClientIP(r), h.UserAgent(r),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToSubscriptionResponse(sub))
}

// ── Coupons ──────────────────────────────────────────────────────────────────

func (h *Handler) CreateCoupon(w http.ResponseWriter, r *http.Request) {
	var req CreateCouponRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	var minCycle *BillingCycle
	if req.MinBillingCycle != nil {
		bc := BillingCycle(*req.MinBillingCycle)
		minCycle = &bc
	}

	actor := h.MustActor(r.Context())
	c, err := h.couponSvc.Create(r.Context(), CreateCouponParams{
		Code:                req.Code,
		Description:         req.Description,
		DiscountType:        DiscountType(req.DiscountType),
		DiscountValue:       req.DiscountValue,
		MaxRedemptions:      req.MaxRedemptions,
		ValidFrom:           req.ValidFrom,
		ValidUntil:          req.ValidUntil,
		ApplicablePlanCodes: req.ApplicablePlanCodes,
		MinBillingCycle:     minCycle,
		DurationMonths:      req.DurationMonths,
	}, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "/api/v1/platform/coupons/"+c.Code, ToCouponResponse(c))
}

func (h *Handler) ListCoupons(w http.ResponseWriter, r *http.Request) {
	status := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))

	if status == "" {
		status = "all"
	}

	if status != "all" && status != "active" && status != "inactive" {
		h.FailMsg(
			w,
			http.StatusBadRequest,
			"INVALID_COUPON_STATUS",
			"status must be all, active, or inactive",
		)
		return
	}

	coupons, err := h.couponSvc.List(r.Context(), status)
	if err != nil {
		h.Fail(w, err)
		return
	}

	out := make([]CouponResponse, len(coupons))
	for i, c := range coupons {
		out[i] = ToCouponResponse(c)
	}

	h.Success(w, out)
}
func (h *Handler) PreviewCoupon(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	var req PreviewCouponRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	cycle := BillingCycle(req.BillingCycle)
	if cycle == "" {
		cycle = CycleMonthly
	}
	prev, err := h.couponSvc.Preview(
		r.Context(), companyID, req.Code, PlanCode(req.PlanCode), cycle, req.BaseAmount,
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{
		"coupon":          ToCouponResponse(prev.Coupon),
		"base_amount":     prev.BaseAmount,
		"discount_amount": prev.DiscountAmount,
		"final_amount":    prev.FinalAmount,
	})
}

// ── Invoices ─────────────────────────────────────────────────────────────────

func (h *Handler) CreateInvoice(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	var req CreateInvoiceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	var planPtr *PlanCode
	if req.PlanCode != nil && *req.PlanCode != "" {
		pc := PlanCode(*req.PlanCode)
		planPtr = &pc
	}
	var taxTypePtr *TaxType
	if req.TaxType != nil && *req.TaxType != "" {
		tt := TaxType(*req.TaxType)
		taxTypePtr = &tt
	}

	actor := h.MustActor(r.Context())
	inv, items, err := h.paySvc.CreateInvoice(r.Context(), CreateInvoiceInput{
		CompanyID:      companyID,
		SubscriptionID: req.SubscriptionID,
		PlanCode:       planPtr,
		BillingCycle:   BillingCycle(req.BillingCycle),
		Description:    req.Description,
		Subtotal:       req.Subtotal,
		CouponCode:     req.CouponCode,
		TaxRate:        req.TaxRate,
		TaxType:        taxTypePtr,
		CustomerGSTIN:  req.CustomerGSTIN,
		PlaceOfSupply:  req.PlaceOfSupply,
		Notes:          req.Notes,
		PeriodStart:    req.PeriodStart,
		PeriodEnd:      req.PeriodEnd,
		DueDays:        req.DueDays,
		IssueNow:       req.IssueNow,
	}, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", ToInvoiceResponse(inv, items))
}

func (h *Handler) ListInvoices(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	limit := h.QueryInt(r, "limit", 20)
	offset := h.QueryInt(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	invs, total, err := h.paySvc.ListInvoices(r.Context(), companyID, limit, offset)
	if err != nil {
		h.Fail(w, err)
		return
	}
	items := make([]InvoiceResponse, len(invs))
	for i, inv := range invs {
		items[i] = ToInvoiceResponse(inv, nil)
	}
	h.Success(w, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (h *Handler) GetInvoice(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	invoiceID, ok := h.UUIDParam(w, r, "invoiceID")
	if !ok {
		return
	}
	inv, items, err := h.paySvc.GetInvoice(r.Context(), companyID, invoiceID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToInvoiceResponse(inv, items))
}

// ── Payments & Refunds ───────────────────────────────────────────────────────

func (h *Handler) RecordManualPayment(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	var req RecordManualPaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}

	actor := h.MustActor(r.Context())
	pay, err := h.paySvc.RecordManualPayment(r.Context(), RecordManualPaymentInput{
		CompanyID:         companyID,
		InvoiceID:         req.InvoiceID,
		Amount:            req.Amount,
		Method:            PaymentMethod(req.Method),
		ReferenceNumber:   req.ReferenceNumber,
		Notes:             req.Notes,
		PaidAt:            req.PaidAt,
		RenewSubscription: req.RenewSubscription,
	}, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", ToPaymentResponse(pay))
}

func (h *Handler) ListPayments(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	limit := h.QueryInt(r, "limit", 20)
	offset := h.QueryInt(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}

	pays, total, err := h.paySvc.ListPayments(r.Context(), companyID, limit, offset)
	if err != nil {
		h.Fail(w, err)
		return
	}
	items := make([]PaymentResponse, len(pays))
	for i, p := range pays {
		items[i] = ToPaymentResponse(p)
	}
	h.Success(w, map[string]any{
		"items":  items,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

func (h *Handler) RefundPayment(w http.ResponseWriter, r *http.Request) {
	companyID, ok := h.resolveCompanyID(w, r)
	if !ok {
		return
	}
	paymentID, ok := h.UUIDParam(w, r, "paymentID")
	if !ok {
		return
	}
	var req RefundPaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}

	actor := h.MustActor(r.Context())
	rf, err := h.paySvc.RefundPayment(
		r.Context(), companyID, paymentID, req.Amount, req.Reason, actor,
		h.ClientIP(r), h.UserAgent(r),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", ToRefundResponse(rf))
}

// ── Razorpay Webhook ─────────────────────────────────────────────────────────

func (h *Handler) RazorpayWebhook(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1 MiB cap
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "failed to read webhook body")
		return
	}

	sig := r.Header.Get("X-Razorpay-Signature")
	evtID := r.Header.Get("X-Razorpay-Event-Id")

	status, err := h.webhookSvc.Process(r.Context(), rawBody, sig, evtID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{"status": string(status)})
}

func (h *Handler) resolveCompanyID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	uuidStr := chi.URLParam(r, "companyUUID")
	companyUUID, err := uuid.Parse(uuidStr)
	if err != nil {
		apperr.WriteError(w, apperr.Validation("INVALID_UUID", "companyUUID must be a UUID"))
		return 0, false
	}
	id, err := h.svc.ResolveCompanyID(r.Context(), companyUUID)
	if err != nil {
		h.Fail(w, err)
		return 0, false
	}
	return id, true
}

type UpdateCouponStatusRequest struct {
	IsActive *bool `json:"is_active"`
}

func (h *Handler) UpdateCouponStatus(w http.ResponseWriter, r *http.Request) {
	couponID, ok := h.UUIDParam(w, r, "couponID")
	if !ok {
		return
	}

	var req UpdateCouponStatusRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(
			w,
			http.StatusBadRequest,
			"INVALID_BODY",
			"invalid JSON body",
		)
		return
	}

	if req.IsActive == nil {
		h.FailMsg(
			w,
			http.StatusBadRequest,
			"MISSING_IS_ACTIVE",
			"is_active is required",
		)
		return
	}

	actor := h.MustActor(r.Context())

	c, err := h.couponSvc.SetActive(
		r.Context(),
		couponID,
		*req.IsActive,
		actor,
		h.ClientIP(r),
		h.UserAgent(r),
	)
	if err != nil {
		h.Fail(w, err)
		return
	}

	h.Success(w, ToCouponResponse(c))
}
// ── Store Owner Self-Serve Billing ───────────────────────────────────────────

func (h *Handler) StoreOverview(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	limits, err := ResolveLimits(r.Context(), h.svc.db.DBTX(), actor.CompanyID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	usage, err := FetchUsage(r.Context(), h.svc.db.DBTX(), actor.CompanyID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	plans, err := h.svc.ListPlans(r.Context())
	if err != nil {
		h.Fail(w, err)
		return
	}
	planResps := make([]PlanResponse, len(plans))
	for i, p := range plans {
		planResps[i] = ToPlanResponse(p)
	}

	var subResp *SubscriptionResponse
	if sub, err := h.svc.GetActive(r.Context(), actor.CompanyID); err == nil {
		sr := ToSubscriptionResponse(sub)
		subResp = &sr
	}

	h.Success(w, map[string]any{
		"limits":       limits,
		"usage":        usage,
		"subscription": subResp,
		"plans":        planResps,
	})
}

func (h *Handler) StoreListInvoices(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	limit := h.QueryInt(r, "limit", 20)
	offset := h.QueryInt(r, "offset", 0)
	invs, total, err := h.paySvc.ListInvoices(r.Context(), actor.CompanyID, limit, offset)
	if err != nil {
		h.Fail(w, err)
		return
	}
	items := make([]InvoiceResponse, len(invs))
	for i, inv := range invs {
		items[i] = ToInvoiceResponse(inv, nil)
	}
	h.Success(w, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

func (h *Handler) StoreListPayments(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	limit := h.QueryInt(r, "limit", 20)
	offset := h.QueryInt(r, "offset", 0)
	pays, total, err := h.paySvc.ListPayments(r.Context(), actor.CompanyID, limit, offset)
	if err != nil {
		h.Fail(w, err)
		return
	}
	items := make([]PaymentResponse, len(pays))
	for i, p := range pays {
		items[i] = ToPaymentResponse(p)
	}
	h.Success(w, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

func (h *Handler) StorePreviewCoupon(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	var req PreviewCouponRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	cycle := BillingCycle(req.BillingCycle)
	if cycle == "" {
		cycle = CycleMonthly
	}
	prev, err := h.couponSvc.Preview(r.Context(), actor.CompanyID, req.Code, PlanCode(req.PlanCode), cycle, req.BaseAmount)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, map[string]any{
		"coupon":          ToCouponResponse(prev.Coupon),
		"base_amount":     prev.BaseAmount,
		"discount_amount": prev.DiscountAmount,
		"final_amount":    prev.FinalAmount,
	})
}

func (h *Handler) StoreCheckout(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	var req StoreCheckoutRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	res, err := h.paySvc.CreateRazorpayCheckout(r.Context(), actor.CompanyID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", res)
}

func (h *Handler) StoreVerifyRazorpay(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	var req VerifyRazorpayRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	pay, err := h.paySvc.VerifyRazorpayPayment(r.Context(), actor.CompanyID, req, actor, h.ClientIP(r), h.UserAgent(r))
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, ToPaymentResponse(pay))
}