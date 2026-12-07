package ledger

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type ItemMeta struct {
	ID               uuid.UUID
	Name             string
	BaseUOM          string
	IssueUOM         string
	ConversionFactor float64
	ReorderPoint     float64
	MovingAvgRate    *float64
	LastPurchaseRate *float64
}

type BalanceSnapshot struct {
	QtyOnHand   float64
	ValueOnHand float64
}

type RecipientInfo struct {
	Name         string
	UserID       *uuid.UUID
	CostCenterID *uuid.UUID
}

type ConsumptionDelta struct {
	CompanyID           int64
	Day                 time.Time
	MonthStart          time.Time
	ItemID              uuid.UUID
	GodownID            int64
	CostCenterID        *uuid.UUID
	QtyIssued           float64
	QtyReturned         float64
	QtyAdjusted         float64
	ValueIssued         float64
	ValueReturned       float64
	ValueAdjusted       float64
	UnpricedQtyIssued   float64
	UnpricedQtyReturned float64
	UnpricedQtyAdjusted float64
}

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) GetActiveItem(ctx context.Context, q db.DBTX, companyID int64, itemID uuid.UUID) (*ItemMeta, error) {
	var m ItemMeta
	err := q.QueryRow(ctx, `
		SELECT id, name, base_uom, issue_uom, conversion_factor, reorder_point,
		       moving_avg_rate, last_purchase_rate
		FROM items
		WHERE company_id = $1 AND id = $2 AND is_active = true
	`, companyID, itemID).Scan(
		&m.ID, &m.Name, &m.BaseUOM, &m.IssueUOM, &m.ConversionFactor,
		&m.ReorderPoint, &m.MovingAvgRate, &m.LastPurchaseRate,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrItemNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get active item: %w", err)
	}
	return &m, nil
}

func (r *Repository) ValidateActiveGodown(ctx context.Context, q db.DBTX, companyID, godownID int64) (string, error) {
	var name string
	err := q.QueryRow(ctx, `
		SELECT name FROM company_locations
		WHERE company_id = $1 AND id = $2 AND active = true
	`, companyID, godownID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrGodownNotFound
	}
	return name, err
}

func (r *Repository) ValidateActiveCostCenter(ctx context.Context, q db.DBTX, companyID int64, ccID uuid.UUID) error {
	var ok bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM cost_centers
			WHERE company_id = $1 AND id = $2 AND is_active = true
		)
	`, companyID, ccID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrRecipientNotFound
	}
	return nil
}

func (r *Repository) ResolveRecipient(ctx context.Context, q db.DBTX, companyID int64, rType string, rID uuid.UUID) (*RecipientInfo, error) {
	switch rType {
	case "person":
		var info RecipientInfo
		err := q.QueryRow(ctx, `
			SELECT COALESCE(NULLIF(u.full_name, ''), u.username)
			FROM company_employees ce
			JOIN company_users u ON u.user_id = ce.user_id
			WHERE ce.company_id = $1 AND ce.user_id = $2
			  AND ce.is_active = true AND u.is_active = true
		`, companyID, rID).Scan(&info.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRecipientNotFound
		}
		uid := rID
		info.UserID = &uid
		return &info, err
	case "line", "machine", "department", "shift", "office", "maintenance":
		var info RecipientInfo
		err := q.QueryRow(ctx, `
			SELECT name FROM cost_centers
			WHERE company_id = $1 AND id = $2 AND is_active = true
		`, companyID, rID).Scan(&info.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRecipientNotFound
		}
		cc := rID
		info.CostCenterID = &cc
		return &info, err
	case "vendor":
		var info RecipientInfo
		err := q.QueryRow(ctx, `
			SELECT name FROM vendors
			WHERE company_id = $1 AND id = $2 AND is_active = true
		`, companyID, rID).Scan(&info.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRecipientNotFound
		}
		return &info, err
	case "supervisor":
		var info RecipientInfo
		err := q.QueryRow(ctx, `
			SELECT COALESCE(NULLIF(u.full_name, ''), u.username)
			FROM company_employees ce
			JOIN company_users u ON u.user_id = ce.user_id
			WHERE ce.company_id = $1 AND ce.user_id = $2 AND ce.is_active = true
		`, companyID, rID).Scan(&info.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrRecipientNotFound
		}
		uid := rID
		info.UserID = &uid
		return &info, err
	}
	return &RecipientInfo{}, nil
}

func (r *Repository) GetPersonIDByUserID(_ context.Context, _ db.DBTX, _ int64, userID uuid.UUID) (*uuid.UUID, error) {
	uid := userID
	return &uid, nil
}

func (r *Repository) EnsureAndLockBalance(ctx context.Context, tx pgx.Tx, companyID, godownID int64, itemID uuid.UUID) (BalanceSnapshot, error) {
	if _, err := tx.Exec(ctx, `
		INSERT INTO stock_balance (company_id, godown_id, item_id, qty_on_hand, value_on_hand)
		VALUES ($1, $2, $3, 0, 0)
		ON CONFLICT (company_id, godown_id, item_id) DO NOTHING
	`, companyID, godownID, itemID); err != nil {
		return BalanceSnapshot{}, fmt.Errorf("ensure stock_balance: %w", err)
	}
	var snap BalanceSnapshot
	if err := tx.QueryRow(ctx, `
		SELECT qty_on_hand, value_on_hand
		FROM stock_balance
		WHERE company_id = $1 AND godown_id = $2 AND item_id = $3
		FOR UPDATE
	`, companyID, godownID, itemID).Scan(&snap.QtyOnHand, &snap.ValueOnHand); err != nil {
		return BalanceSnapshot{}, fmt.Errorf("lock stock_balance: %w", err)
	}
	return snap, nil
}

func (r *Repository) UpdateBalance(ctx context.Context, tx pgx.Tx, companyID, godownID int64, itemID uuid.UUID, newQty, newVal float64, lastTxnID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		UPDATE stock_balance
		SET qty_on_hand = $4, value_on_hand = $5, last_txn_id = $6, updated_at = now()
		WHERE company_id = $1 AND godown_id = $2 AND item_id = $3
	`, companyID, godownID, itemID, newQty, newVal, lastTxnID)
	if err != nil {
		return fmt.Errorf("update stock_balance: %w", err)
	}
	return nil
}

