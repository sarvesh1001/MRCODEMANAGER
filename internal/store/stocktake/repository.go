package stocktake

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) IsStockTakeEnabledForPlan(ctx context.Context, q db.DBTX, companyID int64) (bool, error) {
	var enabled bool
	err := q.QueryRow(ctx, `
		SELECT COALESCE((p.features->>'stock_take')::boolean, true)
		FROM companies c
		JOIN plans p ON p.code = c.plan
		WHERE c.id = $1
	`, companyID).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

func (r *Repository) CreateSession(ctx context.Context, tx pgx.Tx, s StockTakeSession) (*StockTakeSession, error) {
	_, err := tx.Exec(ctx, `
		INSERT INTO stock_take_sessions (
			id, company_id, godown_id, started_by, started_at, status, notes,
			device_id, device_timestamp, uuid
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`,
		s.ID, s.CompanyID, s.GodownID, s.StartedBy, s.StartedAt, s.Status,
		s.Notes, s.DeviceID, s.DeviceTimestamp, s.UUID,
	)
	if err != nil {
		return nil, fmt.Errorf("insert stock_take_session: %w", err)
	}
	return r.GetSessionByID(ctx, tx, s.CompanyID, s.ID, false)
}

func (r *Repository) PreloadGodownItems(ctx context.Context, tx pgx.Tx, companyID, godownID int64, sessionID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO stock_take_lines (
			id, session_id, item_id, expected_qty, counted_qty, variance_qty
		)
		SELECT gen_random_uuid(), $1, sb.item_id, sb.qty_on_hand, sb.qty_on_hand, 0
		FROM stock_balance sb
		JOIN items i ON i.id = sb.item_id
		WHERE sb.company_id = $2 AND sb.godown_id = $3 AND i.is_active = true
		ON CONFLICT (session_id, item_id) DO NOTHING
	`, sessionID, companyID, godownID)
	if err != nil {
		return fmt.Errorf("preload stock_take_lines: %w", err)
	}
	return nil
}

func (r *Repository) GetSessionByUUID(ctx context.Context, q db.DBTX, companyID int64, clientUUID uuid.UUID) (*StockTakeSession, error) {
	row := q.QueryRow(ctx, sessionSelectSQL+` WHERE sts.company_id = $1 AND sts.uuid = $2`, companyID, clientUUID)
	s, err := scanSession(row)
	if err != nil {
		return nil, err
	}
	lines, err := r.ListLines(ctx, q, s.ID)
	if err != nil {
		return nil, err
	}
	s.Lines = lines
	return s, nil
}

func (r *Repository) GetSessionByID(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID, withLines bool) (*StockTakeSession, error) {
	row := q.QueryRow(ctx, sessionSelectSQL+` WHERE sts.company_id = $1 AND sts.id = $2`, companyID, id)
	s, err := scanSession(row)
	if err != nil {
		return nil, err
	}
	if withLines {
		lines, err := r.ListLines(ctx, q, s.ID)
		if err != nil {
			return nil, err
		}
		s.Lines = lines
	}
	return s, nil
}

func (r *Repository) GetSessionForUpdate(ctx context.Context, tx pgx.Tx, companyID, godownID int64, id uuid.UUID) (*StockTakeSession, error) {
	var s StockTakeSession
	var err error
	if godownID > 0 {
		err = tx.QueryRow(ctx, `
			SELECT id, company_id, godown_id, started_by, started_at, submitted_at,
			       status, approved_by, approved_at, rejected_by, rejected_at,
			       rejection_reason, notes, device_id, device_timestamp, server_timestamp,
			       uuid, created_at, updated_at
			FROM stock_take_sessions
			WHERE company_id = $1 AND godown_id = $2 AND id = $3
			FOR UPDATE
		`, companyID, godownID, id).Scan(
			&s.ID, &s.CompanyID, &s.GodownID, &s.StartedBy, &s.StartedAt, &s.SubmittedAt,
			&s.Status, &s.ApprovedBy, &s.ApprovedAt, &s.RejectedBy, &s.RejectedAt,
			&s.RejectionReason, &s.Notes, &s.DeviceID, &s.DeviceTimestamp, &s.ServerTimestamp,
			&s.UUID, &s.CreatedAt, &s.UpdatedAt,
		)
	} else {
		err = tx.QueryRow(ctx, `
			SELECT id, company_id, godown_id, started_by, started_at, submitted_at,
			       status, approved_by, approved_at, rejected_by, rejected_at,
			       rejection_reason, notes, device_id, device_timestamp, server_timestamp,
			       uuid, created_at, updated_at
			FROM stock_take_sessions
			WHERE company_id = $1 AND id = $2
			FOR UPDATE
		`, companyID, id).Scan(
			&s.ID, &s.CompanyID, &s.GodownID, &s.StartedBy, &s.StartedAt, &s.SubmittedAt,
			&s.Status, &s.ApprovedBy, &s.ApprovedAt, &s.RejectedBy, &s.RejectedAt,
			&s.RejectionReason, &s.Notes, &s.DeviceID, &s.DeviceTimestamp, &s.ServerTimestamp,
			&s.UUID, &s.CreatedAt, &s.UpdatedAt,
		)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock stock_take_session: %w", err)
	}
	return &s, nil
}

func (r *Repository) GetExpectedQty(ctx context.Context, tx pgx.Tx, companyID, godownID int64, itemID uuid.UUID) (float64, error) {
	var qty float64
	err := tx.QueryRow(ctx, `
		SELECT COALESCE(qty_on_hand, 0)
		FROM stock_balance
		WHERE company_id = $1 AND godown_id = $2 AND item_id = $3
	`, companyID, godownID, itemID).Scan(&qty)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return qty, err
}

func (r *Repository) UpsertLine(
	ctx context.Context,
	tx pgx.Tx,
	sessionID, itemID uuid.UUID,
	expectedQty, countedQty, varianceQty float64,
	reasonCode, photoURL, notes *string,
) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO stock_take_lines (
			id, session_id, item_id, expected_qty, counted_qty, variance_qty,
			reason_code, photo_url, notes
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (session_id, item_id) DO UPDATE SET
			expected_qty = EXCLUDED.expected_qty,
			counted_qty  = EXCLUDED.counted_qty,
			variance_qty = EXCLUDED.variance_qty,
			reason_code  = EXCLUDED.reason_code,
			photo_url    = COALESCE(EXCLUDED.photo_url, stock_take_lines.photo_url),
			notes        = COALESCE(EXCLUDED.notes, stock_take_lines.notes)
	`, uuid.New(), sessionID, itemID, expectedQty, countedQty, varianceQty, reasonCode, photoURL, notes)
	if err != nil {
		return fmt.Errorf("upsert stock_take_line: %w", err)
	}
	return nil
}

