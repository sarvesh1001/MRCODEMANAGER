package reports

import (
	"time"

	"github.com/google/uuid"
)

// PricingHonesty surfaces unpriced quantities explicitly on every MIS report
// so zero-valued consumption/stock is never mistaken for zero cost.
type PricingHonesty struct {
	PricedQty         float64 `json:"priced_qty"`
	UnpricedQty       float64 `json:"unpriced_qty"`
	UnpricedPct       float64 `json:"unpriced_pct"`
	UnpricedItemCount int     `json:"unpriced_item_count"`
	HasUnpricedData   bool    `json:"has_unpriced_data"`
	Warning           string  `json:"warning,omitempty"`
}

type DateRange struct {
	From     string `json:"from"`
	To       string `json:"to"`
	Timezone string `json:"timezone"`
}

// ── #1 Leak / Shrinkage Report ───────────────────────────────────────────────

type LeakItemRow struct {
	Source      string    `json:"source"` // stock_take | adjustment
	GodownID    int64     `json:"godown_id"`
	GodownName  string    `json:"godown_name"`
	ItemID      uuid.UUID `json:"item_id"`
	ItemName    string    `json:"item_name"`
	BaseUOM     string    `json:"base_uom"`
	ReasonCode  string    `json:"reason_code"`
	EventCount  int       `json:"event_count"`
	LossQty     float64   `json:"loss_qty"`
	LossValue   float64   `json:"loss_value"`
	GainQty     float64   `json:"gain_qty"`
	GainValue   float64   `json:"gain_value"`
	UnpricedQty float64   `json:"unpriced_qty"`
}

type LeakReasonSummary struct {
	ReasonCode  string  `json:"reason_code"`
	EventCount  int     `json:"event_count"`
	LossQty     float64 `json:"loss_qty"`
	LossValue   float64 `json:"loss_value"`
	GainQty     float64 `json:"gain_qty"`
	GainValue   float64 `json:"gain_value"`
	UnpricedQty float64 `json:"unpriced_qty"`
}

type LeakReport struct {
	Range          DateRange           `json:"range"`
	TotalLossQty   float64             `json:"total_loss_qty"`
	TotalLossValue float64             `json:"total_loss_value"`
	TotalGainQty   float64             `json:"total_gain_qty"`
	TotalGainValue float64             `json:"total_gain_value"`
	NetLeakValue   float64             `json:"net_leak_value"`
	Pricing        PricingHonesty      `json:"pricing_honesty"`
	ByReason       []LeakReasonSummary `json:"by_reason"`
	Items          []LeakItemRow       `json:"items"`
}

// ── #2 Consumption Per Unit Produced ─────────────────────────────────────────

type LineEfficiencySummary struct {
	LineID              uuid.UUID `json:"line_id"`
	LineName            string    `json:"line_name"`
	TotalProduced       int64     `json:"total_produced"`
	TotalRejected       int64     `json:"total_rejected"`
	GoodUnits           int64     `json:"good_units"`
	RejectionPct        float64   `json:"rejection_pct"`
	TotalConsumedValue  float64   `json:"total_consumed_value"`
	UnpricedConsumedQty float64   `json:"unpriced_consumed_qty"`
	CostPerUnitProduced *float64  `json:"cost_per_unit_produced,omitempty"`
	CostPerGoodUnit     *float64  `json:"cost_per_good_unit,omitempty"`
	HasUnpricedData     bool      `json:"has_unpriced_data"`
}

type ConsumptionPerUnitRow struct {
	LineID              uuid.UUID `json:"line_id"`
	LineName            string    `json:"line_name"`
	ItemID              uuid.UUID `json:"item_id"`
	ItemName            string    `json:"item_name"`
	ItemClass           string    `json:"item_class"`
	BaseUOM             string    `json:"base_uom"`
	TotalProduced       int64     `json:"total_produced"`
	NetConsumedQty      float64   `json:"net_consumed_qty"`
	NetConsumedValue    float64   `json:"net_consumed_value"`
	UnpricedQty         float64   `json:"unpriced_qty"`
	QtyPerUnitProduced  *float64  `json:"qty_per_unit_produced,omitempty"`
	CostPerUnitProduced *float64  `json:"cost_per_unit_produced,omitempty"`
}

