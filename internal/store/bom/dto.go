package bom

import "github.com/google/uuid"

type BOMInputRequest struct {
	ItemID    uuid.UUID `json:"item_id"`
	Quantity  float64   `json:"quantity"`
	SortOrder *int      `json:"sort_order,omitempty"`
}

type BOMCoOutputRequest struct {
	ItemID   uuid.UUID `json:"item_id"`
	Quantity float64   `json:"quantity"`
}

type CreateBOMRequest struct {
	ProductItemID uuid.UUID            `json:"product_item_id"`
	Name          string               `json:"name"`
	OutputQty     float64              `json:"output_qty"`
	IsDefault     bool                 `json:"is_default"`
	Notes         *string              `json:"notes,omitempty"`
	Inputs        []BOMInputRequest    `json:"inputs"`
	CoOutputs     []BOMCoOutputRequest `json:"co_outputs,omitempty"`
}

type UpdateBOMRequest struct {
	ProductItemID *uuid.UUID           `json:"product_item_id,omitempty"` // NEW
	Name          *string              `json:"name,omitempty"`
	OutputQty     *float64             `json:"output_qty,omitempty"`
	IsDefault     *bool                `json:"is_default,omitempty"`
	IsActive      *bool                `json:"is_active,omitempty"`
	Notes         *string              `json:"notes,omitempty"`
	Inputs        []BOMInputRequest    `json:"inputs,omitempty"`
	CoOutputs     []BOMCoOutputRequest `json:"co_outputs,omitempty"`
}
type CalculateATPRequest struct {
	ProductItemID uuid.UUID  `json:"product_item_id"`
	BOMID         *uuid.UUID `json:"bom_id,omitempty"`
	TargetQty     *float64   `json:"target_qty,omitempty"`
}

type CreateHoldRequest struct {
	ProductItemID uuid.UUID  `json:"product_item_id"`
	BOMID         *uuid.UUID `json:"bom_id,omitempty"`
	HoldQty       float64    `json:"hold_qty"`
	ReferenceNo   *string    `json:"reference_no,omitempty"`
	Notes         *string    `json:"notes,omitempty"`
}

type RunMaterialInput struct {
	ItemID   uuid.UUID `json:"item_id"`
	Quantity float64   `json:"quantity"`
}

type StartRunRequest struct {
	LineID         uuid.UUID          `json:"line_id"`
	ProductItemID  uuid.UUID          `json:"product_item_id"`
	BOMID          *uuid.UUID         `json:"bom_id,omitempty"`
	HoldID         *uuid.UUID         `json:"hold_id,omitempty"`
	RunDate        string             `json:"run_date,omitempty"` // YYYY-MM-DD
	Shift          *string            `json:"shift,omitempty"`
	BatchNo        string             `json:"batch_no,omitempty"`
	TargetOutput   *float64           `json:"target_output,omitempty"`
	ExpectedOutput *float64           `json:"expected_output,omitempty"`
	Materials      []RunMaterialInput `json:"materials,omitempty"`
	Notes          *string            `json:"notes,omitempty"`
}

type AddRunMaterialRequest struct {
	ItemID            uuid.UUID `json:"item_id"`
	Quantity          float64   `json:"quantity"`
	AddExpectedOutput *float64  `json:"add_expected_output,omitempty"`
	Notes             *string   `json:"notes,omitempty"`
}

type RunCoOutputEntry struct {
	ItemID   uuid.UUID `json:"item_id"`
	Quantity float64   `json:"quantity"`
}

type RecordRunOutputRequest struct {
	GoodQty       float64            `json:"good_qty"`
	WastageQty    float64            `json:"wastage_qty"`
	WastageReason *string            `json:"wastage_reason,omitempty"`
	CoOutputs     []RunCoOutputEntry `json:"co_outputs,omitempty"`
	Notes         *string            `json:"notes,omitempty"`
}

type ResolveRunRequest struct {
	Action             string   `json:"action"` // accept_wastage | reject_wastage | accept_excess
	ApprovedWastageQty *float64 `json:"approved_wastage_qty,omitempty"`
	Notes              *string  `json:"notes,omitempty"`
}