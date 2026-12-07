package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/idempotency"
)

type Service struct {
	db       *db.Client
	planRepo *PlanRepository
	subRepo  *SubscriptionRepository
	audit    *audit.Service
	idem     idempotency.Store
	log      *slog.Logger
}

func NewService(
	db *db.Client,
	planRepo *PlanRepository,
	subRepo *SubscriptionRepository,
	auditSvc *audit.Service,
	idem idempotency.Store,
	log *slog.Logger,
) *Service {
	return &Service{
		db: db, planRepo: planRepo, subRepo: subRepo,
		audit: auditSvc, idem: idem, log: log,
	}
}

// ============================================================
// StartTrial — public + InTx variants
// ============================================================

func (s *Service) StartTrial(
	ctx context.Context,
	companyID int64,
	planCode PlanCode,
	actor auth.Actor,
	ip, ua string,
) (*Subscription, error) {
	if !planCode.Valid() {
		return nil, apperr.Validation("INVALID_PLAN_CODE", "invalid plan code")
	}

	idemKey := idempotency.KeyFromContext(ctx)
	var result *Subscription

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		sub, err := s.startTrialInTx(ctx, tx, companyID, planCode, actor, ip, ua)
		if err != nil {
			return err
		}
		result = sub
		s.finalizeIdemKey(ctx, tx, idemKey, 201, sub)
		return nil
	})
	return result, err
}

func (s *Service) StartTrialInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	planCode PlanCode,
	actor auth.Actor,
	ip, ua string,
) (*Subscription, error) {
	return s.startTrialInTx(ctx, tx, companyID, planCode, actor, ip, ua)
}

func (s *Service) startTrialInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	planCode PlanCode,
	actor auth.Actor,
	ip, ua string,
) (*Subscription, error) {
	plan, err := s.planRepo.GetByCode(ctx, tx, planCode)
	if err != nil {
		return nil, err
	}
	if !plan.IsActive {
		return nil, ErrPlanInactive
	}

	locQty := 1
	_ = tx.QueryRow(ctx, `SELECT purchased_locations FROM companies WHERE id = $1`, companyID).Scan(&locQty)
	if locQty < 1 {
		locQty = 1
	}

	now := time.Now().UTC()
	status := SubTrialing
	var periodEnd time.Time
	var trialStart, trialEnd *time.Time

	if plan.TrialDays > 0 {
		periodEnd = now.AddDate(0, 0, plan.TrialDays)
		trialStart = &now
		te := periodEnd
		trialEnd = &te
	} else {
		status = SubActive
		periodEnd = now.AddDate(0, 0, CycleMonthly.Days())
	}

	unitPrice := plan.PriceMonthlyINR
	totalPrice := unitPrice * float64(locQty)

	sub, err := s.subRepo.Create(ctx, tx, CreateSubscriptionParams{
		CompanyID:         companyID,
		PlanCode:          plan.Code,
		Status:            status,
		BillingCycle:      CycleMonthly,
		DurationDays:      CycleMonthly.Days(),
		PeriodStart:       now,
		PeriodEnd:         periodEnd,
		TrialStart:        trialStart,
		TrialEnd:          trialEnd,
		LocationQuantity:  locQty,
		UnitPriceLockedIn: unitPrice,
		PriceLockedIn:     totalPrice,
		Currency:          "INR",
		AutoRenew:         false,
	})
	if err != nil {
		return nil, err
	}

	companyStatus := "trial"
	if status == SubActive {
		companyStatus = "active"
	}
	if err := s.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
		CompanyID:          companyID,
		SubscriptionID:     &sub.SubscriptionID,
		PlanCode:           string(plan.Code),
		SubscriptionStatus: string(status),
		Status:             companyStatus,
		PeriodStart:        &now,
		PeriodEnd:          &periodEnd,
		PurchasedLocations: &locQty,
	}); err != nil {
		return nil, err
	}

	evtType := EventTrialStarted
	if status == SubActive {
		evtType = EventRenewed
	}
	if err := s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
		SubscriptionID:     sub.SubscriptionID,
		CompanyID:          companyID,
		EventType:          evtType,
		ToStatus:           strPtr(string(status)),
		ToPlanCode:         strPtr(string(plan.Code)),
		ToLocationQuantity: &locQty,
		Metadata: map[string]any{
			"trial_days":        plan.TrialDays,
			"period_end":        periodEnd,
			"location_quantity": locQty,
			"unit_price_locked": unitPrice,
			"price_locked":      totalPrice,
			"billing_cycle":     string(CycleMonthly),
		},
		ActorType: ActorAdmin,
		ActorID:   &actor.AdminID,
	}); err != nil {
		return nil, err
	}

	if err := s.audit.Log(ctx, tx, audit.Entry{
		Action:     "subscription.start",
		EntityType: "subscription",
		EntityID:   sub.SubscriptionID.String(),
		CompanyID:  &companyID,
		Actor:      actor,
		After:      auditJSONSubscription(sub),
		IPAddress:  ip,
		UserAgent:  ua,
	}); err != nil {
		return nil, err
	}

	return sub, nil
}

