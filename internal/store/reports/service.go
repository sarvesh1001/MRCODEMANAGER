package reports

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const (
	// reportReadTimeout is a per-request upper bound on report queries. Reports
	// fan out over large joins and can be misused (e.g. year-wide ranges) —
	// 15s is generous for a store-scale company and cheap insurance against
	// slow queries pinning a read-pool connection indefinitely. Callers that
	// genuinely need longer can pass an outer context; whichever deadline is
	// shorter wins.
	reportReadTimeout = 15 * time.Second

	// maxReportRangeDays caps user-supplied from/to so a single request cannot
	// force a full-table scan against years of history. 366 days = a full
	// calendar year including leap-day.
	maxReportRangeDays = 366
)

type Service struct {
	db   *db.Client
	repo *Repository
}

func NewService(dbClient *db.Client, repo *Repository) *Service {
	return &Service{db: dbClient, repo: repo}
}

// readCtx applies the standard report read timeout. Every public report method
// calls this once at the top and defers cancel.
func (s *Service) readCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, reportReadTimeout)
}

type resolvedRange struct {
	dr             DateRange
	fromDate       time.Time
	toDate         time.Time
	fromUTC        time.Time
	toExclusiveUTC time.Time
	localToday     time.Time
}

func (s *Service) resolveRange(ctx context.Context, companyID int64, fromStr, toStr string) (*resolvedRange, error) {
	tz, loc := s.repo.GetCompanyTimezone(ctx, s.db.ReadDBTX(), companyID)
	nowLocal := time.Now().In(loc)
	localToday := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, time.UTC)

	toDate := localToday
	if strings.TrimSpace(toStr) != "" {
		d, err := time.Parse("2006-01-02", strings.TrimSpace(toStr))
		if err != nil {
			return nil, apperr.Validation("INVALID_TO", "to must be YYYY-MM-DD")
		}
		toDate = d
	}

	fromDate := toDate.AddDate(0, 0, -29)
	if strings.TrimSpace(fromStr) != "" {
		d, err := time.Parse("2006-01-02", strings.TrimSpace(fromStr))
		if err != nil {
			return nil, apperr.Validation("INVALID_FROM", "from must be YYYY-MM-DD")
		}
		fromDate = d
	}
	if fromDate.After(toDate) {
		return nil, apperr.Validation("INVALID_DATE_RANGE", "from must be <= to")
	}
	if toDate.Sub(fromDate) > maxReportRangeDays*24*time.Hour {
		return nil, apperr.Validation("INVALID_DATE_RANGE",
			fmt.Sprintf("date range must not exceed %d days", maxReportRangeDays))
	}

	fromLocal := time.Date(fromDate.Year(), fromDate.Month(), fromDate.Day(), 0, 0, 0, 0, loc)
	toExclusiveLocal := time.Date(toDate.Year(), toDate.Month(), toDate.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1)

	return &resolvedRange{
		dr: DateRange{
			From:     fromDate.Format("2006-01-02"),
			To:       toDate.Format("2006-01-02"),
			Timezone: tz,
		},
		fromDate:       fromDate,
		toDate:         toDate,
		fromUTC:        fromLocal.UTC(),
		toExclusiveUTC: toExclusiveLocal.UTC(),
		localToday:     localToday,
	}, nil
}

