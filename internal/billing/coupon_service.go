package billing

import (
	"context"
	"encoding/json"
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

type CouponService struct {
	db    *db.Client
	repo  *CouponRepository
	audit *audit.Service
	log   *slog.Logger
}

func NewCouponService(
	client *db.Client,
	repo *CouponRepository,
	auditSvc *audit.Service,
	log *slog.Logger,
) *CouponService {
	return &CouponService{
		db:    client,
		repo:  repo,
		audit: auditSvc,
		log:   log,
	}
}

type CreateCouponParams struct {
	Code                string
	Description         *string
	DiscountType        DiscountType
	DiscountValue       float64
	MaxRedemptions      *int
	ValidFrom           *time.Time
	ValidUntil          *time.Time
	ApplicablePlanCodes []string
	MinBillingCycle     *BillingCycle
	DurationMonths      *int
}

func NormalizeCouponCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func (s *CouponService) Create(
	ctx context.Context,
	p CreateCouponParams,
	actor auth.Actor,
	ip, ua string,
) (*Coupon, error) {
	// Normalize and validate coupon code.
	code := NormalizeCouponCode(p.Code)

	if len(code) < 3 || len(code) > 50 {
		return nil, apperr.Validation(
			"INVALID_COUPON_CODE",
			"coupon code must be 3-50 characters",
		)
	}

	if !p.DiscountType.Valid() {
		return nil, apperr.Validation(
			"INVALID_DISCOUNT_TYPE",
			"discount_type must be percent or fixed_amount",
		)
	}

	if p.DiscountValue <= 0 {
		return nil, apperr.Validation(
			"INVALID_DISCOUNT_VALUE",
			"discount_value must be > 0",
		)
	}

	if p.DiscountType == DiscountPercent && p.DiscountValue > 100 {
		return nil, apperr.Validation(
			"INVALID_DISCOUNT_VALUE",
			"percent discount cannot exceed 100",
		)
	}

	if p.MaxRedemptions != nil && *p.MaxRedemptions < 1 {
		return nil, apperr.Validation(
			"INVALID_MAX_REDEMPTIONS",
			"max_redemptions must be >= 1",
		)
	}

	if p.MinBillingCycle != nil && !p.MinBillingCycle.Valid() {
		return nil, apperr.Validation(
			"INVALID_BILLING_CYCLE",
			"min_billing_cycle must be monthly or yearly",
		)
	}

	for _, pc := range p.ApplicablePlanCodes {
		if !PlanCode(pc).Valid() {
			return nil, apperr.Validation(
				"INVALID_PLAN_CODE",
				fmt.Sprintf("invalid plan code %q", pc),
			)
		}
	}

	// Default valid_from to the current UTC time.
	validFrom := time.Now().UTC()
	if p.ValidFrom != nil {
		validFrom = p.ValidFrom.UTC()
	}

	if p.ValidUntil != nil && !p.ValidUntil.After(validFrom) {
		return nil, apperr.Validation(
			"INVALID_VALID_UNTIL",
			"valid_until must be after valid_from",
		)
	}

	// The repository receives the normalized code and valid_from.
	p.Code = code
	p.ValidFrom = &validFrom

	var result *Coupon

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		c, err := s.repo.Create(ctx, tx, p)
		if err != nil {
			return err
		}

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "coupon.create",
			EntityType: "coupon",
			EntityID:   c.CouponID.String(),
			Actor:      actor,
			After:      auditJSONAny(c),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		result = c
		return nil
	})

	if err != nil {
		return nil, err
	}

	return result, nil
}

func (s *CouponService) List(
	ctx context.Context,
	status string,
) ([]*Coupon, error) {
	if status == "" {
		status = "all"
	}

	return s.repo.List(ctx, s.db.DBTX(), status)
}
func (s *CouponService) GetByCode(
	ctx context.Context,
	code string,
) (*Coupon, error) {
	return s.repo.GetByCode(
		ctx,
		s.db.DBTX(),
		NormalizeCouponCode(code),
	)
}

type CouponPreview struct {
	Coupon         *Coupon `json:"coupon"`
	BaseAmount     float64 `json:"base_amount"`
	DiscountAmount float64 `json:"discount_amount"`
	FinalAmount    float64 `json:"final_amount"`
}

func (s *CouponService) Preview(
	ctx context.Context,
	companyID int64,
	code string,
	planCode PlanCode,
	cycle BillingCycle,
	baseAmount float64,
) (*CouponPreview, error) {
	c, err := s.repo.GetByCode(
		ctx,
		s.db.DBTX(),
		NormalizeCouponCode(code),
	)
	if err != nil {
		return nil, err
	}

	if err := validateCouponEligibility(
		ctx,
		s.repo,
		s.db.DBTX(),
		c,
		companyID,
		planCode,
		cycle,
	); err != nil {
		return nil, err
	}

	discount, finalAmt := computeDiscount(c, baseAmount)

	return &CouponPreview{
		Coupon:         c,
		BaseAmount:     baseAmount,
		DiscountAmount: discount,
		FinalAmount:    finalAmt,
	}, nil
}

