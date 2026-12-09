package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const (
	ExportStatusQueued     = "queued"
	ExportStatusProcessing = "processing"
	ExportStatusReady      = "ready"
	ExportStatusDownloaded = "downloaded"
	ExportStatusExpired    = "expired"
	ExportStatusFailed     = "failed"

	maxExportSpan      = 366 * 24 * time.Hour
	exportChunkSize    = 500
	exportMaxRows      = 50000
	exportFileTTL      = 24 * time.Hour
	maxActiveJobsPerUser = 2
)

type CreateLedgerExportRequest struct {
	Month       string     `json:"month,omitempty"`         // YYYY-MM
	From        string     `json:"from,omitempty"`          // YYYY-MM-DD or RFC3339
	To          string     `json:"to,omitempty"`            // YYYY-MM-DD or RFC3339
	ItemID      *uuid.UUID `json:"item_id,omitempty"`       // particular item
	IssuedToID  *uuid.UUID `json:"issued_to_id,omitempty"`  // particular person/recipient received
	ActorUserID *uuid.UUID `json:"actor_user_id,omitempty"` // particular person gave/did
	TxnType     string     `json:"txn_type,omitempty"`
	BatchNo     string     `json:"batch_no,omitempty"`
	Search      string     `json:"q,omitempty"`
}

type LedgerExportFilters struct {
	Month       string     `json:"month,omitempty"`
	From        time.Time  `json:"from"`
	To          time.Time  `json:"to"`
	ItemID      *uuid.UUID `json:"item_id,omitempty"`
	IssuedToID  *uuid.UUID `json:"issued_to_id,omitempty"`
	ActorUserID *uuid.UUID `json:"actor_user_id,omitempty"`
	TxnType     string     `json:"txn_type,omitempty"`
	BatchNo     string     `json:"batch_no,omitempty"`
	Search      string     `json:"q,omitempty"`
}

type LedgerExportJob struct {
	ID            uuid.UUID           `json:"id"`
	CompanyID     int64               `json:"company_id"`
	CreatedBy     uuid.UUID           `json:"created_by"`
	GodownID      *int64              `json:"godown_id,omitempty"`
	Status        string              `json:"status"`
	Filters       LedgerExportFilters `json:"filters"`
	IncludePrices bool                `json:"include_prices"`
	FileName      *string             `json:"file_name,omitempty"`
	FileSize      int64               `json:"file_size"`
	RowCount      int                 `json:"row_count"`
	ErrorMessage  *string             `json:"error_message,omitempty"`
	StartedAt     *time.Time          `json:"started_at,omitempty"`
	CompletedAt   *time.Time          `json:"completed_at,omitempty"`
	DownloadedAt  *time.Time          `json:"downloaded_at,omitempty"`
	ExpiresAt     *time.Time          `json:"expires_at,omitempty"`
	CreatedAt     time.Time           `json:"created_at"`
}

func (s *Service) SetExportWakeup(fn func()) {
	s.exportWakeup = fn
}

func (s *Service) EnqueueLedgerExport(ctx context.Context, actor auth.Actor, godownID *int64, req CreateLedgerExportRequest) (*LedgerExportJob, error) {
	if req.TxnType != "" && !isValidTxnType(req.TxnType) {
		return nil, apperr.Validation("INVALID_TXN_TYPE", "invalid txn_type")
	}

	loc := s.companyLocation(ctx, actor.CompanyID)
	fromTS, toTS, err := resolveExportWindow(req.Month, req.From, req.To, loc)
	if err != nil {
		return nil, err
	}

	var activeCount int
	if err := s.db.DBTX().QueryRow(ctx, `
		SELECT count(*) FROM ledger_export_jobs
		WHERE company_id = $1 AND created_by = $2 AND status IN ('queued', 'processing')
	`, actor.CompanyID, actor.UserID).Scan(&activeCount); err != nil {
		return nil, fmt.Errorf("count active export jobs: %w", err)
	}
	if activeCount >= maxActiveJobsPerUser {
		return nil, apperr.Conflict("EXPORT_IN_PROGRESS", "you already have export jobs being prepared; please wait for them to finish")
	}

	filters := LedgerExportFilters{
		Month:       strings.TrimSpace(req.Month),
		From:        fromTS.UTC(),
		To:          toTS.UTC(),
		ItemID:      req.ItemID,
		IssuedToID:  req.IssuedToID,
		ActorUserID: req.ActorUserID,
		TxnType:     strings.TrimSpace(req.TxnType),
		BatchNo:     strings.TrimSpace(req.BatchNo),
		Search:      strings.TrimSpace(req.Search),
	}
	filtersJSON, _ := json.Marshal(filters)

	ownOnly := !actor.Mask.Has(auth.PermStoreIssueViewAll)
	includePrices := CanSeePrices(actor.RoleName)

	var (
		job        LedgerExportJob
		outFilters []byte
	)
	err = s.db.DBTX().QueryRow(ctx, `
		INSERT INTO ledger_export_jobs (
			company_id, created_by, godown_id, status, filters, include_prices, own_only
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, company_id, created_by, godown_id, status, filters, include_prices,
		          file_name, file_size, row_count, error_message,
		          started_at, completed_at, downloaded_at, expires_at, created_at
	`, actor.CompanyID, actor.UserID, godownID, ExportStatusQueued, filtersJSON, includePrices, ownOnly).Scan(
		&job.ID, &job.CompanyID, &job.CreatedBy, &job.GodownID, &job.Status, &outFilters, &job.IncludePrices,
		&job.FileName, &job.FileSize, &job.RowCount, &job.ErrorMessage,
		&job.StartedAt, &job.CompletedAt, &job.DownloadedAt, &job.ExpiresAt, &job.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert ledger_export_job: %w", err)
	}
	_ = json.Unmarshal(outFilters, &job.Filters)

	if s.exportWakeup != nil {
		s.exportWakeup()
	}
	return &job, nil
}