func (r *Repository) ListLines(ctx context.Context, q db.DBTX, sessionID uuid.UUID) ([]*StockTakeLine, error) {
	rows, err := q.Query(ctx, `
		SELECT stl.id, stl.session_id, stl.item_id, i.name, i.base_uom,
		       stl.expected_qty, stl.counted_qty, stl.variance_qty,
		       stl.reason_code, stl.photo_url, stl.notes, stl.adjustment_txn_id, stl.created_at
		FROM stock_take_lines stl
		JOIN items i ON i.id = stl.item_id
		WHERE stl.session_id = $1
		ORDER BY ABS(stl.variance_qty) DESC, i.name ASC
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list stock_take_lines: %w", err)
	}
	defer rows.Close()

	out := []*StockTakeLine{}
	for rows.Next() {
		var l StockTakeLine
		if err := rows.Scan(
			&l.ID, &l.SessionID, &l.ItemID, &l.ItemName, &l.BaseUOM,
			&l.ExpectedQty, &l.CountedQty, &l.VarianceQty,
			&l.ReasonCode, &l.PhotoURL, &l.Notes, &l.AdjustmentTxnID, &l.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan stock_take_line: %w", err)
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

func (r *Repository) MarkSubmitted(ctx context.Context, tx pgx.Tx, sessionID uuid.UUID, notes *string) error {
	_, err := tx.Exec(ctx, `
		UPDATE stock_take_sessions
		SET status = 'submitted',
		    submitted_at = now(),
		    notes = COALESCE($2, notes),
		    updated_at = now()
		WHERE id = $1
	`, sessionID, notes)
	return err
}

func (r *Repository) SetLineAdjustmentTxn(ctx context.Context, tx pgx.Tx, lineID, adjTxnID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		UPDATE stock_take_lines SET adjustment_txn_id = $2 WHERE id = $1
	`, lineID, adjTxnID)
	return err
}

