package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

// PlanRepository is read-only. Plans are curated by ops via direct SQL (or a
// future admin endpoint). The app only reads them.
type PlanRepository struct {
	client *db.Client
}

func NewPlanRepository(client *db.Client) *PlanRepository {
	return &PlanRepository{client: client}
}

func (r *PlanRepository) Client() *db.Client { return r.client }

const planSelectCols = `
	code, name, description,
	price_monthly_inr, price_yearly_inr,
	max_users, max_locations, max_items,
	trial_days, features, is_public, display_order, is_active,
	razorpay_plan_id_monthly, razorpay_plan_id_yearly,
	created_at, updated_at
`

func (r *PlanRepository) GetByCode(ctx context.Context, q db.DBTX, code PlanCode) (*Plan, error) {
	row := q.QueryRow(ctx, `SELECT `+planSelectCols+` FROM plans WHERE code = $1`, string(code))
	return scanPlan(row)
}

// ListPublic returns plans for the pricing page — is_public=true, is_active=true.
func (r *PlanRepository) ListPublic(ctx context.Context, q db.DBTX) ([]*Plan, error) {
	rows, err := q.Query(ctx, `
		SELECT `+planSelectCols+` FROM plans
		WHERE is_public = true AND is_active = true
		ORDER BY display_order ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list public plans: %w", err)
	}
	defer rows.Close()

	out := []*Plan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ListAll returns every plan, including retired and hidden (enterprise) ones.
// Used by admin UI and downgrade-preview to validate any plan code.
func (r *PlanRepository) ListAll(ctx context.Context, q db.DBTX) ([]*Plan, error) {
	rows, err := q.Query(ctx, `
		SELECT `+planSelectCols+` FROM plans
		ORDER BY display_order ASC, code ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list plans: %w", err)
	}
	defer rows.Close()

	out := []*Plan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanPlan(row interface{ Scan(...any) error }) (*Plan, error) {
	var (
		codeStr                     string
		desc, rzpMonthly, rzpYearly *string
		featuresJSON                []byte
		p                           Plan
	)
	err := row.Scan(
		&codeStr, &p.Name, &desc,
		&p.PriceMonthlyINR, &p.PriceYearlyINR,
		&p.MaxUsers, &p.MaxLocations, &p.MaxItems,
		&p.TrialDays, &featuresJSON, &p.IsPublic, &p.DisplayOrder, &p.IsActive,
		&rzpMonthly, &rzpYearly,
		&p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrPlanNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan plan: %w", err)
	}
	p.Code = PlanCode(codeStr)
	p.Description = desc
	p.RazorpayPlanIDMonth = rzpMonthly
	p.RazorpayPlanIDYear = rzpYearly
	if len(featuresJSON) > 0 {
		if err := json.Unmarshal(featuresJSON, &p.Features); err != nil {
			return nil, fmt.Errorf("decode plan features: %w", err)
		}
	}
	return &p, nil
}
