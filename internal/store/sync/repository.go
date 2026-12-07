package sync

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

// ── Snapshot Queries ─────────────────────────────────────────────────────────

func (r *Repository) GetSnapshotSettings(ctx context.Context, q db.DBTX, companyID int64) (SnapshotSettings, error) {
	var s SnapshotSettings
	err := q.QueryRow(ctx, `
		SELECT timezone, currency, locale, fy_start_month,
		       approval_threshold_amount, approval_threshold_qty
		FROM company_settings
		WHERE company_id = $1
	`, companyID).Scan(
		&s.Timezone, &s.Currency, &s.Locale, &s.FYStartMonth,
		&s.ApprovalThresholdAmount, &s.ApprovalThresholdQty,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SnapshotSettings{
			Timezone:     "Asia/Kolkata",
			Currency:     "INR",
			Locale:       "en",
			FYStartMonth: 4,
		}, nil
	}
	return s, err
}

func (r *Repository) ListAccessibleLocations(ctx context.Context, q db.DBTX, actor auth.Actor) ([]SnapshotLocation, error) {
	switch actor.LocationScope {
	case auth.LocationScopeAll:
		rows, err := q.Query(ctx, `
			SELECT id, name, branch_code, code, type, is_default
			FROM company_locations
			WHERE company_id = $1 AND active = true
			ORDER BY is_default DESC, branch_code ASC, code ASC
		`, actor.CompanyID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []SnapshotLocation{}
		for rows.Next() {
			var l SnapshotLocation
			if err := rows.Scan(&l.ID, &l.Name, &l.BranchCode, &l.Code, &l.Type, &l.IsDefault); err != nil {
				return nil, err
			}
			l.AccessLevel = "manage"
			out = append(out, l)
		}
		return out, rows.Err()

	case auth.LocationScopePrimary:
		if actor.PrimaryLocationID <= 0 {
			return []SnapshotLocation{}, nil
		}
		var l SnapshotLocation
		err := q.QueryRow(ctx, `
			SELECT id, name, branch_code, code, type, is_default
			FROM company_locations
			WHERE company_id = $1 AND id = $2 AND active = true
		`, actor.CompanyID, actor.PrimaryLocationID).Scan(&l.ID, &l.Name, &l.BranchCode, &l.Code, &l.Type, &l.IsDefault)
		if errors.Is(err, pgx.ErrNoRows) {
			return []SnapshotLocation{}, nil
		}
		if err != nil {
			return nil, err
		}
		l.AccessLevel = "manage"
		return []SnapshotLocation{l}, nil

	case auth.LocationScopeSelected:
		rows, err := q.Query(ctx, `
			SELECT cl.id, cl.name, cl.branch_code, cl.code, cl.type, cl.is_default, ela.access_level
			FROM employee_location_access ela
			JOIN company_locations cl ON cl.id = ela.location_id
			WHERE ela.company_id = $1 AND ela.user_id = $2 AND cl.active = true
			ORDER BY cl.is_default DESC, cl.branch_code ASC, cl.code ASC
		`, actor.CompanyID, actor.UserID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []SnapshotLocation{}
		for rows.Next() {
			var l SnapshotLocation
			if err := rows.Scan(&l.ID, &l.Name, &l.BranchCode, &l.Code, &l.Type, &l.IsDefault, &l.AccessLevel); err != nil {
				return nil, err
			}
			out = append(out, l)
		}
		return out, rows.Err()
	}
	return []SnapshotLocation{}, nil
}

func (r *Repository) ListSnapshotCategories(ctx context.Context, q db.DBTX, companyID int64, updatedAfter *time.Time) ([]SnapshotCategory, error) {
	where := []string{"company_id = $1"}
	args := []any{companyID}
	if updatedAfter != nil {
		where = append(where, "updated_at >= $2")
		args = append(args, *updatedAfter)
	} else {
		where = append(where, "is_active = true")
	}
	rows, err := q.Query(ctx, `
		SELECT id, name, parent_id, default_item_class, default_issue_mode, display_order, is_active, updated_at
		FROM categories
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY display_order ASC, name ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotCategory{}
	for rows.Next() {
		var c SnapshotCategory
		if err := rows.Scan(&c.ID, &c.Name, &c.ParentID, &c.DefaultItemClass, &c.DefaultIssueMode, &c.DisplayOrder, &c.IsActive, &c.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *Repository) ListSnapshotVendors(ctx context.Context, q db.DBTX, companyID int64, updatedAfter *time.Time) ([]SnapshotVendor, error) {
	where := []string{"company_id = $1"}
	args := []any{companyID}
	if updatedAfter != nil {
		where = append(where, "updated_at >= $2")
		args = append(args, *updatedAfter)
	} else {
		where = append(where, "is_active = true")
	}
	rows, err := q.Query(ctx, `
		SELECT id, name, phone, is_active, updated_at
		FROM vendors
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY name ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotVendor{}
	for rows.Next() {
		var v SnapshotVendor
		if err := rows.Scan(&v.ID, &v.Name, &v.Phone, &v.IsActive, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *Repository) ListSnapshotCostCenters(ctx context.Context, q db.DBTX, companyID int64, updatedAfter *time.Time) ([]SnapshotCostCenter, error) {
	where := []string{"company_id = $1"}
	args := []any{companyID}
	if updatedAfter != nil {
		where = append(where, "updated_at >= $2")
		args = append(args, *updatedAfter)
	} else {
		where = append(where, "is_active = true")
	}
	rows, err := q.Query(ctx, `
		SELECT id, name, code, type, parent_id, display_order, is_active, updated_at
		FROM cost_centers
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY display_order ASC, name ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotCostCenter{}
	for rows.Next() {
		var cc SnapshotCostCenter
		if err := rows.Scan(&cc.ID, &cc.Name, &cc.Code, &cc.Type, &cc.ParentID, &cc.DisplayOrder, &cc.IsActive, &cc.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, cc)
	}
	return out, rows.Err()
}

func (r *Repository) ListSnapshotPersons(ctx context.Context, q db.DBTX, companyID int64, updatedAfter *time.Time) ([]SnapshotPerson, error) {
	where := []string{"ce.company_id = $1"}
	args := []any{companyID}
	if updatedAfter != nil {
		where = append(where, "GREATEST(ce.updated_at, u.updated_at) >= $2")
		args = append(args, *updatedAfter)
	} else {
		where = append(where, "ce.is_active = true", "u.is_active = true")
	}
	rows, err := q.Query(ctx, `
		SELECT ce.user_id,
		       COALESCE(NULLIF(u.full_name, ''), u.username) AS name,
		       ce.employee_code,
		       NULL::uuid AS cost_center_id,
		       ce.user_id,
		       (ce.is_active AND u.is_active) AS is_active,
		       GREATEST(ce.updated_at, u.updated_at) AS updated_at
		FROM company_employees ce
		JOIN company_users u ON u.user_id = ce.user_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY name ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotPerson{}
	for rows.Next() {
		var p SnapshotPerson
		if err := rows.Scan(&p.ID, &p.Name, &p.EmployeeCode, &p.CostCenterID, &p.UserID, &p.IsActive, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (r *Repository) ListSnapshotItems(ctx context.Context, q db.DBTX, companyID int64, updatedAfter *time.Time) ([]SnapshotItem, error) {
	where := []string{"company_id = $1"}
	args := []any{companyID}
	if updatedAfter != nil {
		where = append(where, "updated_at >= $2")
		args = append(args, *updatedAfter)
	} else {
		where = append(where, "is_active = true")
	}
	rows, err := q.Query(ctx, `
		SELECT id, qr_token, sku, name, short_name, category_id,
		       item_class, default_issue_mode, item_type,
		       base_uom, issue_uom, conversion_factor, reorder_point,
		       approval_threshold_qty,
		       preferred_vendor_id, last_purchase_rate, moving_avg_rate,
		       default_qty, photo_url, is_active, updated_at
		FROM items
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY name ASC
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotItem{}
	for rows.Next() {
		var it SnapshotItem
		if err := rows.Scan(
			&it.ID, &it.QRToken, &it.SKU, &it.Name, &it.ShortName, &it.CategoryID,
			&it.ItemClass, &it.DefaultIssueMode, &it.ItemType,
			&it.BaseUOM, &it.IssueUOM, &it.ConversionFactor, &it.ReorderPoint,
			&it.ApprovalThresholdQty,
			&it.PreferredVendorID, &it.LastPurchaseRate, &it.MovingAvgRate,
			&it.DefaultQty, &it.PhotoURL, &it.IsActive, &it.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
func (r *Repository) ListSnapshotReorderRules(ctx context.Context, q db.DBTX, companyID int64, locIDs []int64, updatedAfter *time.Time) ([]SnapshotReorderRule, error) {
	if len(locIDs) == 0 {
		return []SnapshotReorderRule{}, nil
	}
	where := []string{"company_id = $1", "godown_id = ANY($2::bigint[])"}
	args := []any{companyID, locIDs}
	if updatedAfter != nil {
		where = append(where, "updated_at >= $3")
		args = append(args, *updatedAfter)
	}
	rows, err := q.Query(ctx, `
		SELECT id, item_id, godown_id, reorder_point, max_level, safety_stock, lead_time_days, alert_enabled, updated_at
		FROM reorder_rules
		WHERE `+strings.Join(where, " AND ")+`
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotReorderRule{}
	for rows.Next() {
		var rr SnapshotReorderRule
		if err := rows.Scan(&rr.ID, &rr.ItemID, &rr.GodownID, &rr.ReorderPoint, &rr.MaxLevel, &rr.SafetyStock, &rr.LeadTimeDays, &rr.AlertEnabled, &rr.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, rr)
	}
	return out, rows.Err()
}

func (r *Repository) ListSnapshotBalances(ctx context.Context, q db.DBTX, companyID int64, locIDs []int64, updatedAfter *time.Time) ([]SnapshotBalance, error) {
	if len(locIDs) == 0 {
		return []SnapshotBalance{}, nil
	}
	where := []string{"sb.company_id = $1", "sb.godown_id = ANY($2::bigint[])", "i.is_active = true"}
	args := []any{companyID, locIDs}
	if updatedAfter != nil {
		where = append(where, "sb.updated_at >= $3")
		args = append(args, *updatedAfter)
	}
	rows, err := q.Query(ctx, `
		SELECT sb.godown_id, sb.item_id, sb.qty_on_hand, sb.value_on_hand,
		       COALESCE(rr.reorder_point, i.reorder_point) AS eff_reorder,
		       sb.updated_at
		FROM stock_balance sb
		JOIN items i ON i.id = sb.item_id
		LEFT JOIN reorder_rules rr ON rr.company_id = sb.company_id AND rr.godown_id = sb.godown_id AND rr.item_id = sb.item_id
		WHERE `+strings.Join(where, " AND ")+`
	`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SnapshotBalance{}
	for rows.Next() {
		var b SnapshotBalance
		if err := rows.Scan(&b.GodownID, &b.ItemID, &b.QtyOnHand, &b.ValueOnHand, &b.ReorderPoint, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ── Batch Ingestion & Querying ───────────────────────────────────────────────

func (r *Repository) CreateBatchInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID, godownID int64,
	userID uuid.UUID,
	deviceID string,
	clientBatchID uuid.UUID,
	ops []BatchOpInput,
) (*SyncBatch, bool, error) {
	var devPtr *string
	if deviceID != "" {
		d := deviceID
		devPtr = &d
	}

	var batchID uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO sync_batches (
			company_id, godown_id, user_id, device_id, client_batch_id, status, total_items
		) VALUES ($1, $2, $3, $4, $5, 'queued', $6)
		RETURNING id
	`, companyID, godownID, userID, devPtr, clientBatchID, len(ops)).Scan(&batchID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			existing, getErr := r.GetBatchByClientID(ctx, tx, companyID, clientBatchID)
			return existing, true, getErr
		}
		return nil, false, fmt.Errorf("insert sync_batch: %w", err)
	}

	pgBatch := &pgx.Batch{}
	now := time.Now().UTC()
	for i, op := range ops {
		seq := op.Seq
		if seq == 0 {
			seq = i + 1
		}
		devTS := now
		if op.DeviceTimestamp != nil {
			devTS = op.DeviceTimestamp.UTC()
		}
		pgBatch.Queue(`
			INSERT INTO sync_batch_items (
				batch_id, company_id, seq, op_type, client_txn_id, device_timestamp, payload
			) VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb)
		`, batchID, companyID, seq, op.OpType, op.ClientTxnID, devTS, []byte(op.Payload))
	}
	br := tx.SendBatch(ctx, pgBatch)
	for range ops {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return nil, false, fmt.Errorf("insert sync_batch_item: %w", err)
		}
	}
	if err := br.Close(); err != nil {
		return nil, false, fmt.Errorf("close sync_batch_item batch: %w", err)
	}

	b, err := r.GetBatchByID(ctx, tx, companyID, batchID, true)
	return b, false, err
}

func (r *Repository) GetBatchByClientID(ctx context.Context, q db.DBTX, companyID int64, clientBatchID uuid.UUID) (*SyncBatch, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `
		SELECT id FROM sync_batches WHERE company_id = $1 AND client_batch_id = $2
	`, companyID, clientBatchID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBatchNotFound
	}
	if err != nil {
		return nil, err
	}
	return r.GetBatchByID(ctx, q, companyID, id, true)
}

func (r *Repository) GetBatchByID(ctx context.Context, q db.DBTX, companyID int64, batchID uuid.UUID, withItems bool) (*SyncBatch, error) {
	var b SyncBatch
	err := q.QueryRow(ctx, `
		SELECT id, company_id, godown_id, user_id, device_id, client_batch_id,
		       status, total_items, synced_count, duplicate_count, rejected_count,
		       started_at, completed_at, created_at, updated_at
		FROM sync_batches
		WHERE company_id = $1 AND id = $2
	`, companyID, batchID).Scan(
		&b.ID, &b.CompanyID, &b.GodownID, &b.UserID, &b.DeviceID, &b.ClientBatchID,
		&b.Status, &b.TotalItems, &b.SyncedCount, &b.DuplicateCount, &b.RejectedCount,
		&b.StartedAt, &b.CompletedAt, &b.CreatedAt, &b.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBatchNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get sync_batch: %w", err)
	}
	if withItems {
		items, err := r.ListBatchItems(ctx, q, batchID, false)
		if err != nil {
			return nil, err
		}
		b.Items = items
	}
	return &b, nil
}

func (r *Repository) ListBatches(ctx context.Context, q db.DBTX, companyID int64, userID *uuid.UUID, status string, limit, offset int) ([]*SyncBatch, int64, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	where := []string{"company_id = $1"}
	args := []any{companyID}
	idx := 2
	if userID != nil {
		where = append(where, fmt.Sprintf("user_id = $%d", idx))
		args = append(args, *userID)
		idx++
	}
	if status != "" {
		where = append(where, fmt.Sprintf("status = $%d", idx))
		args = append(args, status)
		idx++
	}
	whereSQL := strings.Join(where, " AND ")

	var total int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM sync_batches WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if total == 0 {
		return []*SyncBatch{}, 0, nil
	}

	args = append(args, limit, offset)
	rows, err := q.Query(ctx, fmt.Sprintf(`
		SELECT id, company_id, godown_id, user_id, device_id, client_batch_id,
		       status, total_items, synced_count, duplicate_count, rejected_count,
		       started_at, completed_at, created_at, updated_at
		FROM sync_batches
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, idx, idx+1), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := make([]*SyncBatch, 0, limit)
	for rows.Next() {
		var b SyncBatch
		if err := rows.Scan(
			&b.ID, &b.CompanyID, &b.GodownID, &b.UserID, &b.DeviceID, &b.ClientBatchID,
			&b.Status, &b.TotalItems, &b.SyncedCount, &b.DuplicateCount, &b.RejectedCount,
			&b.StartedAt, &b.CompletedAt, &b.CreatedAt, &b.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		out = append(out, &b)
	}
	return out, total, rows.Err()
}

func (r *Repository) ListBatchItems(ctx context.Context, q db.DBTX, batchID uuid.UUID, pendingOnly bool) ([]*SyncBatchItem, error) {
	where := "batch_id = $1"
	if pendingOnly {
		where += " AND status = 'pending'"
	}
	rows, err := q.Query(ctx, `
		SELECT id, batch_id, company_id, seq, op_type, client_txn_id, device_timestamp,
		       payload, status, result_id, error_code, error_message, processed_at, created_at
		FROM sync_batch_items
		WHERE `+where+`
		ORDER BY device_timestamp ASC, seq ASC
	`, batchID)
	if err != nil {
		return nil, fmt.Errorf("list sync_batch_items: %w", err)
	}
	defer rows.Close()

	out := []*SyncBatchItem{}
	for rows.Next() {
		var it SyncBatchItem
		if err := rows.Scan(
			&it.ID, &it.BatchID, &it.CompanyID, &it.Seq, &it.OpType, &it.ClientTxnID, &it.DeviceTimestamp,
			&it.Payload, &it.Status, &it.ResultID, &it.ErrorCode, &it.ErrorMessage, &it.ProcessedAt, &it.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, &it)
	}
	return out, rows.Err()
}

// ── Worker Queue Operations ──────────────────────────────────────────────────

type ClaimedBatch struct {
	ID        uuid.UUID
	CompanyID int64
	GodownID  int64
	UserID    uuid.UUID
	DeviceID  string
}

func (r *Repository) RecoverStaleProcessingBatches(ctx context.Context, q db.DBTX) (int64, error) {
	tag, err := q.Exec(ctx, `
		UPDATE sync_batches
		SET status = 'queued', updated_at = now()
		WHERE status = 'processing'
		  AND updated_at < now() - INTERVAL '3 minutes'
	`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ClaimNextBatch claims the oldest queued batch for a company that has no other
// batch currently in 'processing' status, using pg_try_advisory_xact_lock(company_id)
// + FOR UPDATE SKIP LOCKED for zero-race, deadlock-free parallelism across 5,000+ companies.
func (r *Repository) ClaimNextBatch(ctx context.Context, dbClient *db.Client) (*ClaimedBatch, error) {
	var cb *ClaimedBatch
	err := dbClient.WithTx(ctx, func(tx pgx.Tx) error {
		var c ClaimedBatch
		err := tx.QueryRow(ctx, `
			WITH candidate AS (
				SELECT sb.id
				FROM sync_batches sb
				WHERE sb.status = 'queued'
				  AND pg_try_advisory_xact_lock(sb.company_id)
				  AND NOT EXISTS (
				      SELECT 1 FROM sync_batches p
				      WHERE p.company_id = sb.company_id
				        AND p.status = 'processing'
				  )
				ORDER BY sb.created_at ASC
				LIMIT 1
				FOR UPDATE OF sb SKIP LOCKED
			)
			UPDATE sync_batches sb
			SET status     = 'processing',
			    started_at = COALESCE(sb.started_at, now()),
			    updated_at = now()
			FROM candidate
			WHERE sb.id = candidate.id
			RETURNING sb.id, sb.company_id, sb.godown_id, sb.user_id, COALESCE(sb.device_id, '')
		`).Scan(&c.ID, &c.CompanyID, &c.GodownID, &c.UserID, &c.DeviceID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		cb = &c
		return nil
	})
	return cb, err
}

func (r *Repository) MarkBatchItemResult(
	ctx context.Context,
	q db.DBTX,
	itemID uuid.UUID,
	status string,
	resultID *uuid.UUID,
	errCode, errMsg *string,
) error {
	_, err := q.Exec(ctx, `
		UPDATE sync_batch_items
		SET status        = $2,
		    result_id     = $3,
		    error_code    = $4,
		    error_message = $5,
		    processed_at  = now()
		WHERE id = $1
	`, itemID, status, resultID, errCode, errMsg)
	return err
}

func (r *Repository) TouchBatchHeartbeat(ctx context.Context, q db.DBTX, batchID uuid.UUID) {
	_, _ = q.Exec(ctx, `UPDATE sync_batches SET updated_at = now() WHERE id = $1`, batchID)
}

func (r *Repository) FinalizeBatch(ctx context.Context, q db.DBTX, batchID uuid.UUID) (*SyncBatch, error) {
	var (
		synced, dup, rej int
		companyID        int64
	)
	if err := q.QueryRow(ctx, `
		SELECT company_id,
		       COUNT(*) FILTER (WHERE status = 'synced')::int,
		       COUNT(*) FILTER (WHERE status = 'duplicate')::int,
		       COUNT(*) FILTER (WHERE status = 'rejected')::int
		FROM sync_batch_items
		WHERE batch_id = $1
		GROUP BY company_id
	`, batchID).Scan(&companyID, &synced, &dup, &rej); err != nil {
		return nil, err
	}

	status := BatchCompleted
	if rej > 0 {
		if synced+dup == 0 {
			status = BatchFailed
		} else {
			status = BatchPartial
		}
	}

	_, err := q.Exec(ctx, `
		UPDATE sync_batches
		SET status          = $2,
		    synced_count    = $3,
		    duplicate_count = $4,
		    rejected_count  = $5,
		    completed_at    = now(),
		    updated_at      = now()
		WHERE id = $1
	`, batchID, status, synced, dup, rej)
	if err != nil {
		return nil, err
	}
	return r.GetBatchByID(ctx, q, companyID, batchID, false)
}

func (r *Repository) HasManageAccessOnGodown(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	userID uuid.UUID,
	scope string,
	primaryLocID, godownID int64,
) (bool, error) {
	switch scope {
	case auth.LocationScopeAll:
		var ok bool
		err := q.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM company_locations WHERE id = $1 AND company_id = $2 AND active = true)
		`, godownID, companyID).Scan(&ok)
		return ok, err
	case auth.LocationScopePrimary:
		return primaryLocID == godownID, nil
	case auth.LocationScopeSelected:
		var ok bool
		err := q.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM employee_location_access ela
				JOIN company_locations cl ON cl.id = ela.location_id
				WHERE ela.company_id = $1 AND ela.user_id = $2 AND ela.location_id = $3
				  AND ela.access_level = 'manage' AND cl.active = true
			)
		`, companyID, userID, godownID).Scan(&ok)
		return ok, err
	}
	return false, nil
}

// ── Duplicate / Idempotency Checks ───────────────────────────────────────────

func (r *Repository) FindExistingStockTxn(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID) (*uuid.UUID, bool, error) {
	var found uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM stock_transactions WHERE company_id = $1 AND id = $2`, companyID, id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &found, true, nil
}

func (r *Repository) FindExistingOutputEntry(ctx context.Context, q db.DBTX, companyID int64, u uuid.UUID) (*uuid.UUID, bool, error) {
	var found uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM output_entries WHERE company_id = $1 AND uuid = $2`, companyID, u).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &found, true, nil
}

func (r *Repository) FindExistingStockTakeSession(ctx context.Context, q db.DBTX, companyID int64, u uuid.UUID) (*uuid.UUID, bool, error) {
	var found uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM stock_take_sessions WHERE company_id = $1 AND uuid = $2`, companyID, u).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return &found, true, nil
}

func (r *Repository) FindPriorSyncedItem(ctx context.Context, q db.DBTX, companyID int64, clientTxnID uuid.UUID) (*uuid.UUID, bool, error) {
	var resID *uuid.UUID
	err := q.QueryRow(ctx, `
		SELECT result_id
		FROM sync_batch_items
		WHERE company_id = $1 AND client_txn_id = $2 AND status = 'synced'
		LIMIT 1
	`, companyID, clientTxnID).Scan(&resID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return resID, true, nil
}
