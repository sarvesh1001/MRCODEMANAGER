package reports

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func writeCSV(w http.ResponseWriter, filename string, headers []string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	cw := csv.NewWriter(w)
	_ = cw.Write(headers)
	for _, row := range rows {
		safe := make([]string, len(row))
		for i, cell := range row {
			safe[i] = sanitizeCSVCell(cell)
		}
		_ = cw.Write(safe)
	}
	cw.Flush()
}

// sanitizeCSVCell prevents CSV/Excel formula injection (=, +, -, @, tab, CR).
func sanitizeCSVCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		// Allow negative numbers like "-12.50" without quoting them as formulas.
		if s[0] == '-' && len(s) > 1 && s[1] >= '0' && s[1] <= '9' {
			return s
		}
		return "'" + s
	}
	return s
}

func fStr(v float64) string { return fmt.Sprintf("%.4f", v) }
func mStr(v float64) string { return fmt.Sprintf("%.2f", v) }
func iStr(v int64) string   { return fmt.Sprintf("%d", v) }
func intStr(v int) string   { return fmt.Sprintf("%d", v) }
func pStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
func pfStr(p *float64) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%.4f", *p)
}
func pmStr(p *float64) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%.2f", *p)
}
func piStr(p *int) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%d", *p)
}
func bStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}
func tStr(p *time.Time) string {
	if p == nil {
		return ""
	}
	return p.UTC().Format(time.RFC3339)
}

