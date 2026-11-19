package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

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
func (l CompanyLimits) WithinLocationLimit(current int64) bool {
	if l.MaxLocations == -1 {
		return true
	}
	return current < int64(l.MaxLocations)
}

// WithinItemLimit returns true if current item count is below the cap.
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
// ResolveLimits reads companies + plans in one query, applies the override-
// first rule, and returns the effective limits.
//
// Call this from every service method that enforces a limit:
//   - CreateLocation   → WithinLocationLimit
//   - CreateEmployee   → WithinUserLimit
//   - CreateItem       → WithinItemLimit
//   - RequireFeature   → HasFeature
//
// It takes db.DBTX so it works both inside a transaction (pass tx) and
// standalone (pass s.db.DBTX()). The query is a single-row join with
// primary-key index hits — ~100µs, not the bottleneck in any request.
//
// Callers already have the company row in most cases (e.g. Service.CreateLocation
// fetches the company first). To avoid the extra query there, use
// ResolveLimitsForCompany which takes the pre-fetched company. Both methods
// return identical results.
func ResolveLimits(ctx context.Context, q db.DBTX, companyID int64) (*CompanyLimits, error) {
	row := q.QueryRow(ctx, `
		SELECT
			c.plan,
			c.max_users_override,
			c.max_locations_override,
			c.max_items_override,
			p.name,
			p.max_users,
			p.max_locations,
			p.max_items,
			p.features
		FROM companies c
		LEFT JOIN plans p ON p.code = c.plan
		WHERE c.id = $1
	`, companyID)

	return scanLimits(row)
}

// ResolveLimitsForCompany is the same logic when the caller already has the
// company's plan + override fields loaded (e.g. from a GetByID that returned
// them). Saves one round-trip. The plan defaults are still fetched (1 row,
// indexed by PK) because they aren't on the companies table.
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
	row := q.QueryRow(ctx, `
		SELECT name, max_users, max_locations, max_items, features
		FROM plans
		WHERE code = $1
	`, planCode)

	var (
		planName     string
		planMaxUsers int
		planMaxLocs  int
		planMaxItems int
		planFeatures []byte
	)
	if err := row.Scan(&planName, &planMaxUsers, &planMaxLocs, &planMaxItems, &planFeatures); err != nil {
		if err == pgx.ErrNoRows {
			return nil, fmt.Errorf("%w: %q (referenced by company but not in catalog)",
				ErrPlanNotFound, planCode)
		}
		return nil, fmt.Errorf("resolve plan defaults: %w", err)
	}

	lim := &CompanyLimits{
		Plan:                PlanCode(planCode),
		PlanName:            planName,
		MaxUsers:            firstNonNilInt(usersOverride, planMaxUsers),
		MaxLocations:        firstNonNilInt(locationsOverride, planMaxLocs),
		MaxItems:            firstNonNilInt(itemsOverride, planMaxItems),
		UsersIsOverride:     usersOverride != nil,
		LocationsIsOverride: locationsOverride != nil,
		ItemsIsOverride:     itemsOverride != nil,
	}
	if len(planFeatures) > 0 {
		if err := json.Unmarshal(planFeatures, &lim.Features); err != nil {
			return nil, fmt.Errorf("decode plan features: %w", err)
		}
	}
	return lim, nil
}

// scanLimits parses the row from ResolveLimits's join.
// Plan fields are nullable because LEFT JOIN — if plan row is missing,
// we can return a precise error instead of "no rows".
func scanLimits(row pgx.Row) (*CompanyLimits, error) {
	var (
		planCode          string
		usersOverride     *int
		locationsOverride *int
		itemsOverride     *int
		planName          *string
		planMaxUsers      *int
		planMaxLocations  *int
		planMaxItems      *int
		planFeatures      []byte
	)

	err := row.Scan(
		&planCode,
		&usersOverride, &locationsOverride, &itemsOverride,
		&planName, &planMaxUsers, &planMaxLocations, &planMaxItems, &planFeatures,
	)
	if err == pgx.ErrNoRows {
		return nil, ErrCompanyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("resolve limits: %w", err)
	}

	// LEFT JOIN returned NULL plan fields → the company's plan_code has no
	// matching row in plans. This is a data-integrity failure (the FK
	// should prevent it), but if it happens, fail loud rather than silently
	// returning wrong limits.
	if planName == nil || planMaxUsers == nil || planMaxLocations == nil || planMaxItems == nil {
		return nil, fmt.Errorf("%w: %q (company %d references unknown plan — data integrity issue)",
			ErrPlanNotFound, planCode, 0)
	}

	lim := &CompanyLimits{
		Plan:                PlanCode(planCode),
		PlanName:            *planName,
		MaxUsers:            firstNonNilInt(usersOverride, *planMaxUsers),
		MaxLocations:        firstNonNilInt(locationsOverride, *planMaxLocations),
		MaxItems:            firstNonNilInt(itemsOverride, *planMaxItems),
		UsersIsOverride:     usersOverride != nil,
		LocationsIsOverride: locationsOverride != nil,
		ItemsIsOverride:     itemsOverride != nil,
	}
	if len(planFeatures) > 0 {
		if err := json.Unmarshal(planFeatures, &lim.Features); err != nil {
			return nil, fmt.Errorf("decode plan features: %w", err)
		}
	}
	return lim, nil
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
