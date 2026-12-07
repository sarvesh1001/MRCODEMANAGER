package billing

import (
	"time"

	"github.com/google/uuid"
)

// ============================================================
// Requests
// ============================================================

type ChangePlanRequest struct {
	Plan string `json:"plan"`
}

type UpdateLocationQuantityRequest struct {
	LocationQuantity int `json:"location_quantity"`
}

type CancelRequest struct {
	Immediate bool   `json:"immediate"`
	Reason    string `json:"reason,omitempty"`
}

// ============================================================
// Responses
// ============================================================

type PlanResponse struct {
	Code            string   `json:"code"`
	Name            string   `json:"name"`
	Description     *string  `json:"description,omitempty"`
	PricingModel    string   `json:"pricing_model"`
	PriceMonthlyINR float64  `json:"price_monthly_inr"`
	PriceYearlyINR  float64  `json:"price_yearly_inr"`
	MaxUsers        int      `json:"max_users"`
	MaxLocations    int      `json:"max_locations"`
	MaxItems        int      `json:"max_items"`
	TrialDays       int      `json:"trial_days"`
	Features        Features `json:"features"`
	DisplayOrder    int      `json:"display_order"`
}

type SubscriptionResponse struct {
	SubscriptionID    uuid.UUID  `json:"subscription_id"`
	PlanCode          string     `json:"plan_code"`
	Status            string     `json:"status"`
	BillingCycle      string     `json:"billing_cycle"`
	DurationDays      int        `json:"duration_days"`
	PeriodStart       time.Time  `json:"period_start"`
	PeriodEnd         time.Time  `json:"period_end"`
	TrialStart        *time.Time `json:"trial_start,omitempty"`
	TrialEnd          *time.Time `json:"trial_end,omitempty"`
	LocationQuantity  int        `json:"location_quantity"`
	UnitPriceLockedIn float64    `json:"unit_price_locked_in"`
	PriceLockedIn     float64    `json:"price_locked_in"`
	Currency          string     `json:"currency"`
	AutoRenew         bool       `json:"auto_renew"`
	CancelAtPeriodEnd bool       `json:"cancel_at_period_end"`
	CanceledAt        *time.Time `json:"canceled_at,omitempty"`
	CancelReason      *string    `json:"cancel_reason,omitempty"`
	Gateway           *string    `json:"gateway,omitempty"`
	PaymentLink       *string    `json:"payment_link,omitempty"`
	DaysRemaining     int        `json:"days_remaining"`
	IsInTrial         bool       `json:"is_in_trial"`
	IsUsable          bool       `json:"is_usable"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

type EventResponse struct {
	EventID              uuid.UUID      `json:"event_id"`
	EventType            string         `json:"event_type"`
	FromStatus           *string        `json:"from_status,omitempty"`
	ToStatus             *string        `json:"to_status,omitempty"`
	FromPlanCode         *string        `json:"from_plan_code,omitempty"`
	ToPlanCode           *string        `json:"to_plan_code,omitempty"`
	FromLocationQuantity *int           `json:"from_location_quantity,omitempty"`
	ToLocationQuantity   *int           `json:"to_location_quantity,omitempty"`
	Metadata             map[string]any `json:"metadata,omitempty"`
	ActorType            string         `json:"actor_type"`
	ActorID              *uuid.UUID     `json:"actor_id,omitempty"`
	CreatedAt            time.Time      `json:"created_at"`
}

type ListSubscriptionsResponse struct {
	Items []SubscriptionResponse `json:"items"`
}

type ListEventsResponse struct {
	Items []EventResponse `json:"items"`
}

// ============================================================
// Mappers
// ============================================================

func ToPlanResponse(p *Plan) PlanResponse {
	return PlanResponse{
		Code:            string(p.Code),
		Name:            p.Name,
		Description:     p.Description,
		PricingModel:    p.PricingModel,
		PriceMonthlyINR: p.PriceMonthlyINR,
		PriceYearlyINR:  p.PriceYearlyINR,
		MaxUsers:        p.MaxUsers,
		MaxLocations:    p.MaxLocations,
		MaxItems:        p.MaxItems,
		TrialDays:       p.TrialDays,
		Features:        p.Features,
		DisplayOrder:    p.DisplayOrder,
	}
}

func ToSubscriptionResponse(s *Subscription) SubscriptionResponse {
	var gw *string
	if s.Gateway != nil {
		g := string(*s.Gateway)
		gw = &g
	}
	return SubscriptionResponse{
		SubscriptionID:    s.SubscriptionID,
		PlanCode:          string(s.PlanCode),
		Status:            string(s.Status),
		BillingCycle:      string(s.BillingCycle),
		DurationDays:      s.DurationDays,
		PeriodStart:       s.PeriodStart,
		PeriodEnd:         s.PeriodEnd,
		TrialStart:        s.TrialStart,
		TrialEnd:          s.TrialEnd,
		LocationQuantity:  s.LocationQuantity,
		UnitPriceLockedIn: s.UnitPriceLockedIn,
		PriceLockedIn:     s.PriceLockedIn,
		Currency:          s.Currency,
		AutoRenew:         s.AutoRenew,
		CancelAtPeriodEnd: s.CancelAtPeriodEnd,
		CanceledAt:        s.CanceledAt,
		CancelReason:      s.CancelReason,
		Gateway:           gw,
		PaymentLink:       s.PaymentLink,
		DaysRemaining:     s.DaysRemaining(),
		IsInTrial:         s.IsInTrial(),
		IsUsable:          s.IsUsable(),
		CreatedAt:         s.CreatedAt,
		UpdatedAt:         s.UpdatedAt,
	}
}

func ToEventResponse(e *SubscriptionEvent) EventResponse {
	return EventResponse{
		EventID:              e.EventID,
		EventType:            string(e.EventType),
		FromStatus:           e.FromStatus,
		ToStatus:             e.ToStatus,
		FromPlanCode:         e.FromPlanCode,
		ToPlanCode:           e.ToPlanCode,
		FromLocationQuantity: e.FromLocationQuantity,
		ToLocationQuantity:   e.ToLocationQuantity,
		Metadata:             e.Metadata,
		ActorType:            string(e.ActorType),
		ActorID:              e.ActorID,
		CreatedAt:            e.CreatedAt,
	}
}

type CreateCouponRequest struct {
	Code                string     `json:"code"`
	Description         *string    `json:"description,omitempty"`
	DiscountType        string     `json:"discount_type"`
	DiscountValue       float64    `json:"discount_value"`
	MaxRedemptions      *int       `json:"max_redemptions,omitempty"`
	ValidFrom           *time.Time `json:"valid_from,omitempty"`
	ValidUntil          *time.Time `json:"valid_until,omitempty"`
	ApplicablePlanCodes []string   `json:"applicable_plan_codes,omitempty"`
	MinBillingCycle     *string    `json:"min_billing_cycle,omitempty"`
	DurationMonths      *int       `json:"duration_months,omitempty"`
}

type PreviewCouponRequest struct {
	Code         string  `json:"code"`
	PlanCode     string  `json:"plan_code"`
	BillingCycle string  `json:"billing_cycle"`
	BaseAmount   float64 `json:"base_amount"`
}

type CouponResponse struct {
	CouponID            uuid.UUID  `json:"coupon_id"`
	Code                string     `json:"code"`
	Description         *string    `json:"description,omitempty"`
	DiscountType        string     `json:"discount_type"`
	DiscountValue       float64    `json:"discount_value"`
	MaxRedemptions      *int       `json:"max_redemptions,omitempty"`
	CurrentRedemptions  int        `json:"current_redemptions"`
	ValidFrom           time.Time  `json:"valid_from"`
	ValidUntil          *time.Time `json:"valid_until,omitempty"`
	ApplicablePlanCodes []string   `json:"applicable_plan_codes,omitempty"`
	MinBillingCycle     *string    `json:"min_billing_cycle,omitempty"`
	DurationMonths      *int       `json:"duration_months,omitempty"`
	IsActive            bool       `json:"is_active"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type CreateInvoiceRequest struct {
	SubscriptionID *uuid.UUID `json:"subscription_id,omitempty"`
	PlanCode       *string    `json:"plan_code,omitempty"`
	BillingCycle   string     `json:"billing_cycle,omitempty"`
	Description    string     `json:"description"`
	Subtotal       float64    `json:"subtotal"`
	CouponCode     string     `json:"coupon_code,omitempty"`
	TaxRate        float64    `json:"tax_rate"`
	TaxType        *string    `json:"tax_type,omitempty"`
	CustomerGSTIN  *string    `json:"customer_gstin,omitempty"`
	PlaceOfSupply  *string    `json:"place_of_supply,omitempty"`
	Notes          *string    `json:"notes,omitempty"`
	PeriodStart    *time.Time `json:"period_start,omitempty"`
	PeriodEnd      *time.Time `json:"period_end,omitempty"`
	DueDays        int        `json:"due_days,omitempty"`
	IssueNow       bool       `json:"issue_now"`
}

type InvoiceItemResponse struct {
	ItemID      uuid.UUID  `json:"item_id"`
	Description string     `json:"description"`
	PlanCode    *string    `json:"plan_code,omitempty"`
	Quantity    float64    `json:"quantity"`
	UnitPrice   float64    `json:"unit_price"`
	Amount      float64    `json:"amount"`
	TaxRate     float64    `json:"tax_rate"`
	TaxAmount   float64    `json:"tax_amount"`
	PeriodStart *time.Time `json:"period_start,omitempty"`
	PeriodEnd   *time.Time `json:"period_end,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type InvoiceResponse struct {
	InvoiceID      uuid.UUID             `json:"invoice_id"`
	SubscriptionID *uuid.UUID            `json:"subscription_id,omitempty"`
	InvoiceNumber  string                `json:"invoice_number"`
	InvoiceDate    time.Time             `json:"invoice_date"`
	PeriodStart    *time.Time            `json:"period_start,omitempty"`
	PeriodEnd      *time.Time            `json:"period_end,omitempty"`
	Currency       string                `json:"currency"`
	Subtotal       float64               `json:"subtotal"`
	DiscountAmount float64               `json:"discount_amount"`
	TaxAmount      float64               `json:"tax_amount"`
	Total          float64               `json:"total"`
	Status         string                `json:"status"`
	IssuedAt       *time.Time            `json:"issued_at,omitempty"`
	DueAt          *time.Time            `json:"due_at,omitempty"`
	PaidAt         *time.Time            `json:"paid_at,omitempty"`
	VoidedAt       *time.Time            `json:"voided_at,omitempty"`
	CustomerGSTIN  *string               `json:"customer_gstin,omitempty"`
	PlaceOfSupply  *string               `json:"place_of_supply,omitempty"`
	TaxType        *string               `json:"tax_type,omitempty"`
	PDFURL         *string               `json:"pdf_url,omitempty"`
	Notes          *string               `json:"notes,omitempty"`
	Items          []InvoiceItemResponse `json:"items,omitempty"`
	CreatedAt      time.Time             `json:"created_at"`
	UpdatedAt      time.Time             `json:"updated_at"`
}

type RecordManualPaymentRequest struct {
	InvoiceID         *uuid.UUID `json:"invoice_id,omitempty"`
	Amount            float64    `json:"amount"`
	Method            string     `json:"method"`
	ReferenceNumber   *string    `json:"reference_number,omitempty"`
	Notes             *string    `json:"notes,omitempty"`
	PaidAt            *time.Time `json:"paid_at,omitempty"`
	RenewSubscription bool       `json:"renew_subscription"`
}

type RefundPaymentRequest struct {
	Amount float64 `json:"amount"`
	Reason string  `json:"reason"`
}

type PaymentResponse struct {
	PaymentID       uuid.UUID  `json:"payment_id"`
	InvoiceID       *uuid.UUID `json:"invoice_id,omitempty"`
	Amount          float64    `json:"amount"`
	Currency        string     `json:"currency"`
	Status          string     `json:"status"`
	Method          *string    `json:"method,omitempty"`
	Gateway         *string    `json:"gateway,omitempty"`
	ReferenceNumber *string    `json:"reference_number,omitempty"`
	Notes           *string    `json:"notes,omitempty"`
	InitiatedAt     time.Time  `json:"initiated_at"`
	PaidAt          *time.Time `json:"paid_at,omitempty"`
	RefundedAt      *time.Time `json:"refunded_at,omitempty"`
	RefundReason    *string    `json:"refund_reason,omitempty"`
	RecordedBy      *uuid.UUID `json:"recorded_by,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type RefundResponse struct {
	RefundID    uuid.UUID  `json:"refund_id"`
	PaymentID   uuid.UUID  `json:"payment_id"`
	Amount      float64    `json:"amount"`
	Reason      string     `json:"reason"`
	Status      string     `json:"status"`
	InitiatedBy *uuid.UUID `json:"initiated_by,omitempty"`
	ProcessedAt *time.Time `json:"processed_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

func ToCouponResponse(c *Coupon) CouponResponse {
	var minCycle *string
	if c.MinBillingCycle != nil {
		s := string(*c.MinBillingCycle)
		minCycle = &s
	}
	return CouponResponse{
		CouponID:            c.CouponID,
		Code:                c.Code,
		Description:         c.Description,
		DiscountType:        string(c.DiscountType),
		DiscountValue:       c.DiscountValue,
		MaxRedemptions:      c.MaxRedemptions,
		CurrentRedemptions:  c.CurrentRedemptions,
		ValidFrom:           c.ValidFrom,
		ValidUntil:          c.ValidUntil,
		ApplicablePlanCodes: c.ApplicablePlanCodes,
		MinBillingCycle:     minCycle,
		DurationMonths:      c.DurationMonths,
		IsActive:            c.IsActive,
		CreatedAt:           c.CreatedAt,
		UpdatedAt:           c.UpdatedAt,
	}
}

func ToInvoiceItemResponse(it *InvoiceItem) InvoiceItemResponse {
	var pc *string
	if it.PlanCode != nil {
		s := string(*it.PlanCode)
		pc = &s
	}
	return InvoiceItemResponse{
		ItemID:      it.ItemID,
		Description: it.Description,
		PlanCode:    pc,
		Quantity:    it.Quantity,
		UnitPrice:   it.UnitPrice,
		Amount:      it.Amount,
		TaxRate:     it.TaxRate,
		TaxAmount:   it.TaxAmount,
		PeriodStart: it.PeriodStart,
		PeriodEnd:   it.PeriodEnd,
		CreatedAt:   it.CreatedAt,
	}
}

func ToInvoiceResponse(inv *SubscriptionInvoice, items []*InvoiceItem) InvoiceResponse {
	var tt *string
	if inv.TaxType != nil {
		s := string(*inv.TaxType)
		tt = &s
	}
	resp := InvoiceResponse{
		InvoiceID:      inv.InvoiceID,
		SubscriptionID: inv.SubscriptionID,
		InvoiceNumber:  inv.InvoiceNumber,
		InvoiceDate:    inv.InvoiceDate,
		PeriodStart:    inv.PeriodStart,
		PeriodEnd:      inv.PeriodEnd,
		Currency:       inv.Currency,
		Subtotal:       inv.Subtotal,
		DiscountAmount: inv.DiscountAmount,
		TaxAmount:      inv.TaxAmount,
		Total:          inv.Total,
		Status:         string(inv.Status),
		IssuedAt:       inv.IssuedAt,
		DueAt:          inv.DueAt,
		PaidAt:         inv.PaidAt,
		VoidedAt:       inv.VoidedAt,
		CustomerGSTIN:  inv.CustomerGSTIN,
		PlaceOfSupply:  inv.PlaceOfSupply,
		TaxType:        tt,
		PDFURL:         inv.PDFURL,
		Notes:          inv.Notes,
		CreatedAt:      inv.CreatedAt,
		UpdatedAt:      inv.UpdatedAt,
	}
	if len(items) > 0 {
		resp.Items = make([]InvoiceItemResponse, len(items))
		for i, it := range items {
			resp.Items[i] = ToInvoiceItemResponse(it)
		}
	}
	return resp
}

func ToPaymentResponse(p *Payment) PaymentResponse {
	var method, gw *string
	if p.Method != nil {
		s := string(*p.Method)
		method = &s
	}
	if p.Gateway != nil {
		s := string(*p.Gateway)
		gw = &s
	}
	return PaymentResponse{
		PaymentID:       p.PaymentID,
		InvoiceID:       p.InvoiceID,
		Amount:          p.Amount,
		Currency:        p.Currency,
		Status:          string(p.Status),
		Method:          method,
		Gateway:         gw,
		ReferenceNumber: p.ReferenceNumber,
		Notes:           p.Notes,
		InitiatedAt:     p.InitiatedAt,
		PaidAt:          p.PaidAt,
		RefundedAt:      p.RefundedAt,
		RefundReason:    p.RefundReason,
		RecordedBy:      p.RecordedBy,
		CreatedAt:       p.CreatedAt,
		UpdatedAt:       p.UpdatedAt,
	}
}

func ToRefundResponse(rf *Refund) RefundResponse {
	return RefundResponse{
		RefundID:    rf.RefundID,
		PaymentID:   rf.PaymentID,
		Amount:      rf.Amount,
		Reason:      rf.Reason,
		Status:      string(rf.Status),
		InitiatedBy: rf.InitiatedBy,
		ProcessedAt: rf.ProcessedAt,
		CreatedAt:   rf.CreatedAt,
	}
}

type StoreCheckoutRequest struct {
	PlanCode         string `json:"plan_code"`
	BillingCycle     string `json:"billing_cycle"` // monthly | yearly
	LocationQuantity int    `json:"location_quantity,omitempty"`
	CouponCode       string `json:"coupon_code,omitempty"`
}

type StoreCheckoutResponse struct {
	FreeActivation bool      `json:"free_activation"`
	KeyID          string    `json:"key_id,omitempty"`
	OrderID        string    `json:"order_id,omitempty"`
	AmountPaise    int64     `json:"amount_paise"`
	Currency       string    `json:"currency"`
	InvoiceID      uuid.UUID `json:"invoice_id"`
	InvoiceNumber  string    `json:"invoice_number"`
	PlanCode       string    `json:"plan_code"`
	BillingCycle   string    `json:"billing_cycle"`
	Subtotal       float64   `json:"subtotal"`
	DiscountAmount float64   `json:"discount_amount"`
	TaxAmount      float64   `json:"tax_amount"`
	Total          float64   `json:"total"`
}

type VerifyRazorpayRequest struct {
	RazorpayOrderID   string `json:"razorpay_order_id"`
	RazorpayPaymentID string `json:"razorpay_payment_id"`
	RazorpaySignature string `json:"razorpay_signature"`
}