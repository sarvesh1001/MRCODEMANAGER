package bom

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

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) ListBOMs(ctx context.Context, q db.DBTX, companyID int64, productItemID *uuid.UUID, activeOnly bool) ([]*BOMHeader, error) {
	where := []string{"bh.company_id = $1"}
	args := []any{companyID}
	idx := 2
	if activeOnly {
		where = append(where, "bh.is_active = true")
	}
	if productItemID != nil {
		where = append(where, fmt.Sprintf("bh.product_item_id = $%d", idx))
		args = append(args, *productItemID)
		idx++
	}

	rows, err := q.Query(ctx, `
		SELECT bh.id, bh.company_id, bh.product_item_id, i.name, i.base_uom, i.item_type,
		       bh.name, bh.output_qty, bh.is_default, bh.is_active, bh.notes,
		       bh.created_at, bh.updated_at
		FROM bom_headers bh
		JOIN items i ON i.id = bh.product_item_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY i.name ASC, bh.is_default DESC, bh.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list bom_headers: %w", err)
	}
	defer rows.Close()

	out := []*BOMHeader{}
	byID := map[uuid.UUID]*BOMHeader{}
	ids := []uuid.UUID{}
	for rows.Next() {
		var h BOMHeader
		if err := rows.Scan(
			&h.ID, &h.CompanyID, &h.ProductItemID, &h.ProductName, &h.ProductUOM, &h.ProductType,
			&h.Name, &h.OutputQty, &h.IsDefault, &h.IsActive, &h.Notes,
			&h.CreatedAt, &h.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan bom_header: %w", err)
		}
		h.Inputs = []BOMInput{}
		h.CoOutputs = []BOMCoOutput{}
		out = append(out, &h)
		byID[h.ID] = &h
		ids = append(ids, h.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return out, nil
	}

	inRows, err := q.Query(ctx, `
		SELECT bi.id, bi.bom_id, bi.item_id, i.name, i.base_uom, i.item_type, bi.quantity, bi.sort_order
		FROM bom_inputs bi
		JOIN items i ON i.id = bi.item_id
		WHERE bi.bom_id = ANY($1::uuid[])
		ORDER BY bi.sort_order ASC, i.name ASC
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("list bom_inputs: %w", err)
	}
	defer inRows.Close()
	for inRows.Next() {
		var in BOMInput
		if err := inRows.Scan(
			&in.ID, &in.BOMID, &in.ItemID, &in.ItemName, &in.ItemUOM, &in.ItemType,
			&in.Quantity, &in.SortOrder,
		); err != nil {
			return nil, err
		}
		if hdr, ok := byID[in.BOMID]; ok {
			hdr.Inputs = append(hdr.Inputs, in)
		}
	}
	if err := inRows.Err(); err != nil {
		return nil, err
	}

	coRows, err := q.Query(ctx, `
		SELECT bco.id, bco.bom_id, bco.item_id, i.name, i.base_uom, bco.quantity
		FROM bom_co_outputs bco
		JOIN items i ON i.id = bco.item_id
		WHERE bco.bom_id = ANY($1::uuid[])
		ORDER BY i.name ASC
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("list bom_co_outputs: %w", err)
	}
	defer coRows.Close()
	for coRows.Next() {
		var co BOMCoOutput
		if err := coRows.Scan(&co.ID, &co.BOMID, &co.ItemID, &co.ItemName, &co.ItemUOM, &co.Quantity); err != nil {
			return nil, err
		}
		if hdr, ok := byID[co.BOMID]; ok {
			hdr.CoOutputs = append(hdr.CoOutputs, co)
		}
	}
	return out, coRows.Err()
}

func (r *Repository) GetBOMByID(ctx context.Context, q db.DBTX, companyID int64, bomID uuid.UUID) (*BOMHeader, error) {
	list, err := r.ListBOMs(ctx, q, companyID, nil, false)
	if err != nil {
		return nil, err
	}
	for _, b := range list {
		if b.ID == bomID {
			return b, nil
		}
	}
	return nil, ErrBOMNotFound
}

func (r *Repository) CreateBOM(ctx context.Context, tx pgx.Tx, companyID int64, userID uuid.UUID, req CreateBOMRequest) (*BOMHeader, error) {
	if req.IsDefault {
		if _, err := tx.Exec(ctx, `
			UPDATE bom_headers SET is_default = false, updated_at = now()
			WHERE company_id = $1 AND product_item_id = $2 AND is_default = true
		`, companyID, req.ProductItemID); err != nil {
			return nil, err
		}
	}

	var bomID uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO bom_headers (company_id, product_item_id, name, output_qty, is_default, notes, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id
	`, companyID, req.ProductItemID, req.Name, req.OutputQty, req.IsDefault, req.Notes, userID).Scan(&bomID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrBOMDuplicate
		}
		return nil, fmt.Errorf("insert bom_header: %w", err)
	}

	if err := r.replaceBOMChildren(ctx, tx, bomID, req.Inputs, req.CoOutputs); err != nil {
		return nil, err
	}
	return r.GetBOMByID(ctx, tx, companyID, bomID)
}

