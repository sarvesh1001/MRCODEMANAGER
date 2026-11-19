package billing

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const defaultGraceDays = 7

// ExpiryWorker drives time-based subscription state transitions and schedules
// reminder rows. It must be started once at app startup and stopped on shutdown.
//
// Design notes:
//
//  1. Each transition runs in its own transaction so one failure does not block
//     the rest of the batch. Transitions are guarded with a conditional UPDATE
//     (WHERE status = from) so a racing manual action wins — the worker skips
//     the row if it was already moved.
//
//  2. The worker does NOT write to audit_log. audit_log's chk_audit_actor
//     constraint requires a non-null platform_admin_id or company_user_id, and
//     a "system" actor has neither. subscription_events.actor_type='system'
//     is the record for worker events. If audit_log entries are required for
//     these later, add an actor_type column in a new migration.
//
//  3. Reminders are scheduled on a daily tick using ON CONFLICT DO NOTHING
//     against the (subscription_id, reminder_type) unique constraint.
type ExpiryWorker struct {
	db      *db.Client
	subRepo *SubscriptionRepository
	log     *slog.Logger

	stateInterval time.Duration
	dailyInterval time.Duration

	stopOnce sync.Once
	stopCh   chan struct{}
	doneCh   chan struct{}
}

func NewExpiryWorker(db *db.Client, subRepo *SubscriptionRepository, log *slog.Logger) *ExpiryWorker {
	return &ExpiryWorker{
		db:            db,
		subRepo:       subRepo,
		log:           log,
		stateInterval: 5 * time.Minute,
		dailyInterval: 24 * time.Hour,
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
	}
}

// Start spawns the worker goroutine. Safe to call once.
func (w *ExpiryWorker) Start(ctx context.Context) {
	go w.run(ctx)
}

// Stop signals the worker to shut down and waits for the goroutine to exit.
func (w *ExpiryWorker) Stop() {
	w.stopOnce.Do(func() { close(w.stopCh) })
	<-w.doneCh
}

// RunOnce is a manual trigger for testing. Not part of the ticker loop.
func (w *ExpiryWorker) RunOnce(ctx context.Context) {
	w.tickState(ctx)
	w.tickReminders(ctx)
}

func (w *ExpiryWorker) run(ctx context.Context) {
	defer close(w.doneCh)

	w.log.Info("expiry worker started",
		"state_interval", w.stateInterval,
		"daily_interval", w.dailyInterval,
	)

	stateTicker := time.NewTicker(w.stateInterval)
	defer stateTicker.Stop()

	dailyTicker := time.NewTicker(w.dailyInterval)
	defer dailyTicker.Stop()

	// Run once at startup so fresh state is picked up immediately.
	w.tickState(ctx)
	w.tickReminders(ctx)

	for {
		select {
		case <-ctx.Done():
			w.log.Info("expiry worker stopping (context cancelled)")
			return
		case <-w.stopCh:
			w.log.Info("expiry worker stopping")
			return
		case <-stateTicker.C:
			w.tickState(ctx)
		case <-dailyTicker.C:
			w.tickReminders(ctx)
		}
	}
}

// ── state tick ───────────────────────────────────────────────────────────────

func (w *ExpiryWorker) tickState(ctx context.Context) {
	if err := w.expireTrials(ctx); err != nil {
		w.log.Error("expiry worker: expire trials", "err", err)
	}
	if err := w.finalizeScheduledCancels(ctx); err != nil {
		w.log.Error("expiry worker: finalize cancels", "err", err)
	}
	if err := w.enterGrace(ctx); err != nil {
		w.log.Error("expiry worker: enter grace", "err", err)
	}
	if err := w.suspendAfterGrace(ctx); err != nil {
		w.log.Error("expiry worker: suspend after grace", "err", err)
	}
}

func (w *ExpiryWorker) expireTrials(ctx context.Context) error {
	subs, err := w.subRepo.FindTrialsExpiring(ctx, w.db.DBTX(), time.Now().UTC())
	if err != nil {
		return fmt.Errorf("find trials: %w", err)
	}
	for _, sub := range subs {
		if err := w.transition(ctx, sub, SubTrialing, SubExpired, EventTrialEnded, nil, map[string]any{
			"reason":     "trial_period_ended",
			"period_end": sub.PeriodEnd,
		}); err != nil {
			w.log.Warn("worker: trial expire failed",
				"sub_id", sub.SubscriptionID, "company_id", sub.CompanyID, "err", err)
		}
	}
	return nil
}

func (w *ExpiryWorker) finalizeScheduledCancels(ctx context.Context) error {
	subs, err := w.subRepo.FindCanceledAtPeriodEnd(ctx, w.db.DBTX(), time.Now().UTC())
	if err != nil {
		return fmt.Errorf("find scheduled cancels: %w", err)
	}
	for _, sub := range subs {
		if err := w.transition(ctx, sub, SubActive, SubCanceled, EventCanceled, nil, map[string]any{
			"reason":        "cancel_at_period_end_reached",
			"period_end":    sub.PeriodEnd,
			"cancel_reason": derefString(sub.CancelReason),
		}); err != nil {
			w.log.Warn("worker: finalize cancel failed",
				"sub_id", sub.SubscriptionID, "company_id", sub.CompanyID, "err", err)
		}
	}
	return nil
}

