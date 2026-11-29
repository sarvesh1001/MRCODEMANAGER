package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type ItemRepository struct{}

func NewItemRepository() *ItemRepository { return &ItemRepository{} }

const itemSelectCols = `
	i.id, i.company_id, i.qr_token, i.sku, i.name, i.short_name,
	i.category_id, c.name,
	i.item_class, i.default_issue_mode, i.item_type,
	i.base_uom, i.issue_uom, i.conversion_factor,
	i.grams_per_issue_unit, i.pieces_per_issue_unit,
	i.reorder_point, i.min_level, i.max_level, i.safety_stock, i.lead_time_days,
	i.approval_threshold_qty,
	i.preferred_vendor_id, v.name, i.last_purchase_rate, i.moving_avg_rate,
	i.shelf_life_days, i.default_qty, i.photo_url, i.notes,
	i.is_active, i.created_at, i.updated_at
`

const itemFromJoin = `
	FROM items i
	LEFT JOIN categories c ON c.id = i.category_id
	LEFT JOIN vendors v ON v.id = i.preferred_vendor_id
`

func (r *ItemRepository) LockCompany(ctx context.Context, tx pgx.Tx, companyID int64) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, 1)`, companyID); err != nil {
		return fmt.Errorf("lock company: %w", err)
	}
	return nil
}

func (r *ItemRepository) CountActiveItems(ctx context.Context, q db.DBTX, companyID int64) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `
		SELECT count(*) FROM items WHERE company_id = $1 AND is_active = true
	`, companyID).Scan(&n)
	return n, err
}

func (r *ItemRepository) Create(ctx context.Context, q db.DBTX, companyID int64, req CreateItemRequest) (*Item, error) {
	conv := 1.0
	if req.ConversionFactor != nil {
		conv = *req.ConversionFactor
	}
	reorder := 0.0
	if req.ReorderPoint != nil {
		reorder = *req.ReorderPoint
	}
	defQty := 1.0
	if req.DefaultQty != nil {
		defQty = *req.DefaultQty
	}

	var id uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO items (
			company_id, qr_token, sku, name, short_name, category_id,
			item_class, default_issue_mode, item_type,
			base_uom, issue_uom, conversion_factor,
			grams_per_issue_unit, pieces_per_issue_unit,
			reorder_point, min_level, max_level, safety_stock, lead_time_days,
			approval_threshold_qty,
			preferred_vendor_id, last_purchase_rate,
			shelf_life_days, default_qty, photo_url, notes
		) VALUES (
			$1,$2,$3,$4,$5,$6,
			$7,$8,$9,
			$10,$11,$12,
			$13,$14,
			$15,$16,$17,$18,$19,
			$20,
			$21,$22,
			$23,$24,$25,$26
		)
		RETURNING id
	`,
		companyID, req.QRToken, req.SKU, req.Name, req.ShortName, req.CategoryID,
		req.ItemClass, req.DefaultIssueMode, req.ItemType,
		req.BaseUOM, req.IssueUOM, conv,
		req.GramsPerIssueUnit, req.PiecesPerIssueUnit,
		reorder, req.MinLevel, req.MaxLevel, req.SafetyStock, req.LeadTimeDays,
		req.ApprovalThresholdQty,
		req.PreferredVendorID, req.LastPurchaseRate,
		req.ShelfLifeDays, defQty, req.PhotoURL, req.Notes,
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "qr_token") {
				return nil, ErrItemDuplicateQR
			}
			return nil, ErrItemDuplicateName
		}
		return nil, fmt.Errorf("insert item: %w", err)
	}
	return r.GetByID(ctx, q, companyID, id)
}

func (r *ItemRepository) GetByID(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID) (*Item, error) {
	row := q.QueryRow(ctx, `SELECT `+itemSelectCols+itemFromJoin+` WHERE i.company_id = $1 AND i.id = $2`, companyID, id)
	return scanItem(row)
}

func (r *ItemRepository) GetByQR(ctx context.Context, q db.DBTX, companyID int64, qrToken string) (*Item, error) {
	row := q.QueryRow(ctx, `
		SELECT `+itemSelectCols+itemFromJoin+`
		WHERE i.company_id = $1 AND i.qr_token = $2 AND i.is_active = true
	`, companyID, qrToken)
	return scanItem(row)
}