// ============================================================
// UpdateLocationQuantity — add/remove paid godown slots
// ============================================================

func (s *Service) UpdateLocationQuantity(
	ctx context.Context,
	companyID int64,
	newQuantity int,
	actor auth.Actor,
	ip, ua string,
) (*Subscription, error) {
	if newQuantity < 1 {
		return nil, apperr.Validation("INVALID_LOCATION_QUANTITY", "location_quantity must be >= 1")
	}

	idemKey := idempotency.KeyFromContext(ctx)
	var result *Subscription

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		current, err := s.subRepo.GetActiveByCompanyIDForUpdate(ctx, tx, companyID)
		if err != nil {
			return err
		}
		if current.LocationQuantity == newQuantity {
			result = current
			return nil
		}

		var activeCount int
		if err := tx.QueryRow(ctx, `
			SELECT COUNT(*)::int FROM company_locations WHERE company_id = $1 AND active = true
		`, companyID).Scan(&activeCount); err != nil {
			return fmt.Errorf("count active locations: %w", err)
		}
		if newQuantity < activeCount {
			return apperr.Conflict("ACTIVE_LOCATIONS_EXCEED_QUOTA",
				fmt.Sprintf("company has %d active godowns; deactivate godowns before reducing limit to %d", activeCount, newQuantity))
		}

		plan, err := s.planRepo.GetByCode(ctx, tx, current.PlanCode)
		if err != nil {
			return err
		}
		unitPrice := plan.PriceMonthlyINR
		if current.BillingCycle == CycleYearly {
			unitPrice = plan.PriceYearlyINR
		}
		newTotal := unitPrice * float64(newQuantity)

		if err := s.subRepo.Update(ctx, tx, current.SubscriptionID, UpdateSubscriptionParams{
			LocationQuantity:  &newQuantity,
			UnitPriceLockedIn: &unitPrice,
			PriceLockedIn:     &newTotal,
		}); err != nil {
			return err
		}

		updated, err := s.subRepo.GetByID(ctx, tx, current.SubscriptionID)
		if err != nil {
			return err
		}

		if err := s.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
			CompanyID:          companyID,
			SubscriptionID:     &updated.SubscriptionID,
			PlanCode:           string(updated.PlanCode),
			SubscriptionStatus: string(updated.Status),
			Status:             statusForCompany(updated.Status),
			PeriodStart:        &updated.PeriodStart,
			PeriodEnd:          &updated.PeriodEnd,
			PurchasedLocations: &newQuantity,
		}); err != nil {
			return err
		}

		evtType := EventLocationsAdded
		if newQuantity < current.LocationQuantity {
			evtType = EventLocationsRemoved
		}
		oldQty := current.LocationQuantity
		if err := s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
			SubscriptionID:       updated.SubscriptionID,
			CompanyID:            companyID,
			EventType:            evtType,
			FromStatus:           strPtr(string(current.Status)),
			ToStatus:             strPtr(string(updated.Status)),
			FromPlanCode:         strPtr(string(current.PlanCode)),
			ToPlanCode:           strPtr(string(updated.PlanCode)),
			FromLocationQuantity: &oldQty,
			ToLocationQuantity:   &newQuantity,
			Metadata: map[string]any{
				"old_quantity": oldQty,
				"new_quantity": newQuantity,
				"unit_price":   unitPrice,
				"old_price":    current.PriceLockedIn,
				"new_price":    newTotal,
			},
			ActorType: ActorAdmin,
			ActorID:   &actor.AdminID,
		}); err != nil {
			return err
		}

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "subscription.update_locations",
			EntityType: "subscription",
			EntityID:   updated.SubscriptionID.String(),
			CompanyID:  &companyID,
			Actor:      actor,
			Before:     auditJSONSubscription(current),
			After:      auditJSONSubscription(updated),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		result = updated
		s.finalizeIdemKey(ctx, tx, idemKey, 200, updated)
		return nil
	})
	return result, err
}

