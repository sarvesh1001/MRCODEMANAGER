package sync

import (
	"context"
	"log/slog"
	stdsync "sync"
	"time"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type WorkerPool struct {
	db         *db.Client
	repo       *Repository
	svc        *Service
	log        *slog.Logger
	numWorkers int
	wakeup     chan struct{}
	cancel     context.CancelFunc
	wg         stdsync.WaitGroup
}

func NewWorkerPool(dbClient *db.Client, repo *Repository, svc *Service, log *slog.Logger, numWorkers int) *WorkerPool {
	if numWorkers <= 0 {
		numWorkers = 12
	}
	return &WorkerPool{
		db:         dbClient,
		repo:       repo,
		svc:        svc,
		log:        log,
		numWorkers: numWorkers,
		wakeup:     make(chan struct{}, numWorkers),
	}
}

func (p *WorkerPool) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	p.cancel = cancel

	// Recover any batches interrupted by a previous server crash/restart.
	if n, err := p.repo.RecoverStaleProcessingBatches(ctx, p.db.DBTX()); err == nil && n > 0 {
		p.log.Info("recovered stale sync batches", "count", n)
	}

	// Periodic stale-batch recovery goroutine.
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n, err := p.repo.RecoverStaleProcessingBatches(ctx, p.db.DBTX()); err == nil && n > 0 {
					p.log.Warn("recovered stale processing sync batches", "count", n)
					p.Wakeup()
				}
			}
		}
	}()

	for i := 0; i < p.numWorkers; i++ {
		workerID := i + 1
		p.wg.Add(1)
		go func(id int) {
			defer p.wg.Done()
			p.runWorker(ctx, id)
		}(workerID)
	}
	p.log.Info("sync worker pool started", "workers", p.numWorkers)
}

func (p *WorkerPool) Wakeup() {
	for i := 0; i < p.numWorkers; i++ {
		select {
		case p.wakeup <- struct{}{}:
		default:
			return
		}
	}
}

func (p *WorkerPool) Stop() {
	if p.cancel != nil {
		p.cancel()
	}
	p.wg.Wait()
	p.log.Info("sync worker pool stopped")
}

func (p *WorkerPool) runWorker(ctx context.Context, workerID int) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		for {
			if ctx.Err() != nil {
				return
			}
			cb, err := p.repo.ClaimNextBatch(ctx, p.db)
			if err != nil {
				if ctx.Err() == nil {
					p.log.Error("sync worker claim failed", "worker", workerID, "err", err)
				}
				break
			}
			if cb == nil {
				break
			}
			p.svc.ProcessClaimedBatch(ctx, cb)
		}

		select {
		case <-ctx.Done():
			return
		case <-p.wakeup:
		case <-ticker.C:
		}
	}
}
