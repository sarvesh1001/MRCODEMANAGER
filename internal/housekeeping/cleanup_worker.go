package housekeeping

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const (
	dailyCleanupInterval = 24 * time.Hour
	idempotencyInterval  = 1 * time.Hour
	initialDelay         = 30 * time.Second
	idempotencyBatchSize = 5000
	syncBatchSize        = 1000
	maxBatchesPerRun     = 50
)

type CleanupWorker struct {
	db     *db.Client
	log    *slog.Logger
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func NewCleanupWorker(dbClient *db.Client, log *slog.Logger) *CleanupWorker {
	return &CleanupWorker{db: dbClient, log: log}
}

func (w *CleanupWorker) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()

		select {
		case <-ctx.Done():
			return
		case <-time.After(initialDelay):
		}

		w.RunOnce(ctx)

		idemTicker := time.NewTicker(idempotencyInterval)
		defer idemTicker.Stop()

		dailyTicker := time.NewTicker(dailyCleanupInterval)
		defer dailyTicker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-idemTicker.C:
				w.runWithAdvisoryLock(ctx, func(tx pgx.Tx) {
					if n := w.pruneIdempotencyKeys(ctx, tx); n > 0 {
						w.log.Info("hourly idempotency cleanup completed", "idempotency_keys_deleted", n)
					}
				})
			case <-dailyTicker.C:
				w.runDailyWithAdvisoryLock(ctx)
			}
		}
	}()
	w.log.Info("cleanup worker started",
		"idempotency_interval", idempotencyInterval.String(),
		"daily_interval", dailyCleanupInterval.String(),
	)
}

func (w *CleanupWorker) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
	w.log.Info("cleanup worker stopped")
}

func (w *CleanupWorker) RunOnce(ctx context.Context) {
	w.runWithAdvisoryLock(ctx, func(tx pgx.Tx) {
		idemDeleted := w.pruneIdempotencyKeys(ctx, tx)
		batchesDeleted := w.pruneOldSyncBatches(ctx, tx)
		sessionsDeleted := w.pruneOldDeviceSessions(ctx, tx)
		notifsDeleted := w.pruneOldReadNotifications(ctx, tx)
		exportsDeleted := w.pruneExpiredLedgerExports(ctx, tx)

		if idemDeleted > 0 || batchesDeleted > 0 || sessionsDeleted > 0 || notifsDeleted > 0 || exportsDeleted > 0 {
			w.log.Info("cleanup completed",
				"idempotency_keys_deleted", idemDeleted,
				"sync_batches_deleted", batchesDeleted,
				"device_sessions_deleted", sessionsDeleted,
				"notifications_deleted", notifsDeleted,
				"exports_cleaned", exportsDeleted,
			)
		}
	})
}

func (w *CleanupWorker) runDailyWithAdvisoryLock(ctx context.Context) {
	w.runWithAdvisoryLock(ctx, func(tx pgx.Tx) {
		batchesDeleted := w.pruneOldSyncBatches(ctx, tx)
		sessionsDeleted := w.pruneOldDeviceSessions(ctx, tx)
		notifsDeleted := w.pruneOldReadNotifications(ctx, tx)
		exportsDeleted := w.pruneExpiredLedgerExports(ctx, tx)

		if batchesDeleted > 0 || sessionsDeleted > 0 || notifsDeleted > 0 || exportsDeleted > 0 {
			w.log.Info("daily cleanup completed",
				"sync_batches_deleted", batchesDeleted,
				"device_sessions_deleted", sessionsDeleted,
				"notifications_deleted", notifsDeleted,
				"exports_cleaned", exportsDeleted,
			)
		}
	})
}

