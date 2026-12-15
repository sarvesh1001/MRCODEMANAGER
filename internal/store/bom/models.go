package bom

import (
	"time"

	"github.com/google/uuid"
)

type BOMInput struct {
	ID        uuid.UUID `json:"id"`
	BOMID     uuid.UUID `json:"bom_id"`
	ItemID    uuid.UUID `json:"item_id"`
	ItemName  string    `json:"item_name,omitempty"`
	ItemUOM   string    `json:"item_uom,omitempty"`
	ItemType  string    `json:"item_type,omitempty"`
	Quantity  float64   `json:"quantity"`
	SortOrder int       `json:"sort_order"`
}

type BOMCoOutput struct {
	ID       uuid.UUID `json:"id"`
	BOMID    uuid.UUID `json:"bom_id"`
	ItemID   uuid.UUID `json:"item_id"`
	ItemName string    `json:"item_name,omitempty"`
	ItemUOM  string    `json:"item_uom,omitempty"`
	Quantity float64   `json:"quantity"`
}

type BOMHeader struct {
	ID            uuid.UUID     `json:"id"`
	CompanyID     int64         `json:"company_id"`
	ProductItemID uuid.UUID     `json:"product_item_id"`
	ProductName   string        `json:"product_name,omitempty"`
	ProductUOM    string        `json:"product_uom,omitempty"`
	ProductType   string        `json:"product_type,omitempty"`
	Name          string        `json:"name"`
	OutputQty     float64       `json:"output_qty"`
	IsDefault     bool          `json:"is_default"`
	IsActive      bool          `json:"is_active"`
	Notes         *string       `json:"notes,omitempty"`
	Inputs        []BOMInput    `json:"inputs"`
	CoOutputs     []BOMCoOutput `json:"co_outputs"`
	CreatedAt     time.Time     `json:"created_at"`
	UpdatedAt     time.Time     `json:"updated_at"`
}

type ATPItemBreakdown struct {
	ItemID            uuid.UUID `json:"item_id"`
	ItemName          string    `json:"item_name"`
	ItemType          string    `json:"item_type"`
	UOM               string    `json:"uom"`
	Level             int       `json:"level"`
	HasChildBOM       bool      `json:"has_child_bom"`
	QtyOnHand         float64   `json:"qty_on_hand"`
	QtyOnHold         float64   `json:"qty_on_hold"`
	QtyAvailable      float64   `json:"qty_available"`
	NeededForTarget   float64   `json:"needed_for_target"`
	ShortageForTarget float64   `json:"shortage_for_target"`
}

type ATPResult struct {
	GodownID                 int64              `json:"godown_id"`
	GodownName               string             `json:"godown_name"`
	ProductItemID            uuid.UUID          `json:"product_item_id"`
	ProductName              string             `json:"product_name"`
	ProductUOM               string             `json:"product_uom"`
	BOMID                    uuid.UUID          `json:"bom_id"`
	BOMName                  string             `json:"bom_name"`
	BOMOutputQty             float64            `json:"bom_output_qty"`
	MaxFromReadySemiFinished float64            `json:"max_from_ready_semi_finished"`
	MaxTotalProducible       float64            `json:"max_total_producible"`
	BottleneckItemID         *uuid.UUID         `json:"bottleneck_item_id,omitempty"`
	BottleneckItemName       *string            `json:"bottleneck_item_name,omitempty"`
	TargetQty                *float64           `json:"target_qty,omitempty"`
	CanProduceTarget         *bool              `json:"can_produce_target,omitempty"`
	Breakdown                []ATPItemBreakdown `json:"breakdown"`
}

type HoldAllocation struct {
	ItemID      uuid.UUID `json:"item_id"`
	ItemName    string    `json:"item_name,omitempty"`
	ItemUOM     string    `json:"item_uom,omitempty"`
	ReservedQty float64   `json:"reserved_qty"`
	Status      string    `json:"status"`
}

