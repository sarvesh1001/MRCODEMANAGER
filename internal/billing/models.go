package billing

import (
	"time"

	"github.com/google/uuid"
)

// ============================================================
// Enums — typed strings for compile-time safety
// ============================================================

type PlanCode string

const (
	PlanFree     PlanCode = "free"
	PlanStore    PlanCode = "store"
	PlanStorePro PlanCode = "store_pro"
)

func (p PlanCode) Valid() bool {
	switch p {
	case PlanFree, PlanStore, PlanStorePro:
		return true
	}
	return false
}

func (p PlanCode) String() string { return string(p) }

type SubscriptionStatus string

const (
	SubTrialing SubscriptionStatus = "trialing"
	SubActive   SubscriptionStatus = "active"
	SubPastDue  SubscriptionStatus = "past_due"
	SubCanceled SubscriptionStatus = "canceled"
	SubExpired  SubscriptionStatus = "expired"
)

func (s SubscriptionStatus) Valid() bool {
	switch s {
	case SubTrialing, SubActive, SubPastDue, SubCanceled, SubExpired:
		return true
	}
	return false
}

// IsActiveOrTrialing returns true if this status allows normal use.
func (s SubscriptionStatus) IsActiveOrTrialing() bool {
	return s == SubActive || s == SubTrialing
}

type BillingCycle string

const (
	CycleMonthly BillingCycle = "monthly"
	CycleYearly  BillingCycle = "yearly"
)

func (c BillingCycle) Valid() bool {
	return c == CycleMonthly || c == CycleYearly
}

func (c BillingCycle) Days() int {
	switch c {
	case CycleMonthly:
		return 30
	case CycleYearly:
		return 365
	}
	return 0
}

type EventType string

const (
	EventTrialStarted     EventType = "trial_started"
	EventTrialEnded       EventType = "trial_ended"
	EventUpgraded         EventType = "upgraded"
	EventDowngraded       EventType = "downgraded"
	EventRenewed          EventType = "renewed"
	EventPaymentSucceeded EventType = "payment_succeeded"
	EventPaymentFailed    EventType = "payment_failed"
	EventEnteredGrace     EventType = "entered_grace"
	EventSuspended        EventType = "suspended"
	EventReactivated      EventType = "reactivated"
	EventCanceled         EventType = "canceled"
	EventExpired          EventType = "expired"
)

type ActorType string

const (
	ActorCustomer ActorType = "customer"
	ActorAdmin    ActorType = "admin"
	ActorSystem   ActorType = "system"
	ActorWebhook  ActorType = "webhook"
)

type InvoiceStatus string

const (
	InvoiceDraft         InvoiceStatus = "draft"
	InvoiceOpen          InvoiceStatus = "open"
	InvoicePaid          InvoiceStatus = "paid"
	InvoiceVoid          InvoiceStatus = "void"
	InvoiceUncollectible InvoiceStatus = "uncollectible"
)

func (s InvoiceStatus) Valid() bool {
	switch s {
	case InvoiceDraft, InvoiceOpen, InvoicePaid, InvoiceVoid, InvoiceUncollectible:
		return true
	}
	return false
}

type PaymentStatus string

const (
	PaymentCreated           PaymentStatus = "created"
	PaymentPending           PaymentStatus = "pending"
	PaymentSucceeded         PaymentStatus = "succeeded"
	PaymentFailed            PaymentStatus = "failed"
	PaymentRefunded          PaymentStatus = "refunded"
	PaymentPartiallyRefunded PaymentStatus = "partially_refunded"
)

func (s PaymentStatus) Valid() bool {
	switch s {
	case PaymentCreated, PaymentPending, PaymentSucceeded,
		PaymentFailed, PaymentRefunded, PaymentPartiallyRefunded:
		return true
	}
	return false
}

func (s PaymentStatus) IsSuccessful() bool { return s == PaymentSucceeded }

type PaymentMethod string

