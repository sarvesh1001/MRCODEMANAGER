package auth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const (
	AllLocationsSentinel = "ALL"
	LocationModeAll      = "all"
	LocationModeSingle   = "location"
	AccessLevelView      = "view"
	AccessLevelManage    = "manage"
)

type LocationContext struct {
	Mode        string // "all" | "location"
	LocationID  int64  // 0 when Mode == "all"
	AccessLevel string // "view" | "manage"
}

type locationCtxKey struct{}

func WithLocationContext(ctx context.Context, lc LocationContext) context.Context {
	return context.WithValue(ctx, locationCtxKey{}, lc)
}

func LocationContextFromContext(ctx context.Context) (LocationContext, bool) {
	lc, ok := ctx.Value(locationCtxKey{}).(LocationContext)
	return lc, ok
}

type LocationAccessChecker interface {
	IsLocationActiveInCompany(ctx context.Context, companyID, locationID int64) (bool, error)
	GetEmployeeLocationAccessLevel(ctx context.Context, companyID int64, userID uuid.UUID, locationID int64) (string, bool, error)
}

type DBStoreLocationChecker struct {
	db *db.Client
}

func NewDBStoreLocationChecker(dbClient *db.Client) *DBStoreLocationChecker {
	return &DBStoreLocationChecker{db: dbClient}
}

func (c *DBStoreLocationChecker) IsLocationActiveInCompany(ctx context.Context, companyID, locationID int64) (bool, error) {
	var ok bool
	err := c.db.DBTX().QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM company_locations
			WHERE id = $1 AND company_id = $2 AND active = true
		)
	`, locationID, companyID).Scan(&ok)
	return ok, err
}

func (c *DBStoreLocationChecker) GetEmployeeLocationAccessLevel(
	ctx context.Context,
	companyID int64,
	userID uuid.UUID,
	locationID int64,
) (string, bool, error) {
	var level string
	err := c.db.DBTX().QueryRow(ctx, `
		SELECT access_level
		FROM employee_location_access
		WHERE company_id = $1 AND user_id = $2 AND location_id = $3
	`, companyID, userID, locationID).Scan(&level)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return level, true, nil
}

func RequireLocationAccess(checker LocationAccessChecker) func(http.Handler) http.Handler {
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

			rawHeader := strings.TrimSpace(r.Header.Get("X-Location-ID"))
			if rawHeader == "" {
				writeAuthAppErr(w, apperr.Validation("MISSING_LOCATION_ID", "X-Location-ID header is required"))
				return
			}

			isWrite := r.Method != http.MethodGet &&
				r.Method != http.MethodHead &&
				r.Method != http.MethodOptions

			if strings.EqualFold(rawHeader, AllLocationsSentinel) {
				if actor.LocationScope != LocationScopeAll {
					writeAuthAppErr(w, apperr.Forbidden("LOCATION_SCOPE_DENIED", "company-wide view is not permitted for this user"))
					return
				}
				if isWrite {
					writeAuthAppErr(w, apperr.Validation("LOCATION_ALL_READ_ONLY", "X-Location-ID: ALL cannot be used for write operations"))
					return
				}
				ctx := WithLocationContext(r.Context(), LocationContext{
					Mode:        LocationModeAll,
					LocationID:  0,
					AccessLevel: AccessLevelManage,
				})
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}

			locID, err := strconv.ParseInt(rawHeader, 10, 64)
			if err != nil || locID <= 0 {
				writeAuthAppErr(w, apperr.Validation("INVALID_LOCATION_ID", "X-Location-ID must be a positive integer or ALL"))
				return
			}

			active, err := checker.IsLocationActiveInCompany(r.Context(), actor.CompanyID, locID)
			if err != nil {
				writeAuthError(w, http.StatusInternalServerError, "location check unavailable")
				return
			}
			if !active {
				writeAuthAppErr(w, apperr.Forbidden("LOCATION_NOT_ALLOWED", "location not found or inactive in this company"))
				return
			}

			var accessLevel string
			switch actor.LocationScope {
			case LocationScopeAll:
				accessLevel = AccessLevelManage
			case LocationScopePrimary:
				if actor.PrimaryLocationID <= 0 || locID != actor.PrimaryLocationID {
					writeAuthAppErr(w, apperr.Forbidden("LOCATION_NOT_ALLOWED", "location access denied"))
					return
				}
				accessLevel = AccessLevelManage
			case LocationScopeSelected:
				lvl, found, err := checker.GetEmployeeLocationAccessLevel(r.Context(), actor.CompanyID, actor.UserID, locID)
				if err != nil {
					writeAuthError(w, http.StatusInternalServerError, "location access check unavailable")
					return
				}
				if !found {
					writeAuthAppErr(w, apperr.Forbidden("LOCATION_NOT_ALLOWED", "location access denied"))
					return
				}
				accessLevel = lvl
			default:
				writeAuthAppErr(w, apperr.Forbidden("LOCATION_SCOPE_MISSING", "location access scope is not configured"))
				return
			}

			if isWrite && accessLevel != AccessLevelManage {
				writeAuthAppErr(w, apperr.Forbidden("LOCATION_READ_ONLY", "write access denied for this location"))
				return
			}

			ctx := WithLocationContext(r.Context(), LocationContext{
				Mode:        LocationModeSingle,
				LocationID:  locID,
				AccessLevel: accessLevel,
			})
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}