// ============================================================
// ChangePlan
// ============================================================

func (s *Service) ChangePlan(
	ctx context.Context,
	companyID int64,
	newPlanCode PlanCode,
	actor auth.Actor,
	ip, ua string,
) (*Subscription, error) {
	if !newPlanCode.Valid() {
		return nil, apperr.Validation("INVALID_PLAN_CODE", "invalid plan code")
	}

	newPlan, err := s.planRepo.GetByCode(ctx, s.db.DBTX(), newPlanCode)
	if err != nil {
		return nil, err
	}
	if !newPlan.IsActive {
		return nil, ErrPlanInactive
	}

	idemKey := idempotency.KeyFromContext(ctx)
	var result *Subscription

	err = s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		current, err := s.subRepo.GetActiveByCompanyIDForUpdate(ctx, tx, companyID)
		if err != nil {
			return err
		}
		if current.PlanCode == newPlanCode {
			return ErrAlreadyOnPlan
		}
		if current.Status == SubPastDue {
			return apperr.Conflict("CANNOT_CHANGE_PLAN_PAST_DUE",
				"cannot change plan while past due; pay outstanding balance first")
		}

		now := time.Now().UTC()
		direction := "upgrade"
		evtType := EventUpgraded
		if newPlan.PriceMonthlyINR < current.UnitPriceLockedIn {
			direction = "downgrade"
			evtType = EventDowngraded
		}

		locQty := current.LocationQuantity
		if locQty < 1 {
			locQty = 1
		}
		unitPrice := newPlan.PriceMonthlyINR
		if current.BillingCycle == CycleYearly {
			unitPrice = newPlan.PriceYearlyINR
		}
		newPrice := unitPrice * float64(locQty)

		var (
			newSub                       *Subscription
			newPeriodStart, newPeriodEnd time.Time
		)

		if current.Status == SubTrialing {
			if err := s.subRepo.Update(ctx, tx, current.SubscriptionID, UpdateSubscriptionParams{
				PlanCode:          &newPlan.Code,
				UnitPriceLockedIn: &unitPrice,
				PriceLockedIn:     &newPrice,
			}); err != nil {
				return err
			}
			newSub, err = s.subRepo.GetByID(ctx, tx, current.SubscriptionID)
			if err != nil {
				return err
			}
			newPeriodStart = current.PeriodStart
			newPeriodEnd = current.PeriodEnd
		} else {
			expired := SubExpired
			nowCopy := now
			if err := s.subRepo.Update(ctx, tx, current.SubscriptionID, UpdateSubscriptionParams{
				Status:    &expired,
				PeriodEnd: &nowCopy,
			}); err != nil {
				return err
			}
			newPeriodStart = now
			newPeriodEnd = now.AddDate(0, 0, current.BillingCycle.Days())
			newSub, err = s.subRepo.Create(ctx, tx, CreateSubscriptionParams{
				CompanyID:         companyID,
				PlanCode:          newPlan.Code,
				Status:            SubActive,
				BillingCycle:      current.BillingCycle,
				DurationDays:      current.BillingCycle.Days(),
				PeriodStart:       newPeriodStart,
				PeriodEnd:         newPeriodEnd,
				LocationQuantity:  locQty,
				UnitPriceLockedIn: unitPrice,
				PriceLockedIn:     newPrice,
				Currency:          current.Currency,
				AutoRenew:         current.AutoRenew,
			})
			if err != nil {
				return err
			}
		}

		if err := s.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
			CompanyID:          companyID,
			SubscriptionID:     &newSub.SubscriptionID,
			PlanCode:           string(newPlan.Code),
			SubscriptionStatus: string(newSub.Status),
			Status:             statusForCompany(newSub.Status),
			PeriodStart:        &newPeriodStart,
			PeriodEnd:          &newPeriodEnd,
		}); err != nil {
			return err
		}

		if err := s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
			SubscriptionID: newSub.SubscriptionID,
			CompanyID:      companyID,
			EventType:      evtType,
			FromPlanCode:   strPtr(string(current.PlanCode)),
			ToPlanCode:     strPtr(string(newPlan.Code)),
			Metadata: map[string]any{
				"direction":   direction,
				"old_price":   current.PriceLockedIn,
				"new_price":   newPrice,
				"price_delta": newPrice - current.PriceLockedIn,
			},
			ActorType: ActorAdmin,
			ActorID:   &actor.AdminID,
		}); err != nil {
			return err
		}

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "subscription.change_plan",
			EntityType: "subscription",
			EntityID:   newSub.SubscriptionID.String(),
			CompanyID:  &companyID,
			Actor:      actor,
			Before:     auditJSONSubscription(current),
			After:      auditJSONSubscription(newSub),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		result = newSub
		s.finalizeIdemKey(ctx, tx, idemKey, 200, newSub)
		return nil
	})
	return result, err
}

