
package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type PaymentService struct {
	db           *db.Client
	invRepo      *InvoiceRepository
	payRepo      *PaymentRepository
	subRepo      *SubscriptionRepository
	planRepo     *PlanRepository
	couponSvc    *CouponService
	audit        *audit.Service
	rzpKeyID     string
	rzpKeySecret string
	log          *slog.Logger
}

func NewPaymentService(
	db *db.Client,
	invRepo *InvoiceRepository,
	payRepo *PaymentRepository,
	subRepo *SubscriptionRepository,
	planRepo *PlanRepository,
	couponSvc *CouponService,
	auditSvc *audit.Service,
	log *slog.Logger,
) *PaymentService {
	return &PaymentService{
		db:        db,
		invRepo:   invRepo,
		payRepo:   payRepo,
		subRepo:   subRepo,
		planRepo:  planRepo,
		couponSvc: couponSvc,
		audit:     auditSvc,
		log:       log,
	}
}

func (s *PaymentService) SetRazorpayKeys(keyID, keySecret string) {
	s.rzpKeyID = strings.TrimSpace(keyID)
	s.rzpKeySecret = strings.TrimSpace(keySecret)
}

type CreateInvoiceInput struct {
	CompanyID      int64
	SubscriptionID *uuid.UUID
	PlanCode       *PlanCode
	BillingCycle   BillingCycle
	Description    string
	Quantity       float64 // defaults to 1 if <= 0
	UnitPrice      float64 // defaults to Subtotal/Quantity if <= 0
	Subtotal       float64
	CouponCode     string
	TaxRate        float64
	TaxType        *TaxType
	CustomerGSTIN  *string
	PlaceOfSupply  *string
	Notes          *string
	PeriodStart    *time.Time
	PeriodEnd      *time.Time
	DueDays        int
	IssueNow       bool
}