func (r *Repository) UpdateItemRates(ctx context.Context, tx pgx.Tx, companyID int64, itemID uuid.UUID, lastRate, movingAvg *float64) error {
	_, err := tx.Exec(ctx, `
		UPDATE items
		SET last_purchase_rate = COALESCE($3, last_purchase_rate),
		    moving_avg_rate    = COALESCE($4, moving_avg_rate),
		    updated_at         = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, itemID, lastRate, movingAvg)
	return err
}

func (r *Repository) SumCompanyItemQty(ctx context.Context, q db.DBTX, companyID int64, itemID uuid.UUID) (float64, error) {
	var total float64
	err := q.QueryRow(ctx, `
		SELECT COALESCE(SUM(qty_on_hand), 0)
		FROM stock_balance
		WHERE company_id = $1 AND item_id = $2
	`, companyID, itemID).Scan(&total)
	return total, err
}

func (r *Repository) InsertTxn(ctx context.Context, tx pgx.Tx, t StockTransaction) (*StockTransaction, error) {
	_, err := tx.Exec(ctx, `
		INSERT INTO stock_transactions (
			id, company_id, godown_id, item_id, txn_type, direction,
			quantity, uom, rate, value,
			issued_to_type, issued_to_id, issued_to_name, cost_center_id,
			reason_code, batch_no, reference_no, photo_url, notes,
			device_timestamp, user_id, device_id, reversal_of
		) VALUES (
			$1,$2,$3,$4,$5,$6,
			$7,$8,$9,$10,
			$11,$12,$13,$14,
			$15,$16,$17,$18,$19,
			$20,$21,$22,$23
		)
	`,
		t.ID, t.CompanyID, t.GodownID, t.ItemID, t.TxnType, t.Direction,
		t.Quantity, t.UOM, t.Rate, t.Value,
		t.IssuedToType, t.IssuedToID, t.IssuedToName, t.CostCenterID,
		t.ReasonCode, t.BatchNo, t.ReferenceNo, t.PhotoURL, t.Notes,
		t.DeviceTimestamp, t.UserID, t.DeviceID, t.ReversalOf,
	)
	if err != nil {
		return nil, fmt.Errorf("insert stock_transaction: %w", err)
	}
	return r.GetTxnByID(ctx, tx, t.CompanyID, t.ID)
}

func (r *Repository) GetTxnByID(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID) (*StockTransaction, error) {
	row := q.QueryRow(ctx, `
		SELECT st.id, st.company_id, st.godown_id, cl.name, st.item_id, i.name,
		       st.txn_type, st.direction, st.quantity, st.uom, st.rate, st.value,
		       st.issued_to_type, st.issued_to_id, st.issued_to_name,
		       st.cost_center_id, cc.name,
		       st.reason_code, st.batch_no, st.reference_no, st.photo_url, st.notes,
		       st.device_timestamp, st.server_timestamp, st.user_id, st.device_id,
		       st.reversal_of, st.sync_status, st.created_at
		FROM stock_transactions st
		JOIN company_locations cl ON cl.id = st.godown_id
		JOIN items i ON i.id = st.item_id
		LEFT JOIN cost_centers cc ON cc.id = st.cost_center_id
		WHERE st.company_id = $1 AND st.id = $2
	`, companyID, id)
	return scanTxn(row)
}

func (r *Repository) HasReversal(ctx context.Context, q db.DBTX, companyID int64, txnID uuid.UUID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM stock_transactions
			WHERE company_id = $1 AND reversal_of = $2
		)
	`, companyID, txnID).Scan(&ok)
	return ok, err
}