// ============================================================
// Renew
// ============================================================

func (s *Service) Renew(
	ctx context.Context,
	companyID int64,
	actor auth.Actor,
	ip, ua string,
) (*Subscription, error) {
	idemKey := idempotency.KeyFromContext(ctx)
	var result *Subscription

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		current, err := s.subRepo.GetActiveByCompanyIDForUpdate(ctx, tx, companyID)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		oldPeriodEnd := current.PeriodEnd
		var newPeriodStart, newPeriodEnd time.Time

		switch current.Status {
		case SubTrialing:
			newPeriodStart = now
			newPeriodEnd = now.AddDate(0, 0, current.BillingCycle.Days())
		case SubActive:
			base := oldPeriodEnd
			if now.After(base) {
				base = now
			}
			newPeriodStart = current.PeriodStart
			newPeriodEnd = base.AddDate(0, 0, current.BillingCycle.Days())
		case SubPastDue:
			newPeriodStart = now
			newPeriodEnd = now.AddDate(0, 0, current.BillingCycle.Days())
		default:
			return ErrNoActiveSubscription
		}

		activeStatus := SubActive
		if err := s.subRepo.Update(ctx, tx, current.SubscriptionID, UpdateSubscriptionParams{
			Status:      &activeStatus,
			PeriodStart: &newPeriodStart,
			PeriodEnd:   &newPeriodEnd,
		}); err != nil {
			return err
		}

		sub, err := s.subRepo.GetByID(ctx, tx, current.SubscriptionID)
		if err != nil {
			return err
		}

		if err := s.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
			CompanyID:          companyID,
			SubscriptionID:     &sub.SubscriptionID,
			PlanCode:           string(sub.PlanCode),
			SubscriptionStatus: string(SubActive),
			Status:             "active",
			PeriodStart:        &newPeriodStart,
			PeriodEnd:          &newPeriodEnd,
		}); err != nil {
			return err
		}

		if err := s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
			SubscriptionID: sub.SubscriptionID,
			CompanyID:      companyID,
			EventType:      EventRenewed,
			FromStatus:     strPtr(string(current.Status)),
			ToStatus:       strPtr(string(SubActive)),
			FromPlanCode:   strPtr(string(current.PlanCode)),
			ToPlanCode:     strPtr(string(sub.PlanCode)),
			Metadata: map[string]any{
				"old_period_end": oldPeriodEnd,
				"new_period_end": newPeriodEnd,
				"duration_days":  current.BillingCycle.Days(),
			},
			ActorType: ActorAdmin,
			ActorID:   &actor.AdminID,
		}); err != nil {
			return err
		}

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "subscription.renew",
			EntityType: "subscription",
			EntityID:   sub.SubscriptionID.String(),
			CompanyID:  &companyID,
			Actor:      actor,
			Before:     auditJSONSubscription(current),
			After:      auditJSONSubscription(sub),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		result = sub
		s.finalizeIdemKey(ctx, tx, idemKey, 200, sub)
		return nil
	})
	return result, err
}

// ============================================================
// Cancel
// ============================================================