func (s *Service) ListLedgerExports(ctx context.Context, actor auth.Actor) ([]*LedgerExportJob, error) {
	rows, err := s.db.DBTX().Query(ctx, `
		SELECT id, company_id, created_by, godown_id, status, filters, include_prices,
		       file_name, file_size, row_count, error_message,
		       started_at, completed_at, downloaded_at, expires_at, created_at
		FROM ledger_export_jobs
		WHERE company_id = $1 AND created_by = $2
		ORDER BY created_at DESC
		LIMIT 15
	`, actor.CompanyID, actor.UserID)
	if err != nil {
		return nil, fmt.Errorf("list ledger_export_jobs: %w", err)
	}
	defer rows.Close()

	out := []*LedgerExportJob{}
	for rows.Next() {
		var (
			job        LedgerExportJob
			outFilters []byte
		)
		if err := rows.Scan(
			&job.ID, &job.CompanyID, &job.CreatedBy, &job.GodownID, &job.Status, &outFilters, &job.IncludePrices,
			&job.FileName, &job.FileSize, &job.RowCount, &job.ErrorMessage,
			&job.StartedAt, &job.CompletedAt, &job.DownloadedAt, &job.ExpiresAt, &job.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(outFilters, &job.Filters)
		out = append(out, &job)
	}
	return out, rows.Err()
}

func (s *Service) GetLedgerExport(ctx context.Context, actor auth.Actor, jobID uuid.UUID) (*LedgerExportJob, error) {
	var (
		job        LedgerExportJob
		outFilters []byte
	)
	err := s.db.DBTX().QueryRow(ctx, `
		SELECT id, company_id, created_by, godown_id, status, filters, include_prices,
		       file_name, file_size, row_count, error_message,
		       started_at, completed_at, downloaded_at, expires_at, created_at
		FROM ledger_export_jobs
		WHERE company_id = $1 AND created_by = $2 AND id = $3
	`, actor.CompanyID, actor.UserID, jobID).Scan(
		&job.ID, &job.CompanyID, &job.CreatedBy, &job.GodownID, &job.Status, &outFilters, &job.IncludePrices,
		&job.FileName, &job.FileSize, &job.RowCount, &job.ErrorMessage,
		&job.StartedAt, &job.CompletedAt, &job.DownloadedAt, &job.ExpiresAt, &job.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("EXPORT_JOB_NOT_FOUND", "ledger export job not found")
	}
	if err != nil {
		return nil, fmt.Errorf("get ledger_export_job: %w", err)
	}
	_ = json.Unmarshal(outFilters, &job.Filters)
	return &job, nil
}

func (s *Service) ClaimExportForDownload(ctx context.Context, actor auth.Actor, jobID uuid.UUID) (filePath, fileName string, err error) {
	var (
		status    string
		pathPtr   *string
		namePtr   *string
		expiresAt *time.Time
	)
	err = s.db.DBTX().QueryRow(ctx, `
		SELECT status, file_path, file_name, expires_at
		FROM ledger_export_jobs
		WHERE company_id = $1 AND created_by = $2 AND id = $3
	`, actor.CompanyID, actor.UserID, jobID).Scan(&status, &pathPtr, &namePtr, &expiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", apperr.NotFound("EXPORT_JOB_NOT_FOUND", "ledger export job not found")
	}
	if err != nil {
		return "", "", fmt.Errorf("lookup export download: %w", err)
	}

	switch status {
	case ExportStatusDownloaded:
		return "", "", apperr.Conflict("EXPORT_ALREADY_DOWNLOADED", "this PDF was already downloaded and deleted from the server")
	case ExportStatusExpired:
		return "", "", apperr.Conflict("EXPORT_EXPIRED", "this PDF export has expired")
	case ExportStatusQueued, ExportStatusProcessing:
		return "", "", apperr.Conflict("EXPORT_NOT_READY", "PDF export is still being generated")
	case ExportStatusFailed:
		return "", "", apperr.Conflict("EXPORT_FAILED", "PDF export failed")
	}
	if expiresAt != nil && time.Now().UTC().After(*expiresAt) {
		_, _ = s.db.DBTX().Exec(ctx, `UPDATE ledger_export_jobs SET status = 'expired', file_path = NULL, updated_at = now() WHERE id = $1`, jobID)
		if pathPtr != nil && *pathPtr != "" {
			_ = os.Remove(*pathPtr)
		}
		return "", "", apperr.Conflict("EXPORT_EXPIRED", "this PDF export has expired")
	}
	if pathPtr == nil || *pathPtr == "" {
		return "", "", apperr.NotFound("EXPORT_FILE_MISSING", "export file is no longer available")
	}

	name := "ledger-export.pdf"
	if namePtr != nil && *namePtr != "" {
		name = *namePtr
	}
	return *pathPtr, name, nil
}

func (s *Service) MarkExportDownloadedAndDelete(ctx context.Context, jobID uuid.UUID, filePath string) {
	if filePath != "" {
		if err := os.Remove(filePath); err != nil && !os.IsNotExist(err) {
			s.log.Warn("failed to delete downloaded ledger pdf", "job_id", jobID, "path", filePath, "err", err)
		}
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.db.DBTX().Exec(dbCtx, `
		UPDATE ledger_export_jobs
		SET status = 'downloaded', downloaded_at = now(), file_path = NULL, updated_at = now()
		WHERE id = $1
	`, jobID); err != nil {
		s.log.Warn("failed to mark export downloaded", "job_id", jobID, "err", err)
	}
}

func (s *Service) companyLocation(ctx context.Context, companyID int64) *time.Location {
	var tz string
	_ = s.db.DBTX().QueryRow(ctx, `SELECT timezone FROM company_settings WHERE company_id = $1`, companyID).Scan(&tz)
	if tz == "" {
		tz = "Asia/Kolkata"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.FixedZone("IST", 5*3600+30*60)
	}
	return loc
}

func resolveExportWindow(month, fromStr, toStr string, loc *time.Location) (time.Time, time.Time, error) {
	month = strings.TrimSpace(month)
	fromStr = strings.TrimSpace(fromStr)
	toStr = strings.TrimSpace(toStr)

	if month != "" {
		t, err := time.ParseInLocation("2006-01", month, loc)
		if err != nil {
			return time.Time{}, time.Time{}, apperr.Validation("INVALID_MONTH", "month must be YYYY-MM")
		}
		from := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
		to := from.AddDate(0, 1, 0)
		return from, to, nil
	}

	nowLocal := time.Now().In(loc)
	todayEnd := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)

	if fromStr == "" && toStr == "" {
		// Default "all data": maximum 1 year up to today
		return todayEnd.AddDate(-1, 0, 0), todayEnd, nil
	}

	var fromTS, toTS time.Time
	var err error
	if toStr != "" {
		toTS, err = parseExportDate(toStr, loc, true)
		if err != nil {
			return time.Time{}, time.Time{}, apperr.Validation("INVALID_TO", "to must be YYYY-MM-DD or RFC3339")
		}
	} else {
		toTS = todayEnd
	}

	if fromStr != "" {
		fromTS, err = parseExportDate(fromStr, loc, false)
		if err != nil {
			return time.Time{}, time.Time{}, apperr.Validation("INVALID_FROM", "from must be YYYY-MM-DD or RFC3339")
		}
	} else {
		fromTS = toTS.AddDate(-1, 0, 0)
	}

	if !toTS.After(fromTS) {
		return time.Time{}, time.Time{}, apperr.Validation("INVALID_DATE_RANGE", "to date must be on or after from date")
	}
	if toTS.Sub(fromTS) > maxExportSpan {
		return time.Time{}, time.Time{}, apperr.Validation("MAX_EXPORT_RANGE_EXCEEDED", "maximum allowed export range is 1 year")
	}
	return fromTS, toTS, nil
}

func parseExportDate(raw string, loc *time.Location, isEnd bool) (time.Time, error) {
	if len(raw) == 10 {
		t, err := time.ParseInLocation("2006-01-02", raw, loc)
		if err != nil {
			return time.Time{}, err
		}
		if isEnd {
			return t.AddDate(0, 0, 1), nil
		}
		return t, nil
	}
	return time.Parse(time.RFC3339, raw)
}

func isValidTxnType(t string) bool {
	switch t {
	case TxnOpening, TxnReceipt, TxnIssue, TxnReturn, TxnAdjustment, TxnTransferOut, TxnTransferIn:
		return true
	}
	return false
}

// ============================================================
// HTTP Handlers
// ============================================================

func (h *Handler) CreateLedgerExport(w http.ResponseWriter, r *http.Request) {
	var req CreateLedgerExportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	lc, _ := auth.LocationContextFromContext(r.Context())
	var godownPtr *int64
	if lc.Mode == auth.LocationModeSingle && lc.LocationID > 0 {
		id := lc.LocationID
		godownPtr = &id
	}
	job, err := h.svc.EnqueueLedgerExport(r.Context(), actor, godownPtr, req)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", job)
}

func (h *Handler) ListLedgerExports(w http.ResponseWriter, r *http.Request) {
	actor := h.MustActor(r.Context())
	jobs, err := h.svc.ListLedgerExports(r.Context(), actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, jobs)
}

func (h *Handler) GetLedgerExport(w http.ResponseWriter, r *http.Request) {
	jobID, ok := h.UUIDParam(w, r, "jobID")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	job, err := h.svc.GetLedgerExport(r.Context(), actor, jobID)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Success(w, job)
}

func (h *Handler) DownloadLedgerExport(w http.ResponseWriter, r *http.Request) {
	jobID, ok := h.UUIDParam(w, r, "jobID")
	if !ok {
		return
	}
	actor := h.MustActor(r.Context())
	filePath, fileName, err := h.svc.ClaimExportForDownload(r.Context(), actor, jobID)
	if err != nil {
		h.Fail(w, err)
		return
	}

	f, err := os.Open(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			h.Fail(w, apperr.NotFound("EXPORT_FILE_MISSING", "export file is no longer available"))
			return
		}
		h.Fail(w, err)
		return
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		h.Fail(w, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, fileName))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	_, copyErr := io.Copy(w, f)
	_ = f.Close()
	if copyErr == nil {
		h.svc.MarkExportDownloadedAndDelete(r.Context(), jobID, filePath)
	}
}