func (w *ExpiryWorker) enterGrace(ctx context.Context) error {
	subs, err := w.subRepo.FindActiveExpiring(ctx, w.db.DBTX(), time.Now().UTC())
	if err != nil {
		return fmt.Errorf("find active expiring: %w", err)
	}
	for _, sub := range subs {
		graceEnd := time.Now().UTC().AddDate(0, 0, defaultGraceDays)
		if err := w.transition(ctx, sub, SubActive, SubPastDue, EventEnteredGrace, &graceEnd, map[string]any{
			"reason":               "period_end_reached",
			"period_end":           sub.PeriodEnd,
			"grace_period_ends_at": graceEnd,
		}); err != nil {
			w.log.Warn("worker: enter grace failed",
				"sub_id", sub.SubscriptionID, "company_id", sub.CompanyID, "err", err)
		}
	}
	return nil
}

func (w *ExpiryWorker) suspendAfterGrace(ctx context.Context) error {
	subs, err := w.subRepo.FindExpiredGrace(ctx, w.db.DBTX(), time.Now().UTC())
	if err != nil {
		return fmt.Errorf("find expired grace: %w", err)
	}
	for _, sub := range subs {
		if err := w.transition(ctx, sub, SubPastDue, SubExpired, EventExpired, nil, map[string]any{
			"reason": "grace_period_ended",
		}); err != nil {
			w.log.Warn("worker: suspend failed",
				"sub_id", sub.SubscriptionID, "company_id", sub.CompanyID, "err", err)
		}
	}
	return nil
}

// transition applies a state change guarded by a conditional UPDATE. If the
// row was already moved (manual action or racing worker), the update is a
// no-op and we return nil without emitting any event/cache change.
func (w *ExpiryWorker) transition(
	ctx context.Context,
	sub *Subscription,
	from, to SubscriptionStatus,
	eventType EventType,
	graceEndsAt *time.Time,
	meta map[string]any,
) error {
	return w.db.WithTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE subscriptions
			SET status = $2, updated_at = now()
			WHERE subscription_id = $1 AND status = $3
		`, sub.SubscriptionID, string(to), string(from))
		if err != nil {
			return fmt.Errorf("update status: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil // already transitioned elsewhere
		}

		fresh, err := w.subRepo.GetByID(ctx, tx, sub.SubscriptionID)
		if err != nil {
			return err
		}

		if err := w.subRepo.SyncCompanyCache(ctx, tx, CompanyCacheUpdate{
			CompanyID:          fresh.CompanyID,
			SubscriptionID:     &fresh.SubscriptionID,
			PlanCode:           string(fresh.PlanCode),
			SubscriptionStatus: string(to),
			Status:             statusForCompany(to),
			PeriodStart:        &fresh.PeriodStart,
			PeriodEnd:          &fresh.PeriodEnd,
			GracePeriodEndsAt:  graceEndsAt,
		}); err != nil {
			return err
		}

		if err := w.subRepo.AppendEvent(ctx, tx, AppendEventParams{
			SubscriptionID: fresh.SubscriptionID,
			CompanyID:      fresh.CompanyID,
			EventType:      eventType,
			FromStatus:     strPtr(string(from)),
			ToStatus:       strPtr(string(to)),
			FromPlanCode:   strPtr(string(fresh.PlanCode)),
			ToPlanCode:     strPtr(string(fresh.PlanCode)),
			Metadata:       meta,
			ActorType:      ActorSystem,
			ActorID:        nil,
		}); err != nil {
			return err
		}

		w.log.Info("worker transition",
			"sub_id", fresh.SubscriptionID,
			"company_id", fresh.CompanyID,
			"from", string(from),
			"to", string(to),
			"event", string(eventType),
		)
		return nil
	})
}

// ── daily tick ───────────────────────────────────────────────────────────────

func (w *ExpiryWorker) tickReminders(ctx context.Context) {
	now := time.Now().UTC()
	offsets := []struct {
		days                  int
		trialType, activeType ReminderType
	}{
		{7, ReminderTrialEnding7d, ReminderRenewalDue7d},
		{3, ReminderTrialEnding3d, ReminderRenewalDue3d},
		{1, ReminderTrialEnding1d, ReminderRenewalDue1d},
		{0, ReminderTrialEnded, ReminderRenewalDueToday},
	}
	for _, off := range offsets {
		target := now.AddDate(0, 0, off.days)
		start := time.Date(target.Year(), target.Month(), target.Day(), 0, 0, 0, 0, time.UTC)
		end := start.Add(24 * time.Hour)

		if err := w.scheduleForStatus(ctx, "trialing", "trial_end", start, end, off.trialType); err != nil {
			w.log.Error("reminder: trial schedule", "offset", off.days, "err", err)
		}
		if err := w.scheduleForStatus(ctx, "active", "period_end", start, end, off.activeType); err != nil {
			w.log.Error("reminder: active schedule", "offset", off.days, "err", err)
		}
	}
}

// scheduleForStatus inserts reminder rows for subs of the given status whose
// dateCol falls in [start, end). Deduplicates against the unique constraint on
// (subscription_id, reminder_type).
func (w *ExpiryWorker) scheduleForStatus(
	ctx context.Context,
	status, dateCol string,
	start, end time.Time,
	reminderType ReminderType,
) error {
	// dateCol is a whitelisted column identifier — never user input.
	q := fmt.Sprintf(`
		INSERT INTO subscription_reminders (company_id, subscription_id, reminder_type, scheduled_for)
		SELECT s.company_id, s.subscription_id, $1, $3
		FROM subscriptions s
		WHERE s.status = $2
		  AND s.%s >= $3
		  AND s.%s <  $4
		ON CONFLICT (subscription_id, reminder_type) DO NOTHING
	`, dateCol, dateCol)

	_, err := w.db.DBTX().Exec(ctx, q, string(reminderType), status, start, end)
	if err != nil {
		return fmt.Errorf("schedule %s: %w", reminderType, err)
	}
	return nil
}