// #1 Leak / Shrinkage Report
func (s *Service) LeakReport(ctx context.Context, companyID int64, godownID *int64, fromStr, toStr string) (*LeakReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	enabled, err := s.repo.IsPlanFeatureEnabled(ctx, s.db.ReadDBTX(), companyID, "leak_report")
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrFeatureNotInPlan
	}
	rng, err := s.resolveRange(ctx, companyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.QueryLeakItems(ctx, s.db.ReadDBTX(), companyID, godownID, rng.fromUTC, rng.toExclusiveUTC)
	if err != nil {
		return nil, err
	}

	rpt := &LeakReport{Range: rng.dr, Items: items}
	reasonMap := map[string]*LeakReasonSummary{}
	unpricedItems := map[uuid.UUID]bool{}
	var totalQty float64
	var unpricedQty float64

	for _, it := range items {
		rpt.TotalLossQty += it.LossQty
		rpt.TotalLossValue += it.LossValue
		rpt.TotalGainQty += it.GainQty
		rpt.TotalGainValue += it.GainValue

		absQty := it.LossQty + it.GainQty
		totalQty += absQty
		unpricedQty += it.UnpricedQty
		if it.UnpricedQty > 0 {
			unpricedItems[it.ItemID] = true
		}

		rs, ok := reasonMap[it.ReasonCode]
		if !ok {
			rs = &LeakReasonSummary{ReasonCode: it.ReasonCode}
			reasonMap[it.ReasonCode] = rs
		}
		rs.EventCount += it.EventCount
		rs.LossQty += it.LossQty
		rs.LossValue += it.LossValue
		rs.GainQty += it.GainQty
		rs.GainValue += it.GainValue
		rs.UnpricedQty += it.UnpricedQty
	}

	rpt.TotalLossQty = round4(rpt.TotalLossQty)
	rpt.TotalLossValue = round2(rpt.TotalLossValue)
	rpt.TotalGainQty = round4(rpt.TotalGainQty)
	rpt.TotalGainValue = round2(rpt.TotalGainValue)
	rpt.NetLeakValue = round2(rpt.TotalLossValue - rpt.TotalGainValue)
	rpt.Pricing = buildPricingHonesty(totalQty, unpricedQty, len(unpricedItems))

	for _, rs := range reasonMap {
		rs.LossQty = round4(rs.LossQty)
		rs.LossValue = round2(rs.LossValue)
		rs.GainQty = round4(rs.GainQty)
		rs.GainValue = round2(rs.GainValue)
		rs.UnpricedQty = round4(rs.UnpricedQty)
		rpt.ByReason = append(rpt.ByReason, *rs)
	}
	sort.Slice(rpt.ByReason, func(i, j int) bool {
		return rpt.ByReason[i].LossValue > rpt.ByReason[j].LossValue
	})
	if rpt.ByReason == nil {
		rpt.ByReason = []LeakReasonSummary{}
	}
	return rpt, nil
}

