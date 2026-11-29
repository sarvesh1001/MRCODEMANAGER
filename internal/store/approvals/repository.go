package approvals

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) GetSettings(ctx context.Context, q db.DBTX, companyID int64) (*CompanySettings, error) {
	var cs CompanySettings
	err := q.QueryRow(ctx, `
		SELECT company_id, timezone, currency, locale, fy_start_month,
		       approval_threshold_amount, approval_threshold_qty, updated_at
		FROM company_settings
		WHERE company_id = $1
	`, companyID).Scan(
		&cs.CompanyID, &cs.Timezone, &cs.Currency, &cs.Locale, &cs.FYStartMonth,
		&cs.ApprovalThresholdAmount, &cs.ApprovalThresholdQty, &cs.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return &CompanySettings{
			CompanyID:    companyID,
			Timezone:     "Asia/Kolkata",
			Currency:     "INR",
			Locale:       "en",
			FYStartMonth: 4,
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get company_settings: %w", err)
	}
	return &cs, nil
}

func (r *Repository) UpdateSettings(ctx context.Context, tx pgx.Tx, companyID int64, req UpdateSettingsRequest) (*CompanySettings, error) {
	if _, err := tx.Exec(ctx, `
		INSERT INTO company_settings (company_id) VALUES ($1)
		ON CONFLICT (company_id) DO NOTHING
	`, companyID); err != nil {
		return nil, fmt.Errorf("ensure company_settings: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE company_settings SET
			timezone                  = COALESCE($2, timezone),
			fy_start_month            = COALESCE($3, fy_start_month),
			approval_threshold_amount = CASE WHEN $4 THEN NULL ELSE COALESCE($5, approval_threshold_amount) END,
			approval_threshold_qty    = CASE WHEN $6 THEN NULL ELSE COALESCE($7, approval_threshold_qty) END,
			updated_at                = now()
		WHERE company_id = $1
	`,
		companyID, req.Timezone, req.FYStartMonth,
		req.ClearThresholdAmount, req.ApprovalThresholdAmount,
		req.ClearThresholdQty, req.ApprovalThresholdQty,
	); err != nil {
		return nil, fmt.Errorf("update company_settings: %w", err)
	}
	return r.GetSettings(ctx, tx, companyID)
}

func (r *Repository) CreateInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	reqType, refType string,
	refID, requestedBy uuid.UUID,
	notes *string,
) (*ApprovalRequest, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO approval_requests (
			company_id, request_type, reference_type, reference_id, requested_by, notes
		) VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id
	`, companyID, reqType, refType, refID, requestedBy, notes).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("insert approval_request: %w", err)
	}
	return r.GetByID(ctx, tx, companyID, id)
}

func (r *Repository) GetByIDForUpdate(ctx context.Context, tx pgx.Tx, companyID int64, id uuid.UUID) (*ApprovalRequest, error) {
	var ar ApprovalRequest
	err := tx.QueryRow(ctx, `
		SELECT id, company_id, request_type, reference_type, reference_id,
		       requested_by, requested_at, status, reviewed_by, reviewed_at,
		       rejection_reason, notes, updated_at
		FROM approval_requests
		WHERE company_id = $1 AND id = $2
		FOR UPDATE
	`, companyID, id).Scan(
		&ar.ID, &ar.CompanyID, &ar.RequestType, &ar.ReferenceType, &ar.ReferenceID,
		&ar.RequestedBy, &ar.RequestedAt, &ar.Status, &ar.ReviewedBy, &ar.ReviewedAt,
		&ar.RejectionReason, &ar.Notes, &ar.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrApprovalNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock approval_request: %w", err)
	}
	return &ar, nil
}

func (r *Repository) GetByID(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID) (*ApprovalRequest, error) {
	row := q.QueryRow(ctx, baseSelectSQL+` WHERE ar.company_id = $1 AND ar.id = $2`, companyID, id)
	return scanApproval(row)
}

func (r *Repository) MarkStatusInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	id uuid.UUID,
	status string,
	reviewedBy uuid.UUID,
	rejectionReason, notes *string,
) (*ApprovalRequest, error) {
	_, err := tx.Exec(ctx, `
		UPDATE approval_requests
		SET status           = $3,
		    reviewed_by      = $4,
		    reviewed_at      = now(),
		    rejection_reason = COALESCE($5, rejection_reason),
		    notes            = COALESCE($6, notes),
		    updated_at       = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, id, status, reviewedBy, rejectionReason, notes)
	if err != nil {
		return nil, fmt.Errorf("update approval_request: %w", err)
	}
	return r.GetByID(ctx, tx, companyID, id)
}

func (r *Repository) List(ctx context.Context, q db.DBTX, companyID int64, f ListFilter) ([]*ApprovalRequest, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	where := []string{"ar.company_id = $1"}
	args := []any{companyID}
	idx := 2

	if f.Status != "" {
		where = append(where, fmt.Sprintf("ar.status = $%d", idx))
		args = append(args, f.Status)
		idx++
	}
	if f.RequestType != "" {
		where = append(where, fmt.Sprintf("ar.request_type = $%d", idx))
		args = append(args, f.RequestType)
		idx++
	}
	if f.OwnOnly {
		where = append(where, fmt.Sprintf("ar.requested_by = $%d", idx))
		args = append(args, f.ActorUserID)
		idx++
	} else if len(f.AllowedTypes) > 0 {
		where = append(where, fmt.Sprintf("(ar.requested_by = $%d OR ar.request_type = ANY($%d::text[]))", idx, idx+1))
		args = append(args, f.ActorUserID, f.AllowedTypes)
		idx += 2
	}

	whereSQL := strings.Join(where, " AND ")
	var total int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM approval_requests ar WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count approval_requests: %w", err)
	}
	if total == 0 {
		return []*ApprovalRequest{}, 0, nil
	}

	listSQL := fmt.Sprintf(`
		%s
		WHERE %s
		ORDER BY CASE WHEN ar.status = 'pending' THEN 0 ELSE 1 END, ar.requested_at DESC
		LIMIT $%d OFFSET $%d
	`, baseSelectSQL, whereSQL, idx, idx+1)
	args = append(args, f.Limit, f.Offset)

	rows, err := q.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list approval_requests: %w", err)
	}
	defer rows.Close()

	out := make([]*ApprovalRequest, 0, f.Limit)
	for rows.Next() {
		ar, err := scanApproval(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, ar)
	}
	return out, total, rows.Err()
}

const baseSelectSQL = `
	SELECT ar.id, ar.company_id, ar.request_type, ar.reference_type, ar.reference_id,
	       ar.requested_by, COALESCE(NULLIF(req_u.full_name, ''), req_u.username), ar.requested_at,
	       ar.status, ar.reviewed_by,
	       CASE WHEN rev_u.user_id IS NOT NULL THEN COALESCE(NULLIF(rev_u.full_name, ''), rev_u.username) END,
	       ar.reviewed_at, ar.rejection_reason, ar.notes, ar.updated_at,
	       COALESCE(st.godown_id, sts.godown_id) AS godown_id,
	       COALESCE(cl_st.name, cl_sts.name) AS godown_name,
	       i.name AS item_name,
	       st.quantity,
	       st.value
	FROM approval_requests ar
	JOIN company_users req_u ON req_u.user_id = ar.requested_by
	LEFT JOIN company_users rev_u ON rev_u.user_id = ar.reviewed_by
	LEFT JOIN stock_transactions st
	  ON ar.reference_type = 'stock_transaction' AND st.id = ar.reference_id AND st.company_id = ar.company_id
	LEFT JOIN items i ON i.id = st.item_id
	LEFT JOIN company_locations cl_st ON cl_st.id = st.godown_id
	LEFT JOIN stock_take_sessions sts
	  ON ar.reference_type = 'stock_take_session' AND sts.id = ar.reference_id AND sts.company_id = ar.company_id
	LEFT JOIN company_locations cl_sts ON cl_sts.id = sts.godown_id
`

func scanApproval(row interface{ Scan(...any) error }) (*ApprovalRequest, error) {
	var ar ApprovalRequest
	err := row.Scan(
		&ar.ID, &ar.CompanyID, &ar.RequestType, &ar.ReferenceType, &ar.ReferenceID,
		&ar.RequestedBy, &ar.RequestedByName, &ar.RequestedAt,
		&ar.Status, &ar.ReviewedBy, &ar.ReviewedByName,
		&ar.ReviewedAt, &ar.RejectionReason, &ar.Notes, &ar.UpdatedAt,
		&ar.GodownID, &ar.GodownName, &ar.ItemName, &ar.Quantity, &ar.Value,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrApprovalNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan approval_request: %w", err)
	}
	return &ar, nil
}
func (r *Repository) GetItemApprovalThresholdQty(ctx context.Context, q db.DBTX, companyID int64, itemID uuid.UUID) (*float64, error) {
	var qty *float64
	err := q.QueryRow(ctx, `
		SELECT approval_threshold_qty
		FROM items
		WHERE company_id = $1 AND id = $2
	`, companyID, itemID).Scan(&qty)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get item approval_threshold_qty: %w", err)
	}
	return qty, nil
}