func (r *ItemRepository) List(ctx context.Context, q db.DBTX, companyID int64, f ListItemsFilter) ([]*Item, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	where := []string{"i.company_id = $1"}
	args := []any{companyID}
	idx := 2

	if f.ActiveOnly {
		where = append(where, "i.is_active = true")
	}
	if f.CategoryID != nil {
		where = append(where, fmt.Sprintf("i.category_id = $%d", idx))
		args = append(args, *f.CategoryID)
		idx++
	}
	if f.ItemClass != "" {
		where = append(where, fmt.Sprintf("i.item_class = $%d", idx))
		args = append(args, f.ItemClass)
		idx++
	}
	if f.ItemType != "" {
		where = append(where, fmt.Sprintf("i.item_type = $%d", idx))
		args = append(args, f.ItemType)
		idx++
	}
	if f.Search != "" {
		where = append(where, fmt.Sprintf(
			"(i.name ILIKE $%d OR COALESCE(i.short_name,'') ILIKE $%d OR COALESCE(i.sku,'') ILIKE $%d OR i.qr_token ILIKE $%d)",
			idx, idx, idx, idx,
		))
		args = append(args, "%"+f.Search+"%")
		idx++
	}

	whereSQL := strings.Join(where, " AND ")

	var total int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM items i WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count items: %w", err)
	}
	if total == 0 {
		return []*Item{}, 0, nil
	}

	listSQL := fmt.Sprintf(`
		SELECT `+itemSelectCols+itemFromJoin+`
		WHERE %s
		ORDER BY i.name ASC
		LIMIT $%d OFFSET $%d
	`, whereSQL, idx, idx+1)
	args = append(args, f.Limit, f.Offset)

	rows, err := q.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list items: %w", err)
	}
	defer rows.Close()

	out := make([]*Item, 0, f.Limit)
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, it)
	}
	return out, total, rows.Err()
}

func (r *ItemRepository) Update(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID, req UpdateItemRequest) (*Item, error) {
	tag, err := q.Exec(ctx, `
		UPDATE items SET
			sku                    = COALESCE($3, sku),
			name                   = COALESCE($4, name),
			short_name             = COALESCE($5, short_name),
			category_id            = COALESCE($6, category_id),
			item_class             = COALESCE($7, item_class),
			default_issue_mode     = COALESCE($8, default_issue_mode),
			item_type              = COALESCE($9, item_type),
			base_uom               = COALESCE($10, base_uom),
			issue_uom              = COALESCE($11, issue_uom),
			conversion_factor      = COALESCE($12, conversion_factor),
			grams_per_issue_unit   = COALESCE($13, grams_per_issue_unit),
			pieces_per_issue_unit  = COALESCE($14, pieces_per_issue_unit),
			reorder_point          = COALESCE($15, reorder_point),
			min_level              = COALESCE($16, min_level),
			max_level              = COALESCE($17, max_level),
			safety_stock           = COALESCE($18, safety_stock),
			lead_time_days         = COALESCE($19, lead_time_days),
			preferred_vendor_id    = COALESCE($20, preferred_vendor_id),
			last_purchase_rate     = COALESCE($21, last_purchase_rate),
			shelf_life_days        = COALESCE($22, shelf_life_days),
			default_qty            = COALESCE($23, default_qty),
			photo_url              = COALESCE($24, photo_url),
			notes                  = COALESCE($25, notes),
			is_active              = COALESCE($26, is_active),
			approval_threshold_qty = CASE WHEN $27 THEN NULL ELSE COALESCE($28, approval_threshold_qty) END,
			updated_at             = now()
		WHERE company_id = $1 AND id = $2
	`,
		companyID, id,
		req.SKU, req.Name, req.ShortName, req.CategoryID,
		req.ItemClass, req.DefaultIssueMode, req.ItemType,
		req.BaseUOM, req.IssueUOM, req.ConversionFactor,
		req.GramsPerIssueUnit, req.PiecesPerIssueUnit,
		req.ReorderPoint, req.MinLevel, req.MaxLevel, req.SafetyStock, req.LeadTimeDays,
		req.PreferredVendorID, req.LastPurchaseRate,
		req.ShelfLifeDays, req.DefaultQty, req.PhotoURL, req.Notes, req.IsActive,
		req.ClearApprovalThresholdQty, req.ApprovalThresholdQty,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrItemDuplicateName
		}
		return nil, fmt.Errorf("update item: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrItemNotFound
	}
	return r.GetByID(ctx, q, companyID, id)
}