func (s *PaymentService) CreateInvoice(
	ctx context.Context,
	in CreateInvoiceInput,
	actor auth.Actor,
	ip, ua string,
) (*SubscriptionInvoice, []*InvoiceItem, error) {
	if in.Subtotal < 0 {
		return nil, nil, apperr.Validation("INVALID_SUBTOTAL", "subtotal must be >= 0")
	}
	if in.Description == "" {
		return nil, nil, apperr.Validation("MISSING_DESCRIPTION", "description is required")
	}
	if in.TaxType != nil && *in.TaxType != TaxCGSTS && *in.TaxType != TaxIGST && *in.TaxType != TaxExempt {
		return nil, nil, apperr.Validation("INVALID_TAX_TYPE", "tax_type must be cgst_sgst, igst, or exempt")
	}
	if in.TaxType != nil && *in.TaxType == TaxExempt {
		in.TaxRate = 0
	} else if in.TaxRate < 0 || in.TaxRate > 100 {
		return nil, nil, apperr.Validation("INVALID_TAX_RATE", "tax_rate must be between 0 and 100")
	}
	if in.DueDays <= 0 {
		in.DueDays = 7
	}

	qty := in.Quantity
	if qty <= 0 {
		qty = 1
	}
	unitPrice := in.UnitPrice
	if unitPrice <= 0 {
		unitPrice = round2(in.Subtotal / qty)
	}

	var (
		inv   *SubscriptionInvoice
		items []*InvoiceItem
	)
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		now := time.Now().UTC()
		invNum, err := s.invRepo.NextInvoiceNumber(ctx, tx, in.CompanyID, now)
		if err != nil {
			return err
		}

		var (
			coupon         *Coupon
			discountAmount float64
		)
		if in.CouponCode != "" {
			var pc PlanCode
			if in.PlanCode != nil {
				pc = *in.PlanCode
			}
			cycle := in.BillingCycle
			if cycle == "" {
				cycle = CycleMonthly
			}
			coupon, discountAmount, err = s.couponSvc.EvaluateInTx(ctx, tx, in.CompanyID, in.CouponCode, pc, cycle, in.Subtotal)
			if err != nil {
				return err
			}
		}

		taxable := math.Max(0, round2(in.Subtotal-discountAmount))
		taxAmount := round2(taxable * in.TaxRate / 100.0)
		total := round2(taxable + taxAmount)

		status := InvoiceDraft
		var issuedAt, dueAt *time.Time
		if in.IssueNow {
			status = InvoiceOpen
			issuedAt = &now
			d := now.AddDate(0, 0, in.DueDays)
			dueAt = &d
		}

		inv, err = s.invRepo.Create(ctx, tx, CreateInvoiceParams{
			CompanyID:      in.CompanyID,
			SubscriptionID: in.SubscriptionID,
			InvoiceNumber:  invNum,
			InvoiceDate:    now,
			PeriodStart:    in.PeriodStart,
			PeriodEnd:      in.PeriodEnd,
			Currency:       "INR",
			Subtotal:       round2(in.Subtotal),
			DiscountAmount: discountAmount,
			TaxAmount:      taxAmount,
			Total:          total,
			Status:         status,
			IssuedAt:       issuedAt,
			DueAt:          dueAt,
			CustomerGSTIN:  in.CustomerGSTIN,
			PlaceOfSupply:  in.PlaceOfSupply,
			TaxType:        in.TaxType,
			Notes:          in.Notes,
			Items: []CreateInvoiceItemParams{
				{
					Description: in.Description,
					PlanCode:    in.PlanCode,
					Quantity:    qty,
					UnitPrice:   round2(unitPrice),
					Amount:      round2(in.Subtotal),
					TaxRate:     in.TaxRate,
					TaxAmount:   taxAmount,
					PeriodStart: in.PeriodStart,
					PeriodEnd:   in.PeriodEnd,
				},
			},
		})
		if err != nil {
			return err
		}

		if coupon != nil {
			if _, err := s.couponSvc.RecordRedemptionInTx(
				ctx, tx, coupon.CouponID, in.CompanyID, in.SubscriptionID, &inv.InvoiceID, discountAmount,
			); err != nil {
				return err
			}
		}

		items, err = s.invRepo.ListItems(ctx, tx, inv.InvoiceID)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "invoice.create",
			EntityType: "subscription_invoice",
			EntityID:   inv.InvoiceID.String(),
			CompanyID:  &in.CompanyID,
			Actor:      actor,
			After:      auditJSONAny(inv),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return inv, items, err
}

func (s *PaymentService) GetInvoice(ctx context.Context, companyID int64, invoiceID uuid.UUID) (*SubscriptionInvoice, []*InvoiceItem, error) {
	inv, err := s.invRepo.GetByID(ctx, s.db.DBTX(), invoiceID)
	if err != nil {
		return nil, nil, err
	}
	if inv.CompanyID != companyID {
		return nil, nil, ErrInvoiceNotFound
	}
	items, err := s.invRepo.ListItems(ctx, s.db.DBTX(), inv.InvoiceID)
	if err != nil {
		return nil, nil, err
	}
	return inv, items, nil
}

func (s *PaymentService) ListInvoices(ctx context.Context, companyID int64, limit, offset int) ([]*SubscriptionInvoice, int64, error) {
	return s.invRepo.ListByCompanyID(ctx, s.db.DBTX(), companyID, limit, offset)
}

type RecordManualPaymentInput struct {
	CompanyID         int64
	InvoiceID         *uuid.UUID
	Amount            float64
	Method            PaymentMethod
	ReferenceNumber   *string
	Notes             *string
	PaidAt            *time.Time
	RenewSubscription bool
}