// EvaluateInTx locks the coupon row FOR UPDATE, validates eligibility,
// and computes the discount without recording the redemption.
//
// Call RecordRedemptionInTx after the invoice has been created,
// using the same transaction.
func (s *CouponService) EvaluateInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	code string,
	planCode PlanCode,
	cycle BillingCycle,
	baseAmount float64,
) (*Coupon, float64, error) {
	c, err := s.repo.GetByCodeForUpdate(
		ctx,
		tx,
		NormalizeCouponCode(code),
	)
	if err != nil {
		return nil, 0, err
	}

	if err := validateCouponEligibility(
		ctx,
		s.repo,
		tx,
		c,
		companyID,
		planCode,
		cycle,
	); err != nil {
		return nil, 0, err
	}

	discount, _ := computeDiscount(c, baseAmount)

	return c, discount, nil
}

func (s *CouponService) RecordRedemptionInTx(
	ctx context.Context,
	tx pgx.Tx,
	couponID uuid.UUID,
	companyID int64,
	subscriptionID, invoiceID *uuid.UUID,
	discountApplied float64,
) (*CouponRedemption, error) {
	redemption, err := s.repo.CreateRedemption(
		ctx,
		tx,
		CreateCouponRedemptionParams{
			CouponID:        couponID,
			CompanyID:       companyID,
			SubscriptionID:  subscriptionID,
			InvoiceID:       invoiceID,
			DiscountApplied: discountApplied,
		},
	)
	if err != nil {
		return nil, err
	}

	if err := s.repo.IncrementRedemptions(ctx, tx, couponID); err != nil {
		return nil, err
	}

	return redemption, nil
}

func validateCouponEligibility(
	ctx context.Context,
	repo *CouponRepository,
	q db.DBTX,
	c *Coupon,
	companyID int64,
	planCode PlanCode,
	cycle BillingCycle,
) error {
	now := time.Now().UTC()

	if !c.IsActive ||
		now.Before(c.ValidFrom) ||
		(c.ValidUntil != nil && now.After(*c.ValidUntil)) {
		return ErrCouponExpired
	}

	if c.MaxRedemptions != nil &&
		c.CurrentRedemptions >= *c.MaxRedemptions {
		return ErrCouponExhausted
	}

	if planCode != "" && !c.AppliesToPlan(planCode) {
		return ErrCouponNotForPlan
	}

	if c.MinBillingCycle != nil &&
		*c.MinBillingCycle == CycleYearly &&
		cycle == CycleMonthly {
		return ErrCouponMinCycleNotMet
	}

	already, err := repo.HasCompanyRedeemed(
		ctx,
		q,
		c.CouponID,
		companyID,
	)
	if err != nil {
		return err
	}

	if already {
		return ErrCouponAlreadyRedeemed
	}

	return nil
}

func computeDiscount(
	c *Coupon,
	baseAmount float64,
) (discount, final float64) {
	if baseAmount <= 0 {
		return 0, 0
	}

	after := c.ApplyToPrice(baseAmount)

	final = math.Round(after*100) / 100
	discount = math.Round((baseAmount-final)*100) / 100

	if discount < 0 {
		discount = 0
	}

	return discount, final
}

func scanCoupon(row interface {
	Scan(...any) error
}) (*Coupon, error) {
	var (
		c            Coupon
		discountType string
		minCycleStr  *string
	)

	err := row.Scan(
		&c.CouponID,
		&c.Code,
		&c.Description,
		&discountType,
		&c.DiscountValue,
		&c.MaxRedemptions,
		&c.CurrentRedemptions,
		&c.ValidFrom,
		&c.ValidUntil,
		&c.ApplicablePlanCodes,
		&minCycleStr,
		&c.DurationMonths,
		&c.IsActive,
		&c.CreatedAt,
		&c.UpdatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCouponNotFound
	}

	if err != nil {
		return nil, fmt.Errorf("scan coupon: %w", err)
	}

	c.DiscountType = DiscountType(discountType)

	if minCycleStr != nil {
		bc := BillingCycle(*minCycleStr)
		c.MinBillingCycle = &bc
	}

	return &c, nil
}

func auditJSONAny(v any) []byte {
	if v == nil {
		return nil
	}

	b, _ := json.Marshal(v)
	return b
}

func (s *CouponService) SetActive(
	ctx context.Context,
	couponID uuid.UUID,
	isActive bool,
	actor auth.Actor,
	ip, ua string,
) (*Coupon, error) {
	var result *Coupon

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		// Lock the coupon to prevent concurrent status changes.
		c, err := s.repo.GetByIDForUpdate(ctx, tx, couponID)
		if err != nil {
			return err
		}

		// Idempotent: don't create duplicate audit entries.
		if c.IsActive == isActive {
			result = c
			return nil
		}

		before := auditJSONAny(c)

		if err := s.repo.SetActive(ctx, tx, couponID, isActive); err != nil {
			return err
		}

		updated, err := s.repo.GetByID(ctx, tx, couponID)
		if err != nil {
			return err
		}

		action := "coupon.deactivate"
		if isActive {
			action = "coupon.activate"
		}

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     action,
			EntityType: "coupon",
			EntityID:   updated.CouponID.String(),
			Actor:      actor,
			Before:     before,
			After:      auditJSONAny(updated),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		result = updated
		return nil
	})

	if err != nil {
		return nil, err
	}

	return result, nil
}

type CreateCouponRedemptionParams struct {
	CouponID        uuid.UUID
	CompanyID       int64
	SubscriptionID  *uuid.UUID
	InvoiceID       *uuid.UUID
	DiscountApplied float64
}
