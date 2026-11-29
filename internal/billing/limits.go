package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

// ============================================================
// Plan cache — 5-minute TTL, in-memory
// ============================================================
//
// Every limit check (item create, user create, location create, QR scan
// gating) needs the plan's defaults + features. That's a stable, tiny table
// (dozens of rows) that changes rarely. Caching it removes a per-request
// round-trip AND a per-request JSON unmarshal of the features blob, which is
// the expensive part.
//
// The cache is keyed by plan code. Invalidation is TTL-only: a plan edit
// takes at most 5 minutes to propagate to a running process. That's fine
// because plan rows are admin-only and effectively immutable in a session;
// if we ever need instant propagation, add a pub/sub bust on the same key.

const planCacheTTL = 5 * time.Minute

type cachedPlan struct {
	name      string
	maxUsers  int
	maxLocs   int
	maxItems  int
	features  Features
	expiresAt time.Time
}

var (
	planCacheMu sync.RWMutex
	planCache   = map[string]cachedPlan{}
)

// getPlanCached returns the plan row for planCode, hitting the in-memory cache
// first. On miss it reads the plans table and populates the cache.
//
// Safe for concurrent use. Slight thundering-herd risk on cold miss — acceptable
// given the table is tiny and the miss window is microseconds.
func getPlanCached(ctx context.Context, q db.DBTX, planCode string) (cachedPlan, error) {
	now := time.Now()
	planCacheMu.RLock()
	if cp, ok := planCache[planCode]; ok && now.Before(cp.expiresAt) {
		planCacheMu.RUnlock()
		return cp, nil
	}
	planCacheMu.RUnlock()

	var (
		cp           cachedPlan
		planFeatures []byte
	)
	err := q.QueryRow(ctx, `
		SELECT name, max_users, max_locations, max_items, features
		FROM plans
		WHERE code = $1
	`, planCode).Scan(&cp.name, &cp.maxUsers, &cp.maxLocs, &cp.maxItems, &planFeatures)
	if err == pgx.ErrNoRows {
		return cachedPlan{}, fmt.Errorf("%w: %q (referenced by company but not in catalog)",
			ErrPlanNotFound, planCode)
	}
	if err != nil {
		return cachedPlan{}, fmt.Errorf("resolve plan defaults: %w", err)
	}
	if len(planFeatures) > 0 {
		if err := json.Unmarshal(planFeatures, &cp.features); err != nil {
			return cachedPlan{}, fmt.Errorf("decode plan features: %w", err)
		}
	}
	cp.expiresAt = now.Add(planCacheTTL)
	planCacheMu.Lock()
	planCache[planCode] = cp
	planCacheMu.Unlock()
	return cp, nil
}

// ============================================================
// CompanyLimits — the resolved answer to "what can this company do?"
// ============================================================
//
// Limits have three layers, applied in order:
//   1. company override (negotiated deal)    → wins if not NULL
//   2. plan default                          → wins if override is NULL
//   3. hardcoded fallback                    → never reached in practice;
//                                              only here to make the resolver
//                                              total (never returns nil)
//
// Features are plan-level only. No override mechanism for individual
// feature flags — if a customer needs a feature, they upgrade the plan.

type CompanyLimits struct {
	// Plan identity
	Plan     PlanCode
	PlanName string

	// Effective quota (override or plan default; -1 = unlimited)
	MaxUsers     int
	MaxLocations int
	MaxItems     int

	// Feature flags (from plan only)
	Features Features

	// Override provenance — for /limits endpoint to show "3 users (custom override)"
	UsersIsOverride     bool
	LocationsIsOverride bool
	ItemsIsOverride     bool
}

// ============================================================
// Quota helpers — cleaner than inline -1 comparisons
// ============================================================

// WithinUserLimit returns true if current user count is below the cap.
// Unlimited (-1) always returns true.
func (l CompanyLimits) WithinUserLimit(current int64) bool {
	if l.MaxUsers == -1 {
		return true
	}
	return current < int64(l.MaxUsers)
}

// WithinLocationLimit returns true if current location count is below the cap.
// Unlimited (-1) always returns true.
func (l CompanyLimits) WithinLocationLimit(current int64) bool {
	if l.MaxLocations == -1 {
		return true
	}
	return current < int64(l.MaxLocations)
}

// WithinItemLimit returns true if current item count is below the cap.
// Unlimited (-1) always returns true.
func (l CompanyLimits) WithinItemLimit(current int64) bool {
	if l.MaxItems == -1 {
		return true
	}
	return current < int64(l.MaxItems)
}

// HasFeature returns true if the feature is enabled on this company's plan.
func (l CompanyLimits) HasFeature(key FeatureKey) bool {
	return l.Features.HasFeature(key)
}