const (
	MethodUPI          PaymentMethod = "upi"
	MethodCard         PaymentMethod = "card"
	MethodNetbanking   PaymentMethod = "netbanking"
	MethodWallet       PaymentMethod = "wallet"
	MethodBankTransfer PaymentMethod = "bank_transfer"
	MethodCash         PaymentMethod = "cash"
	MethodCheque       PaymentMethod = "cheque"
)

func (m PaymentMethod) Valid() bool {
	switch m {
	case MethodUPI, MethodCard, MethodNetbanking, MethodWallet,
		MethodBankTransfer, MethodCash, MethodCheque:
		return true
	}
	return false
}

type Gateway string

const (
	GatewayRazorpay Gateway = "razorpay"
	GatewayStripe   Gateway = "stripe"
)

func (g Gateway) Valid() bool {
	return g == GatewayRazorpay || g == GatewayStripe
}

type RefundStatus string

const (
	RefundPending   RefundStatus = "pending"
	RefundSucceeded RefundStatus = "succeeded"
	RefundFailed    RefundStatus = "failed"
)

type DiscountType string

const (
	DiscountPercent     DiscountType = "percent"
	DiscountFixedAmount DiscountType = "fixed_amount"
)

func (d DiscountType) Valid() bool {
	return d == DiscountPercent || d == DiscountFixedAmount
}

type ReminderType string

const (
	ReminderTrialEnding7d   ReminderType = "trial_ending_7d"
	ReminderTrialEnding3d   ReminderType = "trial_ending_3d"
	ReminderTrialEnding1d   ReminderType = "trial_ending_1d"
	ReminderTrialEnded      ReminderType = "trial_ended"
	ReminderRenewalDue7d    ReminderType = "renewal_due_7d"
	ReminderRenewalDue3d    ReminderType = "renewal_due_3d"
	ReminderRenewalDue1d    ReminderType = "renewal_due_1d"
	ReminderRenewalDueToday ReminderType = "renewal_due_today"
	ReminderRenewed         ReminderType = "renewed_successfully"
	ReminderPaymentFailed   ReminderType = "payment_failed"
	ReminderGraceEnding     ReminderType = "grace_ending"
	ReminderSubExpired      ReminderType = "subscription_expired"
	ReminderSubCanceled     ReminderType = "subscription_canceled"
)

type ReminderChannel string

const (
	ChannelEmail    ReminderChannel = "email"
	ChannelSMS      ReminderChannel = "sms"
	ChannelWhatsApp ReminderChannel = "whatsapp"
	ChannelPush     ReminderChannel = "push"
	ChannelInApp    ReminderChannel = "in_app"
)

type WebhookStatus string

const (
	WebhookPending   WebhookStatus = "pending"
	WebhookProcessed WebhookStatus = "processed"
	WebhookFailed    WebhookStatus = "failed"
	WebhookIgnored   WebhookStatus = "ignored"
)

type TaxType string

const (
	TaxCGSTS  TaxType = "cgst_sgst"
	TaxIGST   TaxType = "igst"
	TaxExempt TaxType = "exempt"
)

// ============================================================
// Features — the JSONB payload on plans
// ============================================================
//
// Feature flags are plan-level only, never per-company. If a customer needs
// a feature turned on, they upgrade (or you add a new plan with it enabled).
// Avoid "companies.features_override" — it defeats the pricing model.

type Features struct {
	QRScan           bool `json:"qr_scan"`
	LeakReport       bool `json:"leak_report"`
	ReorderAlerts    bool `json:"reorder_alerts"`
	WhatsAppShare    bool `json:"whatsapp_share"`
	MultiGodown      bool `json:"multi_godown"`
	VendorComparison bool `json:"vendor_comparison"`
	StockTake        bool `json:"stock_take"`
}

// FeatureKey is used by RequireFeature middleware and HasFeature helpers.
type FeatureKey string