func (r *ItemRepository) UpsertItemVendor(ctx context.Context, tx pgx.Tx, companyID int64, itemID, vendorID uuid.UUID, req UpsertItemVendorRequest) error {
	if req.IsPreferred {
		if _, err := tx.Exec(ctx, `
			UPDATE item_vendors SET is_preferred = false WHERE item_id = $1
		`, itemID); err != nil {
			return fmt.Errorf("clear preferred vendor: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE items SET preferred_vendor_id = $3, updated_at = now()
			WHERE company_id = $1 AND id = $2
		`, companyID, itemID, vendorID); err != nil {
			return fmt.Errorf("sync preferred_vendor_id: %w", err)
		}
	} else {
		if _, err := tx.Exec(ctx, `
			UPDATE items SET preferred_vendor_id = NULL, updated_at = now()
			WHERE company_id = $1 AND id = $2 AND preferred_vendor_id = $3
		`, companyID, itemID, vendorID); err != nil {
			return fmt.Errorf("unsync preferred_vendor_id: %w", err)
		}
	}

	_, err := tx.Exec(ctx, `
		INSERT INTO item_vendors (item_id, vendor_id, last_rate, lead_time_days, is_preferred)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (item_id, vendor_id) DO UPDATE SET
			last_rate      = COALESCE(EXCLUDED.last_rate, item_vendors.last_rate),
			lead_time_days = COALESCE(EXCLUDED.lead_time_days, item_vendors.lead_time_days),
			is_preferred   = EXCLUDED.is_preferred
	`, itemID, vendorID, req.LastRate, req.LeadTimeDays, req.IsPreferred)
	if err != nil {
		return fmt.Errorf("upsert item_vendor: %w", err)
	}
	return nil
}

func (r *ItemRepository) DeleteItemVendor(ctx context.Context, tx pgx.Tx, companyID int64, itemID, vendorID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		DELETE FROM item_vendors WHERE item_id = $1 AND vendor_id = $2
	`, itemID, vendorID); err != nil {
		return fmt.Errorf("delete item_vendor: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE items SET preferred_vendor_id = NULL, updated_at = now()
		WHERE company_id = $1 AND id = $2 AND preferred_vendor_id = $3
	`, companyID, itemID, vendorID); err != nil {
		return fmt.Errorf("clear preferred_vendor_id: %w", err)
	}
	return nil
}

func (r *ItemRepository) ListItemVendors(ctx context.Context, q db.DBTX, itemID uuid.UUID) ([]*ItemVendor, error) {
	rows, err := q.Query(ctx, `
		SELECT iv.item_id, i.name, i.base_uom, iv.vendor_id, v.name, iv.last_rate, iv.last_purchase_at,
		       iv.lead_time_days, iv.is_preferred
		FROM item_vendors iv
		JOIN items i ON i.id = iv.item_id
		JOIN vendors v ON v.id = iv.vendor_id
		WHERE iv.item_id = $1 AND v.is_active = true
		ORDER BY iv.is_preferred DESC, v.name ASC
	`, itemID)
	if err != nil {
		return nil, fmt.Errorf("list item vendors: %w", err)
	}
	defer rows.Close()

	out := []*ItemVendor{}
	for rows.Next() {
		var iv ItemVendor
		if err := rows.Scan(
			&iv.ItemID, &iv.ItemName, &iv.BaseUOM, &iv.VendorID, &iv.VendorName, &iv.LastRate,
			&iv.LastPurchaseAt, &iv.LeadTimeDays, &iv.IsPreferred,
		); err != nil {
			return nil, fmt.Errorf("scan item vendor: %w", err)
		}
		out = append(out, &iv)
	}
	return out, rows.Err()
}

func scanItem(row interface{ Scan(...any) error }) (*Item, error) {
	var it Item
	err := row.Scan(
		&it.ID, &it.CompanyID, &it.QRToken, &it.SKU, &it.Name, &it.ShortName,
		&it.CategoryID, &it.CategoryName,
		&it.ItemClass, &it.DefaultIssueMode, &it.ItemType,
		&it.BaseUOM, &it.IssueUOM, &it.ConversionFactor,
		&it.GramsPerIssueUnit, &it.PiecesPerIssueUnit,
		&it.ReorderPoint, &it.MinLevel, &it.MaxLevel, &it.SafetyStock, &it.LeadTimeDays,
		&it.ApprovalThresholdQty,
		&it.PreferredVendorID, &it.PreferredVendorName, &it.LastPurchaseRate, &it.MovingAvgRate,
		&it.ShelfLifeDays, &it.DefaultQty, &it.PhotoURL, &it.Notes,
		&it.IsActive, &it.CreatedAt, &it.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrItemNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan item: %w", err)
	}
	return &it, nil
}