func (r *Repository) GetCompanyLocalDay(ctx context.Context, q db.DBTX, companyID int64, ts time.Time) (day time.Time, monthStart time.Time, err error) {
	var tz string
	_ = q.QueryRow(ctx, `SELECT timezone FROM company_settings WHERE company_id = $1`, companyID).Scan(&tz)
	if tz == "" {
		tz = "Asia/Kolkata"
	}
	loc, lErr := time.LoadLocation(tz)
	if lErr != nil {
		loc = time.FixedZone("IST", 5*3600+30*60)
	}
	local := ts.In(loc)
	day = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	monthStart = time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, time.UTC)
	return day, monthStart, nil
}

func (r *Repository) UpsertConsumptionInTx(ctx context.Context, tx pgx.Tx, d ConsumptionDelta) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO daily_consumption (
			company_id, day, item_id, godown_id, cost_center_id,
			qty_issued, qty_returned, qty_adjusted,
			value_issued, value_returned, value_adjusted,
			unpriced_qty_issued, unpriced_qty_returned, unpriced_qty_adjusted
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (company_id, day, item_id, godown_id, COALESCE(cost_center_id, '00000000-0000-0000-0000-000000000000'::uuid))
		DO UPDATE SET
			qty_issued            = daily_consumption.qty_issued + EXCLUDED.qty_issued,
			qty_returned          = daily_consumption.qty_returned + EXCLUDED.qty_returned,
			qty_adjusted          = daily_consumption.qty_adjusted + EXCLUDED.qty_adjusted,
			value_issued          = daily_consumption.value_issued + EXCLUDED.value_issued,
			value_returned        = daily_consumption.value_returned + EXCLUDED.value_returned,
			value_adjusted        = daily_consumption.value_adjusted + EXCLUDED.value_adjusted,
			unpriced_qty_issued   = daily_consumption.unpriced_qty_issued + EXCLUDED.unpriced_qty_issued,
			unpriced_qty_returned = daily_consumption.unpriced_qty_returned + EXCLUDED.unpriced_qty_returned,
			unpriced_qty_adjusted = daily_consumption.unpriced_qty_adjusted + EXCLUDED.unpriced_qty_adjusted,
			updated_at            = now()
	`,
		d.CompanyID, d.Day, d.ItemID, d.GodownID, d.CostCenterID,
		d.QtyIssued, d.QtyReturned, d.QtyAdjusted,
		d.ValueIssued, d.ValueReturned, d.ValueAdjusted,
		d.UnpricedQtyIssued, d.UnpricedQtyReturned, d.UnpricedQtyAdjusted,
	); err != nil {
		return fmt.Errorf("upsert daily_consumption: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO monthly_consumption (
			company_id, month_start, item_id, godown_id, cost_center_id,
			qty_issued, qty_returned, qty_adjusted,
			value_issued, value_returned, value_adjusted,
			unpriced_qty_issued, unpriced_qty_returned, unpriced_qty_adjusted
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (company_id, month_start, item_id, godown_id, COALESCE(cost_center_id, '00000000-0000-0000-0000-000000000000'::uuid))
		DO UPDATE SET
			qty_issued            = monthly_consumption.qty_issued + EXCLUDED.qty_issued,
			qty_returned          = monthly_consumption.qty_returned + EXCLUDED.qty_returned,
			qty_adjusted          = monthly_consumption.qty_adjusted + EXCLUDED.qty_adjusted,
			value_issued          = monthly_consumption.value_issued + EXCLUDED.value_issued,
			value_returned        = monthly_consumption.value_returned + EXCLUDED.value_returned,
			value_adjusted        = monthly_consumption.value_adjusted + EXCLUDED.value_adjusted,
			unpriced_qty_issued   = monthly_consumption.unpriced_qty_issued + EXCLUDED.unpriced_qty_issued,
			unpriced_qty_returned = monthly_consumption.unpriced_qty_returned + EXCLUDED.unpriced_qty_returned,
			unpriced_qty_adjusted = monthly_consumption.unpriced_qty_adjusted + EXCLUDED.unpriced_qty_adjusted,
			updated_at            = now()
	`,
		d.CompanyID, d.MonthStart, d.ItemID, d.GodownID, d.CostCenterID,
		d.QtyIssued, d.QtyReturned, d.QtyAdjusted,
		d.ValueIssued, d.ValueReturned, d.ValueAdjusted,
		d.UnpricedQtyIssued, d.UnpricedQtyReturned, d.UnpricedQtyAdjusted,
	); err != nil {
		return fmt.Errorf("upsert monthly_consumption: %w", err)
	}
	return nil
}