// New signature — caller passes the "before" snapshot for default bookkeeping
func (r *Repository) UpdateBOM(
	ctx context.Context, tx pgx.Tx,
	companyID int64, bomID uuid.UUID,
	req UpdateBOMRequest, before *BOMHeader,
) (*BOMHeader, error) {
	productID := before.ProductItemID
	if req.ProductItemID != nil {
		productID = *req.ProductItemID
	}
	productChanged := productID != before.ProductItemID

	// Clear other defaults on the (possibly new) product first
	if req.IsDefault != nil && *req.IsDefault {
		if _, err := tx.Exec(ctx, `
			UPDATE bom_headers SET is_default = false, updated_at = now()
			WHERE company_id = $1 AND product_item_id = $2 AND id <> $3 AND is_default = true
		`, companyID, productID, bomID); err != nil {
			return nil, err
		}
	}

	tag, err := tx.Exec(ctx, `
		UPDATE bom_headers SET
			product_item_id = COALESCE($3, product_item_id),
			name            = COALESCE($4, name),
			output_qty      = COALESCE($5, output_qty),
			is_default      = COALESCE($6, is_default),
			is_active       = COALESCE($7, is_active),
			notes           = COALESCE($8, notes),
			updated_at      = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, bomID, req.ProductItemID, req.Name, req.OutputQty,
		req.IsDefault, req.IsActive, req.Notes)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrBOMDuplicate
		}
		return nil, fmt.Errorf("update bom_header: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrBOMNotFound
	}

	// If product moved and the caller didn't say anything about is_default,
	// leave the BOM non-default on the new product so it can't silently
	// hijack another product's default.
	if productChanged && req.IsDefault == nil {
		if _, err := tx.Exec(ctx, `
			UPDATE bom_headers SET is_default = false, updated_at = now()
			WHERE company_id = $1 AND id = $2
		`, companyID, bomID); err != nil {
			return nil, err
		}
	}

	if err := r.replaceBOMChildren(ctx, tx, bomID, req.Inputs, req.CoOutputs); err != nil {
		return nil, err
	}
	return r.GetBOMByID(ctx, tx, companyID, bomID)
}

// Each side is now independently replaceable.
//   nil slice       → leave the existing rows alone
//   non-nil slice   → DELETE then re-INSERT (empty slice clears it)
func (r *Repository) replaceBOMChildren(
	ctx context.Context, tx pgx.Tx, bomID uuid.UUID,
	inputs []BOMInputRequest, coOutputs []BOMCoOutputRequest,
) error {
	if inputs != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM bom_inputs WHERE bom_id = $1`, bomID); err != nil {
			return err
		}
		for i, in := range inputs {
			ord := (i + 1) * 10
			if in.SortOrder != nil {
				ord = *in.SortOrder
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO bom_inputs (bom_id, item_id, quantity, sort_order)
				VALUES ($1, $2, $3, $4)
			`, bomID, in.ItemID, in.Quantity, ord); err != nil {
				return fmt.Errorf("insert bom_input: %w", err)
			}
		}
	}

	if coOutputs != nil {
		if _, err := tx.Exec(ctx, `DELETE FROM bom_co_outputs WHERE bom_id = $1`, bomID); err != nil {
			return err
		}
		for _, co := range coOutputs {
			if _, err := tx.Exec(ctx, `
				INSERT INTO bom_co_outputs (bom_id, item_id, quantity)
				VALUES ($1, $2, $3)
			`, bomID, co.ItemID, co.Quantity); err != nil {
				return fmt.Errorf("insert bom_co_output: %w", err)
			}
		}
	}
	return nil
}



type stockSnapRow struct {
	ItemID   uuid.UUID
	Name     string
	ItemType string
	BaseUOM  string
	OnHand   float64
	OnHold   float64
}

func (r *Repository) LoadGodownItemAvailabilityMap(ctx context.Context, q db.DBTX, companyID, godownID int64) (map[uuid.UUID]stockSnapRow, error) {
	rows, err := q.Query(ctx, `
		SELECT i.id, i.name, i.item_type, i.base_uom,
		       COALESCE(sb.qty_on_hand, 0) AS on_hand,
		       COALESCE(res.on_hold, 0) AS on_hold
		FROM items i
		LEFT JOIN stock_balance sb
		  ON sb.company_id = i.company_id AND sb.godown_id = $2 AND sb.item_id = i.id
		LEFT JOIN (
			SELECT item_id, SUM(reserved_qty) AS on_hold
			FROM production_hold_allocations
			WHERE company_id = $1 AND godown_id = $2 AND status = 'active'
			GROUP BY item_id
		) res ON res.item_id = i.id
		WHERE i.company_id = $1 AND i.is_active = true
	`, companyID, godownID)
	if err != nil {
		return nil, fmt.Errorf("load godown item availability: %w", err)
	}
	defer rows.Close()

	out := map[uuid.UUID]stockSnapRow{}
	for rows.Next() {
		var s stockSnapRow
		if err := rows.Scan(&s.ItemID, &s.Name, &s.ItemType, &s.BaseUOM, &s.OnHand, &s.OnHold); err != nil {
			return nil, err
		}
		out[s.ItemID] = s
	}
	return out, rows.Err()
}

func (r *Repository) ListStockAvailability(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, search, itemType string) ([]*GodownStockAvailability, error) {
	where := []string{"i.company_id = $1", "i.is_active = true", "cl.company_id = $1", "cl.active = true"}
	args := []any{companyID}
	idx := 2
	if godownID != nil && *godownID > 0 {
		where = append(where, fmt.Sprintf("cl.id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if itemType != "" {
		where = append(where, fmt.Sprintf("i.item_type = $%d", idx))
		args = append(args, itemType)
		idx++
	}
	if search != "" {
		where = append(where, fmt.Sprintf("(i.name ILIKE $%d OR i.qr_token ILIKE $%d OR COALESCE(i.sku,'') ILIKE $%d)", idx, idx, idx))
		args = append(args, "%"+search+"%")
		idx++
	}
	// Only return rows with stock or active hold unless searched
	if search == "" {
		where = append(where, "(COALESCE(sb.qty_on_hand, 0) > 0 OR COALESCE(res.on_hold, 0) > 0)")
	}

	rows, err := q.Query(ctx, `
		SELECT cl.id, cl.name, i.id, i.name, i.item_type, i.base_uom, i.qr_token,
		       COALESCE(sb.qty_on_hand, 0) AS qty_on_hand,
		       COALESCE(res.on_hold, 0) AS qty_on_hold,
		       GREATEST(0, COALESCE(sb.qty_on_hand, 0) - COALESCE(res.on_hold, 0)) AS qty_available
		FROM items i
		CROSS JOIN company_locations cl
		LEFT JOIN stock_balance sb
		  ON sb.company_id = i.company_id AND sb.godown_id = cl.id AND sb.item_id = i.id
		LEFT JOIN (
			SELECT godown_id, item_id, SUM(reserved_qty) AS on_hold
			FROM production_hold_allocations
			WHERE company_id = $1 AND status = 'active'
			GROUP BY godown_id, item_id
		) res ON res.godown_id = cl.id AND res.item_id = i.id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY cl.name ASC, i.name ASC
		LIMIT 300
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list stock availability: %w", err)
	}
	defer rows.Close()

	out := []*GodownStockAvailability{}
	for rows.Next() {
		var a GodownStockAvailability
		if err := rows.Scan(
			&a.GodownID, &a.GodownName, &a.ItemID, &a.ItemName, &a.ItemType,
			&a.BaseUOM, &a.QRToken, &a.QtyOnHand, &a.QtyOnHold, &a.QtyAvailable,
		); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

func (r *Repository) ListHolds(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, status string) ([]*ProductionHold, error) {
	where := []string{"ph.company_id = $1"}
	args := []any{companyID}
	idx := 2
	if godownID != nil && *godownID > 0 {
		where = append(where, fmt.Sprintf("ph.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if status != "" && status != "all" {
		where = append(where, fmt.Sprintf("ph.status = $%d", idx))
		args = append(args, status)
		idx++
	}

	rows, err := q.Query(ctx, `
		SELECT ph.id, ph.company_id, ph.godown_id, cl.name,
		       ph.product_item_id, i.name, i.base_uom,
		       ph.bom_id, bh.name, ph.hold_qty, ph.status, ph.reference_no, ph.notes,
		       ph.created_by, COALESCE(NULLIF(cu.full_name,''), cu.username, ''),
		       ph.released_by, CASE WHEN ph.released_by IS NOT NULL THEN COALESCE(NULLIF(ru.full_name,''), ru.username, '') ELSE NULL END,
		       ph.released_at, ph.consumed_run_id, ph.created_at
		FROM production_holds ph
		JOIN company_locations cl ON cl.id = ph.godown_id
		JOIN items i ON i.id = ph.product_item_id
		JOIN bom_headers bh ON bh.id = ph.bom_id
		LEFT JOIN company_users cu ON cu.user_id = ph.created_by
		LEFT JOIN company_users ru ON ru.user_id = ph.released_by
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY ph.created_at DESC
		LIMIT 100
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list production_holds: %w", err)
	}
	defer rows.Close()

	out := []*ProductionHold{}
	byID := map[uuid.UUID]*ProductionHold{}
	ids := []uuid.UUID{}
	for rows.Next() {
		var h ProductionHold
		if err := rows.Scan(
			&h.ID, &h.CompanyID, &h.GodownID, &h.GodownName,
			&h.ProductItemID, &h.ProductName, &h.ProductUOM,
			&h.BOMID, &h.BOMName, &h.HoldQty, &h.Status, &h.ReferenceNo, &h.Notes,
			&h.CreatedBy, &h.CreatedByName, &h.ReleasedBy, &h.ReleasedByName,
			&h.ReleasedAt, &h.ConsumedRunID, &h.CreatedAt,
		); err != nil {
			return nil, err
		}
		h.Allocations = []HoldAllocation{}
		out = append(out, &h)
		byID[h.ID] = &h
		ids = append(ids, h.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return out, nil
	}

	aRows, err := q.Query(ctx, `
		SELECT pha.hold_id, pha.item_id, i.name, i.base_uom, pha.reserved_qty, pha.status
		FROM production_hold_allocations pha
		JOIN items i ON i.id = pha.item_id
		WHERE pha.hold_id = ANY($1::uuid[])
		ORDER BY i.name ASC
	`, ids)
	if err != nil {
		return nil, err
	}
	defer aRows.Close()
	for aRows.Next() {
		var holdID uuid.UUID
		var al HoldAllocation
		if err := aRows.Scan(&holdID, &al.ItemID, &al.ItemName, &al.ItemUOM, &al.ReservedQty, &al.Status); err != nil {
			return nil, err
		}
		if h, ok := byID[holdID]; ok {
			h.Allocations = append(h.Allocations, al)
		}
	}
	return out, aRows.Err()
}

func (r *Repository) GetHoldByID(ctx context.Context, q db.DBTX, companyID int64, holdID uuid.UUID) (*ProductionHold, error) {	all, err := r.ListHolds(ctx, q, companyID, nil, "all")
	if err != nil {
		return nil, err
	}
	for _, h := range all {
		if h.ID == holdID {
			return h, nil
		}
	}
	return nil, ErrHoldNotFound
}