package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bhavikachhabra/mr-store-manager/internal/factory"
	"github.com/bhavikachhabra/mr-store-manager/internal/server"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

// run() contains all logic so defer statements fire before os.Exit(1) in main.
// This is the standard Go pattern — main() is a 5-line shell, everything else
// is testable.
func run() error {
	// ── Boot ───────────────────────────────────────────────────────────────
	initCtx, cancelInit := context.WithTimeout(context.Background(), 30*time.Second)
	f, err := factory.New(initCtx)
	cancelInit()
	if err != nil {
		return err
	}
	defer f.Close()
	f.StartExpiryWorker() // ← new line, after New, before router

	// ── Server ─────────────────────────────────────────────────────────────
	srv := server.New(f.Config().HTTPAddr, f.Router())

	// ListenAndServe blocks, so run it in a goroutine. Errors other than
	// ErrServerClosed (which fires on graceful shutdown) go to errCh and
	// terminate the process.
	errCh := make(chan error, 1)
	go func() {
		slog.Info("server starting",
			"addr", srv.Addr,
			"env", f.Config().Env,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	// ── Shutdown ───────────────────────────────────────────────────────────
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-stop:
		slog.Info("shutdown signal received", "signal", sig.String())
	case err := <-errCh:
		slog.Error("server error", "err", err)
		return err
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelShutdown()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "err", err)
		return err
	}

	slog.Info("server stopped cleanly")
	return nil
}