// #2 Consumption Per Unit Produced
func (s *Service) ConsumptionPerUnitReport(ctx context.Context, companyID int64, godownID *int64, lineID *uuid.UUID, fromStr, toStr string) (*ConsumptionPerUnitReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	rng, err := s.resolveRange(ctx, companyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	lines, items, err := s.repo.QueryConsumptionPerUnit(ctx, s.db.ReadDBTX(), companyID, godownID, lineID, rng.fromDate, rng.toDate)
	if err != nil {
		return nil, err
	}

	rpt := &ConsumptionPerUnitReport{Range: rng.dr, Lines: lines, Items: items}
	for _, l := range lines {
		rpt.TotalProduced += l.TotalProduced
		rpt.TotalRejected += l.TotalRejected
	}
	var totalQty, unpricedQty float64
	unpricedItems := map[uuid.UUID]bool{}
	for _, it := range items {
		rpt.TotalValue += it.NetConsumedValue
		if it.NetConsumedQty > 0 {
			totalQty += it.NetConsumedQty
		}
		if it.UnpricedQty > 0 {
			unpricedQty += it.UnpricedQty
			unpricedItems[it.ItemID] = true
		}
	}
	rpt.TotalValue = round2(rpt.TotalValue)
	rpt.Pricing = buildPricingHonesty(totalQty, unpricedQty, len(unpricedItems))
	return rpt, nil
}

// #3 Stock Valuation
func (s *Service) ValuationReport(ctx context.Context, companyID int64, godownID *int64, categoryID *uuid.UUID) (*ValuationReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	items, err := s.repo.QueryValuation(ctx, s.db.ReadDBTX(), companyID, godownID, categoryID)
	if err != nil {
		return nil, err
	}
	rpt := &ValuationReport{Items: items}
	distinctItems := map[uuid.UUID]bool{}
	unpricedItems := map[uuid.UUID]bool{}
	var unpricedQty float64
	for _, it := range items {
		distinctItems[it.ItemID] = true
		rpt.TotalQtyOnHand += it.QtyOnHand
		rpt.TotalValueOnHand += it.ValueOnHand
		if it.IsUnpriced {
			unpricedQty += it.QtyOnHand
			unpricedItems[it.ItemID] = true
		}
	}
	rpt.TotalSKUs = len(distinctItems)
	rpt.TotalQtyOnHand = round4(rpt.TotalQtyOnHand)
	rpt.TotalValueOnHand = round2(rpt.TotalValueOnHand)
	rpt.Pricing = buildPricingHonesty(rpt.TotalQtyOnHand, unpricedQty, len(unpricedItems))
	return rpt, nil
}

// #4 Daily / Monthly Consumption
func (s *Service) ConsumptionReport(ctx context.Context, companyID int64, granularity string, godownID *int64, itemID, costCenterID *uuid.UUID, fromStr, toStr string) (*ConsumptionReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	gran := strings.ToLower(strings.TrimSpace(granularity))
	if gran == "" {
		gran = "daily"
	}
	if gran != "daily" && gran != "monthly" {
		return nil, apperr.Validation("INVALID_GRANULARITY", "granularity must be daily or monthly")
	}
	rng, err := s.resolveRange(ctx, companyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.QueryConsumption(ctx, s.db.ReadDBTX(), companyID, gran, godownID, itemID, costCenterID, rng.fromDate, rng.toDate)
	if err != nil {
		return nil, err
	}
	rpt := &ConsumptionReport{Range: rng.dr, Granularity: gran, Rows: rows}
	unpricedItems := map[uuid.UUID]bool{}
	var unpricedQty float64
	for _, r := range rows {
		rpt.TotalNetQty += r.NetQty
		rpt.TotalNetVal += r.NetValue
		if r.UnpricedNetQty > 0 {
			unpricedQty += r.UnpricedNetQty
			unpricedItems[r.ItemID] = true
		}
	}
	rpt.TotalNetQty = round4(rpt.TotalNetQty)
	rpt.TotalNetVal = round2(rpt.TotalNetVal)
	rpt.Pricing = buildPricingHonesty(math.Max(0, rpt.TotalNetQty), unpricedQty, len(unpricedItems))
	return rpt, nil
}

// #5 Dead Stock
func (s *Service) DeadstockReport(ctx context.Context, companyID int64, godownID *int64, days int) (*DeadstockReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	if days <= 0 {
		days = 60
	}
	items, err := s.repo.QueryDeadstock(ctx, s.db.ReadDBTX(), companyID, godownID, days)
	if err != nil {
		return nil, err
	}
	rpt := &DeadstockReport{ThresholdDays: days, TotalItems: len(items), Items: items}
	unpricedItems := map[uuid.UUID]bool{}
	var unpricedQty float64
	for _, it := range items {
		rpt.TotalDeadstockQty += it.QtyOnHand
		rpt.TotalDeadstockValue += it.ValueOnHand
		if it.IsUnpriced {
			unpricedQty += it.QtyOnHand
			unpricedItems[it.ItemID] = true
		}
	}
	rpt.TotalDeadstockQty = round4(rpt.TotalDeadstockQty)
	rpt.TotalDeadstockValue = round2(rpt.TotalDeadstockValue)
	rpt.Pricing = buildPricingHonesty(rpt.TotalDeadstockQty, unpricedQty, len(unpricedItems))
	return rpt, nil
}

// #6 ABC Consumption
func (s *Service) ABCConsumptionReport(ctx context.Context, companyID int64, godownID *int64, fromStr, toStr string) (*ABCConsumptionReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	rng, err := s.resolveRange(ctx, companyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.QueryABCConsumption(ctx, s.db.ReadDBTX(), companyID, godownID, rng.fromDate, rng.toDate)
	if err != nil {
		return nil, err
	}

	rpt := &ABCConsumptionReport{Range: rng.dr, Basis: "value", Items: items}
	unpricedItems := map[uuid.UUID]bool{}
	var unpricedQty float64
	for _, it := range items {
		rpt.TotalNetQty += it.NetQty
		rpt.TotalNetVal += it.NetValue
		if it.UnpricedQty > 0 {
			unpricedQty += it.UnpricedQty
			unpricedItems[it.ItemID] = true
		}
	}

	denom := rpt.TotalNetVal
	if denom <= 0 {
		rpt.Basis = "qty"
		denom = rpt.TotalNetQty
		sort.Slice(rpt.Items, func(i, j int) bool {
			return rpt.Items[i].NetQty > rpt.Items[j].NetQty
		})
	}

	var cum float64
	for i := range rpt.Items {
		rpt.Items[i].Rank = i + 1
		metric := rpt.Items[i].NetValue
		if rpt.Basis == "qty" {
			metric = rpt.Items[i].NetQty
		}
		var share float64
		if denom > 0 {
			share = (metric / denom) * 100
		}
		prevCum := cum
		cum += share
		rpt.Items[i].SharePct = round2(share)
		rpt.Items[i].CumulativePct = round2(math.Min(100, cum))
		switch {
		case prevCum < 80:
			rpt.Items[i].ABCClass = "A"
		case prevCum < 95:
			rpt.Items[i].ABCClass = "B"
		default:
			rpt.Items[i].ABCClass = "C"
		}
	}

	rpt.TotalNetQty = round4(rpt.TotalNetQty)
	rpt.TotalNetVal = round2(rpt.TotalNetVal)
	rpt.Pricing = buildPricingHonesty(math.Max(0, rpt.TotalNetQty), unpricedQty, len(unpricedItems))
	return rpt, nil
}

// #7 Stock Movement Register
func (s *Service) StockMovementReport(ctx context.Context, companyID int64, godownID *int64, itemID *uuid.UUID, fromStr, toStr string) (*StockMovementReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	rng, err := s.resolveRange(ctx, companyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.QueryStockMovement(ctx, s.db.ReadDBTX(), companyID, godownID, itemID, rng.fromUTC, rng.toExclusiveUTC)
	if err != nil {
		return nil, err
	}
	var movedQty, unpricedQty float64
	unpricedItems := map[uuid.UUID]bool{}
	for _, it := range items {
		movedQty += it.ReceiptQty + it.TransferInQty + it.ReturnQty + it.IssueQty + it.TransferOutQty + math.Abs(it.AdjNetQty)
		if it.UnpricedTxnQty > 0 {
			unpricedQty += it.UnpricedTxnQty
			unpricedItems[it.ItemID] = true
		}
	}
	return &StockMovementReport{
		Range:   rng.dr,
		Pricing: buildPricingHonesty(movedQty, unpricedQty, len(unpricedItems)),
		Items:   items,
	}, nil
}

// #8 Vendor Rate Comparison
func (s *Service) VendorComparisonReport(ctx context.Context, companyID int64, godownID *int64, itemID *uuid.UUID, fromStr, toStr string) (*VendorComparisonReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	enabled, err := s.repo.IsPlanFeatureEnabled(ctx, s.db.ReadDBTX(), companyID, "vendor_comparison")
	if err != nil {
		return nil, err
	}
	if !enabled {
		return nil, ErrFeatureNotInPlan
	}
	rng, err := s.resolveRange(ctx, companyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.QueryVendorComparison(ctx, s.db.ReadDBTX(), companyID, godownID, itemID, rng.fromUTC, rng.toExclusiveUTC)
	if err != nil {
		return nil, err
	}

	bestRateByItem := map[uuid.UUID]float64{}
	var totalQty, unpricedQty, totalSpend float64
	unpricedItems := map[uuid.UUID]bool{}
	for _, it := range items {
		totalQty += it.TotalQty
		totalSpend += it.TotalSpend
		if it.UnpricedQty > 0 {
			unpricedQty += it.UnpricedQty
			unpricedItems[it.ItemID] = true
		}
		if it.AvgRate != nil && *it.AvgRate > 0 {
			if cur, ok := bestRateByItem[it.ItemID]; !ok || *it.AvgRate < cur {
				bestRateByItem[it.ItemID] = *it.AvgRate
			}
		}
	}
	for i := range items {
		if items[i].AvgRate != nil {
			if best, ok := bestRateByItem[items[i].ItemID]; ok && best > 0 {
				v := round2(((*items[i].AvgRate - best) / best) * 100)
				items[i].VarianceVsBestPct = &v
			}
		}
	}

	return &VendorComparisonReport{
		Range:      rng.dr,
		TotalSpend: round2(totalSpend),
		Pricing:    buildPricingHonesty(totalQty, unpricedQty, len(unpricedItems)),
		Items:      items,
	}, nil
}

// #9 Reorder & Stock-Out Risk
func (s *Service) ReorderStatusReport(ctx context.Context, companyID int64, godownID *int64, alertsOnly bool) (*ReorderStatusReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	_, loc := s.repo.GetCompanyTimezone(ctx, s.db.ReadDBTX(), companyID)
	nowLocal := time.Now().In(loc)
	localToday := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, time.UTC)

	items, err := s.repo.QueryReorderStatus(ctx, s.db.ReadDBTX(), companyID, godownID, localToday, alertsOnly)
	if err != nil {
		return nil, err
	}

	rpt := &ReorderStatusReport{Items: items}
	var orderQty, unpricedOrderQty float64
	unpricedItems := map[uuid.UUID]bool{}
	for _, it := range items {
		switch it.RiskStatus {
		case "out_of_stock":
			rpt.OutOfStockCount++
			rpt.TotalAlerts++
		case "below_reorder", "stockout_before_lead_time":
			rpt.BelowReorderCount++
			rpt.TotalAlerts++
		}
		if it.SuggestedOrderQty > 0 {
			orderQty += it.SuggestedOrderQty
			if it.EstimatedOrderCost != nil {
				rpt.EstimatedPOCost += *it.EstimatedOrderCost
			} else {
				unpricedOrderQty += it.SuggestedOrderQty
				unpricedItems[it.ItemID] = true
			}
		}
	}
	rpt.EstimatedPOCost = round2(rpt.EstimatedPOCost)
	rpt.Pricing = buildPricingHonesty(orderQty, unpricedOrderQty, len(unpricedItems))
	return rpt, nil
}

// #10 Approvals Exception Report
func (s *Service) ApprovalsReport(ctx context.Context, companyID int64, godownID *int64, status, reqType, fromStr, toStr string) (*ApprovalsReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	rng, err := s.resolveRange(ctx, companyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.QueryApprovals(ctx, s.db.ReadDBTX(), companyID, godownID, status, reqType, rng.fromUTC, rng.toExclusiveUTC)
	if err != nil {
		return nil, err
	}

	rpt := &ApprovalsReport{
		Range:         rng.dr,
		TotalRequests: len(items),
		Items:         items,
	}
	var latSum float64
	var latCount int
	for _, it := range items {
		switch it.Status {
		case "pending":
			rpt.PendingCount++
			if it.Value != nil {
				rpt.PendingValueAtRisk += *it.Value
			}
		case "approved":
			rpt.ApprovedCount++
		case "rejected":
			rpt.RejectedCount++
		case "cancelled":
			rpt.CancelledCount++
		}
		if it.LatencyHours != nil {
			latSum += *it.LatencyHours
			latCount++
		}
	}
	rpt.PendingValueAtRisk = round2(rpt.PendingValueAtRisk)
	if latCount > 0 {
		avg := round2(latSum / float64(latCount))
		rpt.AvgReviewHours = &avg
	}
	return rpt, nil
}

// Person Consumption Report
func (s *Service) ByPersonReport(ctx context.Context, actor auth.Actor, granularity string, godownID *int64, personID, costCenterID, itemID *uuid.UUID, fromStr, toStr string) (*PersonConsumptionReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	gran := strings.ToLower(strings.TrimSpace(granularity))
	if gran != "monthly" {
		gran = "daily"
	}

	if !actor.Mask.Has(auth.PermStoreConsumptionViewAll) {
		pid, err := s.repo.GetPersonIDByUserID(ctx, s.db.ReadDBTX(), actor.CompanyID, actor.UserID)
		if err != nil {
			return nil, err
		}
		if pid == nil {
			rng, err := s.resolveRange(ctx, actor.CompanyID, fromStr, toStr)
			if err != nil {
				return nil, err
			}
			return &PersonConsumptionReport{
				Range:       rng.dr,
				Granularity: gran,
				Timeline:    []PersonPeriodRow{},
				Items:       []PersonConsumptionRow{},
			}, nil
		}
		personID = pid
	}

	rng, err := s.resolveRange(ctx, actor.CompanyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.QueryByPerson(ctx, s.db.ReadDBTX(), actor.CompanyID, godownID, personID, costCenterID, itemID, rng.fromUTC, rng.toExclusiveUTC)
	if err != nil {
		return nil, err
	}
	timeline, err := s.repo.QueryByPersonTimeline(ctx, s.db.ReadDBTX(), actor.CompanyID, gran, rng.dr.Timezone, godownID, personID, itemID, rng.fromUTC, rng.toExclusiveUTC)
	if err != nil {
		return nil, err
	}

	rpt := &PersonConsumptionReport{Range: rng.dr, Granularity: gran, Timeline: timeline, Items: items}
	var unpricedQty float64
	unpricedItems := map[uuid.UUID]bool{}
	for _, it := range items {
		rpt.TotalNetQty += it.NetQty
		rpt.TotalNetVal += it.NetValue
		if it.UnpricedQty > 0 {
			unpricedQty += it.UnpricedQty
			unpricedItems[it.ItemID] = true
		}
	}
	rpt.TotalNetQty = round4(rpt.TotalNetQty)
	rpt.TotalNetVal = round2(rpt.TotalNetVal)
	rpt.Pricing = buildPricingHonesty(math.Max(0, rpt.TotalNetQty), unpricedQty, len(unpricedItems))
	return rpt, nil
}
// Batch Traceability Report (BATCH-112)
func (s *Service) ByBatchReport(ctx context.Context, companyID int64, godownID *int64, itemID *uuid.UUID, batchNo, fromStr, toStr string) (*BatchTraceReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	rng, err := s.resolveRange(ctx, companyID, fromStr, toStr)
	if err != nil {
		return nil, err
	}
	summary, trail, outputs, err := s.repo.QueryByBatch(
		ctx, s.db.ReadDBTX(), companyID, godownID, itemID,
		strings.TrimSpace(batchNo),
		rng.fromUTC, rng.toExclusiveUTC,
		rng.fromDate, rng.toDate,
	)
	if err != nil {
		return nil, err
	}

	// ── Material cost & pricing honesty (unchanged semantics) ──
	var totalQty, unpricedQty, totalCost float64
	unpricedItems := map[uuid.UUID]bool{}
	for _, sm := range summary {
		totalCost += sm.NetValue
		if sm.NetQty > 0 {
			totalQty += sm.NetQty
		}
		if sm.UnpricedQty > 0 {
			unpricedQty += sm.UnpricedQty
			unpricedItems[sm.ItemID] = true
		}
	}

	// ── Production side: produced / rejected / good units ──
	var totalProd, totalRej int64
	for _, oe := range outputs {
		totalProd += int64(oe.QuantityProduced)
		totalRej += int64(oe.QuantityRejected)
	}
	goodUnits := totalProd - totalRej
	if goodUnits < 0 {
		goodUnits = 0
	}

	rpt := &BatchTraceReport{
		Range:             rng.dr,
		BatchNo:           strings.ToUpper(strings.TrimSpace(batchNo)),
		TotalMaterialCost: round2(totalCost),
		TotalProduced:     totalProd,
		TotalRejected:     totalRej,
		GoodUnits:         goodUnits,
		Pricing:           buildPricingHonesty(totalQty, unpricedQty, len(unpricedItems)),
		Summary:           summary,
		Output:            outputs,
		Trail:             trail,
	}
	if totalProd > 0 {
		cpu := round4(rpt.TotalMaterialCost / float64(totalProd))
		rpt.CostPerUnit = &cpu
	}
	if goodUnits > 0 {
		cpgu := round4(rpt.TotalMaterialCost / float64(goodUnits))
		rpt.CostPerGoodUnit = &cpgu
	}
	return rpt, nil
}

// Missing-Price Honesty Audit
func (s *Service) MissingPricesReport(ctx context.Context, companyID int64, godownID *int64) (*MissingPriceReport, error) {
	ctx, cancel := s.readCtx(ctx)
	defer cancel()

	_, loc := s.repo.GetCompanyTimezone(ctx, s.db.ReadDBTX(), companyID)
	nowLocal := time.Now().In(loc)
	localToday := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, time.UTC)

	items, err := s.repo.QueryMissingPrices(ctx, s.db.ReadDBTX(), companyID, godownID, localToday)
	if err != nil {
		return nil, err
	}
	rpt := &MissingPriceReport{
		TotalUnpricedItems: len(items),
		Items:              items,
	}
	for _, it := range items {
		rpt.TotalUnpricedStock += it.QtyOnHand
		rpt.TotalUnpricedConsume += it.UnpricedConsumed30
	}
	rpt.TotalUnpricedStock = round4(rpt.TotalUnpricedStock)
	rpt.TotalUnpricedConsume = round4(rpt.TotalUnpricedConsume)
	return rpt, nil
}

func buildPricingHonesty(totalQty, unpricedQty float64, unpricedItemCount int) PricingHonesty {
	if unpricedQty < 0 {
		unpricedQty = 0
	}
	if totalQty < unpricedQty {
		totalQty = unpricedQty
	}
	priced := round4(totalQty - unpricedQty)
	unpriced := round4(unpricedQty)
	var pct float64
	if totalQty > 0 {
		pct = round2((unpriced / totalQty) * 100)
	}
	ph := PricingHonesty{
		PricedQty:         priced,
		UnpricedQty:       unpriced,
		UnpricedPct:       pct,
		UnpricedItemCount: unpricedItemCount,
		HasUnpricedData:   unpriced > 0 || unpricedItemCount > 0,
	}
	if ph.HasUnpricedData {
		ph.Warning = fmt.Sprintf(
			"%.4g units across %d item(s) had no purchase rate / moving average rate; monetary totals exclude unpriced quantities.",
			unpriced, unpricedItemCount,
		)
	}
	return ph
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }