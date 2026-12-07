package auth

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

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

// locationCacheTTL bounds how long a location-status / employee-access change
// can take to propagate on a single replica. 30 s keeps the middleware
// off the DB in the common case while still letting admin-side revocation
// take effect promptly (see also DBStoreLocationChecker's Invalidate helpers
// if/when those need to be wired up).
const locationCacheTTL = 30 * time.Second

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

type companyLocationKey struct {
	companyID  int64
	locationID int64
}

type employeeLocationKey struct {
	companyID  int64
	userID     uuid.UUID
	locationID int64
}

type employeeLocationAccessEntry struct {
	level string
	found bool
}

func hashCompanyLocationKey(k companyLocationKey) uint64 {
	return hashInt64(k.companyID) ^ (hashInt64(k.locationID) * 0x9e3779b97f4a7c15)
}

func hashEmployeeLocationKey(k employeeLocationKey) uint64 {
	return hashInt64(k.companyID) ^ hashUUID(k.userID) ^ (hashInt64(k.locationID) * 0x9e3779b97f4a7c15)
}

type DBStoreLocationChecker struct {
	db          *db.Client
	activeCache *ttlCache[companyLocationKey, bool]
	accessCache *ttlCache[employeeLocationKey, employeeLocationAccessEntry]
}

func NewDBStoreLocationChecker(dbClient *db.Client) *DBStoreLocationChecker {
	return &DBStoreLocationChecker{
		db:          dbClient,
		activeCache: newTTLCache[companyLocationKey, bool](locationCacheTTL, hashCompanyLocationKey),
		accessCache: newTTLCache[employeeLocationKey, employeeLocationAccessEntry](locationCacheTTL, hashEmployeeLocationKey),
	}
}

func (c *DBStoreLocationChecker) IsLocationActiveInCompany(ctx context.Context, companyID, locationID int64) (bool, error) {
	key := companyLocationKey{companyID: companyID, locationID: locationID}
	if ok, hit := c.activeCache.get(key); hit {
		return ok, nil
	}

	var ok bool
	err := c.db.ReadDBTX().QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM company_locations
			WHERE id = $1 AND company_id = $2 AND active = true
		)
	`, locationID, companyID).Scan(&ok)
	if err != nil {
		return false, err
	}

	c.activeCache.set(key, ok)
	return ok, nil
}

func (c *DBStoreLocationChecker) GetEmployeeLocationAccessLevel(
	ctx context.Context,
	companyID int64,
	userID uuid.UUID,
	locationID int64,
) (string, bool, error) {
	key := employeeLocationKey{companyID: companyID, userID: userID, locationID: locationID}
	if ent, hit := c.accessCache.get(key); hit {
		return ent.level, ent.found, nil
	}

	var level string
	err := c.db.ReadDBTX().QueryRow(ctx, `
		SELECT access_level
		FROM employee_location_access
		WHERE company_id = $1 AND user_id = $2 AND location_id = $3
	`, companyID, userID, locationID).Scan(&level)
	if errors.Is(err, pgx.ErrNoRows) {
		c.accessCache.set(key, employeeLocationAccessEntry{level: "", found: false})
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}

	c.accessCache.set(key, employeeLocationAccessEntry{level: level, found: true})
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