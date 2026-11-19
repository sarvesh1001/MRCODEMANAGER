package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
)

var ErrUnauthenticated = errors.New("unauthenticated")

type Authenticator interface {
	Authenticate(ctx context.Context, token string) (Actor, error)
}

type SessionChecker interface {
	IsSessionActive(ctx context.Context, actor Actor) error
}

const DevSuperAdminToken = "dev-super-admin"

type DevAuthenticator struct {
	env     string
	adminID uuid.UUID
	log     *slog.Logger
}

func NewDevAuthenticator(env string, adminID uuid.UUID, log *slog.Logger) *DevAuthenticator {
	return &DevAuthenticator{env: env, adminID: adminID, log: log}
}

func (a *DevAuthenticator) Authenticate(ctx context.Context, token string) (Actor, error) {
	if a.env != "development" {
		return Actor{}, ErrUnauthenticated
	}
	if token != DevSuperAdminToken {
		return Actor{}, ErrUnauthenticated
	}
	if a.adminID == uuid.Nil && a.log != nil {
		a.log.Error("dev auth: bootstrap admin UUID is nil — company writes will fail on audit_log FK")
	}
	return Actor{
		Kind:     ActorKindPlatformAdmin,
		AdminID:  a.adminID,
		RoleType: RoleTypeSuperAdmin,
		RoleName: "super_admin",
		Mask:     MaskAll,
		Username: "dev-super-admin",
		DeviceID: "dev-cli",
	}, nil
}

type JWTAuthenticator struct {
	jwt     *JWTService
	checker SessionChecker
}

func NewJWTAuthenticator(jwt *JWTService, checker SessionChecker) *JWTAuthenticator {
	return &JWTAuthenticator{jwt: jwt, checker: checker}
}

func (a *JWTAuthenticator) Authenticate(ctx context.Context, token string) (Actor, error) {
	claims, err := a.jwt.ValidateAccessToken(token)
	if err != nil {
		return Actor{}, ErrUnauthenticated
	}
	actor, err := ClaimsToActor(claims)
	if err != nil {
		return Actor{}, ErrUnauthenticated
	}
	if a.checker != nil {
		if err := a.checker.IsSessionActive(ctx, actor); err != nil {
			if errors.Is(err, ErrSessionRevoked) || errors.Is(err, ErrSessionInvalid) {
				return Actor{}, ErrUnauthenticated
			}
			return Actor{}, err
		}
	}
	return actor, nil
}

type ChainAuthenticator struct {
	authenticators []Authenticator
}

func NewChainAuthenticator(authns ...Authenticator) *ChainAuthenticator {
	return &ChainAuthenticator{authenticators: authns}
}

func (c *ChainAuthenticator) Authenticate(ctx context.Context, token string) (Actor, error) {
	for _, a := range c.authenticators {
		if a == nil {
			continue
		}
		actor, err := a.Authenticate(ctx, token)
		if err == nil {
			return actor, nil
		}
		if !errors.Is(err, ErrUnauthenticated) {
			return Actor{}, err
		}
	}
	return Actor{}, ErrUnauthenticated
}

func RequireAuth(authn Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hdr := r.Header.Get("Authorization")
			if hdr == "" {
				writeAuthError(w, http.StatusUnauthorized, "missing Authorization header")
				return
			}
			const prefix = "Bearer "
			if !strings.HasPrefix(hdr, prefix) {
				writeAuthError(w, http.StatusUnauthorized, "Authorization must be Bearer <token>")
				return
			}
			token := strings.TrimSpace(hdr[len(prefix):])
			if token == "" {
				writeAuthError(w, http.StatusUnauthorized, "empty bearer token")
				return
			}
			actor, err := authn.Authenticate(r.Context(), token)
			if err != nil {
				if errors.Is(err, ErrUnauthenticated) {
					writeAuthError(w, http.StatusUnauthorized, "invalid, expired, or revoked token")
					return
				}
				writeAuthError(w, http.StatusInternalServerError, "auth backend unavailable")
				return
			}
			next.ServeHTTP(w, r.WithContext(WithActor(r.Context(), actor)))
		})
	}
}

func RequirePlatformAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := FromContext(r.Context())
		if !ok {
			writeAuthError(w, http.StatusInternalServerError, "auth middleware misconfigured")
			return
		}
		if !actor.IsPlatformAdmin() {
			writeAuthError(w, http.StatusForbidden, "platform admin session required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func RequireCompanyUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := FromContext(r.Context())
		if !ok {
			writeAuthError(w, http.StatusInternalServerError, "auth middleware misconfigured")
			return
		}
		if !actor.IsCompanyUser() || actor.CompanyID <= 0 {
			writeAuthError(w, http.StatusForbidden, "company user session required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func RequireDeviceMatch(next http.Handler) http.Handler {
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
		clientDevice := strings.TrimSpace(r.Header.Get("X-Device-ID"))
		if clientDevice == "" {
			writeAuthAppErr(w, apperr.Validation("MISSING_DEVICE_ID", "X-Device-ID header is required"))
			return
		}
		if clientDevice != actor.DeviceID {
			writeAuthAppErr(w, ErrDeviceMismatch)
			return
		}
		if rawCompany := strings.TrimSpace(r.Header.Get("X-Company-ID")); rawCompany != "" {
			if rawCompany != actor.CompanyUUID.String() {
				writeAuthAppErr(w, apperr.Forbidden("COMPANY_MISMATCH", "X-Company-ID does not match active session"))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func RequirePermission(perm Mask) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, ok := FromContext(r.Context())
			if !ok {
				writeAuthError(w, http.StatusInternalServerError, "auth middleware misconfigured")
				return
			}
			if !actor.Mask.Has(perm) {
				writeAuthError(w, http.StatusForbidden, "permission denied")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func RequireAnyPermission(perms ...Mask) func(http.Handler) http.Handler {
	var combined Mask
	for _, p := range perms {
		combined |= p
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			actor, ok := FromContext(r.Context())
			if !ok {
				writeAuthError(w, http.StatusInternalServerError, "auth middleware misconfigured")
				return
			}
			if !actor.Mask.HasAny(combined) {
				writeAuthError(w, http.StatusForbidden, "permission denied")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func writeAuthError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error":  http.StatusText(status),
		"detail": msg,
	})
}

func writeAuthAppErr(w http.ResponseWriter, err *apperr.AppError) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(err.Status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": false,
		"error": map[string]any{
			"code":    err.Code,
			"message": err.Message,
		},
	})
}