type ConsumptionPerUnitReport struct {
	Range         DateRange               `json:"range"`
	TotalProduced int64                   `json:"total_produced"`
	TotalRejected int64                   `json:"total_rejected"`
	TotalValue    float64                 `json:"total_consumed_value"`
	Pricing       PricingHonesty          `json:"pricing_honesty"`
	Lines         []LineEfficiencySummary `json:"lines"`
	Items         []ConsumptionPerUnitRow `json:"items"`
}

// ── #3 Valuation Report ──────────────────────────────────────────────────────

type ValuationRow struct {
	GodownID         int64      `json:"godown_id"`
	GodownName       string     `json:"godown_name"`
	ItemID           uuid.UUID  `json:"item_id"`
	ItemName         string     `json:"item_name"`
	SKU              *string    `json:"sku,omitempty"`
	CategoryName     *string    `json:"category_name,omitempty"`
	ItemType         string     `json:"item_type"`
	ItemClass        string     `json:"item_class"`
	BaseUOM          string     `json:"base_uom"`
	QtyOnHand        float64    `json:"qty_on_hand"`
	MovingAvgRate    *float64   `json:"moving_avg_rate,omitempty"`
	LastPurchaseRate *float64   `json:"last_purchase_rate,omitempty"`
	ValueOnHand      float64    `json:"value_on_hand"`
	IsUnpriced       bool       `json:"is_unpriced"`
	LastReceivedAt   *time.Time `json:"last_received_at,omitempty"`
	LastIssuedAt     *time.Time `json:"last_issued_at,omitempty"`
}

type ValuationReport struct {
	TotalSKUs        int            `json:"total_skus"`
	TotalQtyOnHand   float64        `json:"total_qty_on_hand"`
	TotalValueOnHand float64        `json:"total_value_on_hand"`
	Pricing          PricingHonesty `json:"pricing_honesty"`
	Items            []ValuationRow `json:"items"`
}

// ── #4 Daily / Monthly Consumption Summary ───────────────────────────────────

type ConsumptionSummaryRow struct {
	Period         string     `json:"period"` // YYYY-MM-DD or YYYY-MM-01
	GodownID       int64      `json:"godown_id"`
	GodownName     string     `json:"godown_name"`
	CostCenterID   *uuid.UUID `json:"cost_center_id,omitempty"`
	CostCenterName *string    `json:"cost_center_name,omitempty"`
	ItemID         uuid.UUID  `json:"item_id"`
	ItemName       string     `json:"item_name"`
	CategoryName   *string    `json:"category_name,omitempty"`
	BaseUOM        string     `json:"base_uom"`
	QtyIssued      float64    `json:"qty_issued"`
	QtyReturned    float64    `json:"qty_returned"`
	QtyAdjusted    float64    `json:"qty_adjusted"`
	NetQty         float64    `json:"net_qty"`
	ValueIssued    float64    `json:"value_issued"`
	ValueReturned  float64    `json:"value_returned"`
	ValueAdjusted  float64    `json:"value_adjusted"`
	NetValue       float64    `json:"net_value"`
	UnpricedNetQty float64    `json:"unpriced_net_qty"`
}

type ConsumptionReport struct {
	Range       DateRange               `json:"range"`
	Granularity string                  `json:"granularity"`
	TotalNetQty float64                 `json:"total_net_qty"`
	TotalNetVal float64                 `json:"total_net_value"`
	Pricing     PricingHonesty          `json:"pricing_honesty"`
	Rows        []ConsumptionSummaryRow `json:"rows"`
}

// ── #5 Dead Stock Report ─────────────────────────────────────────────────────

type DeadstockRow struct {
	GodownID           int64      `json:"godown_id"`
	GodownName         string     `json:"godown_name"`
	ItemID             uuid.UUID  `json:"item_id"`
	ItemName           string     `json:"item_name"`
	CategoryName       *string    `json:"category_name,omitempty"`
	BaseUOM            string     `json:"base_uom"`
	QtyOnHand          float64    `json:"qty_on_hand"`
	ValueOnHand        float64    `json:"value_on_hand"`
	IsUnpriced         bool       `json:"is_unpriced"`
	LastIssuedAt       *time.Time `json:"last_issued_at,omitempty"`
	LastReceivedAt     *time.Time `json:"last_received_at,omitempty"`
	DaysSinceLastIssue int        `json:"days_since_last_issue"`
}

type DeadstockReport struct {
	ThresholdDays       int            `json:"threshold_days"`
	TotalItems          int            `json:"total_items"`
	TotalDeadstockQty   float64        `json:"total_deadstock_qty"`
	TotalDeadstockValue float64        `json:"total_deadstock_value"`
	Pricing             PricingHonesty `json:"pricing_honesty"`
	Items               []DeadstockRow `json:"items"`
}