// ============================================================
// Background Worker (1 worker goroutine — avoids Postgres pressure)
// ============================================================

type ExportWorker struct {
	db        *db.Client
	svc       *Service
	log       *slog.Logger
	exportDir string
	wakeup    chan struct{}
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

func NewExportWorker(dbClient *db.Client, svc *Service, log *slog.Logger) *ExportWorker {
	dir := strings.TrimSpace(os.Getenv("LEDGER_EXPORT_DIR"))
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "mr-store-ledger-exports")
	}
	w := &ExportWorker{
		db:        dbClient,
		svc:       svc,
		log:       log,
		exportDir: dir,
		wakeup:    make(chan struct{}, 8),
	}
	svc.SetExportWakeup(w.Wakeup)
	return w
}

func (w *ExportWorker) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel

	w.recoverStaleJobs(ctx)

	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.run(ctx)
	}()
	w.log.Info("ledger export worker started", "dir", w.exportDir)
}

func (w *ExportWorker) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
	w.log.Info("ledger export worker stopped")
}

func (w *ExportWorker) Wakeup() {
	select {
	case w.wakeup <- struct{}{}:
	default:
	}
}

func (w *ExportWorker) recoverStaleJobs(ctx context.Context) {
	tag, err := w.db.DBTX().Exec(ctx, `
		UPDATE ledger_export_jobs SET status = 'queued', updated_at = now()
		WHERE status = 'processing' AND started_at < now() - interval '15 minutes'
	`)
	if err == nil && tag.RowsAffected() > 0 {
		w.log.Warn("recovered stale ledger export jobs", "count", tag.RowsAffected())
		w.Wakeup()
	}
}