func (s *PaymentService) RecordManualPayment(
	ctx context.Context,
	in RecordManualPaymentInput,
	actor auth.Actor,
	ip, ua string,
) (*Payment, error) {
	if in.Amount <= 0 {
		return nil, apperr.Validation("INVALID_AMOUNT", "amount must be > 0")
	}
	if !in.Method.Valid() {
		return nil, apperr.Validation("INVALID_METHOD", "invalid payment method")
	}

	paidAt := time.Now().UTC()
	if in.PaidAt != nil {
		paidAt = in.PaidAt.UTC()
	}

	var pay *Payment
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if in.InvoiceID != nil {
			inv, err := s.invRepo.GetByIDForUpdate(ctx, tx, *in.InvoiceID)
			if err != nil {
				return err
			}
			if inv.CompanyID != in.CompanyID {
				return ErrInvoiceNotFound
			}
			if inv.Status == InvoicePaid {
				return ErrInvoiceAlreadyPaid
			}
			if inv.Status == InvoiceVoid {
				return ErrInvoiceNotPayable
			}
			if in.Amount+0.01 < inv.Total {
				return apperr.Validation("UNDERPAYMENT",
					fmt.Sprintf("payment amount %.2f is less than invoice total %.2f", in.Amount, inv.Total))
			}
			if err := s.invRepo.MarkPaid(ctx, tx, inv.InvoiceID, paidAt); err != nil {
				return err
			}
		}

		method := in.Method
		adminID := actor.AdminID
		var err error
		pay, err = s.payRepo.Create(ctx, tx, CreatePaymentParams{
			CompanyID:       in.CompanyID,
			InvoiceID:       in.InvoiceID,
			Amount:          round2(in.Amount),
			Currency:        "INR",
			Status:          PaymentSucceeded,
			Method:          &method,
			ReferenceNumber: in.ReferenceNumber,
			Notes:           in.Notes,
			InitiatedAt:     paidAt,
			PaidAt:          &paidAt,
			RecordedBy:      &adminID,
		})
		if err != nil {
			return err
		}

		if in.RenewSubscription {
			if err := s.activateOrExtendSubInTx(ctx, tx, in.CompanyID, pay.PaymentID, in.Amount, ActorAdmin, &adminID, in.InvoiceID); err != nil {
				return err
			}
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "payment.record_manual",
			EntityType: "payment",
			EntityID:   pay.PaymentID.String(),
			CompanyID:  &in.CompanyID,
			Actor:      actor,
			After:      auditJSONAny(pay),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return pay, err
}

func (s *PaymentService) ListPayments(ctx context.Context, companyID int64, limit, offset int) ([]*Payment, int64, error) {
	return s.payRepo.ListByCompanyID(ctx, s.db.DBTX(), companyID, limit, offset)
}

func (s *PaymentService) RefundPayment(
	ctx context.Context,
	companyID int64,
	paymentID uuid.UUID,
	amount float64,
	reason string,
	actor auth.Actor,
	ip, ua string,
) (*Refund, error) {
	if amount <= 0 {
		return nil, apperr.Validation("INVALID_AMOUNT", "refund amount must be > 0")
	}
	if reason == "" {
		return nil, apperr.Validation("MISSING_REASON", "refund reason is required")
	}

	var rf *Refund
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		pay, err := s.payRepo.GetByIDForUpdate(ctx, tx, paymentID)
		if err != nil {
			return err
		}
		if pay.CompanyID != companyID {
			return ErrPaymentNotFound
		}

		now := time.Now().UTC()
		adminID := actor.AdminID
		rf, err = s.payRepo.CreateRefundInTx(ctx, tx, CreateRefundParams{
			PaymentID:   paymentID,
			CompanyID:   companyID,
			Amount:      round2(amount),
			Reason:      reason,
			Status:      RefundSucceeded,
			InitiatedBy: &adminID,
			ProcessedAt: &now,
		})
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "payment.refund",
			EntityType: "refund",
			EntityID:   rf.RefundID.String(),
			CompanyID:  &companyID,
			Actor:      actor,
			After:      auditJSONAny(rf),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return rf, err
}

// ============================================================
// Razorpay Checkout (Per-Godown Location Pricing)
// ============================================================

func (s *PaymentService) CreateRazorpayCheckout(
	ctx context.Context,
	companyID int64,
	req StoreCheckoutRequest,
	actor auth.Actor,
	ip, ua string,
) (*StoreCheckoutResponse, error) {
	pc := PlanCode(strings.TrimSpace(req.PlanCode))
	if pc == "" {
		pc = PlanStore
	}
	if pc != PlanStore {
		return nil, apperr.Validation("INVALID_PLAN", "plan_code must be store")
	}
	cycle := BillingCycle(strings.TrimSpace(req.BillingCycle))
	if cycle == "" {
		cycle = CycleMonthly
	}
	if !cycle.Valid() {
		return nil, apperr.Validation("INVALID_BILLING_CYCLE", "billing_cycle must be monthly or yearly")
	}

	var (
		planName           string
		pricingModel       string
		monthlyPrice       float64
		yearlyPrice        float64
		companyUUID        uuid.UUID
		purchasedLocations int
		activeLocations    int
	)
	if err := s.db.DBTX().QueryRow(ctx, `
		SELECT name, pricing_model, price_monthly_inr, price_yearly_inr
		FROM plans
		WHERE code = $1 AND is_active = true
	`, string(pc)).Scan(&planName, &pricingModel, &monthlyPrice, &yearlyPrice); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPlanNotFound
		}
		return nil, err
	}
	if err := s.db.DBTX().QueryRow(ctx, `
		SELECT c.company_uuid, c.purchased_locations,
		       (SELECT COUNT(*)::int FROM company_locations cl WHERE cl.company_id = c.id AND cl.active = true)
		FROM companies c
		WHERE c.id = $1
	`, companyID).Scan(&companyUUID, &purchasedLocations, &activeLocations); err != nil {
		return nil, ErrCompanyNotFound
	}

	locQty := req.LocationQuantity
	if locQty <= 0 {
		locQty = purchasedLocations
		if locQty < 1 {
			locQty = 1
		}
	}
	if locQty < activeLocations {
		return nil, apperr.Conflict("ACTIVE_LOCATIONS_EXCEED_QUOTA",
			fmt.Sprintf("you have %d active godowns; deactivate godowns or choose at least %d godowns", activeLocations, activeLocations))
	}

	unitPrice := monthlyPrice
	if cycle == CycleYearly {
		unitPrice = yearlyPrice
	}
	subtotal := round2(unitPrice)
	if pricingModel == "per_location" {
		subtotal = round2(unitPrice * float64(locQty))
	}

	var subID *uuid.UUID
	if sub, err := s.subRepo.GetActiveByCompanyID(ctx, s.db.DBTX(), companyID); err == nil {
		subID = &sub.SubscriptionID
	}

	now := time.Now().UTC()
	pEnd := now.AddDate(0, 0, cycle.Days())
	desc := fmt.Sprintf("%s — %d godown(s) (%s)", planName, locQty, string(cycle))
	exempt := TaxExempt

	inv, _, err := s.CreateInvoice(ctx, CreateInvoiceInput{
		CompanyID:      companyID,
		SubscriptionID: subID,
		PlanCode:       &pc,
		BillingCycle:   cycle,
		Description:    desc,
		Quantity:       float64(locQty),
		UnitPrice:      round2(unitPrice),
		Subtotal:       subtotal,
		CouponCode:     strings.TrimSpace(req.CouponCode),
		TaxRate:        0,
		TaxType:        &exempt,
		PeriodStart:    &now,
		PeriodEnd:      &pEnd,
		DueDays:        1,
		IssueNow:       true,
	}, actor, ip, ua)
	if err != nil {
		return nil, err
	}

	// 100% coupon discount — activate immediately without calling Razorpay
	if inv.Total <= 0 {
		if err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
			if err := s.invRepo.MarkPaid(ctx, tx, inv.InvoiceID, now); err != nil {
				return err
			}
			return s.activateOrExtendSubInTx(ctx, tx, companyID, uuid.Nil, 0, ActorCustomer, &actor.UserID, &inv.InvoiceID)
		}); err != nil {
			return nil, err
		}
		return &StoreCheckoutResponse{
			FreeActivation: true,
			AmountPaise:    0,
			Currency:       "INR",
			InvoiceID:      inv.InvoiceID,
			InvoiceNumber:  inv.InvoiceNumber,
			PlanCode:       string(pc),
			BillingCycle:   string(cycle),
			Subtotal:       inv.Subtotal,
			DiscountAmount: inv.DiscountAmount,
			TaxAmount:      inv.TaxAmount,
			Total:          inv.Total,
		}, nil
	}

	if s.rzpKeyID == "" || s.rzpKeySecret == "" {
		return nil, apperr.Validation("RAZORPAY_NOT_CONFIGURED", "Razorpay payment gateway keys are not configured on server")
	}

	amountPaise := int64(math.Round(inv.Total * 100))
	order, err := createRazorpayOrder(ctx, s.rzpKeyID, s.rzpKeySecret, amountPaise, "INR", inv.InvoiceNumber, map[string]string{
		"company_id":        fmt.Sprintf("%d", companyID),
		"company_uuid":      companyUUID.String(),
		"invoice_id":        inv.InvoiceID.String(),
		"plan_code":         string(pc),
		"billing_cycle":     string(cycle),
		"location_quantity": fmt.Sprintf("%d", locQty),
	})
	if err != nil {
		return nil, apperr.Internal(err)
	}

	gw := GatewayRazorpay
	if _, err := s.payRepo.Create(ctx, s.db.DBTX(), CreatePaymentParams{
		CompanyID:      companyID,
		InvoiceID:      &inv.InvoiceID,
		Amount:         inv.Total,
		Currency:       "INR",
		Status:         PaymentCreated,
		Gateway:        &gw,
		GatewayOrderID: &order.ID,
		InitiatedAt:    now,
	}); err != nil {
		return nil, err
	}

	return &StoreCheckoutResponse{
		KeyID:          s.rzpKeyID,
		OrderID:        order.ID,
		AmountPaise:    amountPaise,
		Currency:       "INR",
		InvoiceID:      inv.InvoiceID,
		InvoiceNumber:  inv.InvoiceNumber,
		PlanCode:       string(pc),
		BillingCycle:   string(cycle),
		Subtotal:       inv.Subtotal,
		DiscountAmount: inv.DiscountAmount,
		TaxAmount:      inv.TaxAmount,
		Total:          inv.Total,
	}, nil
}

