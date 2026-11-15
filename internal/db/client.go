package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/bhavikachhabra/mr-store-manager/internal/config"
)

// ============================================================
// DBTX — the subset of methods shared by *pgxpool.Pool and pgx.Tx
// ============================================================
//
// Repository methods accept a DBTX as their first argument so they can
// run either directly on the pool (auto-commit) or inside an active
// transaction without two method variants.
//
// Both *pgxpool.Pool and pgx.Tx satisfy DBTX.
type DBTX interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Compile-time guarantees.
var (
	_ DBTX = (*pgxpool.Pool)(nil)
	_ DBTX = (pgx.Tx)(nil)
)

// TxFunc is the function signature accepted by WithTx.
// A non-nil error rolls back; nil commits.
type TxFunc func(tx pgx.Tx) error

// ============================================================
// Client — the single entry point for database access
// ============================================================

type Client struct {
	pool *pgxpool.Pool
	cfg  config.DBConfig
	log  *slog.Logger
}

// NewClient parses config, opens the pool, verifies connectivity, and
// returns a ready-to-use client. Any error here is fatal — the process
// should not start without a working DB.
//
// NOTE: statement_timeout is NOT sent as a startup parameter. PgBouncer
// in transaction mode rejects it (SQLSTATE 08P01, "unsupported startup
// parameter") because connections are shared between clients. Instead,
// Postgres server-level config (docker-compose: -c statement_timeout=30000)
// provides the default. For stricter per-query timeouts, use
// `SET LOCAL statement_timeout = '5s'` inside a transaction.
func NewClient(ctx context.Context, cfg config.DBConfig, log *slog.Logger) (*Client, error) {
	pgxCfg, err := pgxpool.ParseConfig(cfg.DSN())
	if err != nil {
		return nil, fmt.Errorf("parse db config: %w", err)
	}

	pgxCfg.MaxConns = cfg.MaxConns
	pgxCfg.MinConns = cfg.MinConns
	pgxCfg.MaxConnLifetime = cfg.MaxConnLifetime
	pgxCfg.MaxConnIdleTime = cfg.MaxConnIdleTime
	pgxCfg.HealthCheckPeriod = cfg.HealthCheckPeriod
	pgxCfg.ConnConfig.ConnectTimeout = cfg.ConnectTimeout

	// PgBouncer supports application_name (special-cased by the driver).
	pgxCfg.ConnConfig.RuntimeParams["application_name"] = "mr-store-api"

	pool, err := pgxpool.NewWithConfig(ctx, pgxCfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping db: %w", err)
	}

	log.Info("database pool ready",
		"host", cfg.Host,
		"port", cfg.Port,
		"db", cfg.Name,
		"max_conns", cfg.MaxConns,
		"statement_timeout_ms", cfg.StatementTimeout.Milliseconds(),
	)

	return &Client{pool: pool, cfg: cfg, log: log}, nil
}

// ============================================================
// Accessors
// ============================================================

// Pool returns the underlying pgxpool.Pool for callers that need
// the full API (Acquire, CopyFrom, SendBatch, etc.). Most code should
// use DBTX-typed repository methods or WithTx.
func (c *Client) Pool() *pgxpool.Pool { return c.pool }

// DBTX returns the pool as a DBTX for repository calls that run
// outside a transaction.
func (c *Client) DBTX() DBTX { return c.pool }

// Stats returns a snapshot of pool stats. Use for metrics/logging.
func (c *Client) Stats() *pgxpool.Stat { return c.pool.Stat() }

// ============================================================
// Health check
// ============================================================
//
// Two-level check: Ping (connection-level) and SELECT 1 (query path,
// proving PgBouncer routing works end-to-end).
func (c *Client) HealthCheck(ctx context.Context) error {
	if c.pool == nil {
		return fmt.Errorf("db client not initialized")
	}
	if err := c.pool.Ping(ctx); err != nil {
		return fmt.Errorf("db ping: %w", err)
	}
	var one int
	if err := c.pool.QueryRow(ctx, "SELECT 1").Scan(&one); err != nil {
		return fmt.Errorf("db query health: %w", err)
	}
	if one != 1 {
		return fmt.Errorf("db query health: unexpected result %d", one)
	}
	return nil
}

// ============================================================
// Close
// ============================================================

// Close releases the pool. Safe to call multiple times — pgxpool.Close
// is idempotent.
func (c *Client) Close() {
	if c.pool != nil {
		c.pool.Close()
		c.log.Info("database pool closed")
	}
}

// ============================================================
// WithTx — the transaction helper
// ============================================================
//
// Runs fn inside a database transaction. Behaviour:
//   - nil from fn       → commit
//   - error from fn     → rollback, original error returned
//   - panic in fn       → rollback, then re-panic
//   - commit error      → returned wrapped
//
// Do NOT nest WithTx. Compose services by passing pgx.Tx explicitly
// to inner service methods that need to participate in the same tx.
//
// Usage:
//
//	err := client.WithTx(ctx, func(tx pgx.Tx) error {
//	    if err := repo.CreateCompany(ctx, tx, c); err != nil { return err }
//	    if err := repo.CreateSettings(ctx, tx, s); err != nil { return err }
//	    return nil
//	})
func (c *Client) WithTx(ctx context.Context, fn TxFunc) (err error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}

	defer func() {
		// Panic path: roll back, then re-panic so the caller sees the panic.
		if r := recover(); r != nil {
			if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				c.log.Error("tx rollback after panic failed", "err", rbErr)
			}
			panic(r)
		}
		// Error path: fn returned an error → roll back.
		if err != nil {
			if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
				c.log.Error("tx rollback failed", "err", rbErr)
			}
		}
	}()

	if err = fn(tx); err != nil {
		return err
	}

	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}
