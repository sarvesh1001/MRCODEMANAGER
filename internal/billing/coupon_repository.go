package billing

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type CouponRepository struct {
	client *db.Client
}

func NewCouponRepository(client *db.Client) *CouponRepository {
	return &CouponRepository{client: client}
}

func (r *CouponRepository) Client() *db.Client {
	return r.client
}

const couponSelectCols = `
	coupon_id, code, description, discount_type, discount_value,
	max_redemptions, current_redemptions, valid_from, valid_until,
	applicable_plan_codes, min_billing_cycle, duration_months,
	is_active, created_at, updated_at
`

func (r *CouponRepository) Create(
	ctx context.Context,
	q db.DBTX,
	p CreateCouponParams,
) (*Coupon, error) {
	var minCycleStr *string
	if p.MinBillingCycle != nil {
		v := string(*p.MinBillingCycle)
		minCycleStr = &v
	}

	var couponID uuid.UUID

	err := q.QueryRow(ctx, `
		INSERT INTO coupons (
			code, description, discount_type, discount_value,
			max_redemptions, valid_from, valid_until,
			applicable_plan_codes, min_billing_cycle, duration_months
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING coupon_id
	`,
		p.Code,
		p.Description,
		string(p.DiscountType),
		p.DiscountValue,
		p.MaxRedemptions,
		p.ValidFrom,
		p.ValidUntil,
		p.ApplicablePlanCodes,
		minCycleStr,
		p.DurationMonths,
	).Scan(&couponID)

	if err != nil {
		if pgErr, ok := err.(*pgconn.PgError); ok && pgErr.Code == "23505" {
			return nil, ErrCouponDuplicateCode
		}
		return nil, fmt.Errorf("insert coupon: %w", err)
	}

	return r.GetByID(ctx, q, couponID)
}

func (r *CouponRepository) GetByID(
	ctx context.Context,
	q db.DBTX,
	couponID uuid.UUID,
) (*Coupon, error) {
	return scanCoupon(q.QueryRow(ctx,
		`SELECT `+couponSelectCols+`
		 FROM coupons
		 WHERE coupon_id = $1`,
		couponID,
	))
}

func (r *CouponRepository) GetByIDForUpdate(
	ctx context.Context,
	tx pgx.Tx,
	couponID uuid.UUID,
) (*Coupon, error) {
	return scanCoupon(tx.QueryRow(ctx,
		`SELECT `+couponSelectCols+`
		 FROM coupons
		 WHERE coupon_id = $1
		 FOR UPDATE`,
		couponID,
	))
}

func (r *CouponRepository) GetByCode(
	ctx context.Context,
	q db.DBTX,
	code string,
) (*Coupon, error) {
	return scanCoupon(q.QueryRow(ctx,
		`SELECT `+couponSelectCols+`
		 FROM coupons
		 WHERE code = $1`,
		code,
	))
}

func (r *CouponRepository) GetByCodeForUpdate(
	ctx context.Context,
	tx pgx.Tx,
	code string,
) (*Coupon, error) {
	return scanCoupon(tx.QueryRow(ctx,
		`SELECT `+couponSelectCols+`
		 FROM coupons
		 WHERE code = $1
		 FOR UPDATE`,
		code,
	))
}

func (r *CouponRepository) List(
	ctx context.Context,
	q db.DBTX,
	status string,
) ([]*Coupon, error) {
	sql := `SELECT ` + couponSelectCols + ` FROM coupons`

	switch status {
	case "active":
		sql += ` WHERE is_active = true`
	case "inactive":
		sql += ` WHERE is_active = false`
	case "all", "":
		// No status filter.
	default:
		return nil, fmt.Errorf("invalid coupon status: %s", status)
	}

	sql += ` ORDER BY created_at DESC`

	rows, err := q.Query(ctx, sql)
	if err != nil {
		return nil, fmt.Errorf("list coupons: %w", err)
	}
	defer rows.Close()

	out := make([]*Coupon, 0)

	for rows.Next() {
		c, err := scanCoupon(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate coupons: %w", err)
	}

	return out, nil
}
func (r *CouponRepository) HasCompanyRedeemed(
	ctx context.Context,
	q db.DBTX,
	couponID uuid.UUID,
	companyID int64,
) (bool, error) {
	var exists bool

	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM coupon_redemptions
			WHERE coupon_id = $1
			  AND company_id = $2
		)
	`, couponID, companyID).Scan(&exists)

	if err != nil {
		return false, fmt.Errorf("check coupon redemption: %w", err)
	}

	return exists, nil
}

func (r *CouponRepository) CreateRedemption(
	ctx context.Context,
	tx pgx.Tx,
	p CreateCouponRedemptionParams,
) (*CouponRedemption, error) {
	var redemption CouponRedemption

	err := tx.QueryRow(ctx, `
		INSERT INTO coupon_redemptions (
			coupon_id, company_id, subscription_id,
			invoice_id, discount_applied
		) VALUES ($1,$2,$3,$4,$5)
		RETURNING redemption_id, redeemed_at
	`,
		p.CouponID,
		p.CompanyID,
		p.SubscriptionID,
		p.InvoiceID,
		p.DiscountApplied,
	).Scan(&redemption.RedemptionID, &redemption.RedeemedAt)

	if err != nil {
		if pgErr, ok := err.(*pgconn.PgError); ok && pgErr.Code == "23505" {
			return nil, ErrCouponAlreadyRedeemed
		}
		return nil, fmt.Errorf("insert coupon redemption: %w", err)
	}

	redemption.CouponID = p.CouponID
	redemption.CompanyID = p.CompanyID
	redemption.SubscriptionID = p.SubscriptionID
	redemption.InvoiceID = p.InvoiceID
	redemption.DiscountApplied = p.DiscountApplied

	return &redemption, nil
}

func (r *CouponRepository) IncrementRedemptions(
	ctx context.Context,
	tx pgx.Tx,
	couponID uuid.UUID,
) error {
	tag, err := tx.Exec(ctx, `
		UPDATE coupons
		SET current_redemptions = current_redemptions + 1,
		    updated_at = now()
		WHERE coupon_id = $1
		  AND is_active = true
		  AND (
		      max_redemptions IS NULL
		      OR current_redemptions < max_redemptions
		  )
	`, couponID)

	if err != nil {
		return fmt.Errorf("increment coupon redemptions: %w", err)
	}

	if tag.RowsAffected() == 0 {
		return ErrCouponExhausted
	}

	return nil
}

func (r *CouponRepository) SetActive(
	ctx context.Context,
	tx pgx.Tx,
	couponID uuid.UUID,
	isActive bool,
) error {
	tag, err := tx.Exec(ctx, `
        UPDATE coupons
        SET is_active = $2,
            updated_at = now()
        WHERE coupon_id = $1
    `, couponID, isActive)

	if err != nil {
		return fmt.Errorf("update coupon status: %w", err)
	}

	if tag.RowsAffected() == 0 {
		return ErrCouponNotFound
	}

	return nil
}