func (s *PaymentService) VerifyRazorpayPayment(
	ctx context.Context,
	companyID int64,
	req VerifyRazorpayRequest,
	actor auth.Actor,
	ip, ua string,
) (*Payment, error) {
	if s.rzpKeySecret == "" {
		return nil, apperr.Validation("RAZORPAY_NOT_CONFIGURED", "Razorpay secret not configured")
	}
	if !verifyRazorpayPaymentSignature(req.RazorpayOrderID, req.RazorpayPaymentID, req.RazorpaySignature, s.rzpKeySecret) {
		return nil, ErrInvalidWebhookSignature
	}

	var pay *Payment
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		existing, err := s.payRepo.GetByGatewayOrderIDForUpdate(ctx, tx, GatewayRazorpay, req.RazorpayOrderID)
		if err != nil {
			return err
		}
		if existing.CompanyID != companyID {
			return ErrPaymentNotFound
		}
		if existing.Status == PaymentSucceeded {
			pay = existing
			return nil
		}

		now := time.Now().UTC()
		if err := s.payRepo.UpdateStatus(ctx, tx, existing.PaymentID, UpdatePaymentStatusParams{
			Status:           PaymentSucceeded,
			GatewayPaymentID: &req.RazorpayPaymentID,
			GatewaySignature: &req.RazorpaySignature,
			PaidAt:           &now,
		}); err != nil {
			return err
		}

		if existing.InvoiceID != nil {
			if err := s.invRepo.MarkPaid(ctx, tx, *existing.InvoiceID, now); err != nil && !errors.Is(err, ErrInvoiceAlreadyPaid) {
				return err
			}
		}

		if err := s.activateOrExtendSubInTx(
			ctx, tx, companyID, existing.PaymentID, existing.Amount, ActorCustomer, &actor.UserID, existing.InvoiceID,
		); err != nil {
			return err
		}

		pay, err = s.payRepo.GetByID(ctx, tx, existing.PaymentID)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "payment.razorpay_verified",
			EntityType: "payment",
			EntityID:   pay.PaymentID.String(),
			CompanyID:  &companyID,
			Actor:      actor,
			After:      auditJSONAny(pay),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return pay, err
}

