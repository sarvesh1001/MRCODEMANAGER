package reports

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

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) IsPlanFeatureEnabled(ctx context.Context, q db.DBTX, companyID int64, feature string) (bool, error) {
	var enabled bool
	err := q.QueryRow(ctx, `
		SELECT COALESCE((p.features->>$2)::boolean, true)
		FROM companies c
		JOIN plans p ON p.code = c.plan
		WHERE c.id = $1
	`, companyID, feature).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

func (r *Repository) GetCompanyTimezone(ctx context.Context, q db.DBTX, companyID int64) (string, *time.Location) {
	var tz string
	_ = q.QueryRow(ctx, `SELECT timezone FROM company_settings WHERE company_id = $1`, companyID).Scan(&tz)
	if tz == "" {
		tz = "Asia/Kolkata"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.FixedZone("IST", 5*3600+30*60)
	}
	return tz, loc
}

// ── #1 Leak / Shrinkage ──────────────────────────────────────────────────────

func (r *Repository) QueryLeakItems(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	godownID *int64,
	fromUTC, toExclusiveUTC time.Time,
) ([]LeakItemRow, error) {
	args := []any{companyID, fromUTC, toExclusiveUTC}
	godownFilterST := ""
	godownFilterAdj := ""
	if godownID != nil {
		args = append(args, *godownID)
		godownFilterST = " AND sts.godown_id = $4"
		godownFilterAdj = " AND st.godown_id = $4"
	}

	sql := fmt.Sprintf(`
		WITH st_leaks AS (
			SELECT
				'stock_take'::text AS source,
				sts.godown_id,
				cl.name AS godown_name,
				stl.item_id,
				i.name AS item_name,
				i.base_uom,
				COALESCE(stl.reason_code, 'unknown') AS reason_code,
				COUNT(*)::int AS event_count,
				COALESCE(SUM(CASE WHEN stl.variance_qty < 0 THEN ABS(stl.variance_qty) ELSE 0 END), 0) AS loss_qty,
				COALESCE(SUM(CASE WHEN stl.variance_qty < 0 THEN COALESCE(adj.value, ABS(stl.variance_qty) * COALESCE(i.moving_avg_rate, i.last_purchase_rate, 0)) ELSE 0 END), 0) AS loss_value,
				COALESCE(SUM(CASE WHEN stl.variance_qty > 0 THEN stl.variance_qty ELSE 0 END), 0) AS gain_qty,
				COALESCE(SUM(CASE WHEN stl.variance_qty > 0 THEN COALESCE(adj.value, stl.variance_qty * COALESCE(i.moving_avg_rate, i.last_purchase_rate, 0)) ELSE 0 END), 0) AS gain_value,
				COALESCE(SUM(CASE WHEN COALESCE(adj.rate, i.moving_avg_rate, i.last_purchase_rate) IS NULL THEN ABS(stl.variance_qty) ELSE 0 END), 0) AS unpriced_qty
			FROM stock_take_lines stl
			JOIN stock_take_sessions sts ON sts.id = stl.session_id
			JOIN company_locations cl ON cl.id = sts.godown_id
			JOIN items i ON i.id = stl.item_id
			LEFT JOIN stock_transactions adj
			  ON adj.company_id = $1
			 AND adj.id = stl.adjustment_txn_id
			WHERE sts.company_id = $1
			  AND sts.status = 'approved'
			  AND sts.approved_at >= $2
			  AND sts.approved_at < $3
			  AND stl.variance_qty <> 0
			  %s
			GROUP BY sts.godown_id, cl.name, stl.item_id, i.name, i.base_uom, COALESCE(stl.reason_code, 'unknown')
		),
		adj_leaks AS (
			SELECT
				'adjustment'::text AS source,
				st.godown_id,
				cl.name AS godown_name,
				st.item_id,
				i.name AS item_name,
				i.base_uom,
				COALESCE(st.reason_code, 'unknown') AS reason_code,
				COUNT(*)::int AS event_count,
				COALESCE(SUM(CASE WHEN st.direction = 'out' THEN st.quantity ELSE 0 END), 0) AS loss_qty,
				COALESCE(SUM(CASE WHEN st.direction = 'out' THEN COALESCE(st.value, 0) ELSE 0 END), 0) AS loss_value,
				COALESCE(SUM(CASE WHEN st.direction = 'in' THEN st.quantity ELSE 0 END), 0) AS gain_qty,
				COALESCE(SUM(CASE WHEN st.direction = 'in' THEN COALESCE(st.value, 0) ELSE 0 END), 0) AS gain_value,
				COALESCE(SUM(CASE WHEN st.value IS NULL THEN st.quantity ELSE 0 END), 0) AS unpriced_qty
			FROM stock_transactions st
			JOIN company_locations cl ON cl.id = st.godown_id
			JOIN items i ON i.id = st.item_id
			WHERE st.company_id = $1
			  AND st.txn_type = 'adjustment'
			  AND st.reversal_of IS NULL
			  AND COALESCE(st.reference_no, '') NOT LIKE 'ST-%%'
			  AND st.server_timestamp >= $2
			  AND st.server_timestamp < $3
			  AND NOT EXISTS (
			      SELECT 1 FROM stock_transactions r
			      WHERE r.company_id = $1 AND r.reversal_of = st.id
			  )
			  %s
			GROUP BY st.godown_id, cl.name, st.item_id, i.name, i.base_uom, COALESCE(st.reason_code, 'unknown')
		)
		SELECT source, godown_id, godown_name, item_id, item_name, base_uom, reason_code,
		       event_count, loss_qty, loss_value, gain_qty, gain_value, unpriced_qty
		FROM (
			SELECT * FROM st_leaks
			UNION ALL
			SELECT * FROM adj_leaks
		) combined
		ORDER BY loss_value DESC, loss_qty DESC, item_name ASC
	`, godownFilterST, godownFilterAdj)

	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query leak report: %w", err)
	}
	defer rows.Close()

	out := []LeakItemRow{}
	for rows.Next() {
		var row LeakItemRow
		if err := rows.Scan(
			&row.Source, &row.GodownID, &row.GodownName, &row.ItemID, &row.ItemName,
			&row.BaseUOM, &row.ReasonCode, &row.EventCount,
			&row.LossQty, &row.LossValue, &row.GainQty, &row.GainValue, &row.UnpricedQty,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── #2 Consumption Per Unit Produced ─────────────────────────────────────────

func (r *Repository) QueryConsumptionPerUnit(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	godownID *int64,
	lineID *uuid.UUID,
	fromDate, toDate time.Time,
) ([]LineEfficiencySummary, []ConsumptionPerUnitRow, error) {
	args := []any{companyID, fromDate, toDate}
	idx := 4
	godownCond := ""
	if godownID != nil {
		godownCond = fmt.Sprintf(" AND dc.godown_id = $%d", idx)
		args = append(args, *godownID)
		idx++
	}
	lineCondOE := ""
	lineCondCC := ""
	if lineID != nil {
		lineCondOE = fmt.Sprintf(" AND oe.line_id = $%d", idx)
		lineCondCC = fmt.Sprintf(" AND dc.cost_center_id = $%d", idx)
		args = append(args, *lineID)
	}

	// When a single godown is selected, prod has no godown filter (output_entries
	// are per-line, not per-godown), so FULL OUTER JOIN would surface lines that
	// produced but had zero consumption in the selected godown. RIGHT JOIN keeps
	// only lines with consumption rows in scope, which is the intended semantics
	// for a godown-filtered view.
	joinType := "FULL OUTER JOIN"
	if godownID != nil {
		joinType = "RIGHT JOIN"
	}

	lineSQL := fmt.Sprintf(`
		WITH prod AS (
			SELECT oe.line_id,
			       COALESCE(SUM(oe.quantity_produced), 0)::bigint AS total_produced,
			       COALESCE(SUM(oe.quantity_rejected), 0)::bigint AS total_rejected
			FROM output_entries oe
			WHERE oe.company_id = $1 AND oe.entry_date >= $2 AND oe.entry_date <= $3 %s
			GROUP BY oe.line_id
		),
		cons AS (
			SELECT dc.cost_center_id AS line_id,
			       COALESCE(SUM(dc.value_issued - dc.value_returned + dc.value_adjusted), 0) AS total_value,
			       COALESCE(SUM(dc.unpriced_qty_issued - dc.unpriced_qty_returned + dc.unpriced_qty_adjusted), 0) AS unpriced_qty
			FROM daily_consumption dc
			WHERE dc.company_id = $1 AND dc.day >= $2 AND dc.day <= $3 AND dc.cost_center_id IS NOT NULL %s %s
			GROUP BY dc.cost_center_id
		)
		SELECT COALESCE(p.line_id, c.line_id) AS line_id,
		       cc.name AS line_name,
		       COALESCE(p.total_produced, 0) AS total_produced,
		       COALESCE(p.total_rejected, 0) AS total_rejected,
		       COALESCE(c.total_value, 0) AS total_value,
		       COALESCE(c.unpriced_qty, 0) AS unpriced_qty
		FROM prod p
		%s cons c ON c.line_id = p.line_id
		JOIN cost_centers cc ON cc.id = COALESCE(p.line_id, c.line_id)
		ORDER BY total_produced DESC, total_value DESC, cc.name ASC
	`, lineCondOE, godownCond, lineCondCC, joinType)

	lRows, err := q.Query(ctx, lineSQL, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("query line efficiency: %w", err)
	}
	defer lRows.Close()

	lines := []LineEfficiencySummary{}
	for lRows.Next() {
		var l LineEfficiencySummary
		if err := lRows.Scan(&l.LineID, &l.LineName, &l.TotalProduced, &l.TotalRejected, &l.TotalConsumedValue, &l.UnpricedConsumedQty); err != nil {
			return nil, nil, err
		}
		l.GoodUnits = l.TotalProduced - l.TotalRejected
		if l.GoodUnits < 0 {
			l.GoodUnits = 0
		}
		if l.TotalProduced > 0 {
			l.RejectionPct = round2(float64(l.TotalRejected) * 100 / float64(l.TotalProduced))
			cpu := round4(l.TotalConsumedValue / float64(l.TotalProduced))
			l.CostPerUnitProduced = &cpu
		}
		if l.GoodUnits > 0 {
			cpgu := round4(l.TotalConsumedValue / float64(l.GoodUnits))
			l.CostPerGoodUnit = &cpgu
		}
		l.HasUnpricedData = l.UnpricedConsumedQty > 0
		lines = append(lines, l)
	}
	if err := lRows.Err(); err != nil {
		return nil, nil, err
	}

	itemSQL := fmt.Sprintf(`
		WITH prod AS (
			SELECT oe.line_id, COALESCE(SUM(oe.quantity_produced), 0)::bigint AS total_produced
			FROM output_entries oe
			WHERE oe.company_id = $1 AND oe.entry_date >= $2 AND oe.entry_date <= $3 %s
			GROUP BY oe.line_id
		)
		SELECT dc.cost_center_id,
		       cc.name,
		       dc.item_id,
		       i.name,
		       i.item_class,
		       i.base_uom,
		       COALESCE(p.total_produced, 0) AS total_produced,
		       COALESCE(SUM(dc.qty_issued - dc.qty_returned + dc.qty_adjusted), 0) AS net_qty,
		       COALESCE(SUM(dc.value_issued - dc.value_returned + dc.value_adjusted), 0) AS net_val,
		       COALESCE(SUM(dc.unpriced_qty_issued - dc.unpriced_qty_returned + dc.unpriced_qty_adjusted), 0) AS unpriced_qty
		FROM daily_consumption dc
		JOIN cost_centers cc ON cc.id = dc.cost_center_id
		JOIN items i ON i.id = dc.item_id
		LEFT JOIN prod p ON p.line_id = dc.cost_center_id
		WHERE dc.company_id = $1 AND dc.day >= $2 AND dc.day <= $3 AND dc.cost_center_id IS NOT NULL %s %s
		GROUP BY dc.cost_center_id, cc.name, dc.item_id, i.name, i.item_class, i.base_uom, p.total_produced
		HAVING SUM(dc.qty_issued - dc.qty_returned + dc.qty_adjusted) <> 0
		    OR SUM(dc.value_issued - dc.value_returned + dc.value_adjusted) <> 0
		ORDER BY cc.name ASC, net_val DESC, net_qty DESC
	`, lineCondOE, godownCond, lineCondCC)

	iRows, err := q.Query(ctx, itemSQL, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("query consumption per unit items: %w", err)
	}
	defer iRows.Close()

	items := []ConsumptionPerUnitRow{}
	for iRows.Next() {
		var it ConsumptionPerUnitRow
		if err := iRows.Scan(
			&it.LineID, &it.LineName, &it.ItemID, &it.ItemName, &it.ItemClass, &it.BaseUOM,
			&it.TotalProduced, &it.NetConsumedQty, &it.NetConsumedValue, &it.UnpricedQty,
		); err != nil {
			return nil, nil, err
		}
		if it.TotalProduced > 0 {
			qpu := round4(it.NetConsumedQty / float64(it.TotalProduced))
			cpu := round4(it.NetConsumedValue / float64(it.TotalProduced))
			it.QtyPerUnitProduced = &qpu
			it.CostPerUnitProduced = &cpu
		}
		items = append(items, it)
	}
	return lines, items, iRows.Err()
}

// ── #3 Valuation ─────────────────────────────────────────────────────────────

func (r *Repository) QueryValuation(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, categoryID *uuid.UUID) ([]ValuationRow, error) {
	where := []string{"sb.company_id = $1", "cl.active = true", "i.is_active = true", "sb.qty_on_hand > 0"}
	args := []any{companyID}
	idx := 2
	if godownID != nil {
		where = append(where, fmt.Sprintf("sb.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if categoryID != nil {
		where = append(where, fmt.Sprintf("i.category_id = $%d", idx))
		args = append(args, *categoryID)
	}

	rows, err := q.Query(ctx, `
		SELECT sb.godown_id, cl.name, sb.item_id, i.name, i.sku, cat.name,
		       i.item_type, i.item_class, i.base_uom, sb.qty_on_hand,
		       i.moving_avg_rate, i.last_purchase_rate, sb.value_on_hand,
		       (sb.qty_on_hand > 0 AND sb.value_on_hand = 0 AND i.moving_avg_rate IS NULL AND i.last_purchase_rate IS NULL) AS is_unpriced,
		       i.last_received_at, i.last_issued_at
		FROM stock_balance sb
		JOIN company_locations cl ON cl.id = sb.godown_id
		JOIN items i ON i.id = sb.item_id
		LEFT JOIN categories cat ON cat.id = i.category_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY sb.value_on_hand DESC, sb.qty_on_hand DESC, i.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query valuation: %w", err)
	}
	defer rows.Close()

	out := []ValuationRow{}
	for rows.Next() {
		var row ValuationRow
		if err := rows.Scan(
			&row.GodownID, &row.GodownName, &row.ItemID, &row.ItemName, &row.SKU, &row.CategoryName,
			&row.ItemType, &row.ItemClass, &row.BaseUOM, &row.QtyOnHand,
			&row.MovingAvgRate, &row.LastPurchaseRate, &row.ValueOnHand, &row.IsUnpriced,
			&row.LastReceivedAt, &row.LastIssuedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── #4 Daily / Monthly Consumption ───────────────────────────────────────────

func (r *Repository) QueryConsumption(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	granularity string,
	godownID *int64,
	itemID, costCenterID *uuid.UUID,
	fromDate, toDate time.Time,
) ([]ConsumptionSummaryRow, error) {
	table := "daily_consumption"
	dateCol := "day"
	if granularity == "monthly" {
		table = "monthly_consumption"
		dateCol = "month_start"
		fromDate = time.Date(fromDate.Year(), fromDate.Month(), 1, 0, 0, 0, 0, time.UTC)
	}

	where := []string{
		"c.company_id = $1",
		fmt.Sprintf("c.%s >= $2", dateCol),
		fmt.Sprintf("c.%s <= $3", dateCol),
	}
	args := []any{companyID, fromDate, toDate}
	idx := 4
	if godownID != nil {
		where = append(where, fmt.Sprintf("c.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if itemID != nil {
		where = append(where, fmt.Sprintf("c.item_id = $%d", idx))
		args = append(args, *itemID)
		idx++
	}
	if costCenterID != nil {
		where = append(where, fmt.Sprintf("c.cost_center_id = $%d", idx))
		args = append(args, *costCenterID)
	}

	sql := fmt.Sprintf(`
		SELECT to_char(c.%s, 'YYYY-MM-DD') AS period,
		       c.godown_id, cl.name, c.cost_center_id, cc.name,
		       c.item_id, i.name, cat.name, i.base_uom,
		       c.qty_issued, c.qty_returned, c.qty_adjusted,
		       (c.qty_issued - c.qty_returned + c.qty_adjusted) AS net_qty,
		       c.value_issued, c.value_returned, c.value_adjusted,
		       (c.value_issued - c.value_returned + c.value_adjusted) AS net_value,
		       (c.unpriced_qty_issued - c.unpriced_qty_returned + c.unpriced_qty_adjusted) AS unpriced_net_qty
		FROM %s c
		JOIN company_locations cl ON cl.id = c.godown_id
		JOIN items i ON i.id = c.item_id
		LEFT JOIN categories cat ON cat.id = i.category_id
		LEFT JOIN cost_centers cc ON cc.id = c.cost_center_id
		WHERE %s
		ORDER BY c.%s DESC, net_value DESC, net_qty DESC, i.name ASC
	`, dateCol, table, strings.Join(where, " AND "), dateCol)

	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query consumption: %w", err)
	}
	defer rows.Close()

	out := []ConsumptionSummaryRow{}
	for rows.Next() {
		var row ConsumptionSummaryRow
		if err := rows.Scan(
			&row.Period, &row.GodownID, &row.GodownName, &row.CostCenterID, &row.CostCenterName,
			&row.ItemID, &row.ItemName, &row.CategoryName, &row.BaseUOM,
			&row.QtyIssued, &row.QtyReturned, &row.QtyAdjusted, &row.NetQty,
			&row.ValueIssued, &row.ValueReturned, &row.ValueAdjusted, &row.NetValue,
			&row.UnpricedNetQty,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── #5 Dead Stock ────────────────────────────────────────────────────────────

func (r *Repository) QueryDeadstock(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, days int) ([]DeadstockRow, error) {
	cutoff := time.Now().UTC().Add(-time.Duration(days) * 24 * time.Hour)
	where := []string{
		"sb.company_id = $1",
		"cl.active = true",
		"i.is_active = true",
		"sb.qty_on_hand > 0",
		"((i.last_issued_at IS NOT NULL AND i.last_issued_at < $2) OR (i.last_issued_at IS NULL AND COALESCE(i.last_received_at, i.created_at) < $2))",
	}
	args := []any{companyID, cutoff}
	if godownID != nil {
		where = append(where, "sb.godown_id = $3")
		args = append(args, *godownID)
	}

	rows, err := q.Query(ctx, `
		SELECT sb.godown_id, cl.name, sb.item_id, i.name, cat.name, i.base_uom,
		       sb.qty_on_hand, sb.value_on_hand,
		       (sb.qty_on_hand > 0 AND sb.value_on_hand = 0 AND i.moving_avg_rate IS NULL AND i.last_purchase_rate IS NULL) AS is_unpriced,
		       i.last_issued_at, i.last_received_at,
		       GREATEST(0, FLOOR(EXTRACT(EPOCH FROM (now() - COALESCE(i.last_issued_at, i.last_received_at, i.created_at))) / 86400))::int AS days_idle
		FROM stock_balance sb
		JOIN company_locations cl ON cl.id = sb.godown_id
		JOIN items i ON i.id = sb.item_id
		LEFT JOIN categories cat ON cat.id = i.category_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY sb.value_on_hand DESC, days_idle DESC, i.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query deadstock: %w", err)
	}
	defer rows.Close()

	out := []DeadstockRow{}
	for rows.Next() {
		var row DeadstockRow
		if err := rows.Scan(
			&row.GodownID, &row.GodownName, &row.ItemID, &row.ItemName, &row.CategoryName, &row.BaseUOM,
			&row.QtyOnHand, &row.ValueOnHand, &row.IsUnpriced,
			&row.LastIssuedAt, &row.LastReceivedAt, &row.DaysSinceLastIssue,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── #6 ABC Consumption ───────────────────────────────────────────────────────

func (r *Repository) QueryABCConsumption(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, fromDate, toDate time.Time) ([]ABCConsumptionRow, error) {
	where := []string{"dc.company_id = $1", "dc.day >= $2", "dc.day <= $3"}
	args := []any{companyID, fromDate, toDate}
	if godownID != nil {
		where = append(where, "dc.godown_id = $4")
		args = append(args, *godownID)
	}

	rows, err := q.Query(ctx, `
		SELECT dc.item_id, i.name, cat.name, i.item_class, i.base_uom,
		       COALESCE(SUM(dc.qty_issued - dc.qty_returned + dc.qty_adjusted), 0) AS net_qty,
		       COALESCE(SUM(dc.value_issued - dc.value_returned + dc.value_adjusted), 0) AS net_val,
		       COALESCE(SUM(dc.unpriced_qty_issued - dc.unpriced_qty_returned + dc.unpriced_qty_adjusted), 0) AS unpriced_qty
		FROM daily_consumption dc
		JOIN items i ON i.id = dc.item_id
		LEFT JOIN categories cat ON cat.id = i.category_id
		WHERE `+strings.Join(where, " AND ")+`
		GROUP BY dc.item_id, i.name, cat.name, i.item_class, i.base_uom
		HAVING SUM(dc.qty_issued - dc.qty_returned + dc.qty_adjusted) > 0
		    OR SUM(dc.value_issued - dc.value_returned + dc.value_adjusted) > 0
		ORDER BY net_val DESC, net_qty DESC, i.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query abc consumption: %w", err)
	}
	defer rows.Close()

	out := []ABCConsumptionRow{}
	for rows.Next() {
		var row ABCConsumptionRow
		if err := rows.Scan(
			&row.ItemID, &row.ItemName, &row.CategoryName, &row.ItemClass, &row.BaseUOM,
			&row.NetQty, &row.NetValue, &row.UnpricedQty,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── #7 Stock Movement Register ───────────────────────────────────────────────

func (r *Repository) QueryStockMovement(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	godownID *int64,
	itemID *uuid.UUID,
	fromUTC, toExclusiveUTC time.Time,
) ([]StockMovementRow, error) {
	args := []any{companyID, fromUTC, toExclusiveUTC}
	idx := 4
	godownFilterSB := ""
	godownFilterST := ""
	itemFilterSB := ""
	itemFilterST := ""
	if godownID != nil {
		godownFilterSB = fmt.Sprintf(" AND sb.godown_id = $%d", idx)
		godownFilterST = fmt.Sprintf(" AND st.godown_id = $%d", idx)
		args = append(args, *godownID)
		idx++
	}
	if itemID != nil {
		itemFilterSB = fmt.Sprintf(" AND sb.item_id = $%d", idx)
		itemFilterST = fmt.Sprintf(" AND st.item_id = $%d", idx)
		args = append(args, *itemID)
	}

	sql := fmt.Sprintf(`
		WITH period_txns AS (
			SELECT st.godown_id, st.item_id,
			       COALESCE(SUM(CASE WHEN st.txn_type IN ('opening', 'receipt') THEN st.quantity ELSE 0 END), 0) AS receipt_qty,
			       COALESCE(SUM(CASE WHEN st.txn_type IN ('opening', 'receipt') THEN COALESCE(st.value, 0) ELSE 0 END), 0) AS receipt_val,
			       COALESCE(SUM(CASE WHEN st.txn_type = 'transfer_in' THEN st.quantity ELSE 0 END), 0) AS transfer_in_qty,
			       COALESCE(SUM(CASE WHEN st.txn_type = 'return' THEN st.quantity ELSE 0 END), 0) AS return_qty,
			       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' THEN st.quantity ELSE 0 END), 0) AS issue_qty,
			       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' THEN COALESCE(st.value, 0) ELSE 0 END), 0) AS issue_val,
			       COALESCE(SUM(CASE WHEN st.txn_type = 'transfer_out' THEN st.quantity ELSE 0 END), 0) AS transfer_out_qty,
			       COALESCE(SUM(CASE WHEN st.txn_type = 'adjustment' THEN (CASE WHEN st.direction = 'in' THEN st.quantity ELSE -st.quantity END) ELSE 0 END), 0) AS adj_net_qty,
			       COALESCE(SUM(CASE WHEN st.txn_type = 'adjustment' THEN (CASE WHEN st.direction = 'in' THEN COALESCE(st.value, 0) ELSE -COALESCE(st.value, 0) END) ELSE 0 END), 0) AS adj_net_val,
			       COALESCE(SUM(CASE WHEN st.direction = 'in' THEN st.quantity ELSE -st.quantity END), 0) AS net_qty,
			       COALESCE(SUM(CASE WHEN st.direction = 'in' THEN COALESCE(st.value, 0) ELSE -COALESCE(st.value, 0) END), 0) AS net_val,
			       COALESCE(SUM(CASE WHEN st.value IS NULL THEN st.quantity ELSE 0 END), 0) AS unpriced_qty
			FROM stock_transactions st
			WHERE st.company_id = $1 AND st.server_timestamp >= $2 AND st.server_timestamp < $3 %s %s
			GROUP BY st.godown_id, st.item_id
		),
		after_txns AS (
			SELECT st.godown_id, st.item_id,
			       COALESCE(SUM(CASE WHEN st.direction = 'in' THEN st.quantity ELSE -st.quantity END), 0) AS net_qty,
			       COALESCE(SUM(CASE WHEN st.direction = 'in' THEN COALESCE(st.value, 0) ELSE -COALESCE(st.value, 0) END), 0) AS net_val
			FROM stock_transactions st
			WHERE st.company_id = $1 AND st.server_timestamp >= $3 %s %s
			GROUP BY st.godown_id, st.item_id
		)
		SELECT sb.godown_id, cl.name, sb.item_id, i.name, i.base_uom,
		       (sb.qty_on_hand - COALESCE(at.net_qty, 0) - COALESCE(pt.net_qty, 0)) AS opening_qty,
		       (sb.value_on_hand - COALESCE(at.net_val, 0) - COALESCE(pt.net_val, 0)) AS opening_val,
		       COALESCE(pt.receipt_qty, 0), COALESCE(pt.receipt_val, 0),
		       COALESCE(pt.transfer_in_qty, 0), COALESCE(pt.return_qty, 0),
		       COALESCE(pt.issue_qty, 0), COALESCE(pt.issue_val, 0),
		       COALESCE(pt.transfer_out_qty, 0),
		       COALESCE(pt.adj_net_qty, 0), COALESCE(pt.adj_net_val, 0),
		       (sb.qty_on_hand - COALESCE(at.net_qty, 0)) AS closing_qty,
		       (sb.value_on_hand - COALESCE(at.net_val, 0)) AS closing_val,
		       COALESCE(pt.unpriced_qty, 0)
		FROM stock_balance sb
		JOIN company_locations cl ON cl.id = sb.godown_id
		JOIN items i ON i.id = sb.item_id
		LEFT JOIN period_txns pt ON pt.godown_id = sb.godown_id AND pt.item_id = sb.item_id
		LEFT JOIN after_txns at ON at.godown_id = sb.godown_id AND at.item_id = sb.item_id
		WHERE sb.company_id = $1 %s %s
		  AND (
		      sb.qty_on_hand <> 0
		      OR COALESCE(pt.net_qty, 0) <> 0
		      OR COALESCE(pt.receipt_qty, 0) <> 0
		      OR COALESCE(pt.issue_qty, 0) <> 0
		      OR COALESCE(at.net_qty, 0) <> 0
		  )
		ORDER BY cl.name ASC, i.name ASC
	`, godownFilterST, itemFilterST, godownFilterST, itemFilterST, godownFilterSB, itemFilterSB)

	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query stock movement: %w", err)
	}
	defer rows.Close()

	out := []StockMovementRow{}
	for rows.Next() {
		var row StockMovementRow
		if err := rows.Scan(
			&row.GodownID, &row.GodownName, &row.ItemID, &row.ItemName, &row.BaseUOM,
			&row.OpeningQty, &row.OpeningValue,
			&row.ReceiptQty, &row.ReceiptValue,
			&row.TransferInQty, &row.ReturnQty,
			&row.IssueQty, &row.IssueValue,
			&row.TransferOutQty,
			&row.AdjNetQty, &row.AdjNetValue,
			&row.ClosingQty, &row.ClosingValue,
			&row.UnpricedTxnQty,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── #8 Vendor Rate Comparison ────────────────────────────────────────────────

func (r *Repository) QueryVendorComparison(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	godownID *int64,
	itemID *uuid.UUID,
	fromUTC, toExclusiveUTC time.Time,
) ([]VendorComparisonRow, error) {
	where := []string{
		"st.company_id = $1",
		"st.txn_type = 'receipt'",
		"st.issued_to_type = 'vendor'",
		"st.issued_to_id IS NOT NULL",
		"st.server_timestamp >= $2",
		"st.server_timestamp < $3",
		"NOT EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id)",
	}
	args := []any{companyID, fromUTC, toExclusiveUTC}
	idx := 4
	if godownID != nil {
		where = append(where, fmt.Sprintf("st.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if itemID != nil {
		where = append(where, fmt.Sprintf("st.item_id = $%d", idx))
		args = append(args, *itemID)
	}

	rows, err := q.Query(ctx, `
		SELECT st.item_id, i.name, i.base_uom,
		       st.issued_to_id AS vendor_id, v.name AS vendor_name,
		       COALESCE(iv.is_preferred, i.preferred_vendor_id = v.id, false) AS is_preferred,
		       COUNT(*)::int AS purchase_count,
		       COALESCE(SUM(st.quantity), 0) AS total_qty,
		       COALESCE(SUM(COALESCE(st.value, 0)), 0) AS total_spend,
		       COALESCE(SUM(CASE WHEN st.rate IS NULL THEN st.quantity ELSE 0 END), 0) AS unpriced_qty,
		       CASE WHEN SUM(CASE WHEN st.rate IS NOT NULL THEN st.quantity ELSE 0 END) > 0
		            THEN ROUND((SUM(CASE WHEN st.rate IS NOT NULL THEN st.value ELSE 0 END) / SUM(CASE WHEN st.rate IS NOT NULL THEN st.quantity ELSE 0 END))::numeric, 4)::float8
		            ELSE NULL END AS avg_rate,
		       MIN(st.rate)::float8 AS min_rate,
		       MAX(st.rate)::float8 AS max_rate,
		       iv.last_rate::float8,
		       MAX(st.server_timestamp) AS last_purchase_at
		FROM stock_transactions st
		JOIN items i ON i.id = st.item_id
		JOIN vendors v ON v.id = st.issued_to_id
		LEFT JOIN item_vendors iv ON iv.item_id = st.item_id AND iv.vendor_id = st.issued_to_id
		WHERE `+strings.Join(where, " AND ")+`
		GROUP BY st.item_id, i.name, i.base_uom, st.issued_to_id, v.name, iv.is_preferred, i.preferred_vendor_id, v.id, iv.last_rate
		ORDER BY i.name ASC, avg_rate ASC NULLS LAST, total_spend DESC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query vendor comparison: %w", err)
	}
	defer rows.Close()

	out := []VendorComparisonRow{}
	for rows.Next() {
		var row VendorComparisonRow
		if err := rows.Scan(
			&row.ItemID, &row.ItemName, &row.BaseUOM,
			&row.VendorID, &row.VendorName, &row.IsPreferred,
			&row.PurchaseCount, &row.TotalQty, &row.TotalSpend, &row.UnpricedQty,
			&row.AvgRate, &row.MinRate, &row.MaxRate, &row.LastRate, &row.LastPurchaseAt,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── #9 Reorder & Stock-Out Risk ──────────────────────────────────────────────

// QueryReorderStatus previously enumerated every (item, godown) pair where a
// reorder point existed — including godowns that had never stocked the item
// and had no rule configured for it. For a company with N godowns and M items
// that produced M×N rows of noise, most of them meaningless "0-qty, out of
// stock" alerts for secondary warehouses. The added predicate matches
// ListLowStock in ledger/repository.go and keeps only pairs that have a real
// relationship: a configured rule, existing stock_balance, or the default
// godown.
func (r *Repository) QueryReorderStatus(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, localToday time.Time, alertsOnly bool) ([]ReorderStatusRow, error) {
	since30 := localToday.AddDate(0, 0, -29)
	where := []string{
		"i.company_id = $1",
		"i.is_active = true",
		"cl.company_id = $1",
		"cl.active = true",
		"COALESCE(rr.alert_enabled, true) = true",
		"COALESCE(rr.reorder_point, i.reorder_point) > 0",
		"(rr.id IS NOT NULL OR sb.item_id IS NOT NULL OR cl.is_default = true)",
	}
	args := []any{companyID, since30, localToday}
	idx := 4
	if godownID != nil {
		where = append(where, fmt.Sprintf("cl.id = $%d", idx))
		args = append(args, *godownID)
	}
	if alertsOnly {
		where = append(where, "COALESCE(sb.qty_on_hand, 0) <= COALESCE(rr.reorder_point, i.reorder_point)")
	}

	rows, err := q.Query(ctx, `
		WITH usage30 AS (
			SELECT godown_id, item_id,
			       COALESCE(SUM(qty_issued - qty_returned), 0) AS net_issued_30d
			FROM daily_consumption
			WHERE company_id = $1 AND day >= $2 AND day <= $3
			GROUP BY godown_id, item_id
		)
		SELECT cl.id, cl.name, i.id, i.name, i.base_uom,
		       COALESCE(sb.qty_on_hand, 0) AS qty_on_hand,
		       COALESCE(rr.reorder_point, i.reorder_point) AS eff_reorder,
		       COALESCE(rr.max_level, i.max_level) AS eff_max,
		       COALESCE(rr.safety_stock, i.safety_stock) AS eff_safety,
		       COALESCE(rr.lead_time_days, i.lead_time_days) AS eff_lead,
		       GREATEST(0, COALESCE(u.net_issued_30d, 0) / 30.0) AS avg_daily_30d,
		       i.last_purchase_rate,
		       v.name AS preferred_vendor_name
		FROM items i
		CROSS JOIN company_locations cl
		LEFT JOIN reorder_rules rr ON rr.company_id = i.company_id AND rr.godown_id = cl.id AND rr.item_id = i.id
		LEFT JOIN stock_balance sb ON sb.company_id = i.company_id AND sb.godown_id = cl.id AND sb.item_id = i.id
		LEFT JOIN usage30 u ON u.godown_id = cl.id AND u.item_id = i.id
		LEFT JOIN vendors v ON v.id = i.preferred_vendor_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY (COALESCE(rr.reorder_point, i.reorder_point) - COALESCE(sb.qty_on_hand, 0)) DESC, cl.name ASC, i.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query reorder status: %w", err)
	}
	defer rows.Close()

	out := []ReorderStatusRow{}
	for rows.Next() {
		var row ReorderStatusRow
		if err := rows.Scan(
			&row.GodownID, &row.GodownName, &row.ItemID, &row.ItemName, &row.BaseUOM,
			&row.QtyOnHand, &row.ReorderPoint, &row.MaxLevel, &row.SafetyStock, &row.LeadTimeDays,
			&row.AvgDailyUsage30d, &row.LastPurchaseRate, &row.PreferredVendorName,
		); err != nil {
			return nil, err
		}
		row.AvgDailyUsage30d = round4(row.AvgDailyUsage30d)
		if row.AvgDailyUsage30d > 0 {
			doc := round2(row.QtyOnHand / row.AvgDailyUsage30d)
			row.DaysOfCover = &doc
		}
		if row.ReorderPoint > row.QtyOnHand {
			row.Deficit = round4(row.ReorderPoint - row.QtyOnHand)
		}
		target := row.ReorderPoint * 2
		if row.MaxLevel != nil && *row.MaxLevel > row.ReorderPoint {
			target = *row.MaxLevel
		}
		if row.QtyOnHand <= row.ReorderPoint || (row.DaysOfCover != nil && row.LeadTimeDays != nil && *row.DaysOfCover <= float64(*row.LeadTimeDays)) {
			if target > row.QtyOnHand {
				row.SuggestedOrderQty = round4(target - row.QtyOnHand)
			}
		}
		if row.SuggestedOrderQty > 0 && row.LastPurchaseRate != nil {
			c := round2(row.SuggestedOrderQty * *row.LastPurchaseRate)
			row.EstimatedOrderCost = &c
		}
		switch {
		case row.QtyOnHand <= 0:
			row.RiskStatus = "out_of_stock"
		case row.QtyOnHand <= row.ReorderPoint:
			row.RiskStatus = "below_reorder"
		case row.DaysOfCover != nil && row.LeadTimeDays != nil && *row.DaysOfCover <= float64(*row.LeadTimeDays):
			row.RiskStatus = "stockout_before_lead_time"
		default:
			row.RiskStatus = "healthy"
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── #10 Approvals Exception Report ───────────────────────────────────────────

func (r *Repository) QueryApprovals(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	godownID *int64,
	status string,
	reqType string,
	fromUTC, toExclusiveUTC time.Time,
) ([]ApprovalReportRow, error) {
	where := []string{
		"ar.company_id = $1",
		"ar.requested_at >= $2",
		"ar.requested_at < $3",
	}
	args := []any{companyID, fromUTC, toExclusiveUTC}
	idx := 4
	if godownID != nil {
		where = append(where, fmt.Sprintf("COALESCE(st.godown_id, sts.godown_id) = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if status != "" {
		where = append(where, fmt.Sprintf("ar.status = $%d", idx))
		args = append(args, status)
		idx++
	}
	if reqType != "" {
		where = append(where, fmt.Sprintf("ar.request_type = $%d", idx))
		args = append(args, reqType)
	}

	rows, err := q.Query(ctx, `
		SELECT ar.id, ar.request_type, ar.reference_type, ar.reference_id, ar.status,
		       ar.requested_by, COALESCE(NULLIF(req_u.full_name, ''), req_u.username), ar.requested_at,
		       CASE WHEN rev_u.user_id IS NOT NULL THEN COALESCE(NULLIF(rev_u.full_name, ''), rev_u.username) END,
		       ar.reviewed_at,
		       CASE WHEN ar.reviewed_at IS NOT NULL THEN ROUND((EXTRACT(EPOCH FROM (ar.reviewed_at - ar.requested_at)) / 3600.0)::numeric, 2)::float8 END,
		       ar.rejection_reason,
		       COALESCE(cl_st.name, cl_sts.name) AS godown_name,
		       i.name AS item_name,
		       st.quantity,
		       st.value
		FROM approval_requests ar
		JOIN company_users req_u ON req_u.user_id = ar.requested_by
		LEFT JOIN company_users rev_u ON rev_u.user_id = ar.reviewed_by
		LEFT JOIN stock_transactions st
		  ON ar.reference_type = 'stock_transaction'
		 AND st.company_id = $1
		 AND st.id = ar.reference_id
		LEFT JOIN items i ON i.id = st.item_id
		LEFT JOIN company_locations cl_st ON cl_st.id = st.godown_id
		LEFT JOIN stock_take_sessions sts
		  ON ar.reference_type = 'stock_take_session' AND sts.id = ar.reference_id AND sts.company_id = ar.company_id
		LEFT JOIN company_locations cl_sts ON cl_sts.id = sts.godown_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY CASE WHEN ar.status = 'pending' THEN 0 ELSE 1 END, ar.requested_at DESC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query approvals report: %w", err)
	}
	defer rows.Close()

	out := []ApprovalReportRow{}
	for rows.Next() {
		var row ApprovalReportRow
		if err := rows.Scan(
			&row.ID, &row.RequestType, &row.ReferenceType, &row.ReferenceID, &row.Status,
			&row.RequestedBy, &row.RequestedByName, &row.RequestedAt,
			&row.ReviewedByName, &row.ReviewedAt, &row.LatencyHours, &row.RejectionReason,
			&row.GodownName, &row.ItemName, &row.Quantity, &row.Value,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── Person Consumption Report ────────────────────────────────────────────────

func (r *Repository) GetPersonIDByUserID(_ context.Context, _ db.DBTX, _ int64, userID uuid.UUID) (*uuid.UUID, error) {
	uid := userID
	return &uid, nil
}

// ── Person Consumption Report ────────────────────────────────────────────────

func (r *Repository) QueryByPerson(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	godownID *int64,
	personID, costCenterID, itemID *uuid.UUID,
	fromUTC, toExclusiveUTC time.Time,
) ([]PersonConsumptionRow, error) {
	where := []string{
		"st.company_id = $1",
		"st.issued_to_type = 'person'",
		"st.issued_to_id IS NOT NULL",
		"st.txn_type IN ('issue', 'return')",
		"st.reversal_of IS NULL",
		"st.server_timestamp >= $2",
		"st.server_timestamp < $3",
		"NOT EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id)",
	}
	args := []any{companyID, fromUTC, toExclusiveUTC}
	idx := 4
	if godownID != nil {
		where = append(where, fmt.Sprintf("st.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if personID != nil {
		where = append(where, fmt.Sprintf("st.issued_to_id = $%d", idx))
		args = append(args, *personID)
		idx++
	}
	if costCenterID != nil {
		where = append(where, fmt.Sprintf("st.cost_center_id = $%d", idx))
		args = append(args, *costCenterID)
		idx++
	}
	if itemID != nil {
		where = append(where, fmt.Sprintf("st.item_id = $%d", idx))
		args = append(args, *itemID)
	}

	rows, err := q.Query(ctx, `
		SELECT u.user_id,
		       COALESCE(NULLIF(u.full_name, ''), u.username),
		       ce.employee_code,
		       COALESCE(MAX(cc.name), MAX(cr.role_name)),
		       st.item_id, i.name, i.base_uom,
		       COUNT(*) FILTER (WHERE st.txn_type = 'issue')::int AS issue_count,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' THEN st.quantity ELSE 0 END), 0) AS qty_issued,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'return' THEN st.quantity ELSE 0 END), 0) AS qty_returned,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' THEN st.quantity ELSE -st.quantity END), 0) AS net_qty,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' THEN COALESCE(st.value, 0) ELSE -COALESCE(st.value, 0) END), 0) AS net_val,
		       COALESCE(SUM(CASE WHEN st.value IS NULL THEN (CASE WHEN st.txn_type = 'issue' THEN st.quantity ELSE -st.quantity END) ELSE 0 END), 0) AS unpriced_qty,
		       MAX(st.server_timestamp) FILTER (WHERE st.txn_type = 'issue') AS last_issued_at
		FROM stock_transactions st
		JOIN company_users u ON u.user_id = st.issued_to_id
		LEFT JOIN company_employees ce ON ce.company_id = st.company_id AND ce.user_id = st.issued_to_id
		LEFT JOIN company_roles cr ON cr.role_id = ce.role_id
		LEFT JOIN cost_centers cc ON cc.id = st.cost_center_id
		JOIN items i ON i.id = st.item_id
		WHERE `+strings.Join(where, " AND ")+`
		GROUP BY u.user_id, u.full_name, u.username, ce.employee_code, st.item_id, i.name, i.base_uom
		ORDER BY net_val DESC, net_qty DESC, COALESCE(NULLIF(u.full_name, ''), u.username) ASC, i.name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("query by person: %w", err)
	}
	defer rows.Close()

	out := []PersonConsumptionRow{}
	for rows.Next() {
		var row PersonConsumptionRow
		if err := rows.Scan(
			&row.PersonID, &row.PersonName, &row.EmployeeCode, &row.CostCenterName,
			&row.ItemID, &row.ItemName, &row.BaseUOM,
			&row.IssueCount, &row.QtyIssued, &row.QtyReturned, &row.NetQty, &row.NetValue,
			&row.UnpricedQty, &row.LastIssuedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (r *Repository) QueryByPersonTimeline(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	granularity string,
	tz string,
	godownID *int64,
	personID, itemID *uuid.UUID,
	fromUTC, toExclusiveUTC time.Time,
) ([]PersonPeriodRow, error) {
	truncUnit := "day"
	fmtMask := "YYYY-MM-DD"
	if granularity == "monthly" {
		truncUnit = "month"
		fmtMask = "YYYY-MM"
	}

	where := []string{
		"st.company_id = $1",
		"st.issued_to_type = 'person'",
		"st.issued_to_id IS NOT NULL",
		"st.txn_type IN ('issue', 'return')",
		"st.reversal_of IS NULL",
		"st.server_timestamp >= $2",
		"st.server_timestamp < $3",
		"NOT EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id)",
	}
	args := []any{companyID, fromUTC, toExclusiveUTC, tz}
	idx := 5
	if godownID != nil {
		where = append(where, fmt.Sprintf("st.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if personID != nil {
		where = append(where, fmt.Sprintf("st.issued_to_id = $%d", idx))
		args = append(args, *personID)
		idx++
	}
	if itemID != nil {
		where = append(where, fmt.Sprintf("st.item_id = $%d", idx))
		args = append(args, *itemID)
	}

	sql := fmt.Sprintf(`
		SELECT to_char(date_trunc('%s', st.server_timestamp AT TIME ZONE $4), '%s') AS period,
		       COUNT(*) FILTER (WHERE st.txn_type = 'issue')::int AS issue_count,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' THEN st.quantity ELSE 0 END), 0) AS qty_issued,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'return' THEN st.quantity ELSE 0 END), 0) AS qty_returned,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' THEN st.quantity ELSE -st.quantity END), 0) AS net_qty,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' THEN COALESCE(st.value, 0) ELSE -COALESCE(st.value, 0) END), 0) AS net_val
		FROM stock_transactions st
		WHERE %s
		GROUP BY 1
		ORDER BY 1 ASC
	`, truncUnit, fmtMask, strings.Join(where, " AND "))

	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query by person timeline: %w", err)
	}
	defer rows.Close()

	out := []PersonPeriodRow{}
	for rows.Next() {
		var row PersonPeriodRow
		if err := rows.Scan(
			&row.Period, &row.IssueCount,
			&row.QtyIssued, &row.QtyReturned, &row.NetQty, &row.NetValue,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// ── Batch Traceability Report (BATCH-112) ────────────────────────────────────

func (r *Repository) QueryByBatch(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	godownID *int64,
	itemID *uuid.UUID,
	batchNo string,
	fromUTC, toExclusiveUTC time.Time,
	fromDate, toDate time.Time,
) ([]BatchSummaryRow, []BatchTrailRow, []BatchOutputRow, error) {
	where := []string{
		"st.company_id = $1",
		"st.batch_no IS NOT NULL",
		"st.server_timestamp >= $2",
		"st.server_timestamp < $3",
	}
	args := []any{companyID, fromUTC, toExclusiveUTC}
	idx := 4
	if godownID != nil {
		where = append(where, fmt.Sprintf("st.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if itemID != nil {
		where = append(where, fmt.Sprintf("st.item_id = $%d", idx))
		args = append(args, *itemID)
		idx++
	}
	if batchNo != "" {
		where = append(where, fmt.Sprintf("st.batch_no ILIKE $%d", idx))
		args = append(args, strings.ToUpper(batchNo)+"%")
	}
	whereSQL := strings.Join(where, " AND ")

	sumRows, err := q.Query(ctx, `
		SELECT st.batch_no, st.item_id, i.name, i.base_uom,
		       COUNT(*)::int AS txn_count,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'issue' AND st.reversal_of IS NULL AND NOT EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id) THEN st.quantity ELSE 0 END), 0) AS qty_issued,
		       COALESCE(SUM(CASE WHEN st.txn_type = 'return' AND st.reversal_of IS NULL AND NOT EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id) THEN st.quantity ELSE 0 END), 0) AS qty_returned,
		       COALESCE(SUM(CASE WHEN st.reversal_of IS NULL AND NOT EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id)
		                         THEN (CASE WHEN st.txn_type = 'issue' THEN st.quantity WHEN st.txn_type = 'return' THEN -st.quantity ELSE 0 END) ELSE 0 END), 0) AS net_qty,
		       COALESCE(SUM(CASE WHEN st.reversal_of IS NULL AND NOT EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id)
		                         THEN (CASE WHEN st.txn_type = 'issue' THEN COALESCE(st.value, 0) WHEN st.txn_type = 'return' THEN -COALESCE(st.value, 0) ELSE 0 END) ELSE 0 END), 0) AS net_val,
		       COALESCE(SUM(CASE WHEN st.reversal_of IS NULL AND NOT EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id) AND st.value IS NULL
		                         THEN (CASE WHEN st.txn_type = 'issue' THEN st.quantity WHEN st.txn_type = 'return' THEN -st.quantity ELSE 0 END) ELSE 0 END), 0) AS unpriced_qty,
		       COUNT(DISTINCT st.issued_to_id) FILTER (WHERE st.issued_to_id IS NOT NULL)::int AS recipients_count,
		       MIN(st.server_timestamp) AS first_issued_at,
		       MAX(st.server_timestamp) AS last_issued_at
		FROM stock_transactions st
		JOIN items i ON i.id = st.item_id
		WHERE `+whereSQL+`
		GROUP BY st.batch_no, st.item_id, i.name, i.base_uom
		ORDER BY last_issued_at DESC, st.batch_no ASC, i.name ASC
	`, args...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query batch summary: %w", err)
	}
	defer sumRows.Close()

	summary := []BatchSummaryRow{}
	for sumRows.Next() {
		var row BatchSummaryRow
		if err := sumRows.Scan(
			&row.BatchNo, &row.ItemID, &row.ItemName, &row.BaseUOM,
			&row.TxnCount, &row.QtyIssued, &row.QtyReturned, &row.NetQty, &row.NetValue,
			&row.UnpricedQty, &row.RecipientsCount, &row.FirstIssuedAt, &row.LastIssuedAt,
		); err != nil {
			return nil, nil, nil, err
		}
		summary = append(summary, row)
	}
	if err := sumRows.Err(); err != nil {
		return nil, nil, nil, err
	}

	trailRows, err := q.Query(ctx, `
		SELECT st.id, st.batch_no, st.godown_id, cl.name, st.item_id, i.name,
		       st.txn_type, st.quantity, st.uom, st.value,
		       st.issued_to_type, st.issued_to_name, st.reference_no,
		       EXISTS (SELECT 1 FROM stock_transactions r WHERE r.company_id = $1 AND r.reversal_of = st.id) AS is_reversed,
		       st.server_timestamp
		FROM stock_transactions st
		JOIN company_locations cl ON cl.id = st.godown_id
		JOIN items i ON i.id = st.item_id
		WHERE `+whereSQL+`
		ORDER BY st.server_timestamp DESC
		LIMIT 500
	`, args...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query batch trail: %w", err)
	}
	defer trailRows.Close()

	trail := []BatchTrailRow{}
	for trailRows.Next() {
		var row BatchTrailRow
		if err := trailRows.Scan(
			&row.TxnID, &row.BatchNo, &row.GodownID, &row.GodownName, &row.ItemID, &row.ItemName,
			&row.TxnType, &row.Quantity, &row.UOM, &row.Value,
			&row.IssuedToType, &row.IssuedToName, &row.ReferenceNo,
			&row.IsReversed, &row.ServerTimestamp,
		); err != nil {
			return nil, nil, nil, err
		}
		trail = append(trail, row)
	}
	if err := trailRows.Err(); err != nil {
		return nil, nil, nil, err
	}

	// Production outputs tied to the same batch, filtered by entry_date
	// (which is the plant-local business day, unlike stock_transactions
	// which are filtered by server_timestamp UTC).
	outWhere := []string{
		"oe.company_id = $1",
		"oe.batch_no IS NOT NULL",
		"oe.entry_date >= $2",
		"oe.entry_date <= $3",
	}
	outArgs := []any{companyID, fromDate, toDate}
	if batchNo != "" {
		outWhere = append(outWhere, "oe.batch_no ILIKE $4")
		outArgs = append(outArgs, strings.ToUpper(batchNo)+"%")
	}

	outRows, err := q.Query(ctx, `
		SELECT oe.id, oe.batch_no, oe.line_id, cc.name,
		       to_char(oe.entry_date, 'YYYY-MM-DD'), oe.shift, oe.style_code,
		       oe.quantity_produced, oe.quantity_rejected
		FROM output_entries oe
		JOIN cost_centers cc ON cc.id = oe.line_id
		WHERE `+strings.Join(outWhere, " AND ")+`
		ORDER BY oe.entry_date DESC, oe.created_at DESC
		LIMIT 200
	`, outArgs...)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query batch output: %w", err)
	}
	defer outRows.Close()

	outputs := []BatchOutputRow{}
	for outRows.Next() {
		var row BatchOutputRow
		if err := outRows.Scan(
			&row.EntryID, &row.BatchNo, &row.LineID, &row.LineName,
			&row.EntryDate, &row.Shift, &row.StyleCode,
			&row.QuantityProduced, &row.QuantityRejected,
		); err != nil {
			return nil, nil, nil, err
		}
		outputs = append(outputs, row)
	}
	return summary, trail, outputs, outRows.Err()
}

// ── Missing-Price Honesty Audit ──────────────────────────────────────────────

func (r *Repository) QueryMissingPrices(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, localToday time.Time) ([]MissingPriceRow, error) {
	since30 := localToday.AddDate(0, 0, -29)
	args := []any{companyID, since30, localToday}
	godownFilterSB := ""
	godownFilterDC := ""
	// When scoped to one godown, drop items that have no presence in that godown
	// and no unpriced consumption in that godown — otherwise the count reports
	// items that are missing prices globally but irrelevant to the selected store.
	godownHaveActivity := ""
	if godownID != nil {
		args = append(args, *godownID)
		godownFilterSB = " AND sb.godown_id = $4"
		godownFilterDC = " AND dc.godown_id = $4"
		godownHaveActivity = " AND (COALESCE(b.qty_on_hand, 0) > 0 OR COALESCE(c.unpriced_30d, 0) > 0)"
	}

	sql := fmt.Sprintf(`
		WITH bal AS (
			SELECT sb.item_id,
			       COALESCE(SUM(sb.qty_on_hand), 0) AS qty_on_hand,
			       COALESCE(SUM(CASE WHEN sb.qty_on_hand > 0 AND sb.value_on_hand = 0 THEN sb.qty_on_hand ELSE 0 END), 0) AS unpriced_bal
			FROM stock_balance sb
			WHERE sb.company_id = $1 %s
			GROUP BY sb.item_id
		),
		cons AS (
			SELECT dc.item_id,
			       COALESCE(SUM(dc.unpriced_qty_issued - dc.unpriced_qty_returned + dc.unpriced_qty_adjusted), 0) AS unpriced_30d
			FROM daily_consumption dc
			WHERE dc.company_id = $1 AND dc.day >= $2 AND dc.day <= $3 %s
			GROUP BY dc.item_id
		)
		SELECT i.id, i.name, i.sku, i.base_uom,
		       COALESCE(b.qty_on_hand, 0),
		       COALESCE(c.unpriced_30d, 0),
		       i.last_received_at, i.last_issued_at
		FROM items i
		LEFT JOIN bal b ON b.item_id = i.id
		LEFT JOIN cons c ON c.item_id = i.id
		WHERE i.company_id = $1
		  AND i.is_active = true
		  %s
		  AND (
		      (i.moving_avg_rate IS NULL AND i.last_purchase_rate IS NULL)
		      OR COALESCE(b.unpriced_bal, 0) > 0
		      OR COALESCE(c.unpriced_30d, 0) > 0
		  )
		ORDER BY (COALESCE(b.qty_on_hand, 0) + COALESCE(c.unpriced_30d, 0)) DESC, i.name ASC
	`, godownFilterSB, godownFilterDC, godownHaveActivity)

	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query missing prices: %w", err)
	}
	defer rows.Close()

	out := []MissingPriceRow{}
	for rows.Next() {
		var row MissingPriceRow
		if err := rows.Scan(
			&row.ItemID, &row.ItemName, &row.SKU, &row.BaseUOM,
			&row.QtyOnHand, &row.UnpricedConsumed30,
			&row.LastReceivedAt, &row.LastIssuedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