// ── #6 ABC / Pareto Consumption Report ───────────────────────────────────────

type ABCConsumptionRow struct {
	Rank          int       `json:"rank"`
	ItemID        uuid.UUID `json:"item_id"`
	ItemName      string    `json:"item_name"`
	CategoryName  *string   `json:"category_name,omitempty"`
	ItemClass     string    `json:"item_class"`
	BaseUOM       string    `json:"base_uom"`
	NetQty        float64   `json:"net_qty"`
	NetValue      float64   `json:"net_value"`
	UnpricedQty   float64   `json:"unpriced_qty"`
	SharePct      float64   `json:"share_pct"`
	CumulativePct float64   `json:"cumulative_pct"`
	ABCClass      string    `json:"abc_class"` // A, B, C
}

type ABCConsumptionReport struct {
	Range       DateRange           `json:"range"`
	Basis       string              `json:"basis"` // value | qty
	TotalNetQty float64             `json:"total_net_qty"`
	TotalNetVal float64             `json:"total_net_value"`
	Pricing     PricingHonesty      `json:"pricing_honesty"`
	Items       []ABCConsumptionRow `json:"items"`
}

// ── #7 CA Stock Movement Register ────────────────────────────────────────────

type StockMovementRow struct {
	GodownID       int64     `json:"godown_id"`
	GodownName     string    `json:"godown_name"`
	ItemID         uuid.UUID `json:"item_id"`
	ItemName       string    `json:"item_name"`
	BaseUOM        string    `json:"base_uom"`
	OpeningQty     float64   `json:"opening_qty"`
	OpeningValue   float64   `json:"opening_value"`
	ReceiptQty     float64   `json:"receipt_qty"`
	ReceiptValue   float64   `json:"receipt_value"`
	TransferInQty  float64   `json:"transfer_in_qty"`
	ReturnQty      float64   `json:"return_qty"`
	IssueQty       float64   `json:"issue_qty"`
	IssueValue     float64   `json:"issue_value"`
	TransferOutQty float64   `json:"transfer_out_qty"`
	AdjNetQty      float64   `json:"adj_net_qty"`
	AdjNetValue    float64   `json:"adj_net_value"`
	ClosingQty     float64   `json:"closing_qty"`
	ClosingValue   float64   `json:"closing_value"`
	UnpricedTxnQty float64   `json:"unpriced_txn_qty"`
}

type StockMovementReport struct {
	Range   DateRange          `json:"range"`
	Pricing PricingHonesty     `json:"pricing_honesty"`
	Items   []StockMovementRow `json:"items"`
}

// ── #8 Vendor Rate Comparison Report ─────────────────────────────────────────

type VendorComparisonRow struct {
	ItemID            uuid.UUID  `json:"item_id"`
	ItemName          string     `json:"item_name"`
	BaseUOM           string     `json:"base_uom"`
	VendorID          uuid.UUID  `json:"vendor_id"`
	VendorName        string     `json:"vendor_name"`
	IsPreferred       bool       `json:"is_preferred"`
	PurchaseCount     int        `json:"purchase_count"`
	TotalQty          float64    `json:"total_qty"`
	TotalSpend        float64    `json:"total_spend"`
	UnpricedQty       float64    `json:"unpriced_qty"`
	AvgRate           *float64   `json:"avg_rate,omitempty"`
	MinRate           *float64   `json:"min_rate,omitempty"`
	MaxRate           *float64   `json:"max_rate,omitempty"`
	LastRate          *float64   `json:"last_rate,omitempty"`
	VarianceVsBestPct *float64   `json:"variance_vs_best_pct,omitempty"`
	LastPurchaseAt    *time.Time `json:"last_purchase_at,omitempty"`
}

type VendorComparisonReport struct {
	Range      DateRange             `json:"range"`
	TotalSpend float64               `json:"total_spend"`
	Pricing    PricingHonesty        `json:"pricing_honesty"`
	Items      []VendorComparisonRow `json:"items"`
}

// ── #9 Reorder & Stock-Out Risk Report ───────────────────────────────────────