// ============================================================
// Subscription activation / renewal / location quantity sync
// ============================================================

func (s *PaymentService) activateOrExtendSubInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	paymentID uuid.UUID,
	amount float64,
	actorType ActorType,
	actorID *uuid.UUID,
	invoiceID *uuid.UUID,
) error {
	var (
		targetPlan      *PlanCode
		targetCycle     *BillingCycle
		targetQty       *int
		targetUnitPrice *float64
	)
	if invoiceID != nil {
		if items, err := s.invRepo.ListItems(ctx, tx, *invoiceID); err == nil && len(items) > 0 {
			if items[0].PlanCode != nil {
				pc := *items[0].PlanCode
				targetPlan = &pc
			}
			c := CycleMonthly
			if items[0].PeriodStart != nil && items[0].PeriodEnd != nil && items[0].PeriodEnd.Sub(*items[0].PeriodStart) > 60*24*time.Hour {
				c = CycleYearly
			}
			targetCycle = &c

			q := int(math.Round(items[0].Quantity))
			if q < 1 {
				q = 1
			}
			targetQty = &q

			up := items[0].UnitPrice
			targetUnitPrice = &up
		}
	}

	now := time.Now().UTC()
	sub, err := s.subRepo.GetActiveByCompanyIDForUpdate(ctx, tx, companyID)
	if errors.Is(err, ErrNoActiveSubscription) {
		if targetPlan == nil {
			return nil
		}
		cycle := CycleMonthly
		if targetCycle != nil {
			cycle = *targetCycle
		}
		qty := 1
		if targetQty != nil {
			qty = *targetQty
		}
		unitPrice := round2(amount / float64(qty))
		if targetUnitPrice != nil && *targetUnitPrice > 0 {
			unitPrice = *targetUnitPrice
		}

		newEnd := now.AddDate(0, 0, cycle.Days())
		created, cErr := s.subRepo.Create(ctx, tx, CreateSubscriptionParams{
			CompanyID:         companyID,
			PlanCode:          *targetPlan,
			Status:            SubActive,
			BillingCycle:      cycle,
			DurationDays:      cycle.Days(),
			PeriodStart:       now,
			PeriodEnd:         newEnd,
			LocationQuantity:  qty,
			UnitPriceLockedIn: unitPrice,
			PriceLockedIn:     amount,
			Currency:          "INR",
			AutoRenew:         false,
		})
		if cErr != nil {
			return cErr
		}
		if sErr := s.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
			CompanyID:          companyID,
			SubscriptionID:     &created.SubscriptionID,
			PlanCode:           string(created.PlanCode),
			SubscriptionStatus: string(SubActive),
			Status:             "active",
			PeriodStart:        &now,
			PeriodEnd:          &newEnd,
			PurchasedLocations: &qty,
		}); sErr != nil {
			return sErr
		}
		return s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
			SubscriptionID:     created.SubscriptionID,
			CompanyID:          companyID,
			EventType:          EventPaymentSucceeded,
			ToStatus:           strPtr(string(SubActive)),
			ToPlanCode:         strPtr(string(created.PlanCode)),
			ToLocationQuantity: &qty,
			Metadata: map[string]any{
				"payment_id":        paymentID.String(),
				"amount":            amount,
				"location_quantity": qty,
				"unit_price":        unitPrice,
			},
			ActorType: actorType,
			ActorID:   actorID,
		})
	}
	if err != nil {
		return err
	}

	effPlan := sub.PlanCode
	if targetPlan != nil {
		effPlan = *targetPlan
	}
	effCycle := sub.BillingCycle
	if targetCycle != nil {
		effCycle = *targetCycle
	}
	oldQty := sub.LocationQuantity
	if oldQty < 1 {
		oldQty = 1
	}
	effQty := oldQty
	if targetQty != nil {
		effQty = *targetQty
	}
	effUnitPrice := sub.UnitPriceLockedIn
	if targetUnitPrice != nil && *targetUnitPrice > 0 {
		effUnitPrice = *targetUnitPrice
	}

	var newStart, newEnd time.Time
	switch sub.Status {
	case SubTrialing, SubPastDue:
		newStart = now
		newEnd = now.AddDate(0, 0, effCycle.Days())
	case SubActive:
		base := sub.PeriodEnd
		if now.After(base) || effPlan != sub.PlanCode {
			base = now
		}
		newStart = sub.PeriodStart
		newEnd = base.AddDate(0, 0, effCycle.Days())
	}

	active := SubActive
	cancelFalse := false
	days := effCycle.Days()
	if err := s.subRepo.Update(ctx, tx, sub.SubscriptionID, UpdateSubscriptionParams{
		PlanCode:          &effPlan,
		BillingCycle:      &effCycle,
		DurationDays:      &days,
		Status:            &active,
		PeriodStart:       &newStart,
		PeriodEnd:         &newEnd,
		LocationQuantity:  &effQty,
		UnitPriceLockedIn: &effUnitPrice,
		PriceLockedIn:     &amount,
		CancelAtPeriodEnd: &cancelFalse,
	}); err != nil {
		return err
	}

	if err := s.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
		CompanyID:          companyID,
		SubscriptionID:     &sub.SubscriptionID,
		PlanCode:           string(effPlan),
		SubscriptionStatus: string(SubActive),
		Status:             "active",
		PeriodStart:        &newStart,
		PeriodEnd:          &newEnd,
		GracePeriodEndsAt:  nil,
		PurchasedLocations: &effQty,
	}); err != nil {
		return err
	}

	if err := s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
		SubscriptionID:       sub.SubscriptionID,
		CompanyID:            companyID,
		EventType:            EventPaymentSucceeded,
		FromStatus:           strPtr(string(sub.Status)),
		ToStatus:             strPtr(string(SubActive)),
		FromPlanCode:         strPtr(string(sub.PlanCode)),
		ToPlanCode:           strPtr(string(effPlan)),
		FromLocationQuantity: &oldQty,
		ToLocationQuantity:   &effQty,
		Metadata: map[string]any{
			"payment_id":        paymentID.String(),
			"amount":            amount,
			"location_quantity": effQty,
			"unit_price":        effUnitPrice,
			"new_period_end":    newEnd,
		},
		ActorType: actorType,
		ActorID:   actorID,
	}); err != nil {
		return err
	}

	if effQty != oldQty {
		qtyEvt := EventLocationsAdded
		if effQty < oldQty {
			qtyEvt = EventLocationsRemoved
		}
		return s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
			SubscriptionID:       sub.SubscriptionID,
			CompanyID:            companyID,
			EventType:            qtyEvt,
			FromStatus:           strPtr(string(sub.Status)),
			ToStatus:             strPtr(string(SubActive)),
			FromPlanCode:         strPtr(string(sub.PlanCode)),
			ToPlanCode:           strPtr(string(effPlan)),
			FromLocationQuantity: &oldQty,
			ToLocationQuantity:   &effQty,
			Metadata: map[string]any{
				"payment_id": paymentID.String(),
			},
			ActorType: actorType,
			ActorID:   actorID,
		})
	}
	return nil
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