type ProductionHold struct {
	ID             uuid.UUID        `json:"id"`
	CompanyID      int64            `json:"company_id"`
	GodownID       int64            `json:"godown_id"`
	GodownName     string           `json:"godown_name,omitempty"`
	ProductItemID  uuid.UUID        `json:"product_item_id"`
	ProductName    string           `json:"product_name,omitempty"`
	ProductUOM     string           `json:"product_uom,omitempty"`
	BOMID          uuid.UUID        `json:"bom_id"`
	BOMName        string           `json:"bom_name,omitempty"`
	HoldQty        float64          `json:"hold_qty"`
	Status         string           `json:"status"`
	ReferenceNo    *string          `json:"reference_no,omitempty"`
	Notes          *string          `json:"notes,omitempty"`
	CreatedBy      uuid.UUID        `json:"created_by"`
	CreatedByName  string           `json:"created_by_name,omitempty"`
	ReleasedBy     *uuid.UUID       `json:"released_by,omitempty"`
	ReleasedByName *string          `json:"released_by_name,omitempty"`
	ReleasedAt     *time.Time       `json:"released_at,omitempty"`
	ConsumedRunID  *uuid.UUID       `json:"consumed_run_id,omitempty"`
	Allocations    []HoldAllocation `json:"allocations"`
	CreatedAt      time.Time        `json:"created_at"`
}

type GodownStockAvailability struct {
	GodownID     int64     `json:"godown_id"`
	GodownName   string    `json:"godown_name"`
	ItemID       uuid.UUID `json:"item_id"`
	ItemName     string    `json:"item_name"`
	ItemType     string    `json:"item_type"`
	BaseUOM      string    `json:"base_uom"`
	QRToken      string    `json:"qr_token"`
	QtyOnHand    float64   `json:"qty_on_hand"`
	QtyOnHold    float64   `json:"qty_on_hold"`
	QtyAvailable float64   `json:"qty_available"`
}
const (
	YieldInProgress   = "in_progress"
	YieldRedShortage  = "red_shortage"
	YieldGreenOK      = "green_ok"
	YieldYellowExcess = "yellow_excess"
)

type RunMaterial struct {
	ItemID      uuid.UUID `json:"item_id"`
	ItemName    string    `json:"item_name,omitempty"`
	ItemUOM     string    `json:"item_uom,omitempty"`
	IssuedQty   float64   `json:"issued_qty"`
	ReturnedQty float64   `json:"returned_qty"`
}

type RunOutputLog struct {
	ID            uuid.UUID `json:"id"`
	RunID         uuid.UUID `json:"run_id"`
	ItemID        uuid.UUID `json:"item_id"`
	ItemName      string    `json:"item_name,omitempty"`
	ItemUOM       string    `json:"item_uom,omitempty"`
	GoodQty       float64   `json:"good_qty"`
	WastageQty    float64   `json:"wastage_qty"`
	WastageReason *string   `json:"wastage_reason,omitempty"`
	Notes         *string   `json:"notes,omitempty"`
	EnteredBy     uuid.UUID `json:"entered_by"`
	EnteredByName string    `json:"entered_by_name,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

type ProductionRun struct {
	ID                 uuid.UUID      `json:"id"`
	CompanyID          int64          `json:"company_id"`
	GodownID           int64          `json:"godown_id"`
	GodownName         string         `json:"godown_name,omitempty"`
	LineID             uuid.UUID      `json:"line_id"`
	LineName           string         `json:"line_name,omitempty"`
	ProductItemID      uuid.UUID      `json:"product_item_id"`
	ProductName        string         `json:"product_name,omitempty"`
	ProductUOM         string         `json:"product_uom,omitempty"`
	ProductType        string         `json:"product_type,omitempty"`
	BOMID              uuid.UUID      `json:"bom_id"`
	BOMName            string         `json:"bom_name,omitempty"`
	HoldID             *uuid.UUID     `json:"hold_id,omitempty"`
	RunDate            string         `json:"run_date"`
	Shift              *string        `json:"shift,omitempty"`
	BatchNo            string         `json:"batch_no"`
	ExpectedOutput     float64        `json:"expected_output"`
	ActualGoodQty      float64        `json:"actual_good_qty"`
	ReportedWastageQty float64        `json:"reported_wastage_qty"`
	ApprovedWastageQty float64        `json:"approved_wastage_qty"`
	WastageReason      *string        `json:"wastage_reason,omitempty"`
	YieldStatus        string         `json:"yield_status"`
	OwnerResolved      bool           `json:"owner_resolved"`
	ResolvedBy         *uuid.UUID     `json:"resolved_by,omitempty"`
	ResolvedByName     *string        `json:"resolved_by_name,omitempty"`
	ResolvedAt         *time.Time     `json:"resolved_at,omitempty"`
	ResolutionNotes    *string        `json:"resolution_notes,omitempty"`
	Notes              *string        `json:"notes,omitempty"`
	StartedBy          uuid.UUID      `json:"started_by"`
	StartedByName      string         `json:"started_by_name,omitempty"`
	Materials          []RunMaterial  `json:"materials"`
	OutputLogs         []RunOutputLog `json:"output_logs"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
}