type ReorderStatusRow struct {
	GodownID            int64     `json:"godown_id"`
	GodownName          string    `json:"godown_name"`
	ItemID              uuid.UUID `json:"item_id"`
	ItemName            string    `json:"item_name"`
	BaseUOM             string    `json:"base_uom"`
	QtyOnHand           float64   `json:"qty_on_hand"`
	ReorderPoint        float64   `json:"reorder_point"`
	MaxLevel            *float64  `json:"max_level,omitempty"`
	SafetyStock         *float64  `json:"safety_stock,omitempty"`
	LeadTimeDays        *int      `json:"lead_time_days,omitempty"`
	AvgDailyUsage30d    float64   `json:"avg_daily_usage_30d"`
	DaysOfCover         *float64  `json:"days_of_cover,omitempty"`
	Deficit             float64   `json:"deficit"`
	SuggestedOrderQty   float64   `json:"suggested_order_qty"`
	LastPurchaseRate    *float64  `json:"last_purchase_rate,omitempty"`
	EstimatedOrderCost  *float64  `json:"estimated_order_cost,omitempty"`
	PreferredVendorName *string   `json:"preferred_vendor_name,omitempty"`
	RiskStatus          string    `json:"risk_status"` // out_of_stock | below_reorder | stockout_before_lead_time | healthy
}

type ReorderStatusReport struct {
	TotalAlerts       int                `json:"total_alerts"`
	OutOfStockCount   int                `json:"out_of_stock_count"`
	BelowReorderCount int                `json:"below_reorder_count"`
	EstimatedPOCost   float64            `json:"estimated_po_cost"`
	Pricing           PricingHonesty     `json:"pricing_honesty"`
	Items             []ReorderStatusRow `json:"items"`
}

// ── #10 Approvals & Governance Exception Report ──────────────────────────────

