package factory

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// buildRouter wires the entire HTTP surface. This is the ONLY place routes
// are registered. Any new feature (items, transactions, stock take) adds a
// r.Route("/items", ...) here — nowhere else.
func buildRouter(f *Factory) chi.Router {
	r := chi.NewRouter()

	// Standard middleware chain. Order matters — RequestID first, Recoverer
	// near the outside so panics still get logged with a request ID.
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(30 * time.Second))

	// Liveness — LB target health check. NEVER touches the DB. Returns 200 if
	// the process is running. A dead DB should NOT mark the process unhealthy;
	// the process should stay up and serve /readyz=503 while ops fix the DB.
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"service": "mr-store-api",
		})
	})

	// Readiness — LB target health check. Pings DB via PgBouncer with a 2s
	// timeout. If this fails, remove the instance from rotation.
	r.Get("/readyz", func(w http.ResponseWriter, req *http.Request) {
		ctx, cancel := context.WithTimeout(req.Context(), 2*time.Second)
		defer cancel()

		if err := f.Health(ctx); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "not_ready",
				"error":  err.Error(),
			})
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

	// API v1 — all business routes live under here.
	r.Route("/api/v1", func(r chi.Router) {
		// ── Platform Console (Step 3b will add these) ──────────────────────
		// r.Route("/platform", func(r chi.Router) {
		//     registerPlatformCompaniesRoutes(r, f)
		//     registerPlatformLocationsRoutes(r, f)
		// })
		//
		// ── Company Console (Step 5+) ──────────────────────────────────────
		// r.Route("/companies/{companyID}", func(r chi.Router) {
		//     registerItemRoutes(r, f)
		//     registerTransactionRoutes(r, f)
		//     registerStockTakeRoutes(r, f)
		// })
	})

	return r
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
