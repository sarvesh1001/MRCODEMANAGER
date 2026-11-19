package housekeeping

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const (
	cleanupInterval      = 24 * time.Hour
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

		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.RunOnce(ctx)
			}
		}
	}()
	w.log.Info("daily cleanup worker started", "interval", cleanupInterval.String())
}

func (w *CleanupWorker) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
	w.log.Info("daily cleanup worker stopped")
}

func (w *CleanupWorker) RunOnce(ctx context.Context) {
	idemDeleted := w.pruneIdempotencyKeys(ctx)
	batchesDeleted := w.pruneOldSyncBatches(ctx)

	if idemDeleted > 0 || batchesDeleted > 0 {
		w.log.Info("daily cleanup completed",
			"idempotency_keys_deleted", idemDeleted,
			"sync_batches_deleted", batchesDeleted,
		)
	}
}

func (w *CleanupWorker) pruneIdempotencyKeys(ctx context.Context) int64 {
	var total int64
	for i := 0; i < maxBatchesPerRun; i++ {
		if ctx.Err() != nil {
			break
		}
		tag, err := w.db.DBTX().Exec(ctx, `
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

func (w *CleanupWorker) pruneOldSyncBatches(ctx context.Context) int64 {
	var total int64
	for i := 0; i < maxBatchesPerRun; i++ {
		if ctx.Err() != nil {
			break
		}
		tag, err := w.db.DBTX().Exec(ctx, `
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
