package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type PaymentService struct {
	db        *db.Client
	invRepo   *InvoiceRepository
	payRepo   *PaymentRepository
	subRepo   *SubscriptionRepository
	planRepo  *PlanRepository
	couponSvc *CouponService
	audit     *audit.Service
	log       *slog.Logger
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

type CreateInvoiceInput struct {
	CompanyID      int64
	SubscriptionID *uuid.UUID
	PlanCode       *PlanCode
	BillingCycle   BillingCycle
	Description    string
	Subtotal       float64
	CouponCode     string
	TaxRate        float64 // e.g. 18.0 for 18% GST; 0 if tax_type == exempt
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
					Quantity:    1,
					UnitPrice:   round2(in.Subtotal),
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
			if err := s.activateOrExtendSubInTx(ctx, tx, in.CompanyID, pay.PaymentID, in.Amount, ActorAdmin, &adminID); err != nil {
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

// activateOrExtendSubInTx activates or renews the company's current active/trialing/past_due
// subscription upon successful payment, clearing any scheduled cancellation or grace period.
func (s *PaymentService) activateOrExtendSubInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	paymentID uuid.UUID,
	amount float64,
	actorType ActorType,
	actorID *uuid.UUID,
) error {
	sub, err := s.subRepo.GetActiveByCompanyIDForUpdate(ctx, tx, companyID)
	if err != nil {
		if errors.Is(err, ErrNoActiveSubscription) {
			return nil // payment recorded without an active subscription row
		}
		return err
	}

	now := time.Now().UTC()
	var newStart, newEnd time.Time
	switch sub.Status {
	case SubTrialing, SubPastDue:
		newStart = now
		newEnd = now.AddDate(0, 0, sub.BillingCycle.Days())
	case SubActive:
		base := sub.PeriodEnd
		if now.After(base) {
			base = now
		}
		newStart = sub.PeriodStart
		newEnd = base.AddDate(0, 0, sub.BillingCycle.Days())
	}

	active := SubActive
	cancelFalse := false
	if err := s.subRepo.Update(ctx, tx, sub.SubscriptionID, UpdateSubscriptionParams{
		Status:            &active,
		PeriodStart:       &newStart,
		PeriodEnd:         &newEnd,
		CancelAtPeriodEnd: &cancelFalse,
	}); err != nil {
		return err
	}

	if err := s.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
		CompanyID:          companyID,
		SubscriptionID:     &sub.SubscriptionID,
		PlanCode:           string(sub.PlanCode),
		SubscriptionStatus: string(SubActive),
		Status:             "active",
		PeriodStart:        &newStart,
		PeriodEnd:          &newEnd,
		GracePeriodEndsAt:  nil,
	}); err != nil {
		return err
	}

	return s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
		SubscriptionID: sub.SubscriptionID,
		CompanyID:      companyID,
		EventType:      EventPaymentSucceeded,
		FromStatus:     strPtr(string(sub.Status)),
		ToStatus:       strPtr(string(SubActive)),
		FromPlanCode:   strPtr(string(sub.PlanCode)),
		ToPlanCode:     strPtr(string(sub.PlanCode)),
		Metadata: map[string]any{
			"payment_id":     paymentID.String(),
			"amount":         amount,
			"new_period_end": newEnd,
		},
		ActorType: actorType,
		ActorID:   actorID,
	})
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