func (w *CleanupWorker) runWithAdvisoryLock(ctx context.Context, fn func(tx pgx.Tx)) {
	err := w.db.WithTx(ctx, func(tx pgx.Tx) error {
		var acquired bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext('mr_store_cleanup'))`).Scan(&acquired); err != nil {
			return err
		}
		if !acquired {
			w.log.Debug("cleanup skipped; another pod holds advisory lock")
			return nil
		}
		fn(tx)
		return nil
	})
	if err != nil && ctx.Err() == nil {
		w.log.Error("cleanup advisory lock transaction failed", "err", err)
	}
}

func (w *CleanupWorker) pruneOldDeviceSessions(ctx context.Context, q db.DBTX) int64 {
	var total int64
	for i := 0; i < maxBatchesPerRun; i++ {
		if ctx.Err() != nil {
			break
		}
		tag, err := q.Exec(ctx, `
			DELETE FROM device_sessions
			WHERE id IN (
				SELECT id FROM device_sessions
				WHERE (revoked_at IS NOT NULL AND revoked_at < now() - INTERVAL '30 days')
				   OR expires_at < now() - INTERVAL '7 days'
				LIMIT $1
			)
		`, syncBatchSize)
		if err != nil {
			if ctx.Err() == nil {
				w.log.Error("cleanup device_sessions failed", "err", err)
			}
			break
		}
		n := tag.RowsAffected()
		total += n
		if n < syncBatchSize {
			break
		}
	}
	return total
}

func (w *CleanupWorker) pruneOldReadNotifications(ctx context.Context, q db.DBTX) int64 {
	var total int64
	for i := 0; i < maxBatchesPerRun; i++ {
		if ctx.Err() != nil {
			break
		}
		tag, err := q.Exec(ctx, `
			DELETE FROM notifications
			WHERE id IN (
				SELECT id FROM notifications
				WHERE is_read = true
				  AND created_at < now() - INTERVAL '90 days'
				LIMIT $1
			)
		`, syncBatchSize)
		if err != nil {
			if ctx.Err() == nil {
				w.log.Error("cleanup notifications failed", "err", err)
			}
			break
		}
		n := tag.RowsAffected()
		total += n
		if n < syncBatchSize {
			break
		}
	}
	return total
}

func (w *CleanupWorker) pruneIdempotencyKeys(ctx context.Context, q db.DBTX) int64 {
	var total int64
	for i := 0; i < maxBatchesPerRun; i++ {
		if ctx.Err() != nil {
			break
		}
		tag, err := q.Exec(ctx, `
			DELETE FROM idempotency_keys
			WHERE key IN (
				SELECT key FROM idempotency_keys
				WHERE expires_at < now()
				LIMIT $1
			)
		`, idempotencyBatchSize)
		if err != nil {
			if ctx.Err() == nil {
				w.log.Error("cleanup idempotency_keys failed", "err", err)
			}
			break
		}
		n := tag.RowsAffected()
		total += n
		if n < idempotencyBatchSize {
			break
		}
	}
	return total
}

func (w *CleanupWorker) pruneOldSyncBatches(ctx context.Context, q db.DBTX) int64 {
	var total int64
	for i := 0; i < maxBatchesPerRun; i++ {
		if ctx.Err() != nil {
			break
		}
		tag, err := q.Exec(ctx, `
			DELETE FROM sync_batches
			WHERE id IN (
				SELECT id FROM sync_batches
				WHERE status IN ('completed', 'partial', 'failed')
				  AND completed_at IS NOT NULL
				  AND completed_at < now() - INTERVAL '30 days'
				LIMIT $1
			)
		`, syncBatchSize)
		if err != nil {
			if ctx.Err() == nil {
				w.log.Error("cleanup sync_batches failed", "err", err)
			}
			break
		}
		n := tag.RowsAffected()
		total += n
		if n < syncBatchSize {
			break
		}
	}
	return total
}

func (w *CleanupWorker) pruneExpiredLedgerExports(ctx context.Context, q db.DBTX) int64 {
	rows, err := q.Query(ctx, `
		SELECT id, file_path
		FROM ledger_export_jobs
		WHERE status = 'ready' AND expires_at IS NOT NULL AND expires_at < now()
		LIMIT 200
	`)
	if err == nil {
		type expRow struct {
			id   string
			path *string
		}
		var expired []expRow
		for rows.Next() {
			var er expRow
			if scanErr := rows.Scan(&er.id, &er.path); scanErr == nil {
				expired = append(expired, er)
			}
		}
		rows.Close()

		for _, er := range expired {
			if er.path != nil && *er.path != "" {
				_ = os.Remove(*er.path)
			}
			_, _ = q.Exec(ctx, `
				UPDATE ledger_export_jobs
				SET status = 'expired', file_path = NULL, updated_at = now()
				WHERE id = $1
			`, er.id)
		}
	}

	tag, err := q.Exec(ctx, `
		DELETE FROM ledger_export_jobs
		WHERE id IN (
			SELECT id FROM ledger_export_jobs
			WHERE status IN ('downloaded', 'expired', 'failed')
			  AND created_at < now() - INTERVAL '7 days'
			LIMIT 500
		)
	`)
	if err != nil {
		if ctx.Err() == nil {
			w.log.Error("cleanup ledger_export_jobs failed", "err", err)
		}
		return 0
	}
	return tag.RowsAffected()
}