const (
	FeatureQRScan           FeatureKey = "qr_scan"
	FeatureLeakReport       FeatureKey = "leak_report"
	FeatureReorderAlerts    FeatureKey = "reorder_alerts"
	FeatureWhatsAppShare    FeatureKey = "whatsapp_share"
	FeatureMultiGodown      FeatureKey = "multi_godown"
	FeatureVendorComparison FeatureKey = "vendor_comparison"
	FeatureStockTake        FeatureKey = "stock_take"
)

// HasFeature returns true if f[key] is enabled. Unknown keys return false
// (safer default — a typo in a feature name means "deny", not "allow").
func (f Features) HasFeature(key FeatureKey) bool {
	switch key {
	case FeatureQRScan:
		return f.QRScan
	case FeatureLeakReport:
		return f.LeakReport
	case FeatureReorderAlerts:
		return f.ReorderAlerts
	case FeatureWhatsAppShare:
		return f.WhatsAppShare
	case FeatureMultiGodown:
		return f.MultiGodown
	case FeatureVendorComparison:
		return f.VendorComparison
	case FeatureStockTake:
		return f.StockTake
	}
	return false
}

// ============================================================
// Domain models — 1:1 with tables
// ============================================================

// Plan — the pricing catalog row. Read-only from application code; admins
// change plans via direct SQL (or a future admin endpoint).
type Plan struct {
	Code                PlanCode  `json:"code"`
	Name                string    `json:"name"`
	Description         *string   `json:"description,omitempty"`
	PriceMonthlyINR     float64   `json:"price_monthly_inr"`
	PriceYearlyINR      float64   `json:"price_yearly_inr"`
	MaxUsers            int       `json:"max_users"`     // -1 = unlimited
	MaxLocations        int       `json:"max_locations"` // -1 = unlimited
	MaxItems            int       `json:"max_items"`     // -1 = unlimited
	TrialDays           int       `json:"trial_days"`
	Features            Features  `json:"features"`
	IsPublic            bool      `json:"is_public"`
	DisplayOrder        int       `json:"display_order"`
	IsActive            bool      `json:"is_active"`
	RazorpayPlanIDMonth *string   `json:"-"`
	RazorpayPlanIDYear  *string   `json:"-"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// IsUnlimited returns true if any of the three quota fields is -1.
func (p Plan) HasUnlimitedUsers() bool     { return p.MaxUsers == -1 }
func (p Plan) HasUnlimitedLocations() bool { return p.MaxLocations == -1 }
func (p Plan) HasUnlimitedItems() bool     { return p.MaxItems == -1 }

// Subscription — one row per continuous paid relationship.
//
// Invariants (enforced by DB):
//   - Exactly one active subscription per company (partial unique index)
//   - period_end > period_start (CHECK)
//   - price_locked_in is what the customer actually agreed to; plan changes
//     do NOT affect it until they renew/re-sign
type Subscription struct {
	SubscriptionID        uuid.UUID          `json:"subscription_id"`
	CompanyID             int64              `json:"-"`
	PlanCode              PlanCode           `json:"plan_code"`
	Status                SubscriptionStatus `json:"status"`
	BillingCycle          BillingCycle       `json:"billing_cycle"`
	DurationDays          int                `json:"duration_days"`
	PeriodStart           time.Time          `json:"period_start"`
	PeriodEnd             time.Time          `json:"period_end"`
	TrialStart            *time.Time         `json:"trial_start,omitempty"`
	TrialEnd              *time.Time         `json:"trial_end,omitempty"`
	PriceLockedIn         float64            `json:"price_locked_in"`
	Currency              string             `json:"currency"`
	AutoRenew             bool               `json:"auto_renew"`
	CancelAtPeriodEnd     bool               `json:"cancel_at_period_end"`
	CanceledAt            *time.Time         `json:"canceled_at,omitempty"`
	CancelReason          *string            `json:"cancel_reason,omitempty"`
	Gateway               *Gateway           `json:"gateway,omitempty"`
	GatewaySubscriptionID *string            `json:"-"`
	GatewayCustomerID     *string            `json:"-"`
	PaymentLink           *string            `json:"payment_link,omitempty"`
	CreatedAt             time.Time          `json:"created_at"`
	UpdatedAt             time.Time          `json:"updated_at"`
}

// DaysRemaining returns floor((period_end - now) / 24h). Negative if past.
func (s Subscription) DaysRemaining() int {
	d := time.Until(s.PeriodEnd)
	return int(d.Hours() / 24)
}

// IsInTrial returns true if status is trialing AND we haven't passed trial_end.
func (s Subscription) IsInTrial() bool {
	if s.Status != SubTrialing || s.TrialEnd == nil {
		return false
	}
	return time.Now().Before(*s.TrialEnd)
}

// IsUsable returns true if the subscription allows normal product use.
func (s Subscription) IsUsable() bool {
	if s.Status.IsActiveOrTrialing() {
		return true
	}
	// past_due within grace: still usable
	if s.Status == SubPastDue {
		return true
	}
	return false
}

// SubscriptionEvent — typed audit trail of state transitions.
// Separate from audit_log so it's queryable without JSONB parsing.
type SubscriptionEvent struct {
	EventID        uuid.UUID      `json:"event_id"`
	SubscriptionID uuid.UUID      `json:"subscription_id"`
	CompanyID      int64          `json:"-"`
	EventType      EventType      `json:"event_type"`
	FromStatus     *string        `json:"from_status,omitempty"`
	ToStatus       *string        `json:"to_status,omitempty"`
	FromPlanCode   *string        `json:"from_plan_code,omitempty"`
	ToPlanCode     *string        `json:"to_plan_code,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	ActorType      ActorType      `json:"actor_type"`
	ActorID        *uuid.UUID     `json:"actor_id,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

// SubscriptionInvoice — the bill for one billing period (or ad-hoc charge).
type SubscriptionInvoice struct {
	InvoiceID      uuid.UUID     `json:"invoice_id"`
	CompanyID      int64         `json:"-"`
	SubscriptionID *uuid.UUID    `json:"subscription_id,omitempty"`
	InvoiceNumber  string        `json:"invoice_number"`
	InvoiceDate    time.Time     `json:"invoice_date"`
	PeriodStart    *time.Time    `json:"period_start,omitempty"`
	PeriodEnd      *time.Time    `json:"period_end,omitempty"`
	Currency       string        `json:"currency"`
	Subtotal       float64       `json:"subtotal"`
	DiscountAmount float64       `json:"discount_amount"`
	TaxAmount      float64       `json:"tax_amount"`
	Total          float64       `json:"total"`
	Status         InvoiceStatus `json:"status"`
	IssuedAt       *time.Time    `json:"issued_at,omitempty"`
	DueAt          *time.Time    `json:"due_at,omitempty"`
	PaidAt         *time.Time    `json:"paid_at,omitempty"`
	VoidedAt       *time.Time    `json:"voided_at,omitempty"`
	CustomerGSTIN  *string       `json:"customer_gstin,omitempty"`
	PlaceOfSupply  *string       `json:"place_of_supply,omitempty"`
	TaxType        *TaxType      `json:"tax_type,omitempty"`
	PDFURL         *string       `json:"pdf_url,omitempty"`
	Notes          *string       `json:"notes,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at"`
}

func (i SubscriptionInvoice) IsPaid() bool { return i.Status == InvoicePaid }

// IsOverdue returns true if status is open AND due date has passed.
func (i SubscriptionInvoice) IsOverdue() bool {
	if i.Status != InvoiceOpen || i.DueAt == nil {
		return false
	}
	return time.Now().After(*i.DueAt)
}

// InvoiceItem — one line on an invoice. quantity is NUMERIC for proration.
type InvoiceItem struct {
	ItemID      uuid.UUID  `json:"item_id"`
	InvoiceID   uuid.UUID  `json:"invoice_id"`
	Description string     `json:"description"`
	PlanCode    *PlanCode  `json:"plan_code,omitempty"`
	Quantity    float64    `json:"quantity"`
	UnitPrice   float64    `json:"unit_price"`
	Amount      float64    `json:"amount"`
	TaxRate     float64    `json:"tax_rate"`
	TaxAmount   float64    `json:"tax_amount"`
	PeriodStart *time.Time `json:"period_start,omitempty"`
	PeriodEnd   *time.Time `json:"period_end,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// Payment — one payment attempt against one invoice.
//
// UNIQUE (gateway, gateway_payment_id) enforces idempotency at DB level:
// a Razorpay webhook retry cannot create a second payment row for the
// same transaction.
type Payment struct {
	PaymentID        uuid.UUID      `json:"payment_id"`
	CompanyID        int64          `json:"-"`
	InvoiceID        *uuid.UUID     `json:"invoice_id,omitempty"`
	Amount           float64        `json:"amount"`
	Currency         string         `json:"currency"`
	Status           PaymentStatus  `json:"status"`
	Method           *PaymentMethod `json:"method,omitempty"`
	Gateway          *Gateway       `json:"gateway,omitempty"`
	GatewayOrderID   *string        `json:"-"`
	GatewayPaymentID *string        `json:"-"`
	GatewaySignature *string        `json:"-"`
	GatewayResponse  map[string]any `json:"-"`
	ReferenceNumber  *string        `json:"reference_number,omitempty"`
	Notes            *string        `json:"notes,omitempty"`
	InitiatedAt      time.Time      `json:"initiated_at"`
	PaidAt           *time.Time     `json:"paid_at,omitempty"`
	RefundedAt       *time.Time     `json:"refunded_at,omitempty"`
	RefundReason     *string        `json:"refund_reason,omitempty"`
	RecordedBy       *uuid.UUID     `json:"recorded_by,omitempty"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
}

// Refund — separate entity, not a mutation of payments.
// Its own gateway ID, its own audit trail.
type Refund struct {
	RefundID        uuid.UUID      `json:"refund_id"`
	PaymentID       uuid.UUID      `json:"payment_id"`
	CompanyID       int64          `json:"-"`
	Amount          float64        `json:"amount"`
	Reason          string         `json:"reason"`
	Status          RefundStatus   `json:"status"`
	GatewayRefundID *string        `json:"-"`
	GatewayResponse map[string]any `json:"-"`
	InitiatedBy     *uuid.UUID     `json:"initiated_by,omitempty"`
	ProcessedAt     *time.Time     `json:"processed_at,omitempty"`
	CreatedAt       time.Time      `json:"created_at"`
}

// Coupon — promo code. discount_value is percentage (1-100) or fixed INR.
type Coupon struct {
	CouponID            uuid.UUID     `json:"coupon_id"`
	Code                string        `json:"code"`
	Description         *string       `json:"description,omitempty"`
	DiscountType        DiscountType  `json:"discount_type"`
	DiscountValue       float64       `json:"discount_value"`
	MaxRedemptions      *int          `json:"max_redemptions,omitempty"`
	CurrentRedemptions  int           `json:"current_redemptions"`
	ValidFrom           time.Time     `json:"valid_from"`
	ValidUntil          *time.Time    `json:"valid_until,omitempty"`
	ApplicablePlanCodes []string      `json:"applicable_plan_codes,omitempty"`
	MinBillingCycle     *BillingCycle `json:"min_billing_cycle,omitempty"`
	DurationMonths      *int          `json:"duration_months,omitempty"`
	IsActive            bool          `json:"is_active"`
	CreatedAt           time.Time     `json:"created_at"`
	UpdatedAt           time.Time     `json:"updated_at"`
}

// IsValidNow returns true if the coupon can currently be redeemed.
func (c Coupon) IsValidNow() bool {
	if !c.IsActive {
		return false
	}
	now := time.Now()
	if now.Before(c.ValidFrom) {
		return false
	}
	if c.ValidUntil != nil && now.After(*c.ValidUntil) {
		return false
	}
	if c.MaxRedemptions != nil && c.CurrentRedemptions >= *c.MaxRedemptions {
		return false
	}
	return true
}

// AppliesToPlan returns true if the coupon can be used for planCode.
// Empty ApplicablePlanCodes means "all plans".
func (c Coupon) AppliesToPlan(planCode PlanCode) bool {
	if len(c.ApplicablePlanCodes) == 0 {
		return true
	}
	for _, p := range c.ApplicablePlanCodes {
		if p == string(planCode) {
			return true
		}
	}
	return false
}

// ApplyToPrice returns the discounted price for a given amount.
func (c Coupon) ApplyToPrice(price float64) float64 {
	switch c.DiscountType {
	case DiscountPercent:
		return price - (price * c.DiscountValue / 100)
	case DiscountFixedAmount:
		result := price - c.DiscountValue
		if result < 0 {
			return 0
		}
		return result
	}
	return price
}

// CouponRedemption — one row per (coupon, company) pair. UNIQUE constraint
// prevents double-redemption regardless of application bugs.
type CouponRedemption struct {
	RedemptionID    uuid.UUID  `json:"redemption_id"`
	CouponID        uuid.UUID  `json:"coupon_id"`
	CompanyID       int64      `json:"-"`
	SubscriptionID  *uuid.UUID `json:"subscription_id,omitempty"`
	InvoiceID       *uuid.UUID `json:"invoice_id,omitempty"`
	DiscountApplied float64    `json:"discount_applied"`
	RedeemedAt      time.Time  `json:"redeemed_at"`
}

// SubscriptionReminder — scheduled outbound message.
//
// UNIQUE (subscription_id, reminder_type) ensures "trial_ending_7d" fires
// exactly once per subscription — even if the cron job is retried 12 times.
type SubscriptionReminder struct {
	ReminderID     uuid.UUID        `json:"reminder_id"`
	CompanyID      int64            `json:"-"`
	SubscriptionID *uuid.UUID       `json:"subscription_id,omitempty"`
	ReminderType   ReminderType     `json:"reminder_type"`
	ScheduledFor   time.Time        `json:"scheduled_for"`
	SentAt         *time.Time       `json:"sent_at,omitempty"`
	Channel        *ReminderChannel `json:"channel,omitempty"`
	Recipient      *string          `json:"recipient,omitempty"`
	Subject        *string          `json:"subject,omitempty"`
	Body           *string          `json:"body,omitempty"`
	Error          *string          `json:"error,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
}

// WebhookEvent — gateway callback, stored raw for debugging and idempotency.
//
// UNIQUE (gateway, gateway_event_id) ensures a retry from Razorpay only
// processes once.
type WebhookEvent struct {
	EventID        uuid.UUID      `json:"event_id"`
	Gateway        Gateway        `json:"gateway"`
	GatewayEventID string         `json:"gateway_event_id"`
	EventType      string         `json:"event_type"`
	Payload        map[string]any `json:"-"`
	Status         WebhookStatus  `json:"status"`
	Error          *string        `json:"error,omitempty"`
	RetryCount     int            `json:"retry_count"`
	ReceivedAt     time.Time      `json:"received_at"`
	ProcessedAt    *time.Time     `json:"processed_at,omitempty"`
}

// BillingContact — the finance person who receives invoices.
// Distinct from companies.contact_* which is the sales contact.
type BillingContact struct {
	ContactID uuid.UUID `json:"contact_id"`
	CompanyID int64     `json:"-"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Phone     *string   `json:"phone,omitempty"`
	GSTIN     *string   `json:"gstin,omitempty"`
	IsPrimary bool      `json:"is_primary"`
	CreatedAt time.Time `json:"created_at"`
}
