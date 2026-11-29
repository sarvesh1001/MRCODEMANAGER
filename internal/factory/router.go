package factory

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/idempotency"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/approvals"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/catalog"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/notifications"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/production"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/reports"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/stocktake"
	storesync "github.com/bhavikachhabra/mr-store-manager/internal/store/sync"
)

func buildRouter(f *Factory) chi.Router {
	r := chi.NewRouter()
	r.Use(corsMiddleware)
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))
	r.Use(idempotency.Middleware)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"service": "mr-store-api",
		})
	})

	r.Get("/readyz", func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithTimeout(req.Context(), 2*time.Second)
		defer cancel()
		if err := f.Health(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready"})
			return
		}
		stat := f.DB().Stats()
		writeJSON(w, http.StatusOK, map[string]any{
			"status":            "ready",
			"db_total_conns":    stat.TotalConns(),
			"db_idle_conns":     stat.IdleConns(),
			"db_acquired_conns": stat.AcquiredConns(),
		})
	})

	r.Route("/api/v1", func(r chi.Router) {
		authn := auth.NewChainAuthenticator(
			auth.NewJWTAuthenticator(f.JWTService(), f.SessionService()),
			auth.NewDevAuthenticator(f.Config().Env, f.BootstrapAdminID(), f.Logger()),
		)
		f.AuthHandler().RegisterRoutes(r, authn)

		r.Route("/platform", func(r chi.Router) {
			r.Use(auth.RequireAuth(authn))
			r.Use(auth.RequirePlatformAdmin)
			f.AuditHandler().RegisterRoutes(r)
			f.AdminHandler().RegisterRoutes(r)
			f.CompanyHandler().RegisterRoutes(r)
			f.BillingHandler().RegisterRoutes(r)
			f.PlatformDeviceHandler().RegisterRoutes(r)
		})

		// Self-serve Owner Billing lives outside RequireUsableSubscription so an
		// expired or past-due company owner can still pay and reactivate.
		r.Route("/store/billing", func(r chi.Router) {
			r.Use(auth.RequireAuth(authn))
			r.Use(auth.RequireCompanyUser)
			r.Use(auth.RequireDeviceMatch)
			f.BillingHandler().RegisterStoreRoutes(r)
		})

		r.Route("/store", func(r chi.Router) {
			r.Use(auth.RequireAuth(authn))
			r.Use(auth.RequireCompanyUser)
			r.Use(auth.RequireDeviceMatch)
			r.Use(auth.RequireUsableSubscription(auth.NewDBSubscriptionChecker(f.DB())))
			locChecker := auth.NewDBStoreLocationChecker(f.DB())
			f.StoreHandler().RegisterRoutes(r, locChecker)
			catalog.RegisterRoutes(r, f.CatalogRefHandler(), f.CatalogItemHandler())
			ledger.RegisterRoutes(r, f.LedgerHandler(), locChecker)
			notifications.RegisterRoutes(r, f.NotificationsHandler())
			approvals.RegisterRoutes(r, f.ApprovalsHandler())
			stocktake.RegisterRoutes(r, f.StockTakeHandler(), locChecker)
			production.RegisterRoutes(r, f.ProductionHandler())
			reports.RegisterRoutes(r, f.ReportsHandler(), locChecker)
			storesync.RegisterRoutes(r, f.SyncHandler(), locChecker)
		})

		f.BillingHandler().RegisterWebhookRoutes(r)
	})

	return r
}

func corsMiddleware(next http.Handler) http.Handler {
	allowedRaw := strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGINS"))
	var allowed []string
	if allowedRaw != "" && allowedRaw != "*" {
		for _, o := range strings.Split(allowedRaw, ",") {
			if trimmed := strings.TrimSpace(o); trimmed != "" {
				allowed = append(allowed, trimmed)
			}
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			if len(allowed) == 0 {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			} else {
				for _, a := range allowed {
					if a == origin {
						w.Header().Set("Access-Control-Allow-Origin", origin)
						break
					}
				}
			}
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Accept, Authorization, Content-Type, X-Device-ID, X-Location-ID, X-Idempotency-Key")
			w.Header().Set("Access-Control-Expose-Headers", "Content-Disposition, Location")
			w.Header().Set("Access-Control-Max-Age", "86400")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}