func (w *ExportWorker) run(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()

	staleTicker := time.NewTicker(5 * time.Minute)
	defer staleTicker.Stop()

	for {
		for {
			if ctx.Err() != nil {
				return
			}
			processed, err := w.claimAndProcessOne(ctx)
			if err != nil {
				w.log.Error("ledger export worker error", "err", err)
				break
			}
			if !processed {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wakeup:
		case <-ticker.C:
		case <-staleTicker.C:
			w.recoverStaleJobs(ctx)
		}
	}
}

func (w *ExportWorker) claimAndProcessOne(ctx context.Context) (bool, error) {
	var (
		jobID         uuid.UUID
		companyID     int64
		createdBy     uuid.UUID
		godownID      *int64
		filtersRaw    []byte
		includePrices bool
		ownOnly       bool
	)

	err := w.db.WithTx(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `
			SELECT id, company_id, created_by, godown_id, filters, include_prices, own_only
			FROM ledger_export_jobs
			WHERE status = 'queued'
			ORDER BY created_at ASC
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		`).Scan(&jobID, &companyID, &createdBy, &godownID, &filtersRaw, &includePrices, &ownOnly)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE ledger_export_jobs SET status = 'processing', started_at = now(), updated_at = now()
			WHERE id = $1
		`, jobID)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	var filters LedgerExportFilters
	_ = json.Unmarshal(filtersRaw, &filters)

	w.processJob(ctx, jobID, companyID, createdBy, godownID, filters, includePrices, ownOnly)
	return true, nil
}

func (w *ExportWorker) processJob(
	ctx context.Context,
	jobID uuid.UUID,
	companyID int64,
	createdBy uuid.UUID,
	godownID *int64,
	filters LedgerExportFilters,
	includePrices bool,
	ownOnly bool,
) {
	var companyName string
	_ = w.db.DBTX().QueryRow(ctx, `SELECT name FROM companies WHERE id = $1`, companyID).Scan(&companyName)

	godownLabel := "All Godowns"
	if godownID != nil && *godownID > 0 {
		var gName string
		if err := w.db.DBTX().QueryRow(ctx, `SELECT name FROM company_locations WHERE company_id = $1 AND id = $2`, companyID, *godownID).Scan(&gName); err == nil && gName != "" {
			godownLabel = gName
		}
	}

	loc := w.svc.companyLocation(ctx, companyID)

	// Chunked keyset reads to avoid pressure on Postgres
	allRows := make([]*StockTransaction, 0, 256)
	var cursorTS *time.Time
	var cursorID *uuid.UUID
	truncated := false

	for len(allRows) < exportMaxRows {
		if ctx.Err() != nil {
			requeueCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			_, _ = w.db.DBTX().Exec(requeueCtx, `UPDATE ledger_export_jobs SET status = 'queued', updated_at = now() WHERE id = $1 AND status = 'processing'`, jobID)
			cancel()
			return
		}

		chunkLimit := exportChunkSize
		if remaining := exportMaxRows - len(allRows); remaining < chunkLimit {
			chunkLimit = remaining
		}

		f := ListTransactionsFilter{
			GodownID:          godownID,
			ItemID:            filters.ItemID,
			FilterActorUserID: filters.ActorUserID,
			FilterIssuedToID:  filters.IssuedToID,
			TxnType:           filters.TxnType,
			BatchNo:           filters.BatchNo,
			Search:            filters.Search,
			From:              &filters.From,
			To:                &filters.To,
			CursorTS:          cursorTS,
			CursorID:          cursorID,
			OwnOnly:           ownOnly,
			ActorUserID:       createdBy,
			OwnPersonID:       &createdBy,
			Limit:             chunkLimit,
		}

		chunk, _, hasNext, err := w.svc.repo.ListTransactions(ctx, w.db.DBTX(), companyID, f)
		if err != nil {
			w.failJob(ctx, jobID, err)
			return
		}
		if !includePrices {
			for _, t := range chunk {
				t.Rate = nil
				t.Value = nil
			}
		}
		allRows = append(allRows, chunk...)
		if !hasNext || len(chunk) == 0 {
			break
		}
		if len(allRows) >= exportMaxRows {
			truncated = true
			break
		}
		last := chunk[len(chunk)-1]
		ts := last.ServerTimestamp
		id := last.ID
		cursorTS = &ts
		cursorID = &id

		// Brief pause between chunks to keep Postgres CPU/IO low
		select {
		case <-ctx.Done():
		case <-time.After(25 * time.Millisecond):
		}
	}

	rangeLabel := fmt.Sprintf("%s to %s",
		filters.From.In(loc).Format("02 Jan 2006"),
		filters.To.Add(-time.Second).In(loc).Format("02 Jan 2006"),
	)
	if filters.Month != "" {
		rangeLabel = filters.Month + " (" + rangeLabel + ")"
	}

	filterParts := w.describeFilters(ctx, companyID, filters)
	if len(filterParts) == 0 {
		filterParts = []string{"All"}
	}

	fileName := buildExportFileName(filters)
	outPath := filepath.Join(w.exportDir, jobID.String()+".pdf")

	err := renderLedgerPDF(outPath, allRows, ledgerPDFMeta{
		CompanyName:   companyName,
		GodownLabel:   godownLabel,
		RangeLabel:    rangeLabel,
		FilterSummary: strings.Join(filterParts, ", "),
		GeneratedAt:   time.Now().UTC(),
		Timezone:      loc,
		IncludePrices: includePrices,
		Truncated:     truncated,
	})
	if err != nil {
		w.failJob(ctx, jobID, err)
		return
	}

	var size int64
	if st, statErr := os.Stat(outPath); statErr == nil {
		size = st.Size()
	}

	expiresAt := time.Now().UTC().Add(exportFileTTL)
	if _, err := w.db.DBTX().Exec(ctx, `
		UPDATE ledger_export_jobs
		SET status = 'ready', file_path = $2, file_name = $3, file_size = $4,
		    row_count = $5, completed_at = now(), expires_at = $6, updated_at = now()
		WHERE id = $1
	`, jobID, outPath, fileName, size, len(allRows), expiresAt); err != nil {
		_ = os.Remove(outPath)
		w.failJob(ctx, jobID, err)
	}
}

func (w *ExportWorker) describeFilters(ctx context.Context, companyID int64, f LedgerExportFilters) []string {
	var parts []string
	if f.ItemID != nil {
		var name string
		if err := w.db.DBTX().QueryRow(ctx, `SELECT name FROM items WHERE company_id = $1 AND id = $2`, companyID, *f.ItemID).Scan(&name); err == nil {
			parts = append(parts, "Item: "+name)
		}
	}
	if f.IssuedToID != nil {
		var name string
		_ = w.db.DBTX().QueryRow(ctx, `
			SELECT COALESCE(
				(SELECT COALESCE(NULLIF(full_name,''), username) FROM company_users WHERE user_id = $2),
				(SELECT name FROM cost_centers WHERE company_id = $1 AND id = $2),
				(SELECT name FROM vendors WHERE company_id = $1 AND id = $2)
			)
		`, companyID, *f.IssuedToID).Scan(&name)
		if name != "" {
			parts = append(parts, "Received By: "+name)
		}
	}
	if f.ActorUserID != nil {
		var name string
		if err := w.db.DBTX().QueryRow(ctx, `SELECT COALESCE(NULLIF(full_name,''), username) FROM company_users WHERE user_id = $1`, *f.ActorUserID).Scan(&name); err == nil && name != "" {
			parts = append(parts, "Done By: "+name)
		}
	}
	if f.TxnType != "" {
		parts = append(parts, "Type: "+f.TxnType)
	}
	if f.BatchNo != "" {
		parts = append(parts, "Batch: "+f.BatchNo)
	}
	if f.Search != "" {
		parts = append(parts, "Search: "+f.Search)
	}
	return parts
}

func (w *ExportWorker) failJob(ctx context.Context, jobID uuid.UUID, cause error) {
	w.log.Error("ledger export job failed", "job_id", jobID, "err", cause)
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	msg := cause.Error()
	_, _ = w.db.DBTX().Exec(dbCtx, `
		UPDATE ledger_export_jobs
		SET status = 'failed', error_message = $2, completed_at = now(), updated_at = now()
		WHERE id = $1
	`, jobID, msg)
}

func buildExportFileName(f LedgerExportFilters) string {
	if f.Month != "" {
		return fmt.Sprintf("stock-ledger-%s.pdf", f.Month)
	}
	return fmt.Sprintf("stock-ledger-%s-to-%s.pdf", f.From.Format("2006-01-02"), f.To.Add(-time.Second).Format("2006-01-02"))
}