func (r *Repository) MarkApproved(ctx context.Context, tx pgx.Tx, sessionID, approvedBy uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		UPDATE stock_take_sessions
		SET status = 'approved',
		    approved_by = $2,
		    approved_at = now(),
		    updated_at = now()
		WHERE id = $1
	`, sessionID, approvedBy)
	return err
}

func (r *Repository) MarkRejected(ctx context.Context, tx pgx.Tx, sessionID, rejectedBy uuid.UUID, reason string) error {
	_, err := tx.Exec(ctx, `
		UPDATE stock_take_sessions
		SET status = 'rejected',
		    rejected_by = $2,
		    rejected_at = now(),
		    rejection_reason = $3,
		    updated_at = now()
		WHERE id = $1
	`, sessionID, rejectedBy, reason)
	return err
}

func (r *Repository) ListSessions(ctx context.Context, q db.DBTX, companyID int64, f ListFilter) ([]*StockTakeSession, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	where := []string{"sts.company_id = $1"}
	args := []any{companyID}
	idx := 2

	if f.GodownID != nil {
		where = append(where, fmt.Sprintf("sts.godown_id = $%d", idx))
		args = append(args, *f.GodownID)
		idx++
	}
	if f.Status != "" {
		where = append(where, fmt.Sprintf("sts.status = $%d", idx))
		args = append(args, f.Status)
		idx++
	}
	if f.OwnOnly {
		where = append(where, fmt.Sprintf("sts.started_by = $%d", idx))
		args = append(args, f.ActorUserID)
		idx++
	}

	whereSQL := strings.Join(where, " AND ")
	var total int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM stock_take_sessions sts WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count stock_take_sessions: %w", err)
	}
	if total == 0 {
		return []*StockTakeSession{}, 0, nil
	}

	listSQL := fmt.Sprintf(`
		%s
		WHERE %s
		ORDER BY sts.started_at DESC
		LIMIT $%d OFFSET $%d
	`, sessionSelectSQL, whereSQL, idx, idx+1)
	args = append(args, f.Limit, f.Offset)

	rows, err := q.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list stock_take_sessions: %w", err)
	}
	defer rows.Close()

	out := make([]*StockTakeSession, 0, f.Limit)
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, s)
	}
	return out, total, rows.Err()
}

const sessionSelectSQL = `
	SELECT sts.id, sts.company_id, sts.godown_id, cl.name,
	       sts.started_by, COALESCE(NULLIF(u.full_name, ''), u.username),
	       sts.started_at, sts.submitted_at, sts.status,
	       sts.approved_by, sts.approved_at, sts.rejected_by, sts.rejected_at,
	       sts.rejection_reason, sts.notes, sts.device_id,
	       sts.device_timestamp, sts.server_timestamp, sts.uuid,
	       sts.created_at, sts.updated_at,
	       COALESCE((SELECT count(*) FROM stock_take_lines l WHERE l.session_id = sts.id), 0) AS total_items,
	       COALESCE((SELECT count(*) FROM stock_take_lines l WHERE l.session_id = sts.id AND l.variance_qty <> 0), 0) AS variance_items
	FROM stock_take_sessions sts
	JOIN company_locations cl ON cl.id = sts.godown_id
	JOIN company_users u ON u.user_id = sts.started_by
`

func scanSession(row interface{ Scan(...any) error }) (*StockTakeSession, error) {
	var s StockTakeSession
	err := row.Scan(
		&s.ID, &s.CompanyID, &s.GodownID, &s.GodownName,
		&s.StartedBy, &s.StartedByName,
		&s.StartedAt, &s.SubmittedAt, &s.Status,
		&s.ApprovedBy, &s.ApprovedAt, &s.RejectedBy, &s.RejectedAt,
		&s.RejectionReason, &s.Notes, &s.DeviceID,
		&s.DeviceTimestamp, &s.ServerTimestamp, &s.UUID,
		&s.CreatedAt, &s.UpdatedAt, &s.TotalItems, &s.VarianceItems,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan stock_take_session: %w", err)
	}
	return &s, nil
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