// ============================================================
// ResolveLimits — the one function that always gives the right answer
// ============================================================
//
// ResolveLimits reads the company row (plan + overrides), then resolves plan
// defaults via the 5-minute in-memory cache. Previously this was a single
// LEFT JOIN, but the plan half never changes within a session and the JSON
// features blob was being unmarshaled on every single limit check — a pure
// waste of CPU on the hot path (item create, QR scan gating, etc.).
//
// Call this from every service method that enforces a limit:
//   - CreateLocation   → WithinLocationLimit
//   - CreateEmployee   → WithinUserLimit
//   - CreateItem       → WithinItemLimit
//   - RequireFeature   → HasFeature
//
// It takes db.DBTX so it works both inside a transaction (pass tx) and
// standalone (pass s.db.DBTX()). The companies lookup is a single-row PK hit;
// the plan side is served from memory after the first call.
//
// Callers already have the company row in most cases (e.g. Service.CreateLocation
// fetches the company first). To avoid the extra query there, use
// ResolveLimitsForCompany which takes the pre-fetched company fields. Both
// methods return identical results.
func ResolveLimits(ctx context.Context, q db.DBTX, companyID int64) (*CompanyLimits, error) {
	var (
		planCode          string
		usersOverride     *int
		locationsOverride *int
		itemsOverride     *int
	)
	err := q.QueryRow(ctx, `
		SELECT plan, max_users_override, max_locations_override, max_items_override
		FROM companies
		WHERE id = $1
	`, companyID).Scan(&planCode, &usersOverride, &locationsOverride, &itemsOverride)
	if err == pgx.ErrNoRows {
		return nil, ErrCompanyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("resolve limits: %w", err)
	}

	plan, err := getPlanCached(ctx, q, planCode)
	if err != nil {
		return nil, err
	}

	return &CompanyLimits{
		Plan:                PlanCode(planCode),
		PlanName:            plan.name,
		MaxUsers:            firstNonNilInt(usersOverride, plan.maxUsers),
		MaxLocations:        firstNonNilInt(locationsOverride, plan.maxLocs),
		MaxItems:            firstNonNilInt(itemsOverride, plan.maxItems),
		Features:            plan.features,
		UsersIsOverride:     usersOverride != nil,
		LocationsIsOverride: locationsOverride != nil,
		ItemsIsOverride:     itemsOverride != nil,
	}, nil
}

// ResolveLimitsForCompany is the same logic when the caller already has the
// company's plan + override fields loaded (e.g. from a GetByID that returned
// them). Saves one round-trip. Plan defaults come from the 5-minute cache, so
// in the steady state this is a pure in-memory operation — no DB hit at all.
//
// Use this when the calling service has already done:
//
//	company, _ := repo.GetByID(ctx, tx, companyID)
//
// and wants limits without a second companies lookup.
func ResolveLimitsForCompany(
	ctx context.Context,
	q db.DBTX,
	planCode string,
	usersOverride, locationsOverride, itemsOverride *int,
) (*CompanyLimits, error) {
	plan, err := getPlanCached(ctx, q, planCode)
	if err != nil {
		return nil, err
	}
	return &CompanyLimits{
		Plan:                PlanCode(planCode),
		PlanName:            plan.name,
		MaxUsers:            firstNonNilInt(usersOverride, plan.maxUsers),
		MaxLocations:        firstNonNilInt(locationsOverride, plan.maxLocs),
		MaxItems:            firstNonNilInt(itemsOverride, plan.maxItems),
		Features:            plan.features,
		UsersIsOverride:     usersOverride != nil,
		LocationsIsOverride: locationsOverride != nil,
		ItemsIsOverride:     itemsOverride != nil,
	}, nil
}

// firstNonNilInt returns the pointed-to int, or the fallback if nil.
// The "override wins if non-NULL" rule in one function.
func firstNonNilInt(p *int, fallback int) int {
	if p != nil {
		return *p
	}
	return fallback
}

// ============================================================
// Usage snapshot — for the /limits endpoint
// ============================================================

// UsageSnapshot is what /companies/{uuid}/limits returns alongside
// CompanyLimits. It answers "how many do I have?" so the UI can render
// "3 of 5 locations used" without separate count queries.
type UsageSnapshot struct {
	Users     int64 `json:"users"`
	Locations int64 `json:"locations"`
	Items     int64 `json:"items"`
}

// FetchUsage counts current active resources for a company.
// Called only by the /limits endpoint — the enforcement path counts the
// specific resource it's about to add, not all three.
func FetchUsage(ctx context.Context, q db.DBTX, companyID int64) (*UsageSnapshot, error) {
	var u UsageSnapshot
	err := q.QueryRow(ctx, `
		SELECT
			(SELECT count(*) FROM company_employees WHERE company_id = $1 AND is_active = true),
			(SELECT count(*) FROM company_locations WHERE company_id = $1 AND active = true),
			(SELECT count(*) FROM items WHERE company_id = $1 AND is_active = true)
	`, companyID).Scan(&u.Users, &u.Locations, &u.Items)
	if err != nil {
		return nil, fmt.Errorf("fetch usage: %w", err)
	}
	return &u, nil
}

// LimitError builds a *specific* 409 for a quota rejection — names the plan,
// the cap, and the current count so the UI can show a real message instead of
// a generic "you're over".
//
// Example output for a Store-plan company at their location cap:
//
//	409 LOCATION_LIMIT_REACHED
//	"plan \"store\" allows 1 location; you have 1. Upgrade to add more."
func LimitError(kind string, plan PlanCode, max int, current int) *apperr.AppError {
	return apperr.Conflict(
		kind+"_LIMIT_REACHED",
		fmt.Sprintf("plan %q allows %d %s; you have %d. Upgrade to add more.",
			plan, max, strings.ToLower(kind), current),
	)
}