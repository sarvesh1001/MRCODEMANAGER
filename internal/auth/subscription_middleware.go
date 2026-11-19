package auth

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type CompanySubscriptionState struct {
	Status            string
	CurrentPeriodEnd  *time.Time
	GracePeriodEndsAt *time.Time
}

type CompanySubscriptionChecker interface {
	GetCompanySubscriptionState(ctx context.Context, companyID int64) (*CompanySubscriptionState, error)
}

type DBSubscriptionChecker struct {
	db *db.Client
}

func NewDBSubscriptionChecker(dbClient *db.Client) *DBSubscriptionChecker {
	return &DBSubscriptionChecker{db: dbClient}
}

func (c *DBSubscriptionChecker) GetCompanySubscriptionState(ctx context.Context, companyID int64) (*CompanySubscriptionState, error) {
	var st CompanySubscriptionState
	err := c.db.DBTX().QueryRow(ctx, `
		SELECT status, current_period_end, grace_period_ends_at
		FROM companies
		WHERE id = $1
	`, companyID).Scan(&st.Status, &st.CurrentPeriodEnd, &st.GracePeriodEndsAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("COMPANY_NOT_FOUND", "company not found")
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func RequireUsableSubscription(checker CompanySubscriptionChecker) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, ok := FromContext(r.Context())
			if !ok {
				writeAuthError(w, http.StatusInternalServerError, "auth middleware misconfigured")
				return
			}
			if actor.IsPlatformAdmin() {
				next.ServeHTTP(w, r)
				return
			}

			state, err := checker.GetCompanySubscriptionState(r.Context(), actor.CompanyID)
			if err != nil {
				var ae *apperr.AppError
				if errors.As(err, &ae) {
					writeAuthAppErr(w, ae)
					return
				}
				writeAuthError(w, http.StatusInternalServerError, "subscription check unavailable")
				return
			}

			isWrite := r.Method != http.MethodGet &&
				r.Method != http.MethodHead &&
				r.Method != http.MethodOptions
			now := time.Now().UTC()

			switch state.Status {
			case "active":
				next.ServeHTTP(w, r)
				return
			case "trial":
				if state.CurrentPeriodEnd != nil && now.After(*state.CurrentPeriodEnd) {
					writeAuthAppErr(w, ErrSubscriptionExpired)
					return
				}
				next.ServeHTTP(w, r)
				return
			case "past_due":
				if state.GracePeriodEndsAt != nil && now.After(*state.GracePeriodEndsAt) {
					writeAuthAppErr(w, ErrSubscriptionExpired)
					return
				}
				if isWrite {
					writeAuthAppErr(w, apperr.PaymentRequired(
						"SUBSCRIPTION_PAST_DUE",
						"subscription is past due; renew to continue making changes",
					))
					return
				}
				w.Header().Set("X-Subscription-Warning", "past_due")
				next.ServeHTTP(w, r)
				return
			case "suspended":
				writeAuthAppErr(w, ErrCompanySuspended)
				return
			case "closed":
				writeAuthAppErr(w, ErrCompanyClosed)
				return
			default: // "expired" or unknown
				writeAuthAppErr(w, ErrSubscriptionExpired)
				return
			}
		})
	}
}