func (s *Service) Cancel(
	ctx context.Context,
	companyID int64,
	immediate bool,
	reason string,
	actor auth.Actor,
	ip, ua string,
) (*Subscription, error) {
	idemKey := idempotency.KeyFromContext(ctx)
	var result *Subscription

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		current, err := s.subRepo.GetActiveByCompanyIDForUpdate(ctx, tx, companyID)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		var reasonPtr *string
		if reason != "" {
			reasonPtr = &reason
		}

		var updates UpdateSubscriptionParams
		var newCompanyStatus, newSubStatus string
		var newPeriodEnd *time.Time

		if immediate {
			newSubStatus = string(SubCanceled)
			newCompanyStatus = "expired"
			zeroEnd := now
			newPeriodEnd = &zeroEnd
			canceled := SubCanceled
			updates = UpdateSubscriptionParams{
				Status:            &canceled,
				PeriodEnd:         &zeroEnd,
				CanceledAt:        &now,
				CancelReason:      reasonPtr,
				CancelAtPeriodEnd: boolPtr(false),
			}
		} else {
			newSubStatus = string(current.Status)
			newCompanyStatus = statusForCompany(current.Status)
			updates = UpdateSubscriptionParams{
				CanceledAt:        &now,
				CancelReason:      reasonPtr,
				CancelAtPeriodEnd: boolPtr(true),
			}
		}

		if err := s.subRepo.Update(ctx, tx, current.SubscriptionID, updates); err != nil {
			return err
		}
		sub, err := s.subRepo.GetByID(ctx, tx, current.SubscriptionID)
		if err != nil {
			return err
		}

		periodStart := sub.PeriodStart
		periodEnd := sub.PeriodEnd
		if newPeriodEnd != nil {
			periodEnd = *newPeriodEnd
		}
		if err := s.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
			CompanyID:          companyID,
			SubscriptionID:     &sub.SubscriptionID,
			PlanCode:           string(sub.PlanCode),
			SubscriptionStatus: newSubStatus,
			Status:             newCompanyStatus,
			PeriodStart:        &periodStart,
			PeriodEnd:          &periodEnd,
		}); err != nil {
			return err
		}

		if err := s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
			SubscriptionID: sub.SubscriptionID,
			CompanyID:      companyID,
			EventType:      EventCanceled,
			FromStatus:     strPtr(string(current.Status)),
			ToStatus:       strPtr(newSubStatus),
			FromPlanCode:   strPtr(string(current.PlanCode)),
			ToPlanCode:     strPtr(string(sub.PlanCode)),
			Metadata: map[string]any{
				"immediate": immediate,
				"reason":    reason,
			},
			ActorType: ActorAdmin,
			ActorID:   &actor.AdminID,
		}); err != nil {
			return err
		}

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "subscription.cancel",
			EntityType: "subscription",
			EntityID:   sub.SubscriptionID.String(),
			CompanyID:  &companyID,
			Actor:      actor,
			Before:     auditJSONSubscription(current),
			After:      auditJSONSubscription(sub),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		result = sub
		s.finalizeIdemKey(ctx, tx, idemKey, 200, sub)
		return nil
	})
	return result, err
}

// ============================================================
// Reactivate
// ============================================================

