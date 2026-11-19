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
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type CouponService struct {
	db    *db.Client
	audit *audit.Service
	log   *slog.Logger
}

func NewCouponService(db *db.Client, auditSvc *audit.Service, log *slog.Logger) *CouponService {
	return &CouponService{db: db, audit: auditSvc, log: log}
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

const couponSelectCols = `
	coupon_id, code, description, discount_type, discount_value,
	max_redemptions, current_redemptions, valid_from, valid_until,
	applicable_plan_codes, min_billing_cycle, duration_months,
	is_active, created_at, updated_at
`

func NormalizeCouponCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func (s *CouponService) Create(ctx context.Context, p CreateCouponParams, actor auth.Actor, ip, ua string) (*Coupon, error) {
	code := NormalizeCouponCode(p.Code)
	if len(code) < 3 || len(code) > 50 {
		return nil, apperr.Validation("INVALID_COUPON_CODE", "coupon code must be 3-50 characters")
	}
	if !p.DiscountType.Valid() {
		return nil, apperr.Validation("INVALID_DISCOUNT_TYPE", "discount_type must be percent or fixed_amount")
	}
	if p.DiscountValue <= 0 {
		return nil, apperr.Validation("INVALID_DISCOUNT_VALUE", "discount_value must be > 0")
	}
	if p.DiscountType == DiscountPercent && p.DiscountValue > 100 {
		return nil, apperr.Validation("INVALID_DISCOUNT_VALUE", "percent discount cannot exceed 100")
	}
	if p.MaxRedemptions != nil && *p.MaxRedemptions < 1 {
		return nil, apperr.Validation("INVALID_MAX_REDEMPTIONS", "max_redemptions must be >= 1")
	}
	if p.MinBillingCycle != nil && !p.MinBillingCycle.Valid() {
		return nil, apperr.Validation("INVALID_BILLING_CYCLE", "min_billing_cycle must be monthly or yearly")
	}
	for _, pc := range p.ApplicablePlanCodes {
		if !PlanCode(pc).Valid() {
			return nil, apperr.Validation("INVALID_PLAN_CODE", fmt.Sprintf("invalid plan code %q", pc))
		}
	}

	validFrom := time.Now().UTC()
	if p.ValidFrom != nil {
		validFrom = p.ValidFrom.UTC()
	}
	if p.ValidUntil != nil && !p.ValidUntil.After(validFrom) {
		return nil, apperr.Validation("INVALID_VALID_UNTIL", "valid_until must be after valid_from")
	}

	var minCycleStr *string
	if p.MinBillingCycle != nil {
		str := string(*p.MinBillingCycle)
		minCycleStr = &str
	}

	var result *Coupon
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		var couponID uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO coupons (
				code, description, discount_type, discount_value,
				max_redemptions, valid_from, valid_until,
				applicable_plan_codes, min_billing_cycle, duration_months
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
			RETURNING coupon_id
		`,
			code, p.Description, string(p.DiscountType), p.DiscountValue,
			p.MaxRedemptions, validFrom, p.ValidUntil,
			p.ApplicablePlanCodes, minCycleStr, p.DurationMonths,
		).Scan(&couponID)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return ErrCouponDuplicateCode
			}
			return fmt.Errorf("insert coupon: %w", err)
		}

		c, err := s.getByID(ctx, tx, couponID)
		if err != nil {
			return err
		}
		result = c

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
		return nil
	})
	return result, err
}

func (s *CouponService) List(ctx context.Context, activeOnly bool) ([]*Coupon, error) {
	sql := `SELECT ` + couponSelectCols + ` FROM coupons`
	if activeOnly {
		sql += ` WHERE is_active = true`
	}
	sql += ` ORDER BY created_at DESC`

	rows, err := s.db.DBTX().Query(ctx, sql)
	if err != nil {
		return nil, fmt.Errorf("list coupons: %w", err)
	}
	defer rows.Close()

	out := []*Coupon{}
	for rows.Next() {
		c, err := scanCoupon(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *CouponService) GetByCode(ctx context.Context, code string) (*Coupon, error) {
	return s.getByCode(ctx, s.db.DBTX(), NormalizeCouponCode(code), false)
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
	c, err := s.getByCode(ctx, s.db.DBTX(), NormalizeCouponCode(code), false)
	if err != nil {
		return nil, err
	}
	if err := validateCouponEligibility(ctx, s.db.DBTX(), c, companyID, planCode, cycle); err != nil {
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

// EvaluateInTx locks the coupon row FOR UPDATE, validates eligibility for the
// company/plan/cycle, and computes the discount amount without recording the
// redemption yet (call RecordRedemptionInTx once the invoice row exists).
func (s *CouponService) EvaluateInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	code string,
	planCode PlanCode,
	cycle BillingCycle,
	baseAmount float64,
) (*Coupon, float64, error) {
	c, err := s.getByCode(ctx, tx, NormalizeCouponCode(code), true)
	if err != nil {
		return nil, 0, err
	}
	if err := validateCouponEligibility(ctx, tx, c, companyID, planCode, cycle); err != nil {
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
	var redemptionID uuid.UUID
	var redeemedAt time.Time
	err := tx.QueryRow(ctx, `
		INSERT INTO coupon_redemptions (
			coupon_id, company_id, subscription_id, invoice_id, discount_applied
		) VALUES ($1,$2,$3,$4,$5)
		RETURNING redemption_id, redeemed_at
	`, couponID, companyID, subscriptionID, invoiceID, discountApplied).Scan(&redemptionID, &redeemedAt)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrCouponAlreadyRedeemed
		}
		return nil, fmt.Errorf("insert coupon redemption: %w", err)
	}

	tag, err := tx.Exec(ctx, `
		UPDATE coupons
		SET current_redemptions = current_redemptions + 1, updated_at = now()
		WHERE coupon_id = $1
		  AND is_active = true
		  AND (max_redemptions IS NULL OR current_redemptions < max_redemptions)
	`, couponID)
	if err != nil {
		return nil, fmt.Errorf("increment coupon redemption: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrCouponExhausted
	}

	return &CouponRedemption{
		RedemptionID:    redemptionID,
		CouponID:        couponID,
		CompanyID:       companyID,
		SubscriptionID:  subscriptionID,
		InvoiceID:       invoiceID,
		DiscountApplied: discountApplied,
		RedeemedAt:      redeemedAt,
	}, nil
}

func (s *CouponService) getByID(ctx context.Context, q db.DBTX, couponID uuid.UUID) (*Coupon, error) {
	row := q.QueryRow(ctx, `SELECT `+couponSelectCols+` FROM coupons WHERE coupon_id = $1`, couponID)
	return scanCoupon(row)
}

func (s *CouponService) getByCode(ctx context.Context, q db.DBTX, code string, forUpdate bool) (*Coupon, error) {
	sql := `SELECT ` + couponSelectCols + ` FROM coupons WHERE code = $1`
	if forUpdate {
		sql += ` FOR UPDATE`
	}
	return scanCoupon(q.QueryRow(ctx, sql, code))
}

func validateCouponEligibility(
	ctx context.Context,
	q db.DBTX,
	c *Coupon,
	companyID int64,
	planCode PlanCode,
	cycle BillingCycle,
) error {
	now := time.Now().UTC()
	if !c.IsActive || now.Before(c.ValidFrom) || (c.ValidUntil != nil && now.After(*c.ValidUntil)) {
		return ErrCouponExpired
	}
	if c.MaxRedemptions != nil && c.CurrentRedemptions >= *c.MaxRedemptions {
		return ErrCouponExhausted
	}
	if planCode != "" && !c.AppliesToPlan(planCode) {
		return ErrCouponNotForPlan
	}
	if c.MinBillingCycle != nil && *c.MinBillingCycle == CycleYearly && cycle == CycleMonthly {
		return ErrCouponMinCycleNotMet
	}

	var already bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM coupon_redemptions WHERE coupon_id = $1 AND company_id = $2
		)
	`, c.CouponID, companyID).Scan(&already); err != nil {
		return fmt.Errorf("check coupon redemption: %w", err)
	}
	if already {
		return ErrCouponAlreadyRedeemed
	}
	return nil
}

func computeDiscount(c *Coupon, baseAmount float64) (discount, final float64) {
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

func scanCoupon(row interface{ Scan(...any) error }) (*Coupon, error) {
	var (
		c            Coupon
		discountType string
		minCycleStr  *string
	)
	err := row.Scan(
		&c.CouponID, &c.Code, &c.Description, &discountType, &c.DiscountValue,
		&c.MaxRedemptions, &c.CurrentRedemptions, &c.ValidFrom, &c.ValidUntil,
		&c.ApplicablePlanCodes, &minCycleStr, &c.DurationMonths,
		&c.IsActive, &c.CreatedAt, &c.UpdatedAt,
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