func (r *Repository) TouchItemLastReceived(ctx context.Context, tx pgx.Tx, companyID int64, itemID uuid.UUID, ts time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE items SET last_received_at = GREATEST(COALESCE(last_received_at, $3), $3), updated_at = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, itemID, ts)
	return err
}

func (r *Repository) TouchItemLastIssued(ctx context.Context, tx pgx.Tx, companyID int64, itemID uuid.UUID, ts time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE items SET last_issued_at = GREATEST(COALESCE(last_issued_at, $3), $3), updated_at = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, itemID, ts)
	return err
}

func (r *Repository) GetEffectiveReorderThreshold(ctx context.Context, q db.DBTX, companyID, godownID int64, item *ItemMeta) (threshold float64, alertEnabled bool, err error) {
	err = q.QueryRow(ctx, `
		SELECT reorder_point, alert_enabled
		FROM reorder_rules
		WHERE company_id = $1 AND item_id = $2 AND godown_id = $3
	`, companyID, item.ID, godownID).Scan(&threshold, &alertEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return item.ReorderPoint, true, nil
	}
	if err != nil {
		return 0, false, err
	}
	return threshold, alertEnabled, nil
}

func (r *Repository) UpsertReorderRule(ctx context.Context, tx pgx.Tx, companyID, godownID int64, req UpsertReorderRuleRequest) (*ReorderRule, error) {
	alertEnabled := true
	if req.AlertEnabled != nil {
		alertEnabled = *req.AlertEnabled
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO reorder_rules (
			company_id, item_id, godown_id, reorder_point, max_level, safety_stock, lead_time_days, alert_enabled
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (company_id, item_id, godown_id) DO UPDATE SET
			reorder_point  = EXCLUDED.reorder_point,
			max_level      = COALESCE(EXCLUDED.max_level, reorder_rules.max_level),
			safety_stock   = COALESCE(EXCLUDED.safety_stock, reorder_rules.safety_stock),
			lead_time_days = COALESCE(EXCLUDED.lead_time_days, reorder_rules.lead_time_days),
			alert_enabled  = EXCLUDED.alert_enabled,
			updated_at     = now()
		RETURNING id
	`, companyID, req.ItemID, godownID, req.ReorderPoint, req.MaxLevel, req.SafetyStock, req.LeadTimeDays, alertEnabled).Scan(&id)
	if err != nil {
		return nil, fmt.Errorf("upsert reorder_rule: %w", err)
	}
	rows, err := r.ListReorderRules(ctx, tx, companyID, &godownID, &req.ItemID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrItemNotFound
	}
	return rows[0], nil
}

func (r *Repository) ListReorderRules(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, itemID *uuid.UUID) ([]*ReorderRule, error) {
	where := []string{"rr.company_id = $1"}
	args := []any{companyID}
	idx := 2
	if godownID != nil {
		where = append(where, fmt.Sprintf("rr.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if itemID != nil {
		where = append(where, fmt.Sprintf("rr.item_id = $%d", idx))
		args = append(args, *itemID)
	}
	rows, err := q.Query(ctx, `
		SELECT rr.id, rr.company_id, rr.item_id, i.name, rr.godown_id, cl.name,
		       rr.reorder_point, rr.max_level, rr.safety_stock, rr.lead_time_days,
		       rr.alert_enabled, rr.last_alerted_at, rr.created_at, rr.updated_at
		FROM reorder_rules rr
		JOIN items i ON i.id = rr.item_id
		JOIN company_locations cl ON cl.id = rr.godown_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY cl.branch_code ASC, cl.code ASC, i.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list reorder_rules: %w", err)
	}
	defer rows.Close()
	out := []*ReorderRule{}
	for rows.Next() {
		var rr ReorderRule
		if err := rows.Scan(
			&rr.ID, &rr.CompanyID, &rr.ItemID, &rr.ItemName, &rr.GodownID, &rr.GodownName,
			&rr.ReorderPoint, &rr.MaxLevel, &rr.SafetyStock, &rr.LeadTimeDays,
			&rr.AlertEnabled, &rr.LastAlertedAt, &rr.CreatedAt, &rr.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan reorder_rule: %w", err)
		}
		out = append(out, &rr)
	}
	return out, rows.Err()
}

func (r *Repository) ListBalances(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, search string, lowOnly bool) ([]*StockBalance, error) {
	where := []string{"sb.company_id = $1", "cl.active = true", "i.is_active = true"}
	args := []any{companyID}
	idx := 2
	if godownID != nil {
		where = append(where, fmt.Sprintf("sb.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if lowOnly {
		where = append(where, "COALESCE(rr.reorder_point, i.reorder_point) > 0 AND sb.qty_on_hand <= COALESCE(rr.reorder_point, i.reorder_point)")
	}
	if search != "" {
		where = append(where, fmt.Sprintf("(i.name ILIKE $%d OR i.qr_token ILIKE $%d)", idx, idx))
		args = append(args, "%"+search+"%")
		idx++
	}
	rows, err := q.Query(ctx, `
		SELECT sb.company_id, sb.godown_id, cl.name, cl.branch_code, cl.code,
		       sb.item_id, i.name, i.base_uom, i.qr_token,
		       sb.qty_on_hand, sb.value_on_hand,
		       COALESCE(rr.reorder_point, i.reorder_point) AS eff_reorder,
		       i.moving_avg_rate,
		       (COALESCE(rr.reorder_point, i.reorder_point) > 0 AND sb.qty_on_hand <= COALESCE(rr.reorder_point, i.reorder_point)) AS is_low,
		       sb.last_txn_id, sb.updated_at
		FROM stock_balance sb
		JOIN company_locations cl ON cl.id = sb.godown_id
		JOIN items i ON i.id = sb.item_id
		LEFT JOIN reorder_rules rr ON rr.company_id = sb.company_id AND rr.godown_id = sb.godown_id AND rr.item_id = sb.item_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY cl.branch_code ASC, cl.code ASC, i.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list stock_balance: %w", err)
	}
	defer rows.Close()
	out := []*StockBalance{}
	for rows.Next() {
		var b StockBalance
		if err := rows.Scan(
			&b.CompanyID, &b.GodownID, &b.GodownName, &b.BranchCode, &b.GodownCode,
			&b.ItemID, &b.ItemName, &b.BaseUOM, &b.QRToken,
			&b.QtyOnHand, &b.ValueOnHand, &b.ReorderPoint, &b.MovingAvg,
			&b.IsLowStock, &b.LastTxnID, &b.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan stock_balance: %w", err)
		}
		out = append(out, &b)
	}
	return out, rows.Err()
}

func (r *Repository) ListLowStock(ctx context.Context, q db.DBTX, companyID int64, godownID *int64) ([]*LowStockItem, error) {
	where := []string{
		"i.company_id = $1",
		"i.is_active = true",
		"cl.company_id = $1",
		"cl.active = true",
		"COALESCE(rr.alert_enabled, true) = true",
		"(rr.id IS NOT NULL OR sb.item_id IS NOT NULL OR cl.is_default = true)",
		"COALESCE(rr.reorder_point, i.reorder_point) > 0",
		"COALESCE(sb.qty_on_hand, 0) <= COALESCE(rr.reorder_point, i.reorder_point)",
	}
	args := []any{companyID}
	if godownID != nil {
		where = append(where, "cl.id = $2")
		args = append(args, *godownID)
	}
	rows, err := q.Query(ctx, `
		SELECT cl.id, cl.name, cl.branch_code, cl.code,
		       i.id, i.name, i.base_uom,
		       COALESCE(sb.qty_on_hand, 0) AS qty_on_hand,
		       COALESCE(rr.reorder_point, i.reorder_point) AS eff_reorder,
		       (COALESCE(rr.reorder_point, i.reorder_point) - COALESCE(sb.qty_on_hand, 0)) AS deficit,
		       i.preferred_vendor_id, v.name, i.last_purchase_rate
		FROM items i
		CROSS JOIN company_locations cl
		LEFT JOIN reorder_rules rr
		  ON rr.company_id = i.company_id AND rr.godown_id = cl.id AND rr.item_id = i.id
		LEFT JOIN stock_balance sb
		  ON sb.company_id = i.company_id AND sb.godown_id = cl.id AND sb.item_id = i.id
		LEFT JOIN vendors v ON v.id = i.preferred_vendor_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY deficit DESC, cl.branch_code ASC, cl.code ASC, i.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list low stock: %w", err)
	}
	defer rows.Close()
	out := []*LowStockItem{}
	for rows.Next() {
		var l LowStockItem
		if err := rows.Scan(
			&l.GodownID, &l.GodownName, &l.BranchCode, &l.GodownCode,
			&l.ItemID, &l.ItemName, &l.BaseUOM,
			&l.QtyOnHand, &l.ReorderPoint, &l.Deficit,
			&l.PreferredVendorID, &l.PreferredVendorName, &l.LastPurchaseRate,
		); err != nil {
			return nil, fmt.Errorf("scan low stock: %w", err)
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

func (r *Repository) ListTransactions(ctx context.Context, q db.DBTX, companyID int64, f ListTransactionsFilter) ([]*StockTransaction, int64, bool, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	where := []string{"st.company_id = $1"}
	args := []any{companyID}
	idx := 2
	if f.GodownID != nil {
		where = append(where, fmt.Sprintf("st.godown_id = $%d", idx))
		args = append(args, *f.GodownID)
		idx++
	}
	if f.ItemID != nil {
		where = append(where, fmt.Sprintf("st.item_id = $%d", idx))
		args = append(args, *f.ItemID)
		idx++
	}
	if f.TxnType != "" {
		where = append(where, fmt.Sprintf("st.txn_type = $%d", idx))
		args = append(args, f.TxnType)
		idx++
	}
	if f.BatchNo != "" {
		where = append(where, fmt.Sprintf("COALESCE(st.batch_no,'') ILIKE $%d", idx))
		args = append(args, "%"+f.BatchNo+"%")
		idx++
	}
	if f.Search != "" {
		where = append(where, fmt.Sprintf(
			"(i.name ILIKE $%d OR i.qr_token ILIKE $%d OR COALESCE(i.sku,'') ILIKE $%d OR COALESCE(st.batch_no,'') ILIKE $%d OR COALESCE(st.issued_to_name,'') ILIKE $%d OR COALESCE(st.reference_no,'') ILIKE $%d OR cl.name ILIKE $%d)",
			idx, idx, idx, idx, idx, idx, idx,
		))
		args = append(args, "%"+f.Search+"%")
		idx++
	}
	if f.From != nil {
		where = append(where, fmt.Sprintf("st.server_timestamp >= $%d", idx))
		args = append(args, *f.From)
		idx++
	}
	if f.To != nil {
		where = append(where, fmt.Sprintf("st.server_timestamp < $%d", idx))
		args = append(args, *f.To)
		idx++
	}
	if f.OwnOnly {
		if f.OwnPersonID != nil {
			where = append(where, fmt.Sprintf(
				"(st.user_id = $%d OR (st.issued_to_type = 'person' AND st.issued_to_id = $%d))",
				idx, idx+1,
			))
			args = append(args, f.ActorUserID, *f.OwnPersonID)
			idx += 2
		} else {
			where = append(where, fmt.Sprintf("st.user_id = $%d", idx))
			args = append(args, f.ActorUserID)
			idx++
		}
	}

	fromJoin := `
		FROM stock_transactions st
		JOIN company_locations cl ON cl.id = st.godown_id
		JOIN items i ON i.id = st.item_id
		LEFT JOIN cost_centers cc ON cc.id = st.cost_center_id
	`

	// Keyset cursor mode: O(1) pagination with zero COUNT(*) and zero OFFSET.
	if f.CursorTS != nil && f.CursorID != nil {
		where = append(where, fmt.Sprintf("(st.server_timestamp, st.id) < ($%d, $%d)", idx, idx+1))
		args = append(args, f.CursorTS.UTC(), *f.CursorID)
		idx += 2

		listSQL := fmt.Sprintf(`
			SELECT st.id, st.company_id, st.godown_id, cl.name, st.item_id, i.name,
			       st.txn_type, st.direction, st.quantity, st.uom, st.rate, st.value,
			       st.issued_to_type, st.issued_to_id, st.issued_to_name,
			       st.cost_center_id, cc.name,
			       st.reason_code, st.batch_no, st.reference_no, st.photo_url, st.notes,
			       st.device_timestamp, st.server_timestamp, st.user_id, st.device_id,
			       st.reversal_of, st.sync_status, st.created_at
			%s
			WHERE %s
			ORDER BY st.server_timestamp DESC, st.id DESC
			LIMIT $%d
		`, fromJoin, strings.Join(where, " AND "), idx)
		args = append(args, f.Limit+1)

		rows, err := q.Query(ctx, listSQL, args...)
		if err != nil {
			return nil, 0, false, fmt.Errorf("list stock_transactions cursor: %w", err)
		}
		defer rows.Close()

		out := make([]*StockTransaction, 0, f.Limit+1)
		for rows.Next() {
			t, err := scanTxn(rows)
			if err != nil {
				return nil, 0, false, err
			}
			out = append(out, t)
		}
		if err := rows.Err(); err != nil {
			return nil, 0, false, err
		}
		hasNext := len(out) > f.Limit
		if hasNext {
			out = out[:f.Limit]
		}
		return out, 0, hasNext, nil
	}

	// Legacy offset mode
	whereSQL := strings.Join(where, " AND ")
	var total int64
	if err := q.QueryRow(ctx, `SELECT count(*) `+fromJoin+` WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, false, fmt.Errorf("count stock_transactions: %w", err)
	}
	if total == 0 {
		return []*StockTransaction{}, 0, false, nil
	}
	listSQL := fmt.Sprintf(`
		SELECT st.id, st.company_id, st.godown_id, cl.name, st.item_id, i.name,
		       st.txn_type, st.direction, st.quantity, st.uom, st.rate, st.value,
		       st.issued_to_type, st.issued_to_id, st.issued_to_name,
		       st.cost_center_id, cc.name,
		       st.reason_code, st.batch_no, st.reference_no, st.photo_url, st.notes,
		       st.device_timestamp, st.server_timestamp, st.user_id, st.device_id,
		       st.reversal_of, st.sync_status, st.created_at
		%s
		WHERE %s
		ORDER BY st.server_timestamp DESC, st.id DESC
		LIMIT $%d OFFSET $%d
	`, fromJoin, whereSQL, idx, idx+1)
	args = append(args, f.Limit, f.Offset)
	rows, err := q.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, false, fmt.Errorf("list stock_transactions: %w", err)
	}
	defer rows.Close()
	out := make([]*StockTransaction, 0, f.Limit)
	for rows.Next() {
		t, err := scanTxn(rows)
		if err != nil {
			return nil, 0, false, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, false, err
	}
	hasNext := int64(f.Offset+len(out)) < total
	return out, total, hasNext, nil
}

func scanTxn(row interface{ Scan(...any) error }) (*StockTransaction, error) {
	var t StockTransaction
	err := row.Scan(
		&t.ID, &t.CompanyID, &t.GodownID, &t.GodownName, &t.ItemID, &t.ItemName,
		&t.TxnType, &t.Direction, &t.Quantity, &t.UOM, &t.Rate, &t.Value,
		&t.IssuedToType, &t.IssuedToID, &t.IssuedToName,
		&t.CostCenterID, &t.CostCenterName,
		&t.ReasonCode, &t.BatchNo, &t.ReferenceNo, &t.PhotoURL, &t.Notes,
		&t.DeviceTimestamp, &t.ServerTimestamp, &t.UserID, &t.DeviceID,
		&t.ReversalOf, &t.SyncStatus, &t.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrTransactionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan stock_transaction: %w", err)
	}
	return &t, nil
}

func (r *Repository) GetNetIssuedQty(
	ctx context.Context,
	q db.DBTX,
	companyID, godownID int64,
	itemID uuid.UUID,
	issuedToType *string,
	issuedToID *uuid.UUID,
	batchNo *string,
) (float64, error) {
	where := []string{
		"st.company_id = $1",
		"st.godown_id = $2",
		"st.item_id = $3",
		"st.txn_type IN ('issue', 'return')",
		"NOT EXISTS (SELECT 1 FROM stock_transactions rev WHERE rev.company_id = st.company_id AND rev.reversal_of = st.id)",
	}
	args := []any{companyID, godownID, itemID}
	idx := 4

	if issuedToType != nil && issuedToID != nil {
		where = append(where, fmt.Sprintf("st.issued_to_type = $%d AND st.issued_to_id = $%d", idx, idx+1))
		args = append(args, *issuedToType, *issuedToID)
		idx += 2
	}
	if batchNo != nil && *batchNo != "" {
		where = append(where, fmt.Sprintf("st.batch_no = $%d", idx))
		args = append(args, *batchNo)
		idx++
	}

	var net float64
	err := q.QueryRow(ctx, `
		SELECT COALESCE(SUM(
			CASE WHEN st.txn_type = 'issue' THEN st.quantity
			     WHEN st.txn_type = 'return' THEN -st.quantity
			     ELSE 0 END
		), 0)
		FROM stock_transactions st
		WHERE `+strings.Join(where, " AND "), args...).Scan(&net)
	if err != nil {
		return 0, fmt.Errorf("get net issued qty: %w", err)
	}
	return net, nil
}
func (r *Repository) UpdateItemOnReceive(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	itemID uuid.UUID,
	lastRate, movingAvg *float64,
	receivedAt time.Time,
) error {
	_, err := tx.Exec(ctx, `
		UPDATE items
		SET last_purchase_rate = COALESCE($3, last_purchase_rate),
		    moving_avg_rate    = COALESCE($4, moving_avg_rate),
		    last_received_at   = GREATEST(COALESCE(last_received_at, $5), $5),
		    updated_at         = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, itemID, lastRate, movingAvg, receivedAt)
	return err
}
func (r *Repository) LockBalanceForRemoval(ctx context.Context, tx pgx.Tx, companyID, godownID int64, itemID uuid.UUID) (qty float64, exists bool, err error) {
	err = tx.QueryRow(ctx, `
        SELECT qty_on_hand
        FROM stock_balance
        WHERE company_id = $1 AND godown_id = $2 AND item_id = $3
        FOR UPDATE
    `, companyID, godownID, itemID).Scan(&qty)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("lock stock_balance for removal: %w", err)
	}
	return qty, true, nil
}

func (r *Repository) DisableGodownItemAndDeleteZeroBalance(
	ctx context.Context,
	tx pgx.Tx,
	companyID, godownID int64,
	itemID uuid.UUID,
	fallbackReorder float64,
) error {
	if _, err := tx.Exec(ctx, `
        DELETE FROM stock_balance
        WHERE company_id = $1 AND godown_id = $2 AND item_id = $3 AND qty_on_hand = 0
    `, companyID, godownID, itemID); err != nil {
		return fmt.Errorf("delete zero stock_balance: %w", err)
	}
	if _, err := tx.Exec(ctx, `
        INSERT INTO reorder_rules (
            company_id, item_id, godown_id, reorder_point, alert_enabled
        ) VALUES ($1, $2, $3, $4, false)
        ON CONFLICT (company_id, item_id, godown_id) DO UPDATE SET
            alert_enabled = false,
            updated_at    = now()
    `, companyID, itemID, godownID, fallbackReorder); err != nil {
		return fmt.Errorf("disable godown reorder alert: %w", err)
	}
	return nil
}
