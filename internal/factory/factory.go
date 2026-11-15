package factory

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/config"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

// Factory owns all long-lived singletons. It is created once in main(),
// used to build the router, and closed once on shutdown.
//
// Keep this struct small. Every field is a startup dependency that can fail
// and a shutdown path that must be written. If a service can be lazily
// constructed without side effects, don't hold it here — construct it per
// request or via a lazy getter that returns a fresh instance.
type Factory struct {
	cfg *config.Config
	log *slog.Logger
	db  *db.Client

	// Router is built once with sync.Once because buildRouter has side effects
	// (registering routes). Two router builds = duplicate route panic.
	routerOnce sync.Once
	router     chi.Router

	closeOnce sync.Once
}

// New constructs the factory. Every failure here is fatal — the process should
// not start if the DB client can't be created.
func New(ctx context.Context) (*Factory, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}

	log := slog.Default()

	dbClient, err := db.NewClient(ctx, cfg.DB, log)
	if err != nil {
		return nil, fmt.Errorf("db client: %w", err)
	}

	return &Factory{
		cfg: cfg,
		log: log,
		db:  dbClient,
	}, nil
}

// ---------------------------------------------------------------------------
// Getters — all fields are guaranteed non-nil after New() succeeds
// ---------------------------------------------------------------------------

func (f *Factory) Config() *config.Config { return f.cfg }
func (f *Factory) Logger() *slog.Logger   { return f.log }
func (f *Factory) DB() *db.Client         { return f.db }

// Router returns the chi router. Built once, reused for the process lifetime.
// Adding new route groups = edit internal/factory/router.go.
func (f *Factory) Router() chi.Router {
	f.routerOnce.Do(func() {
		f.router = buildRouter(f)
	})
	return f.router
}

// Health checks all live dependencies. Called by /readyz.
func (f *Factory) Health(ctx context.Context) error {
	return f.db.HealthCheck(ctx)
}

// Close releases resources. Idempotent.
func (f *Factory) Close() {
	f.closeOnce.Do(func() {
		f.db.Close()
	})
}