func ExportLeakCSV(w http.ResponseWriter, rpt *LeakReport) {
	headers := []string{"source", "godown_id", "godown_name", "item_id", "item_name", "base_uom", "reason_code", "event_count", "loss_qty", "loss_value", "gain_qty", "gain_value", "unpriced_qty"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			it.Source, iStr(it.GodownID), it.GodownName, it.ItemID.String(), it.ItemName,
			it.BaseUOM, it.ReasonCode, intStr(it.EventCount), fStr(it.LossQty), mStr(it.LossValue),
			fStr(it.GainQty), mStr(it.GainValue), fStr(it.UnpricedQty),
		})
	}
	writeCSV(w, fmt.Sprintf("leak-report-%s-to-%s.csv", rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportConsumptionPerUnitCSV(w http.ResponseWriter, rpt *ConsumptionPerUnitReport) {
	headers := []string{"line_id", "line_name", "item_id", "item_name", "item_class", "base_uom", "total_produced", "net_consumed_qty", "net_consumed_value", "unpriced_qty", "qty_per_unit_produced", "cost_per_unit_produced"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			it.LineID.String(), it.LineName, it.ItemID.String(), it.ItemName, it.ItemClass, it.BaseUOM,
			iStr(it.TotalProduced), fStr(it.NetConsumedQty), mStr(it.NetConsumedValue), fStr(it.UnpricedQty),
			pfStr(it.QtyPerUnitProduced), pmStr(it.CostPerUnitProduced),
		})
	}
	writeCSV(w, fmt.Sprintf("consumption-per-unit-%s-to-%s.csv", rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportValuationCSV(w http.ResponseWriter, rpt *ValuationReport) {
	headers := []string{"godown_id", "godown_name", "item_id", "item_name", "sku", "category", "item_type", "item_class", "base_uom", "qty_on_hand", "moving_avg_rate", "last_purchase_rate", "value_on_hand", "is_unpriced", "last_received_at", "last_issued_at"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			iStr(it.GodownID), it.GodownName, it.ItemID.String(), it.ItemName, pStr(it.SKU), pStr(it.CategoryName),
			it.ItemType, it.ItemClass, it.BaseUOM, fStr(it.QtyOnHand), pfStr(it.MovingAvgRate), pfStr(it.LastPurchaseRate),
			mStr(it.ValueOnHand), bStr(it.IsUnpriced), tStr(it.LastReceivedAt), tStr(it.LastIssuedAt),
		})
	}
	writeCSV(w, fmt.Sprintf("stock-valuation-%s.csv", time.Now().UTC().Format("2006-01-02")), headers, rows)
}

func ExportConsumptionCSV(w http.ResponseWriter, rpt *ConsumptionReport) {
	headers := []string{"period", "godown_id", "godown_name", "cost_center_name", "item_id", "item_name", "category", "base_uom", "qty_issued", "qty_returned", "qty_adjusted", "net_qty", "value_issued", "value_returned", "value_adjusted", "net_value", "unpriced_net_qty"}
	rows := make([][]string, 0, len(rpt.Rows))
	for _, it := range rpt.Rows {
		rows = append(rows, []string{
			it.Period, iStr(it.GodownID), it.GodownName, pStr(it.CostCenterName), it.ItemID.String(),
			it.ItemName, pStr(it.CategoryName), it.BaseUOM,
			fStr(it.QtyIssued), fStr(it.QtyReturned), fStr(it.QtyAdjusted), fStr(it.NetQty),
			mStr(it.ValueIssued), mStr(it.ValueReturned), mStr(it.ValueAdjusted), mStr(it.NetValue),
			fStr(it.UnpricedNetQty),
		})
	}
	writeCSV(w, fmt.Sprintf("consumption-%s-%s-to-%s.csv", rpt.Granularity, rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportDeadstockCSV(w http.ResponseWriter, rpt *DeadstockReport) {
	headers := []string{"godown_id", "godown_name", "item_id", "item_name", "category", "base_uom", "qty_on_hand", "value_on_hand", "is_unpriced", "last_issued_at", "last_received_at", "days_since_last_issue"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			iStr(it.GodownID), it.GodownName, it.ItemID.String(), it.ItemName, pStr(it.CategoryName),
			it.BaseUOM, fStr(it.QtyOnHand), mStr(it.ValueOnHand), bStr(it.IsUnpriced),
			tStr(it.LastIssuedAt), tStr(it.LastReceivedAt), intStr(it.DaysSinceLastIssue),
		})
	}
	writeCSV(w, fmt.Sprintf("deadstock-%ddays.csv", rpt.ThresholdDays), headers, rows)
}

func ExportABCConsumptionCSV(w http.ResponseWriter, rpt *ABCConsumptionReport) {
	headers := []string{"rank", "abc_class", "item_id", "item_name", "category", "item_class", "base_uom", "net_qty", "net_value", "unpriced_qty", "share_pct", "cumulative_pct"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			intStr(it.Rank), it.ABCClass, it.ItemID.String(), it.ItemName, pStr(it.CategoryName), it.ItemClass,
			it.BaseUOM, fStr(it.NetQty), mStr(it.NetValue), fStr(it.UnpricedQty), mStr(it.SharePct), mStr(it.CumulativePct),
		})
	}
	writeCSV(w, fmt.Sprintf("abc-consumption-%s-to-%s.csv", rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportStockMovementCSV(w http.ResponseWriter, rpt *StockMovementReport) {
	headers := []string{"godown_id", "godown_name", "item_id", "item_name", "base_uom", "opening_qty", "opening_value", "receipt_qty", "receipt_value", "transfer_in_qty", "return_qty", "issue_qty", "issue_value", "transfer_out_qty", "adj_net_qty", "adj_net_value", "closing_qty", "closing_value", "unpriced_txn_qty"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			iStr(it.GodownID), it.GodownName, it.ItemID.String(), it.ItemName, it.BaseUOM,
			fStr(it.OpeningQty), mStr(it.OpeningValue), fStr(it.ReceiptQty), mStr(it.ReceiptValue),
			fStr(it.TransferInQty), fStr(it.ReturnQty), fStr(it.IssueQty), mStr(it.IssueValue),
			fStr(it.TransferOutQty), fStr(it.AdjNetQty), mStr(it.AdjNetValue),
			fStr(it.ClosingQty), mStr(it.ClosingValue), fStr(it.UnpricedTxnQty),
		})
	}
	writeCSV(w, fmt.Sprintf("stock-movement-%s-to-%s.csv", rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportVendorComparisonCSV(w http.ResponseWriter, rpt *VendorComparisonReport) {
	headers := []string{"item_id", "item_name", "base_uom", "vendor_id", "vendor_name", "is_preferred", "purchase_count", "total_qty", "total_spend", "unpriced_qty", "avg_rate", "min_rate", "max_rate", "last_rate", "variance_vs_best_pct", "last_purchase_at"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			it.ItemID.String(), it.ItemName, it.BaseUOM, it.VendorID.String(), it.VendorName, bStr(it.IsPreferred),
			intStr(it.PurchaseCount), fStr(it.TotalQty), mStr(it.TotalSpend), fStr(it.UnpricedQty),
			pfStr(it.AvgRate), pfStr(it.MinRate), pfStr(it.MaxRate), pfStr(it.LastRate),
			pmStr(it.VarianceVsBestPct), tStr(it.LastPurchaseAt),
		})
	}
	writeCSV(w, fmt.Sprintf("vendor-comparison-%s-to-%s.csv", rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportReorderStatusCSV(w http.ResponseWriter, rpt *ReorderStatusReport) {
	headers := []string{"risk_status", "godown_id", "godown_name", "item_id", "item_name", "base_uom", "qty_on_hand", "reorder_point", "max_level", "safety_stock", "lead_time_days", "avg_daily_usage_30d", "days_of_cover", "deficit", "suggested_order_qty", "last_purchase_rate", "estimated_order_cost", "preferred_vendor_name"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			it.RiskStatus, iStr(it.GodownID), it.GodownName, it.ItemID.String(), it.ItemName, it.BaseUOM,
			fStr(it.QtyOnHand), fStr(it.ReorderPoint), pfStr(it.MaxLevel), pfStr(it.SafetyStock),
			piStr(it.LeadTimeDays), fStr(it.AvgDailyUsage30d), pmStr(it.DaysOfCover), fStr(it.Deficit),
			fStr(it.SuggestedOrderQty), pfStr(it.LastPurchaseRate), pmStr(it.EstimatedOrderCost),
			pStr(it.PreferredVendorName),
		})
	}
	writeCSV(w, fmt.Sprintf("reorder-status-%s.csv", time.Now().UTC().Format("2006-01-02")), headers, rows)
}

func ExportApprovalsCSV(w http.ResponseWriter, rpt *ApprovalsReport) {
	headers := []string{"id", "request_type", "reference_type", "reference_id", "status", "requested_by", "requested_at", "reviewed_by", "reviewed_at", "latency_hours", "godown_name", "item_name", "quantity", "value", "rejection_reason"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			it.ID.String(), it.RequestType, it.ReferenceType, it.ReferenceID.String(), it.Status,
			it.RequestedByName, it.RequestedAt.UTC().Format(time.RFC3339),
			pStr(it.ReviewedByName), tStr(it.ReviewedAt), pmStr(it.LatencyHours),
			pStr(it.GodownName), pStr(it.ItemName), pfStr(it.Quantity), pmStr(it.Value),
			pStr(it.RejectionReason),
		})
	}
	writeCSV(w, fmt.Sprintf("approvals-report-%s-to-%s.csv", rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportByPersonCSV(w http.ResponseWriter, rpt *PersonConsumptionReport) {
	headers := []string{"person_id", "person_name", "employee_code", "cost_center_name", "item_id", "item_name", "base_uom", "issue_count", "qty_issued", "qty_returned", "net_qty", "net_value", "unpriced_qty", "last_issued_at"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			it.PersonID.String(), it.PersonName, pStr(it.EmployeeCode), pStr(it.CostCenterName),
			it.ItemID.String(), it.ItemName, it.BaseUOM, intStr(it.IssueCount),
			fStr(it.QtyIssued), fStr(it.QtyReturned), fStr(it.NetQty), mStr(it.NetValue),
			fStr(it.UnpricedQty), tStr(it.LastIssuedAt),
		})
	}
	writeCSV(w, fmt.Sprintf("person-consumption-%s-to-%s.csv", rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportByBatchCSV(w http.ResponseWriter, rpt *BatchTraceReport) {
	headers := []string{"txn_id", "batch_no", "godown_id", "godown_name", "item_id", "item_name", "txn_type", "quantity", "uom", "value", "issued_to_type", "issued_to_name", "reference_no", "is_reversed", "server_timestamp"}
	rows := make([][]string, 0, len(rpt.Trail))
	for _, it := range rpt.Trail {
		rows = append(rows, []string{
			it.TxnID.String(), it.BatchNo, iStr(it.GodownID), it.GodownName, it.ItemID.String(), it.ItemName,
			it.TxnType, fStr(it.Quantity), it.UOM, pmStr(it.Value), pStr(it.IssuedToType), pStr(it.IssuedToName),
			pStr(it.ReferenceNo), bStr(it.IsReversed), it.ServerTimestamp.UTC().Format(time.RFC3339),
		})
	}
	suffix := strings.ToUpper(strings.TrimSpace(rpt.BatchNo))
	if suffix == "" {
		suffix = "all"
	}
	writeCSV(w, fmt.Sprintf("batch-trace-%s-%s-to-%s.csv", suffix, rpt.Range.From, rpt.Range.To), headers, rows)
}

func ExportMissingPricesCSV(w http.ResponseWriter, rpt *MissingPriceReport) {
	headers := []string{"item_id", "item_name", "sku", "base_uom", "qty_on_hand", "unpriced_consumed_30d", "last_received_at", "last_issued_at"}
	rows := make([][]string, 0, len(rpt.Items))
	for _, it := range rpt.Items {
		rows = append(rows, []string{
			it.ItemID.String(), it.ItemName, pStr(it.SKU), it.BaseUOM,
			fStr(it.QtyOnHand), fStr(it.UnpricedConsumed30),
			tStr(it.LastReceivedAt), tStr(it.LastIssuedAt),
		})
	}
	writeCSV(w, fmt.Sprintf("missing-prices-%s.csv", time.Now().UTC().Format("2006-01-02")), headers, rows)
}
