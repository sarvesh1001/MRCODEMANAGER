package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type SubscriptionRepository struct {
	client *db.Client
}

func NewSubscriptionRepository(client *db.Client) *SubscriptionRepository {
	return &SubscriptionRepository{client: client}
}

func (r *SubscriptionRepository) Client() *db.Client { return r.client }

// ============================================================
// Create
// ============================================================

type CreateSubscriptionParams struct {
	CompanyID       int64
	PlanCode        PlanCode
	Status          SubscriptionStatus
	BillingCycle    BillingCycle
	DurationDays    int
	PeriodStart     time.Time
	PeriodEnd       time.Time
	TrialStart      *time.Time
	TrialEnd        *time.Time
	PriceLockedIn   float64
	Currency        string
	AutoRenew       bool
	Gateway         *Gateway
	GatewaySubID    *string
	GatewayCustomer *string
	PaymentLink     *string
}

func (r *SubscriptionRepository) Create(ctx context.Context, q db.DBTX, p CreateSubscriptionParams) (*Subscription, error) {
	var subID uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO subscriptions (
			company_id, plan_code, status, billing_cycle, duration_days,
			period_start, period_end, trial_start, trial_end,
			price_locked_in, currency, auto_renew,
			gateway, gateway_subscription_id, gateway_customer_id, payment_link
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING subscription_id
	`,
		p.CompanyID, string(p.PlanCode), string(p.Status), string(p.BillingCycle), p.DurationDays,
		p.PeriodStart, p.PeriodEnd, p.TrialStart, p.TrialEnd,
		p.PriceLockedIn, p.Currency, p.AutoRenew,
		gatewayStr(p.Gateway), p.GatewaySubID, p.GatewayCustomer, p.PaymentLink,
	).Scan(&subID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			strings.Contains(pgErr.ConstraintName, "uniq_active_subscription") {
			return nil, ErrActiveSubscriptionExists
		}
		return nil, fmt.Errorf("insert subscription: %w", err)
	}
	return r.GetByID(ctx, q, subID)
}

// ============================================================
// Read
// ============================================================

const subSelectCols = `
	subscription_id, company_id, plan_code, status, billing_cycle, duration_days,
	period_start, period_end, trial_start, trial_end,
	price_locked_in, currency, auto_renew, cancel_at_period_end,
	canceled_at, cancel_reason,
	gateway, gateway_subscription_id, gateway_customer_id, payment_link,
	created_at, updated_at
`

func (r *SubscriptionRepository) GetByID(ctx context.Context, q db.DBTX, subID uuid.UUID) (*Subscription, error) {
	row := q.QueryRow(ctx, `
		SELECT `+subSelectCols+` FROM subscriptions WHERE subscription_id = $1
	`, subID)
	return scanSubscription(row)
}

// GetActiveByCompanyID returns the company's current usable subscription
// (status IN trialing, active, past_due). At most one row by the unique index.
func (r *SubscriptionRepository) GetActiveByCompanyID(ctx context.Context, q db.DBTX, companyID int64) (*Subscription, error) {
	row := q.QueryRow(ctx, `
		SELECT `+subSelectCols+` FROM subscriptions
		WHERE company_id = $1 AND status IN ('trialing', 'active', 'past_due')
	`, companyID)
	return scanSubscription(row)
}

// GetActiveByCompanyIDForUpdate is the same query with a row lock, used inside
// state-transition transactions so concurrent calls serialize correctly.
func (r *SubscriptionRepository) GetActiveByCompanyIDForUpdate(ctx context.Context, q db.DBTX, companyID int64) (*Subscription, error) {
	row := q.QueryRow(ctx, `
		SELECT `+subSelectCols+` FROM subscriptions
		WHERE company_id = $1 AND status IN ('trialing', 'active', 'past_due')
		FOR UPDATE
	`, companyID)
	return scanSubscription(row)
}

func (r *SubscriptionRepository) ListByCompanyID(ctx context.Context, q db.DBTX, companyID int64, limit int) ([]*Subscription, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := q.Query(ctx, `
		SELECT `+subSelectCols+` FROM subscriptions
		WHERE company_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, companyID, limit)
	if err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}
	defer rows.Close()
	out := []*Subscription{}
	for rows.Next() {
		s, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ============================================================
// Update
// ============================================================

type UpdateSubscriptionParams struct {
	PlanCode          *PlanCode
	BillingCycle      *BillingCycle
	DurationDays      *int
	Status            *SubscriptionStatus
	PeriodStart       *time.Time
	PeriodEnd         *time.Time
	PriceLockedIn     *float64
	AutoRenew         *bool
	CancelAtPeriodEnd *bool
	CanceledAt        *time.Time
	CancelReason      *string
}

func (r *SubscriptionRepository) Update(ctx context.Context, q db.DBTX, subID uuid.UUID, p UpdateSubscriptionParams) error {
	var (
		planCode, status, cycleStr   *string
		cancelAtPeriodEnd, autoRenew *bool
	)
	if p.PlanCode != nil {
		s := string(*p.PlanCode)
		planCode = &s
	}
	if p.BillingCycle != nil {
		s := string(*p.BillingCycle)
		cycleStr = &s
	}
	if p.Status != nil {
		s := string(*p.Status)
		status = &s
	}
	cancelAtPeriodEnd = p.CancelAtPeriodEnd
	autoRenew = p.AutoRenew

	tag, err := q.Exec(ctx, `
		UPDATE subscriptions SET
			plan_code             = COALESCE($2, plan_code),
			billing_cycle         = COALESCE($3, billing_cycle),
			duration_days         = COALESCE($4, duration_days),
			status                = COALESCE($5, status),
			period_start          = COALESCE($6, period_start),
			period_end            = COALESCE($7, period_end),
			price_locked_in       = COALESCE($8, price_locked_in),
			auto_renew            = COALESCE($9, auto_renew),
			cancel_at_period_end  = COALESCE($10, cancel_at_period_end),
			canceled_at           = COALESCE($11, canceled_at),
			cancel_reason         = COALESCE($12, cancel_reason),
			updated_at            = now()
		WHERE subscription_id = $1
	`,
		subID,
		planCode, cycleStr, p.DurationDays, status,
		p.PeriodStart, p.PeriodEnd,
		p.PriceLockedIn, autoRenew,
		cancelAtPeriodEnd,
		p.CanceledAt, p.CancelReason,
	)
	if err != nil {
		return fmt.Errorf("update subscription: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrSubscriptionNotFound
	}
	return nil
}

// ============================================================
// Company cache sync — the dual-write
// ============================================================

// CompanyCacheUpdate pushes subscription state onto companies for fast reads
// by auth middleware + ResolveLimits.
//
// SubscriptionID nil = free plan (no subscription row). If a subscription exists,
// always pass its ID (even on immediate cancel — you want it discoverable).
//
// PlanCode is the effective plan after the transition. Critical — ResolveLimits
// reads companies.plan first; if you forget this field, plan changes silently
// don't affect limit enforcement (the test that masked this bug updated both
// tables manually, which the endpoint path would NOT do).
type CompanyCacheUpdate struct {
	CompanyID          int64
	SubscriptionID     *uuid.UUID
	PlanCode           string
	SubscriptionStatus string
	Status             string
	PeriodStart        *time.Time
	PeriodEnd          *time.Time
	GracePeriodEndsAt  *time.Time
}

func (r *SubscriptionRepository) SyncCompanyCache(ctx context.Context, q db.DBTX, u CompanyCacheUpdate) error {
	tag, err := q.Exec(ctx, `
		UPDATE companies SET
			current_subscription_id = $2,
			plan                    = $3,
			subscription_status     = $4,
			status                  = $5,
			current_period_start    = $6,
			current_period_end      = $7,
			grace_period_ends_at    = $8,
			updated_at              = now()
		WHERE id = $1
	`,
		u.CompanyID, u.SubscriptionID, u.PlanCode, u.SubscriptionStatus, u.Status,
		u.PeriodStart, u.PeriodEnd, u.GracePeriodEndsAt,
	)
	if err != nil {
		return fmt.Errorf("sync company cache: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrCompanyNotFound
	}
	return nil
}

// ============================================================
// Events — the audit trail
// ============================================================

type AppendEventParams struct {
	SubscriptionID uuid.UUID
	CompanyID      int64
	EventType      EventType
	FromStatus     *string
	ToStatus       *string
	FromPlanCode   *string
	ToPlanCode     *string
	Metadata       map[string]any
	ActorType      ActorType
	ActorID        *uuid.UUID
}

func (r *SubscriptionRepository) AppendEvent(ctx context.Context, q db.DBTX, p AppendEventParams) error {
	var metaJSON []byte
	if p.Metadata != nil {
		b, err := json.Marshal(p.Metadata)
		if err != nil {
			return fmt.Errorf("marshal event metadata: %w", err)
		}
		metaJSON = b
	}
	if metaJSON == nil {
		metaJSON = []byte("{}") // ← column is NOT NULL; never send nil
	}
	_, err := q.Exec(ctx, `
		INSERT INTO subscription_events (
			subscription_id, company_id, event_type,
			from_status, to_status, from_plan_code, to_plan_code,
			metadata, actor_type, actor_id
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`,
		p.SubscriptionID, p.CompanyID, string(p.EventType),
		p.FromStatus, p.ToStatus, p.FromPlanCode, p.ToPlanCode,
		metaJSON, string(p.ActorType), p.ActorID,
	)
	if err != nil {
		return fmt.Errorf("append subscription event: %w", err)
	}
	return nil
}

func (r *SubscriptionRepository) ListEventsByCompanyID(ctx context.Context, q db.DBTX, companyID int64, limit int) ([]*SubscriptionEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := q.Query(ctx, `
		SELECT event_id, subscription_id, company_id, event_type,
		       from_status, to_status, from_plan_code, to_plan_code,
		       metadata, actor_type, actor_id, created_at
		FROM subscription_events
		WHERE company_id = $1
		ORDER BY created_at DESC
		LIMIT $2
	`, companyID, limit)
	if err != nil {
		return nil, fmt.Errorf("list subscription events: %w", err)
	}
	defer rows.Close()
	out := []*SubscriptionEvent{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ============================================================
// Queries for the expiry worker
// ============================================================

// FindTrialsExpiring returns trials whose trial_end passed before `before`.
func (r *SubscriptionRepository) FindTrialsExpiring(ctx context.Context, q db.DBTX, before time.Time) ([]*Subscription, error) {
	return r.findMany(ctx, q, `
		SELECT `+subSelectCols+` FROM subscriptions
		WHERE status = 'trialing' AND period_end < $1
		ORDER BY period_end ASC
		LIMIT 1000
	`, before)
}

// FindActiveExpiring returns active subs whose period_end passed.
func (r *SubscriptionRepository) FindActiveExpiring(ctx context.Context, q db.DBTX, before time.Time) ([]*Subscription, error) {
	return r.findMany(ctx, q, `
		SELECT `+subSelectCols+` FROM subscriptions
		WHERE status = 'active' AND period_end < $1 AND cancel_at_period_end = false
		ORDER BY period_end ASC
		LIMIT 1000
	`, before)
}

// FindCanceledAtPeriodEnd returns active subs whose period_end passed AND they
// requested cancel_at_period_end — these transition straight to canceled.
func (r *SubscriptionRepository) FindCanceledAtPeriodEnd(ctx context.Context, q db.DBTX, before time.Time) ([]*Subscription, error) {
	return r.findMany(ctx, q, `
		SELECT `+subSelectCols+` FROM subscriptions
		WHERE status = 'active' AND period_end < $1 AND cancel_at_period_end = true
		ORDER BY period_end ASC
		LIMIT 1000
	`, before)
}

// FindExpiredGrace returns past_due subs whose grace_period_ends_at has passed.
// Grace lives on companies.grace_period_ends_at, not subscriptions.
func (r *SubscriptionRepository) FindExpiredGrace(ctx context.Context, q db.DBTX, before time.Time) ([]*Subscription, error) {
	return r.findMany(ctx, q, `
		SELECT s.subscription_id, s.company_id, s.plan_code, s.status, s.billing_cycle,
		       s.duration_days, s.period_start, s.period_end, s.trial_start, s.trial_end,
		       s.price_locked_in, s.currency, s.auto_renew, s.cancel_at_period_end,
		       s.canceled_at, s.cancel_reason,
		       s.gateway, s.gateway_subscription_id, s.gateway_customer_id, s.payment_link,
		       s.created_at, s.updated_at
		FROM subscriptions s
		JOIN companies c ON c.id = s.company_id
		WHERE s.status = 'past_due' AND c.grace_period_ends_at < $1
		ORDER BY s.period_end ASC
		LIMIT 1000
	`, before)
}

func (r *SubscriptionRepository) findMany(ctx context.Context, q db.DBTX, sql string, args ...any) ([]*Subscription, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("find subscriptions: %w", err)
	}
	defer rows.Close()
	out := []*Subscription{}
	for rows.Next() {
		s, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ============================================================
// Scan helpers
// ============================================================

func scanSubscription(row interface{ Scan(...any) error }) (*Subscription, error) {
	var (
		s                                        Subscription
		planCode, status, billingCycle           string
		trialStart, trialEnd, canceledAt         *time.Time
		cancelReason                             *string
		gatewayStr                               *string
		gatewaySub, gatewayCustomer, paymentLink *string
	)
	err := row.Scan(
		&s.SubscriptionID, &s.CompanyID, &planCode, &status, &billingCycle, &s.DurationDays,
		&s.PeriodStart, &s.PeriodEnd, &trialStart, &trialEnd,
		&s.PriceLockedIn, &s.Currency, &s.AutoRenew, &s.CancelAtPeriodEnd,
		&canceledAt, &cancelReason,
		&gatewayStr, &gatewaySub, &gatewayCustomer, &paymentLink,
		&s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoActiveSubscription
	}
	if err != nil {
		return nil, fmt.Errorf("scan subscription: %w", err)
	}
	s.PlanCode = PlanCode(planCode)
	s.Status = SubscriptionStatus(status)
	s.BillingCycle = BillingCycle(billingCycle)
	s.TrialStart = trialStart
	s.TrialEnd = trialEnd
	s.CanceledAt = canceledAt
	s.CancelReason = cancelReason
	if gatewayStr != nil {
		g := Gateway(*gatewayStr)
		s.Gateway = &g
	}
	s.GatewaySubscriptionID = gatewaySub
	s.GatewayCustomerID = gatewayCustomer
	s.PaymentLink = paymentLink
	return &s, nil
}

func scanEvent(row interface{ Scan(...any) error }) (*SubscriptionEvent, error) {
	var (
		e                    SubscriptionEvent
		eventType, actorType string
		metaJSON             []byte
	)
	err := row.Scan(
		&e.EventID, &e.SubscriptionID, &e.CompanyID, &eventType,
		&e.FromStatus, &e.ToStatus, &e.FromPlanCode, &e.ToPlanCode,
		&metaJSON, &actorType, &e.ActorID, &e.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("scan subscription event: %w", err)
	}
	e.EventType = EventType(eventType)
	e.ActorType = ActorType(actorType)
	if len(metaJSON) > 0 {
		_ = json.Unmarshal(metaJSON, &e.Metadata)
	}
	return &e, nil
}

// gatewayStr converts a *Gateway to a *string for SQL.
func gatewayStr(g *Gateway) *string {
	if g == nil {
		return nil
	}
	s := string(*g)
	return &s
}