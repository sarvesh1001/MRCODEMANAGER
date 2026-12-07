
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

const planCacheTTL = 5 * time.Minute

type cachedPlan struct {
	name         string
	pricingModel string
	maxUsers     int
	maxLocs      int
	maxItems     int
	features     Features
	expiresAt    time.Time
}

var (
	planCacheMu sync.RWMutex
	planCache   = map[string]cachedPlan{}
)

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
		SELECT name, pricing_model, max_users, max_locations, max_items, features
		FROM plans
		WHERE code = $1
	`, planCode).Scan(&cp.name, &cp.pricingModel, &cp.maxUsers, &cp.maxLocs, &cp.maxItems, &planFeatures)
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

type CompanyLimits struct {
	Plan     PlanCode
	PlanName string

	// Effective quota (override or purchased_locations/plan default; -1 = unlimited)
	MaxUsers           int
	MaxLocations       int
	MaxItems           int
	PurchasedLocations int

	Features Features

	UsersIsOverride     bool
	LocationsIsOverride bool
	ItemsIsOverride     bool
}

func (l CompanyLimits) WithinUserLimit(current int64) bool {
	if l.MaxUsers == -1 {
		return true
	}
	return current < int64(l.MaxUsers)
}

func (l CompanyLimits) WithinLocationLimit(current int64) bool {
	if l.MaxLocations == -1 {
		return true
	}
	return current < int64(l.MaxLocations)
}

func (l CompanyLimits) WithinItemLimit(current int64) bool {
	if l.MaxItems == -1 {
		return true
	}
	return current < int64(l.MaxItems)
}

func (l CompanyLimits) HasFeature(key FeatureKey) bool {
	return l.Features.HasFeature(key)
}

func ResolveLimits(ctx context.Context, q db.DBTX, companyID int64) (*CompanyLimits, error) {
	var (
		planCode           string
		purchasedLocations int
		usersOverride      *int
		locationsOverride  *int
		itemsOverride      *int
	)
	err := q.QueryRow(ctx, `
		SELECT plan, purchased_locations, max_users_override, max_locations_override, max_items_override
		FROM companies
		WHERE id = $1
	`, companyID).Scan(&planCode, &purchasedLocations, &usersOverride, &locationsOverride, &itemsOverride)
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

	defaultMaxLocs := plan.maxLocs
	if plan.pricingModel == "per_location" && plan.maxLocs != -1 {
		if purchasedLocations < 1 {
			purchasedLocations = 1
		}
		defaultMaxLocs = purchasedLocations * plan.maxLocs
	}

	return &CompanyLimits{
		Plan:                PlanCode(planCode),
		PlanName:            plan.name,
		MaxUsers:            firstNonNilInt(usersOverride, plan.maxUsers),
		MaxLocations:        firstNonNilInt(locationsOverride, defaultMaxLocs),
		MaxItems:            firstNonNilInt(itemsOverride, plan.maxItems),
		PurchasedLocations:  purchasedLocations,
		Features:            plan.features,
		UsersIsOverride:     usersOverride != nil,
		LocationsIsOverride: locationsOverride != nil,
		ItemsIsOverride:     itemsOverride != nil,
	}, nil
}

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
		PurchasedLocations:  1,
		Features:            plan.features,
		UsersIsOverride:     usersOverride != nil,
		LocationsIsOverride: locationsOverride != nil,
		ItemsIsOverride:     itemsOverride != nil,
	}, nil
}

func firstNonNilInt(p *int, fallback int) int {
	if p != nil {
		return *p
	}
	return fallback
}

type UsageSnapshot struct {
	Users     int64 `json:"users"`
	Locations int64 `json:"locations"`
	Items     int64 `json:"items"`
}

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

func LimitError(kind string, plan PlanCode, max int, current int) *apperr.AppError {
	if strings.EqualFold(kind, "LOCATION") {
		return apperr.Conflict(
			"LOCATION_LIMIT_REACHED",
			fmt.Sprintf("godown limit reached (%d of %d allowed). Pay ₹500/month per additional godown to add more.",
				current, max),
		)
	}
	return apperr.Conflict(
		kind+"_LIMIT_REACHED",
		fmt.Sprintf("plan %q allows %d %s; you have %d. Upgrade to add more.",
			plan, max, strings.ToLower(kind), current),
	)
}