func (s *Service) Reactivate(
	ctx context.Context,
	companyID int64,
	actor auth.Actor,
	ip, ua string,
) (*Subscription, error) {
	idemKey := idempotency.KeyFromContext(ctx)
	var result *Subscription

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		current, err := s.subRepo.GetActiveByCompanyIDForUpdate(ctx, tx, companyID)
		if err != nil {
			return err
		}
		if !current.CancelAtPeriodEnd {
			return apperr.Conflict("NOT_CANCELED", "subscription is not scheduled for cancellation")
		}

		if err := s.subRepo.Update(ctx, tx, current.SubscriptionID, UpdateSubscriptionParams{
			CancelAtPeriodEnd: boolPtr(false),
		}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE subscriptions SET canceled_at = NULL, cancel_reason = NULL
			WHERE subscription_id = $1
		`, current.SubscriptionID); err != nil {
			return err
		}
		sub, err := s.subRepo.GetByID(ctx, tx, current.SubscriptionID)
		if err != nil {
			return err
		}

		if err := s.subRepo.AppendEvent(ctx, tx, AppendEventParams{
			SubscriptionID: sub.SubscriptionID,
			CompanyID:      companyID,
			EventType:      EventReactivated,
			FromStatus:     strPtr(string(current.Status)),
			ToStatus:       strPtr(string(sub.Status)),
			FromPlanCode:   strPtr(string(current.PlanCode)),
			ToPlanCode:     strPtr(string(sub.PlanCode)),
			Metadata: map[string]any{
				"previous_cancel_reason": derefString(current.CancelReason),
				"previous_canceled_at":   current.CanceledAt,
			},
			ActorType: ActorAdmin,
			ActorID:   &actor.AdminID,
		}); err != nil {
			return err
		}

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "subscription.reactivate",
			EntityType: "subscription",
			EntityID:   sub.SubscriptionID.String(),
			CompanyID:  &companyID,
			Actor:      actor,
			Before:     auditJSONSubscription(current),
			After:      auditJSONSubscription(sub),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		result = sub
		s.finalizeIdemKey(ctx, tx, idemKey, 200, sub)
		return nil
	})
	return result, err
}

// ============================================================
// Read methods
// ============================================================

func (s *Service) GetActive(ctx context.Context, companyID int64) (*Subscription, error) {
	return s.subRepo.GetActiveByCompanyID(ctx, s.db.DBTX(), companyID)
}

func (s *Service) GetByID(ctx context.Context, subID uuid.UUID) (*Subscription, error) {
	return s.subRepo.GetByID(ctx, s.db.DBTX(), subID)
}

func (s *Service) ListByCompany(ctx context.Context, companyID int64) ([]*Subscription, error) {
	return s.subRepo.ListByCompanyID(ctx, s.db.DBTX(), companyID, 50)
}

func (s *Service) ListEvents(ctx context.Context, companyID int64) ([]*SubscriptionEvent, error) {
	return s.subRepo.ListEventsByCompanyID(ctx, s.db.DBTX(), companyID, 50)
}

func (s *Service) ListPlans(ctx context.Context) ([]*Plan, error) {
	return s.planRepo.ListPublic(ctx, s.db.DBTX())
}

func (s *Service) ResolveCompanyID(ctx context.Context, companyUUID uuid.UUID) (int64, error) {
	var id int64
	err := s.db.DBTX().QueryRow(ctx,
		`SELECT id FROM companies WHERE company_uuid = $1`, companyUUID,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrCompanyNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("resolve company: %w", err)
	}
	return id, nil
}

// ============================================================
// Idempotency helpers
// ============================================================

func (s *Service) reserveIdemKey(ctx context.Context, tx pgx.Tx, key string) (bool, *Subscription, error) {
	if key == "" {
		return false, nil, nil
	}
	var status int
	var body []byte
	err := tx.QueryRow(ctx, `
		INSERT INTO idempotency_keys (key, status_code, response, expires_at)
		VALUES ($1, 0, '{}'::jsonb, now() + interval '24 hours')
		ON CONFLICT (key) DO UPDATE SET key = idempotency_keys.key
		RETURNING status_code, response
	`, key).Scan(&status, &body)
	if err != nil {
		return false, nil, fmt.Errorf("reserve idempotency key: %w", err)
	}
	if status == 0 {
		return false, nil, nil
	}
	var cached Subscription
	if err := json.Unmarshal(body, &cached); err != nil {
		s.log.Warn("idem replay unmarshal failed — treating as miss", "key", key, "err", err)
		return false, nil, nil
	}
	return true, &cached, nil
}

func (s *Service) finalizeIdemKey(ctx context.Context, tx pgx.Tx, key string, statusCode int, sub *Subscription) {
	if key == "" || sub == nil {
		return
	}
	body, err := json.Marshal(sub)
	if err != nil {
		s.log.Warn("idem response marshal failed", "key", key, "err", err)
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE idempotency_keys SET status_code = $1, response = $2 WHERE key = $3
	`, statusCode, body, key); err != nil {
		s.log.Warn("idem finalize failed", "key", key, "err", err)
	}
}

// ============================================================
// Small helpers
// ============================================================

func statusForCompany(s SubscriptionStatus) string {
	switch s {
	case SubTrialing:
		return "trial"
	case SubActive:
		return "active"
	case SubPastDue:
		return "past_due"
	case SubCanceled:
		return "expired"
	case SubExpired:
		return "expired"
	}
	return "expired"
}

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func auditJSONSubscription(s *Subscription) []byte {
	if s == nil {
		return nil
	}
	b, _ := json.Marshal(s)
	return b
}