type ApprovalReportRow struct {
	ID              uuid.UUID  `json:"id"`
	RequestType     string     `json:"request_type"`
	ReferenceType   string     `json:"reference_type"`
	ReferenceID     uuid.UUID  `json:"reference_id"`
	Status          string     `json:"status"`
	RequestedBy     uuid.UUID  `json:"requested_by"`
	RequestedByName string     `json:"requested_by_name"`
	RequestedAt     time.Time  `json:"requested_at"`
	ReviewedByName  *string    `json:"reviewed_by_name,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	LatencyHours    *float64   `json:"latency_hours,omitempty"`
	RejectionReason *string    `json:"rejection_reason,omitempty"`
	GodownName      *string    `json:"godown_name,omitempty"`
	ItemName        *string    `json:"item_name,omitempty"`
	Quantity        *float64   `json:"quantity,omitempty"`
	Value           *float64   `json:"value,omitempty"`
}

type ApprovalsReport struct {
	Range              DateRange           `json:"range"`
	TotalRequests      int                 `json:"total_requests"`
	PendingCount       int                 `json:"pending_count"`
	ApprovedCount      int                 `json:"approved_count"`
	RejectedCount      int                 `json:"rejected_count"`
	CancelledCount     int                 `json:"cancelled_count"`
	PendingValueAtRisk float64             `json:"pending_value_at_risk"`
	AvgReviewHours     *float64            `json:"avg_review_hours,omitempty"`
	Items              []ApprovalReportRow `json:"items"`
}

// ── Person Consumption Report (BATCH-112 Pack) ───────────────────────────────

type PersonConsumptionRow struct {
	PersonID       uuid.UUID  `json:"person_id"`
	PersonName     string     `json:"person_name"`
	EmployeeCode   *string    `json:"employee_code,omitempty"`
	CostCenterName *string    `json:"cost_center_name,omitempty"`
	ItemID         uuid.UUID  `json:"item_id"`
	ItemName       string     `json:"item_name"`
	BaseUOM        string     `json:"base_uom"`
	IssueCount     int        `json:"issue_count"`
	QtyIssued      float64    `json:"qty_issued"`
	QtyReturned    float64    `json:"qty_returned"`
	NetQty         float64    `json:"net_qty"`
	NetValue       float64    `json:"net_value"`
	UnpricedQty    float64    `json:"unpriced_qty"`
	LastIssuedAt   *time.Time `json:"last_issued_at,omitempty"`
}

type PersonPeriodRow struct {
	Period     string  `json:"period"` // YYYY-MM-DD or YYYY-MM
	IssueCount int     `json:"issue_count"`
	QtyIssued  float64 `json:"qty_issued"`
	QtyReturned float64 `json:"qty_returned"`
	NetQty     float64 `json:"net_qty"`
	NetValue   float64 `json:"net_value"`
}

type PersonConsumptionReport struct {
	Range       DateRange              `json:"range"`
	Granularity string                 `json:"granularity"`
	TotalNetQty float64                `json:"total_net_qty"`
	TotalNetVal float64                `json:"total_net_value"`
	Pricing     PricingHonesty         `json:"pricing_honesty"`
	Timeline    []PersonPeriodRow      `json:"timeline"`
	Items       []PersonConsumptionRow `json:"items"`
}
// ── Batch Traceability Report (BATCH-112) ────────────────────────────────────

type BatchSummaryRow struct {
	BatchNo         string    `json:"batch_no"`
	ItemID          uuid.UUID `json:"item_id"`
	ItemName        string    `json:"item_name"`
	BaseUOM         string    `json:"base_uom"`
	TxnCount        int       `json:"txn_count"`
	QtyIssued       float64   `json:"qty_issued"`
	QtyReturned     float64   `json:"qty_returned"`
	NetQty          float64   `json:"net_qty"`
	NetValue        float64   `json:"net_value"`
	UnpricedQty     float64   `json:"unpriced_qty"`
	RecipientsCount int       `json:"recipients_count"`
	FirstIssuedAt   time.Time `json:"first_issued_at"`
	LastIssuedAt    time.Time `json:"last_issued_at"`
}

type BatchTrailRow struct {
	TxnID           uuid.UUID `json:"txn_id"`
	BatchNo         string    `json:"batch_no"`
	GodownID        int64     `json:"godown_id"`
	GodownName      string    `json:"godown_name"`
	ItemID          uuid.UUID `json:"item_id"`
	ItemName        string    `json:"item_name"`
	TxnType         string    `json:"txn_type"`
	Quantity        float64   `json:"quantity"`
	UOM             string    `json:"uom"`
	Value           *float64  `json:"value,omitempty"`
	IssuedToType    *string   `json:"issued_to_type,omitempty"`
	IssuedToName    *string   `json:"issued_to_name,omitempty"`
	ReferenceNo     *string   `json:"reference_no,omitempty"`
	IsReversed      bool      `json:"is_reversed"`
	ServerTimestamp time.Time `json:"server_timestamp"`
}


// ── Missing-Price Honesty Audit ──────────────────────────────────────────────

type MissingPriceRow struct {
	ItemID             uuid.UUID  `json:"item_id"`
	ItemName           string     `json:"item_name"`
	SKU                *string    `json:"sku,omitempty"`
	BaseUOM            string     `json:"base_uom"`
	QtyOnHand          float64    `json:"qty_on_hand"`
	UnpricedConsumed30 float64    `json:"unpriced_consumed_30d"`
	LastReceivedAt     *time.Time `json:"last_received_at,omitempty"`
	LastIssuedAt       *time.Time `json:"last_issued_at,omitempty"`
}

type MissingPriceReport struct {
	TotalUnpricedItems   int               `json:"total_unpriced_items"`
	TotalUnpricedStock   float64           `json:"total_unpriced_stock_qty"`
	TotalUnpricedConsume float64           `json:"total_unpriced_consumed_30d"`
	Items                []MissingPriceRow `json:"items"`
}
type BatchOutputRow struct {
	EntryID          uuid.UUID `json:"entry_id"`
	BatchNo          string    `json:"batch_no"`
	LineID           uuid.UUID `json:"line_id"`
	LineName         string    `json:"line_name"`
	EntryDate        string    `json:"entry_date"`
	Shift            *string   `json:"shift,omitempty"`
	StyleCode        *string   `json:"style_code,omitempty"`
	QuantityProduced int       `json:"quantity_produced"`
	QuantityRejected int       `json:"quantity_rejected"`
}

type BatchTraceReport struct {
	Range             DateRange         `json:"range"`
	BatchNo           string            `json:"batch_no,omitempty"`
	TotalMaterialCost float64           `json:"total_material_cost"`
	TotalProduced     int64             `json:"total_produced"`
	TotalRejected     int64             `json:"total_rejected"`
	GoodUnits         int64             `json:"good_units"`
	CostPerUnit       *float64          `json:"cost_per_unit,omitempty"`
	CostPerGoodUnit   *float64          `json:"cost_per_good_unit,omitempty"`
	Pricing           PricingHonesty    `json:"pricing_honesty"`
	Summary           []BatchSummaryRow `json:"summary"`
	Output            []BatchOutputRow  `json:"output"`
	Trail             []BatchTrailRow   `json:"trail"`
}