package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/billing"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
)

const (
	BulkKindCategories = "categories"
	BulkKindVendors    = "vendors"
	BulkKindItems      = "items"
	BulkKindStock      = "stock"
)

type resolvedCategoryRow struct {
	RowNum           int     `json:"row_num"`
	Name             string  `json:"name"`
	DefaultItemClass *string `json:"default_item_class,omitempty"`
	DefaultIssueMode *string `json:"default_issue_mode,omitempty"`
	DisplayOrder     int     `json:"display_order"`
}

type resolvedVendorRow struct {
	RowNum  int     `json:"row_num"`
	Name    string  `json:"name"`
	Phone   *string `json:"phone,omitempty"`
	GSTIN   *string `json:"gstin,omitempty"`
	Address *string `json:"address,omitempty"`
}

type resolvedItemRow struct {
	RowNum               int        `json:"row_num"`
	Name                 string     `json:"name"`
	ShortName            *string    `json:"short_name,omitempty"`
	SKU                  *string    `json:"sku,omitempty"`
	BaseUOM              string     `json:"base_uom"`
	IssueUOM             string     `json:"issue_uom"`
	ConversionFactor     float64    `json:"conversion_factor"`
	CategoryID           *uuid.UUID `json:"category_id,omitempty"`
	CategoryName         *string    `json:"category_name,omitempty"`
	PreferredVendorID    *uuid.UUID `json:"preferred_vendor_id,omitempty"`
	PreferredVendorName  *string    `json:"preferred_vendor_name,omitempty"`
	ItemType             string     `json:"item_type"`
	ItemClass            string     `json:"item_class"`
	DefaultIssueMode     string     `json:"default_issue_mode"`
	LastPurchaseRate     *float64   `json:"last_purchase_rate,omitempty"`
	ReorderPoint         float64    `json:"reorder_point"`
	ApprovalThresholdQty *float64   `json:"approval_threshold_qty,omitempty"`
	OpeningGodownID      *int64     `json:"opening_godown_id,omitempty"`
	OpeningQty           *float64   `json:"opening_qty,omitempty"`
	OpeningRate          *float64   `json:"opening_rate,omitempty"`
}

type resolvedStockRow struct {
	RowNum       int        `json:"row_num"`
	GodownID     int64      `json:"godown_id"`
	TxnType      string     `json:"txn_type"` // opening | receipt | issue
	ItemID       uuid.UUID  `json:"item_id"`
	Quantity     float64    `json:"quantity"`
	UOM          string     `json:"uom,omitempty"`
	Rate         *float64   `json:"rate,omitempty"`
	VendorID     *uuid.UUID `json:"vendor_id,omitempty"`
	IssuedToType string     `json:"issued_to_type,omitempty"`
	IssuedToID   *uuid.UUID `json:"issued_to_id,omitempty"`
	BatchNo      *string    `json:"batch_no,omitempty"`
	ReferenceNo  *string    `json:"reference_no,omitempty"`
	Notes        *string    `json:"notes,omitempty"`
}

// ============================================================
// HTTP Handlers
// ============================================================

func (h *Handler) BulkImportCategories(w http.ResponseWriter, r *http.Request) {
	var req BulkSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	job, err := h.svc.EnqueueBulkCategories(r.Context(), req.CSVText, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", job)
}

func (h *Handler) BulkImportVendors(w http.ResponseWriter, r *http.Request) {
	var req BulkSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	job, err := h.svc.EnqueueBulkVendors(r.Context(), req.CSVText, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", job)
}

func (h *Handler) BulkImportItems(w http.ResponseWriter, r *http.Request) {
	var req BulkSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	job, err := h.svc.EnqueueBulkItems(r.Context(), req.CSVText, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", job)
}

func (h *Handler) BulkImportStock(w http.ResponseWriter, r *http.Request) {
	var req BulkSetupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.FailMsg(w, http.StatusBadRequest, "INVALID_BODY", "invalid JSON body")
		return
	}
	actor := h.MustActor(r.Context())
	job, err := h.svc.EnqueueBulkStock(r.Context(), req.CSVText, actor)
	if err != nil {
		h.Fail(w, err)
		return
	}
	h.Created(w, "", job)
}

// ============================================================
// 1. Bulk Categories
// ============================================================

func (s *Service) EnqueueBulkCategories(ctx context.Context, csvText string, actor auth.Actor) (*BulkSetupJob, error) {
	headers, dataRows, err := parseCSVTable(csvText, 500)
	if err != nil {
		_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindCategories, 0,
			[]BulkRowError{{Row: 1, Code: "INVALID_CSV", Message: err.Error()}},
			"Category bulk setup failed: "+err.Error())
		return nil, err
	}
	colIdx := mapHeaders(headers)
	if _, ok := colIdx["name"]; !ok {
		msg := `missing required CSV column "name"`
		_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindCategories, len(dataRows),
			[]BulkRowError{{Row: 1, Code: "MISSING_COLUMN", Message: msg}},
			"Category bulk setup failed: "+msg)
		return nil, apperr.Validation("MISSING_COLUMN", msg)
	}

	existing := map[string]bool{}
	rows, err := s.db.DBTX().Query(ctx, `SELECT LOWER(name) FROM categories WHERE company_id = $1`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			existing[strings.TrimSpace(n)] = true
		}
	}
	rows.Close()

	seen := map[string]int{}
	valid := make([]resolvedCategoryRow, 0, len(dataRows))
	rowErrors := []BulkRowError{}

	for i, rec := range dataRows {
		rowNum := i + 2
		name := strings.TrimSpace(cell(rec, colIdx, "name"))
		if len(name) < 1 || len(name) > 100 {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_NAME", Message: "name must be 1-100 characters"})
			continue
		}
		key := strings.ToLower(name)
		if existing[key] {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "DUPLICATE_NAME", Message: fmt.Sprintf("category %q already exists", name)})
			continue
		}
		if prev, dup := seen[key]; dup {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "CSV_DUPLICATE", Message: fmt.Sprintf("duplicate category %q (same as row %d)", name, prev)})
			continue
		}

		ic := optCell(rec, colIdx, "default_item_class")
		if ic != nil {
			v := strings.ToLower(*ic)
			if !isBulkItemClass(v) {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_ITEM_CLASS", Message: fmt.Sprintf("invalid default_item_class %q", *ic)})
				continue
			}
			ic = &v
		}
		im := optCell(rec, colIdx, "default_issue_mode")
		if im != nil {
			v := strings.ToLower(*im)
			if !isBulkIssueMode(v) {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_ISSUE_MODE", Message: fmt.Sprintf("invalid default_issue_mode %q", *im)})
				continue
			}
			im = &v
		}
		order := 100
		if rawOrd := cell(rec, colIdx, "display_order"); rawOrd != "" {
			n, convErr := strconv.Atoi(rawOrd)
			if convErr != nil {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_ORDER", Message: "display_order must be an integer"})
				continue
			}
			order = n
		}

		seen[key] = rowNum
		valid = append(valid, resolvedCategoryRow{
			RowNum:           rowNum,
			Name:             name,
			DefaultItemClass: ic,
			DefaultIssueMode: im,
			DisplayOrder:     order,
		})
	}

	if len(valid) == 0 {
		return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindCategories, len(dataRows), rowErrors,
			fmt.Sprintf("Category setup blocked: 0 valid rows (%d errors)", len(rowErrors)))
	}
	job, err := s.insertQueuedBulkJob(ctx, actor.CompanyID, actor.UserID, BulkKindCategories, len(dataRows), valid, rowErrors)
	if err != nil {
		return nil, err
	}
	if s.bulkWakeup != nil {
		s.bulkWakeup()
	}
	return job, nil
}

func (s *Service) processBulkCategoriesJob(ctx context.Context, jobID uuid.UUID, companyID int64, userID uuid.UUID, totalRows int, payloadRaw []byte, rowErrors []BulkRowError) {
	var rows []resolvedCategoryRow
	_ = json.Unmarshal(payloadRaw, &rows)

	inserted, skipped := 0, 0
	status := BulkStatusCompleted

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		batch := &pgx.Batch{}
		for _, r := range rows {
			batch.Queue(`
				INSERT INTO categories (company_id, name, default_item_class, default_issue_mode, display_order)
				VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (company_id, name) DO NOTHING
			`, companyID, r.Name, r.DefaultItemClass, r.DefaultIssueMode, r.DisplayOrder)
		}
		br := tx.SendBatch(ctx, batch)
		for _, r := range rows {
			ct, execErr := br.Exec()
			if execErr != nil {
				rowErrors = append(rowErrors, BulkRowError{Row: r.RowNum, Code: "DB_ERROR", Message: execErr.Error()})
				continue
			}
			if ct.RowsAffected() == 0 {
				skipped++
				rowErrors = append(rowErrors, BulkRowError{Row: r.RowNum, Code: "CONFLICT", Message: fmt.Sprintf("category %q already exists", r.Name)})
			} else {
				inserted++
			}
		}
		if err := br.Close(); err != nil {
			return err
		}
		if inserted == 0 && len(rowErrors) > 0 {
			status = BulkStatusFailed
		}
		summary := fmt.Sprintf("Category bulk setup %s: %d added, %d skipped, %d errors (out of %d rows).", status, inserted, skipped, len(rowErrors), totalRows)
		_ = s.audit.Log(ctx, tx, audit.Entry{
			Action: "category.bulk_import", EntityType: "bulk_setup_job", EntityID: jobID.String(),
			CompanyID: &companyID, Actor: auth.Actor{UserID: userID, CompanyID: companyID},
			After: audit.JSONOf(map[string]any{"inserted": inserted, "skipped": skipped, "errors": len(rowErrors)}),
		})
		return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindCategories, status, inserted, skipped, rowErrors, summary)
	})
	if err != nil {
		s.failJobUnexpected(ctx, jobID, companyID, userID, BulkKindCategories, err)
	}
}

// ============================================================
// 2. Bulk Vendors
// ============================================================

func (s *Service) EnqueueBulkVendors(ctx context.Context, csvText string, actor auth.Actor) (*BulkSetupJob, error) {
	headers, dataRows, err := parseCSVTable(csvText, 500)
	if err != nil {
		_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindVendors, 0,
			[]BulkRowError{{Row: 1, Code: "INVALID_CSV", Message: err.Error()}},
			"Vendor bulk setup failed: "+err.Error())
		return nil, err
	}
	colIdx := mapHeaders(headers)
	if _, ok := colIdx["name"]; !ok {
		msg := `missing required CSV column "name"`
		_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindVendors, len(dataRows),
			[]BulkRowError{{Row: 1, Code: "MISSING_COLUMN", Message: msg}},
			"Vendor bulk setup failed: "+msg)
		return nil, apperr.Validation("MISSING_COLUMN", msg)
	}

	existing := map[string]bool{}
	rows, err := s.db.DBTX().Query(ctx, `SELECT LOWER(name) FROM vendors WHERE company_id = $1`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			existing[strings.TrimSpace(n)] = true
		}
	}
	rows.Close()

	seen := map[string]int{}
	valid := make([]resolvedVendorRow, 0, len(dataRows))
	rowErrors := []BulkRowError{}

	for i, rec := range dataRows {
		rowNum := i + 2
		name := strings.TrimSpace(cell(rec, colIdx, "name"))
		if len(name) < 1 || len(name) > 255 {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_NAME", Message: "name must be 1-255 characters"})
			continue
		}
		key := strings.ToLower(name)
		if existing[key] {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "DUPLICATE_NAME", Message: fmt.Sprintf("vendor %q already exists", name)})
			continue
		}
		if prev, dup := seen[key]; dup {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "CSV_DUPLICATE", Message: fmt.Sprintf("duplicate vendor %q (same as row %d)", name, prev)})
			continue
		}
		seen[key] = rowNum
		valid = append(valid, resolvedVendorRow{
			RowNum:  rowNum,
			Name:    name,
			Phone:   optCell(rec, colIdx, "phone"),
			GSTIN:   optCell(rec, colIdx, "gstin"),
			Address: optCell(rec, colIdx, "address"),
		})
	}

	if len(valid) == 0 {
		return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindVendors, len(dataRows), rowErrors,
			fmt.Sprintf("Vendor setup blocked: 0 valid rows (%d errors)", len(rowErrors)))
	}
	job, err := s.insertQueuedBulkJob(ctx, actor.CompanyID, actor.UserID, BulkKindVendors, len(dataRows), valid, rowErrors)
	if err != nil {
		return nil, err
	}
	if s.bulkWakeup != nil {
		s.bulkWakeup()
	}
	return job, nil
}

func (s *Service) processBulkVendorsJob(ctx context.Context, jobID uuid.UUID, companyID int64, userID uuid.UUID, totalRows int, payloadRaw []byte, rowErrors []BulkRowError) {
	var rows []resolvedVendorRow
	_ = json.Unmarshal(payloadRaw, &rows)

	inserted, skipped := 0, 0
	status := BulkStatusCompleted

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		batch := &pgx.Batch{}
		for _, r := range rows {
			batch.Queue(`
				INSERT INTO vendors (company_id, name, phone, gstin, address)
				VALUES ($1,$2,$3,$4,$5)
				ON CONFLICT (company_id, name) DO NOTHING
			`, companyID, r.Name, r.Phone, r.GSTIN, r.Address)
		}
		br := tx.SendBatch(ctx, batch)
		for _, r := range rows {
			ct, execErr := br.Exec()
			if execErr != nil {
				rowErrors = append(rowErrors, BulkRowError{Row: r.RowNum, Code: "DB_ERROR", Message: execErr.Error()})
				continue
			}
			if ct.RowsAffected() == 0 {
				skipped++
				rowErrors = append(rowErrors, BulkRowError{Row: r.RowNum, Code: "CONFLICT", Message: fmt.Sprintf("vendor %q already exists", r.Name)})
			} else {
				inserted++
			}
		}
		if err := br.Close(); err != nil {
			return err
		}
		if inserted == 0 && len(rowErrors) > 0 {
			status = BulkStatusFailed
		}
		summary := fmt.Sprintf("Vendor bulk setup %s: %d added, %d skipped, %d errors (out of %d rows).", status, inserted, skipped, len(rowErrors), totalRows)
		_ = s.audit.Log(ctx, tx, audit.Entry{
			Action: "vendor.bulk_import", EntityType: "bulk_setup_job", EntityID: jobID.String(),
			CompanyID: &companyID, Actor: auth.Actor{UserID: userID, CompanyID: companyID},
			After: audit.JSONOf(map[string]any{"inserted": inserted, "skipped": skipped, "errors": len(rowErrors)}),
		})
		return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindVendors, status, inserted, skipped, rowErrors, summary)
	})
	if err != nil {
		s.failJobUnexpected(ctx, jobID, companyID, userID, BulkKindVendors, err)
	}
}

// ============================================================
// 3. Bulk Items (+ auto-create Categories/Vendors + optional Opening Stock)
// ============================================================

func (s *Service) EnqueueBulkItems(ctx context.Context, csvText string, actor auth.Actor) (*BulkSetupJob, error) {
	headers, dataRows, err := parseCSVTable(csvText, 500)
	if err != nil {
		_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindItems, 0,
			[]BulkRowError{{Row: 1, Code: "INVALID_CSV", Message: err.Error()}},
			"Items bulk setup failed: "+err.Error())
		return nil, err
	}
	colIdx := mapHeaders(headers)
	for _, reqCol := range []string{"name", "base_uom"} {
		if _, ok := colIdx[reqCol]; !ok {
			msg := fmt.Sprintf("missing required CSV column %q", reqCol)
			_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindItems, len(dataRows),
				[]BulkRowError{{Row: 1, Code: "MISSING_COLUMN", Message: msg}},
				"Items bulk setup failed: "+msg)
			return nil, apperr.Validation("MISSING_COLUMN", msg)
		}
	}

	// Single-pass reference resolution
	existingItemNames := map[string]bool{}
	var activeItemsCount int64
	iRows, err := s.db.DBTX().Query(ctx, `SELECT LOWER(name), is_active FROM items WHERE company_id = $1`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for iRows.Next() {
		var n string
		var active bool
		if iRows.Scan(&n, &active) == nil {
			existingItemNames[strings.TrimSpace(n)] = true
			if active {
				activeItemsCount++
			}
		}
	}
	iRows.Close()

	catByName := map[string]uuid.UUID{}
	cRows, err := s.db.DBTX().Query(ctx, `SELECT id, LOWER(name) FROM categories WHERE company_id = $1 AND is_active = true`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for cRows.Next() {
		var id uuid.UUID
		var n string
		if cRows.Scan(&id, &n) == nil {
			catByName[strings.TrimSpace(n)] = id
		}
	}
	cRows.Close()

	vendorByName := map[string]uuid.UUID{}
	vRows, err := s.db.DBTX().Query(ctx, `SELECT id, LOWER(name) FROM vendors WHERE company_id = $1 AND is_active = true`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for vRows.Next() {
		var id uuid.UUID
		var n string
		if vRows.Scan(&id, &n) == nil {
			vendorByName[strings.TrimSpace(n)] = id
		}
	}
	vRows.Close()

	locs, err := s.repo.ListLocations(ctx, s.db.DBTX(), actor.CompanyID)
	if err != nil {
		return nil, err
	}
	locByKey := map[string]int64{}
	for _, l := range locs {
		locByKey[strings.ToLower(strings.TrimSpace(l.Name))] = l.ID
		if l.Code != nil {
			locByKey[strings.ToUpper(strings.TrimSpace(*l.Code))] = l.ID
		}
		if l.BranchCode != nil && l.Code != nil {
			locByKey[strings.ToUpper(strings.TrimSpace(*l.BranchCode))+"-"+strings.ToUpper(strings.TrimSpace(*l.Code))] = l.ID
		}
	}

	seenNames := map[string]int{}
	valid := make([]resolvedItemRow, 0, len(dataRows))
	rowErrors := []BulkRowError{}

	for i, rec := range dataRows {
		rowNum := i + 2
		name := strings.TrimSpace(cell(rec, colIdx, "name"))
		if len(name) < 1 || len(name) > 255 {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_NAME", Message: "name must be 1-255 characters"})
			continue
		}
		nameKey := strings.ToLower(name)
		if existingItemNames[nameKey] {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "DUPLICATE_NAME", Message: fmt.Sprintf("item %q already exists", name)})
			continue
		}
		if prev, dup := seenNames[nameKey]; dup {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "CSV_DUPLICATE", Message: fmt.Sprintf("duplicate item %q (same as row %d)", name, prev)})
			continue
		}

		baseUOM := strings.ToLower(strings.TrimSpace(cell(rec, colIdx, "base_uom")))
		if !isBulkUOM(baseUOM) {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_UOM", Message: fmt.Sprintf("invalid base_uom %q", baseUOM)})
			continue
		}
		issueUOM := strings.ToLower(strings.TrimSpace(cell(rec, colIdx, "issue_uom")))
		if issueUOM == "" {
			issueUOM = baseUOM
		}

		conv := 1.0
		if rawConv := cell(rec, colIdx, "conversion_factor"); rawConv != "" {
			v, parseErr := strconv.ParseFloat(rawConv, 64)
			if parseErr != nil || v <= 0 {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_CONVERSION", Message: "conversion_factor must be > 0"})
				continue
			}
			conv = v
		}

		itemType := strings.ToLower(strings.TrimSpace(cell(rec, colIdx, "item_type")))
		if itemType == "" {
			itemType = "consumable"
		} else if !isBulkItemType(itemType) {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_ITEM_TYPE", Message: fmt.Sprintf("invalid item_type %q", itemType)})
			continue
		}

		itemClass := strings.ToLower(strings.TrimSpace(cell(rec, colIdx, "item_class")))
		if itemClass == "" {
			itemClass = "overhead"
		} else if !isBulkItemClass(itemClass) {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_ITEM_CLASS", Message: fmt.Sprintf("invalid item_class %q", itemClass)})
			continue
		}

		issueMode := strings.ToLower(strings.TrimSpace(cell(rec, colIdx, "default_issue_mode")))
		if issueMode == "" {
			issueMode = "department"
		} else if !isBulkIssueMode(issueMode) {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_ISSUE_MODE", Message: fmt.Sprintf("invalid default_issue_mode %q", issueMode)})
			continue
		}

		var ratePtr *float64
		if rawRate := firstNonEmptyCell(rec, colIdx, "rate", "last_purchase_rate"); rawRate != "" {
			v, parseErr := strconv.ParseFloat(rawRate, 64)
			if parseErr != nil || v < 0 {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_RATE", Message: "rate must be >= 0"})
				continue
			}
			ratePtr = &v
		}

		reorder := 0.0
		if rawRe := cell(rec, colIdx, "reorder_point"); rawRe != "" {
			v, parseErr := strconv.ParseFloat(rawRe, 64)
			if parseErr != nil || v < 0 {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_REORDER", Message: "reorder_point must be >= 0"})
				continue
			}
			reorder = v
		}

		var threshPtr *float64
		if rawTh := firstNonEmptyCell(rec, colIdx, "large_issue_qty", "approval_threshold_qty"); rawTh != "" {
			v, parseErr := strconv.ParseFloat(rawTh, 64)
			if parseErr != nil || v < 0 {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_THRESHOLD", Message: "large_issue_qty must be >= 0"})
				continue
			}
			threshPtr = &v
		}

		var catID *uuid.UUID
		var catName *string
		if cn := firstNonEmptyCell(rec, colIdx, "category_name", "category"); cn != "" {
			if id, ok := catByName[strings.ToLower(cn)]; ok {
				catID = &id
			} else {
				catName = &cn
			}
		}

		var vendID *uuid.UUID
		var vendName *string
		if vn := firstNonEmptyCell(rec, colIdx, "preferred_vendor", "vendor"); vn != "" {
			if id, ok := vendorByName[strings.ToLower(vn)]; ok {
				vendID = &id
			} else {
				vendName = &vn
			}
		}

		// Optional opening stock per item
		var openGodownID *int64
		var openQtyPtr, openRatePtr *float64
		openGodownRef := cell(rec, colIdx, "opening_godown")
		rawOpenQty := cell(rec, colIdx, "opening_qty")
		if rawOpenQty != "" {
			oq, parseErr := strconv.ParseFloat(rawOpenQty, 64)
			if parseErr != nil || oq < 0 {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_OPENING_QTY", Message: "opening_qty must be >= 0"})
				continue
			}
			if oq > 0 {
				if openGodownRef == "" {
					rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "MISSING_OPENING_GODOWN", Message: "opening_godown is required when opening_qty > 0"})
					continue
				}
				gid, found := locByKey[strings.ToUpper(openGodownRef)]
				if !found {
					gid, found = locByKey[strings.ToLower(openGodownRef)]
				}
				if !found {
					rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_GODOWN", Message: fmt.Sprintf("opening_godown %q not found", openGodownRef)})
					continue
				}
				openGodownID = &gid
				openQtyPtr = &oq
				if rawOR := cell(rec, colIdx, "opening_rate"); rawOR != "" {
					orVal, rErr := strconv.ParseFloat(rawOR, 64)
					if rErr != nil || orVal < 0 {
						rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_OPENING_RATE", Message: "opening_rate must be >= 0"})
						continue
					}
					openRatePtr = &orVal
				} else {
					openRatePtr = ratePtr
				}
			}
		}

		seenNames[nameKey] = rowNum
		valid = append(valid, resolvedItemRow{
			RowNum:               rowNum,
			Name:                 name,
			ShortName:            optCell(rec, colIdx, "short_name"),
			SKU:                  optCell(rec, colIdx, "sku"),
			BaseUOM:              baseUOM,
			IssueUOM:             issueUOM,
			ConversionFactor:     conv,
			CategoryID:           catID,
			CategoryName:         catName,
			PreferredVendorID:    vendID,
			PreferredVendorName:  vendName,
			ItemType:             itemType,
			ItemClass:            itemClass,
			DefaultIssueMode:     issueMode,
			LastPurchaseRate:     ratePtr,
			ReorderPoint:         reorder,
			ApprovalThresholdQty: threshPtr,
			OpeningGodownID:      openGodownID,
			OpeningQty:           openQtyPtr,
			OpeningRate:          openRatePtr,
		})
	}

	// Pre-flight plan item limit check
	limits, err := billing.ResolveLimits(ctx, s.db.DBTX(), actor.CompanyID)
	if err != nil {
		return nil, err
	}
	if limits.MaxItems != -1 && len(valid) > 0 {
		projected := activeItemsCount + int64(len(valid))
		if projected > int64(limits.MaxItems) {
			limitMsg := fmt.Sprintf(
				"Plan %q allows max %d items (currently %d, trying to add %d). Upgrade plan or reduce rows.",
				limits.Plan, limits.MaxItems, activeItemsCount, len(valid),
			)
			rowErrors = append([]BulkRowError{{Row: 0, Code: "PLAN_LIMIT_ITEMS", Message: limitMsg}}, rowErrors...)
			return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindItems, len(dataRows), rowErrors, limitMsg)
		}
	}

	if len(valid) == 0 {
		return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindItems, len(dataRows), rowErrors,
			fmt.Sprintf("Items setup blocked: 0 valid rows (%d errors)", len(rowErrors)))
	}

	job, err := s.insertQueuedBulkJob(ctx, actor.CompanyID, actor.UserID, BulkKindItems, len(dataRows), valid, rowErrors)
	if err != nil {
		return nil, err
	}
	if s.bulkWakeup != nil {
		s.bulkWakeup()
	}
	return job, nil
}

func (s *Service) processBulkItemsJob(ctx context.Context, jobID uuid.UUID, companyID int64, userID uuid.UUID, totalRows int, payloadRaw []byte, rowErrors []BulkRowError) {
	var rows []resolvedItemRow
	_ = json.Unmarshal(payloadRaw, &rows)

	inserted, skipped := 0, 0
	status := BulkStatusCompleted
	type openingEntry struct {
		rowNum   int
		godownID int64
		itemID   uuid.UUID
		qty      float64
		rate     *float64
	}
	var openings []openingEntry

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, companyID); err != nil {
			return err
		}
		limits, err := billing.ResolveLimits(ctx, tx, companyID)
		if err != nil {
			return err
		}
		if limits.MaxItems != -1 {
			var curCount int64
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM items WHERE company_id = $1 AND is_active = true`, companyID).Scan(&curCount); err != nil {
				return err
			}
			if curCount+int64(len(rows)) > int64(limits.MaxItems) {
				msg := fmt.Sprintf("Plan %q allows max %d items (currently %d, trying to add %d).", limits.Plan, limits.MaxItems, curCount, len(rows))
				rowErrors = append([]BulkRowError{{Row: 0, Code: "PLAN_LIMIT_ITEMS", Message: msg}}, rowErrors...)
				return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindItems, BulkStatusFailed, 0, 0, rowErrors, msg)
			}
		}

		// Auto-create any missing categories & vendors referenced in CSV
		catCache := map[string]uuid.UUID{}
		vendCache := map[string]uuid.UUID{}
		for i := range rows {
			r := &rows[i]
			if r.CategoryID == nil && r.CategoryName != nil {
				k := strings.ToLower(strings.TrimSpace(*r.CategoryName))
				if id, ok := catCache[k]; ok {
					r.CategoryID = &id
				} else {
					var id uuid.UUID
					if err := tx.QueryRow(ctx, `
						INSERT INTO categories (company_id, name) VALUES ($1, $2)
						ON CONFLICT (company_id, name) DO UPDATE SET name = EXCLUDED.name
						RETURNING id
					`, companyID, *r.CategoryName).Scan(&id); err != nil {
						return err
					}
					catCache[k] = id
					r.CategoryID = &id
				}
			}
			if r.PreferredVendorID == nil && r.PreferredVendorName != nil {
				k := strings.ToLower(strings.TrimSpace(*r.PreferredVendorName))
				if id, ok := vendCache[k]; ok {
					r.PreferredVendorID = &id
				} else {
					var id uuid.UUID
					if err := tx.QueryRow(ctx, `
						INSERT INTO vendors (company_id, name) VALUES ($1, $2)
						ON CONFLICT (company_id, name) DO UPDATE SET name = EXCLUDED.name
						RETURNING id
					`, companyID, *r.PreferredVendorName).Scan(&id); err != nil {
						return err
					}
					vendCache[k] = id
					r.PreferredVendorID = &id
				}
			}
		}

		for _, r := range rows {
			sp, spErr := tx.Begin(ctx)
			if spErr != nil {
				return spErr
			}
			qrTok, qrErr := generateBulkQRToken()
			if qrErr != nil {
				_ = sp.Rollback(ctx)
				return qrErr
			}

			var itemID uuid.UUID
			err := sp.QueryRow(ctx, `
				INSERT INTO items (
					company_id, qr_token, sku, name, short_name, category_id,
					item_class, default_issue_mode, item_type,
					base_uom, issue_uom, conversion_factor,
					reorder_point, approval_threshold_qty,
					preferred_vendor_id, last_purchase_rate
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
				ON CONFLICT (company_id, name) DO NOTHING
				RETURNING id
			`,
				companyID, qrTok, r.SKU, r.Name, r.ShortName, r.CategoryID,
				r.ItemClass, r.DefaultIssueMode, r.ItemType,
				r.BaseUOM, r.IssueUOM, r.ConversionFactor,
				r.ReorderPoint, r.ApprovalThresholdQty,
				r.PreferredVendorID, r.LastPurchaseRate,
			).Scan(&itemID)
			if err != nil {
				_ = sp.Rollback(ctx)
				skipped++
				rowErrors = append(rowErrors, BulkRowError{Row: r.RowNum, Code: "ITEM_CONFLICT", Message: fmt.Sprintf("item %q skipped: %v", r.Name, err)})
				continue
			}

			if r.PreferredVendorID != nil {
				_, _ = sp.Exec(ctx, `
					INSERT INTO item_vendors (item_id, vendor_id, last_rate, is_preferred)
					VALUES ($1, $2, $3, true)
					ON CONFLICT (item_id, vendor_id) DO UPDATE SET
						last_rate = COALESCE(EXCLUDED.last_rate, item_vendors.last_rate),
						is_preferred = true
				`, itemID, *r.PreferredVendorID, r.LastPurchaseRate)
			}

			if err := sp.Commit(ctx); err != nil {
				return err
			}
			inserted++

			if r.OpeningGodownID != nil && r.OpeningQty != nil && *r.OpeningQty > 0 {
				openings = append(openings, openingEntry{
					rowNum:   r.RowNum,
					godownID: *r.OpeningGodownID,
					itemID:   itemID,
					qty:      *r.OpeningQty,
					rate:     r.OpeningRate,
				})
			}
		}

		if inserted == 0 && len(rowErrors) > 0 {
			status = BulkStatusFailed
		}
		summary := fmt.Sprintf("Items bulk setup %s: %d added, %d skipped, %d errors (out of %d rows).", status, inserted, skipped, len(rowErrors), totalRows)
		_ = s.audit.Log(ctx, tx, audit.Entry{
			Action: "item.bulk_import", EntityType: "bulk_setup_job", EntityID: jobID.String(),
			CompanyID: &companyID, Actor: auth.Actor{UserID: userID, CompanyID: companyID},
			After: audit.JSONOf(map[string]any{"inserted": inserted, "skipped": skipped, "errors": len(rowErrors)}),
		})
		return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindItems, status, inserted, skipped, rowErrors, summary)
	})
	if err != nil {
		s.failJobUnexpected(ctx, jobID, companyID, userID, BulkKindItems, err)
		return
	}

	// Post optional opening stock entries via ledger.Service
	if len(openings) > 0 && s.ledgerSvc != nil {
		actor := auth.Actor{UserID: userID, CompanyID: companyID}
		for _, op := range openings {
			if _, opErr := s.ledgerSvc.Opening(ctx, op.godownID, ledger.ReceiveRequest{
				ItemID:   op.itemID,
				Quantity: op.qty,
				Rate:     op.rate,
			}, actor); opErr != nil {
				rowErrors = append(rowErrors, BulkRowError{Row: op.rowNum, Code: "OPENING_STOCK_FAILED", Message: opErr.Error()})
			}
		}
	}
}

// ============================================================
// 4. Bulk Stock (Opening / Receive / Issue)
// ============================================================

func (s *Service) EnqueueBulkStock(ctx context.Context, csvText string, actor auth.Actor) (*BulkSetupJob, error) {
	headers, dataRows, err := parseCSVTable(csvText, 500)
	if err != nil {
		_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindStock, 0,
			[]BulkRowError{{Row: 1, Code: "INVALID_CSV", Message: err.Error()}},
			"Stock bulk setup failed: "+err.Error())
		return nil, err
	}
	colIdx := mapHeaders(headers)
	for _, reqCol := range []string{"godown", "txn_type", "item", "quantity"} {
		if _, ok := colIdx[reqCol]; !ok {
			msg := fmt.Sprintf("missing required CSV column %q", reqCol)
			_, _ = s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindStock, len(dataRows),
				[]BulkRowError{{Row: 1, Code: "MISSING_COLUMN", Message: msg}},
				"Stock bulk setup failed: "+msg)
			return nil, apperr.Validation("MISSING_COLUMN", msg)
		}
	}

	// Resolve accessible godowns
	accLocs, err := s.repo.ListAccessibleLocations(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID, actor.LocationScope, actor.PrimaryLocationID)
	if err != nil {
		return nil, err
	}
	manageLocByKey := map[string]int64{}
	for _, l := range accLocs {
		if l.AccessLevel != "manage" {
			continue
		}
		manageLocByKey[strings.ToLower(strings.TrimSpace(l.Name))] = l.ID
		if l.Code != nil {
			manageLocByKey[strings.ToUpper(strings.TrimSpace(*l.Code))] = l.ID
		}
		if l.BranchCode != nil && l.Code != nil {
			manageLocByKey[strings.ToUpper(strings.TrimSpace(*l.BranchCode))+"-"+strings.ToUpper(strings.TrimSpace(*l.Code))] = l.ID
		}
	}

	// Resolve items (by qr_token, sku, or name)
	itemByKey := map[string]uuid.UUID{}
	iRows, err := s.db.DBTX().Query(ctx, `SELECT id, LOWER(name), qr_token, COALESCE(sku,'') FROM items WHERE company_id = $1 AND is_active = true`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for iRows.Next() {
		var id uuid.UUID
		var name, qr, sku string
		if iRows.Scan(&id, &name, &qr, &sku) == nil {
			itemByKey[strings.TrimSpace(name)] = id
			itemByKey[strings.ToUpper(strings.TrimSpace(qr))] = id
			if sku != "" {
				itemByKey[strings.ToUpper(strings.TrimSpace(sku))] = id
			}
		}
	}
	iRows.Close()

	// Resolve vendors
	vendorByName := map[string]uuid.UUID{}
	vRows, err := s.db.DBTX().Query(ctx, `SELECT id, LOWER(name) FROM vendors WHERE company_id = $1 AND is_active = true`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for vRows.Next() {
		var id uuid.UUID
		var n string
		if vRows.Scan(&id, &n) == nil {
			vendorByName[strings.TrimSpace(n)] = id
		}
	}
	vRows.Close()

	// Resolve team persons (by username or full_name)
	personByKey := map[string]uuid.UUID{}
	pRows, err := s.db.DBTX().Query(ctx, `
		SELECT ce.user_id, LOWER(u.username), LOWER(COALESCE(NULLIF(u.full_name,''), u.username))
		FROM company_employees ce
		JOIN company_users u ON u.user_id = ce.user_id
		WHERE ce.company_id = $1 AND ce.is_active = true AND u.is_active = true
	`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for pRows.Next() {
		var uid uuid.UUID
		var uname, fname string
		if pRows.Scan(&uid, &uname, &fname) == nil {
			personByKey[strings.TrimSpace(uname)] = uid
			personByKey[strings.TrimSpace(fname)] = uid
		}
	}
	pRows.Close()

	// Resolve cost centers (by type|name or name or code)
	ccByKey := map[string]uuid.UUID{}
	ccRows, err := s.db.DBTX().Query(ctx, `SELECT id, type, LOWER(name), COALESCE(code,'') FROM cost_centers WHERE company_id = $1 AND is_active = true`, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	for ccRows.Next() {
		var id uuid.UUID
		var t, n, c string
		if ccRows.Scan(&id, &t, &n, &c) == nil {
			ccByKey[t+"|"+strings.TrimSpace(n)] = id
			ccByKey[strings.TrimSpace(n)] = id
			if c != "" {
				ccByKey[strings.ToUpper(strings.TrimSpace(c))] = id
			}
		}
	}
	ccRows.Close()

	valid := make([]resolvedStockRow, 0, len(dataRows))
	rowErrors := []BulkRowError{}

	for i, rec := range dataRows {
		rowNum := i + 2
		gRef := cell(rec, colIdx, "godown")
		gid, gFound := manageLocByKey[strings.ToUpper(gRef)]
		if !gFound {
			gid, gFound = manageLocByKey[strings.ToLower(gRef)]
		}
		if !gFound {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_OR_DENIED_GODOWN", Message: fmt.Sprintf("godown %q not found or you lack manage access", gRef)})
			continue
		}

		txnType := strings.ToLower(strings.TrimSpace(cell(rec, colIdx, "txn_type")))
		switch txnType {
		case "opening":
			if !actor.Mask.HasAny(auth.PermStoreReceiveCreate | auth.PermStoreAdjustmentCreate) {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "FORBIDDEN", Message: "missing permission for opening stock"})
				continue
			}
		case "receipt", "receive":
			txnType = "receipt"
			if !actor.Mask.Has(auth.PermStoreReceiveCreate) {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "FORBIDDEN", Message: "missing store.receive.create permission"})
				continue
			}
		case "issue":
			if !actor.Mask.Has(auth.PermStoreIssueCreate) {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "FORBIDDEN", Message: "missing store.issue.create permission"})
				continue
			}
		default:
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_TXN_TYPE", Message: fmt.Sprintf("txn_type %q must be opening, receipt, or issue", txnType)})
			continue
		}

		itemRef := cell(rec, colIdx, "item")
		itemID, iFound := itemByKey[strings.ToUpper(itemRef)]
		if !iFound {
			itemID, iFound = itemByKey[strings.ToLower(itemRef)]
		}
		if !iFound {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_ITEM", Message: fmt.Sprintf("item %q not found", itemRef)})
			continue
		}

		qty, qErr := strconv.ParseFloat(cell(rec, colIdx, "quantity"), 64)
		if qErr != nil || qty <= 0 {
			rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_QUANTITY", Message: "quantity must be > 0"})
			continue
		}

		var ratePtr *float64
		if rawRate := cell(rec, colIdx, "rate"); rawRate != "" {
			rv, rErr := strconv.ParseFloat(rawRate, 64)
			if rErr != nil || rv < 0 {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_RATE", Message: "rate must be >= 0"})
				continue
			}
			ratePtr = &rv
		}

		var vendorID *uuid.UUID
		if vName := cell(rec, colIdx, "vendor"); vName != "" {
			id, ok := vendorByName[strings.ToLower(vName)]
			if !ok {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_VENDOR", Message: fmt.Sprintf("vendor %q not found", vName)})
				continue
			}
			vendorID = &id
		}

		var issuedToType string
		var issuedToID *uuid.UUID
		if txnType == "issue" {
			issuedToType = strings.ToLower(strings.TrimSpace(cell(rec, colIdx, "issued_to_type")))
			if issuedToType == "" {
				issuedToType = "person"
			}
			recipRef := cell(rec, colIdx, "recipient")
			if recipRef == "" {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "MISSING_RECIPIENT", Message: "recipient is required for issue"})
				continue
			}
			if issuedToType == "person" {
				uid, ok := personByKey[strings.ToLower(recipRef)]
				if !ok {
					rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_PERSON", Message: fmt.Sprintf("team member %q not found", recipRef)})
					continue
				}
				issuedToID = &uid
			} else if issuedToType == "line" || issuedToType == "machine" || issuedToType == "department" {
				cid, ok := ccByKey[issuedToType+"|"+strings.ToLower(recipRef)]
				if !ok {
					cid, ok = ccByKey[strings.ToLower(recipRef)]
				}
				if !ok {
					cid, ok = ccByKey[strings.ToUpper(recipRef)]
				}
				if !ok {
					rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "UNKNOWN_COST_CENTER", Message: fmt.Sprintf("%s %q not found", issuedToType, recipRef)})
					continue
				}
				issuedToID = &cid
			} else {
				rowErrors = append(rowErrors, BulkRowError{Row: rowNum, Code: "INVALID_ISSUED_TO_TYPE", Message: "issued_to_type must be person, line, machine, or department"})
				continue
			}
		}

		valid = append(valid, resolvedStockRow{
			RowNum:       rowNum,
			GodownID:     gid,
			TxnType:      txnType,
			ItemID:       itemID,
			Quantity:     qty,
			UOM:          strings.ToLower(cell(rec, colIdx, "uom")),
			Rate:         ratePtr,
			VendorID:     vendorID,
			IssuedToType: issuedToType,
			IssuedToID:   issuedToID,
			BatchNo:      optCell(rec, colIdx, "batch_no"),
			ReferenceNo:  optCell(rec, colIdx, "reference_no"),
			Notes:        optCell(rec, colIdx, "notes"),
		})
	}

	if len(valid) == 0 {
		return s.recordAndNotifyFailure(ctx, actor.CompanyID, actor.UserID, BulkKindStock, len(dataRows), rowErrors,
			fmt.Sprintf("Stock bulk setup blocked: 0 valid rows (%d errors)", len(rowErrors)))
	}

	job, err := s.insertQueuedBulkJob(ctx, actor.CompanyID, actor.UserID, BulkKindStock, len(dataRows), valid, rowErrors)
	if err != nil {
		return nil, err
	}
	if s.bulkWakeup != nil {
		s.bulkWakeup()
	}
	return job, nil
}

func (s *Service) processBulkStockJob(ctx context.Context, jobID uuid.UUID, companyID int64, userID uuid.UUID, totalRows int, payloadRaw []byte, rowErrors []BulkRowError) {
	if s.ledgerSvc == nil {
		s.failJobUnexpected(ctx, jobID, companyID, userID, BulkKindStock, fmt.Errorf("ledger service not wired"))
		return
	}

	var rows []resolvedStockRow
	_ = json.Unmarshal(payloadRaw, &rows)

	actor := s.rebuildActorForBulk(ctx, companyID, userID)

	inserted, skipped := 0, 0
	for _, r := range rows {
		var err error
		switch r.TxnType {
		case "opening":
			_, err = s.ledgerSvc.Opening(ctx, r.GodownID, ledger.ReceiveRequest{
				ItemID:      r.ItemID,
				Quantity:    r.Quantity,
				UOM:         r.UOM,
				Rate:        r.Rate,
				ReferenceNo: r.ReferenceNo,
				Notes:       r.Notes,
			}, actor)
		case "receipt":
			_, err = s.ledgerSvc.Receive(ctx, r.GodownID, ledger.ReceiveRequest{
				ItemID:      r.ItemID,
				Quantity:    r.Quantity,
				UOM:         r.UOM,
				Rate:        r.Rate,
				VendorID:    r.VendorID,
				ReferenceNo: r.ReferenceNo,
				Notes:       r.Notes,
			}, actor)
		case "issue":
			_, err = s.ledgerSvc.Issue(ctx, r.GodownID, ledger.IssueRequest{
				ItemID:       r.ItemID,
				Quantity:     r.Quantity,
				UOM:          r.UOM,
				IssuedToType: r.IssuedToType,
				IssuedToID:   r.IssuedToID,
				BatchNo:      r.BatchNo,
				ReferenceNo:  r.ReferenceNo,
				Notes:        r.Notes,
			}, actor)
		}
		if err != nil {
			skipped++
			rowErrors = append(rowErrors, BulkRowError{Row: r.RowNum, Code: apperr.CodeOf(err), Message: apperr.MessageOf(err)})
			continue
		}
		inserted++
	}

	status := BulkStatusCompleted
	if inserted == 0 && len(rowErrors) > 0 {
		status = BulkStatusFailed
	}
	summary := fmt.Sprintf("Stock bulk setup %s: %d posted, %d failed/skipped, %d total errors (out of %d rows).",
		status, inserted, skipped, len(rowErrors), totalRows)

	_ = s.db.WithTx(ctx, func(tx pgx.Tx) error {
		_ = s.audit.Log(ctx, tx, audit.Entry{
			Action: "stock.bulk_import", EntityType: "bulk_setup_job", EntityID: jobID.String(),
			CompanyID: &companyID, Actor: actor,
			After: audit.JSONOf(map[string]any{"posted": inserted, "skipped": skipped, "errors": len(rowErrors)}),
		})
		return s.finalizeBulkJobTx(ctx, tx, jobID, companyID, userID, BulkKindStock, status, inserted, skipped, rowErrors, summary)
	})
}

func (s *Service) rebuildActorForBulk(ctx context.Context, companyID int64, userID uuid.UUID) auth.Actor {
	actor := auth.Actor{Kind: auth.ActorKindCompanyUser, CompanyID: companyID, UserID: userID}
	var roleID uuid.UUID
	var primaryLoc *int64
	if err := s.db.DBTX().QueryRow(ctx, `
		SELECT u.username, cr.role_id, cr.role_name, ce.location_access_scope, ce.primary_location_id
		FROM company_employees ce
		JOIN company_users u ON u.user_id = ce.user_id
		JOIN company_roles cr ON cr.role_id = ce.role_id
		WHERE ce.company_id = $1 AND ce.user_id = $2
	`, companyID, userID).Scan(&actor.Username, &roleID, &actor.RoleName, &actor.LocationScope, &primaryLoc); err == nil {
		if primaryLoc != nil {
			actor.PrimaryLocationID = *primaryLoc
		}
		pRows, pErr := s.db.DBTX().Query(ctx, `
			SELECT p.permission_name
			FROM company_role_permissions crp
			JOIN permissions p ON p.permission_id = crp.permission_id
			WHERE crp.role_id = $1
		`, roleID)
		if pErr == nil {
			var mask auth.Mask
			for pRows.Next() {
				var pname string
				if pRows.Scan(&pname) == nil {
					if bit, ok := auth.PermFromName(pname); ok {
						mask |= bit
					}
				}
			}
			pRows.Close()
			actor.Mask = mask
		}
	}
	return actor
}

func generateBulkQRToken() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "ITM-" + strings.ToUpper(hex.EncodeToString(b)), nil
}

func isBulkUOM(u string) bool {
	switch u {
	case "pcs", "kg", "g", "litre", "ml", "metre", "box", "pack", "roll", "cone", "drum", "set":
		return true
	}
	return false
}

func isBulkItemType(t string) bool {
	switch t {
	case "consumable", "raw_material", "semi_finished", "finished_good", "spare_part":
		return true
	}
	return false
}
func isBulkItemClass(c string) bool {
	switch c {
	case "intensity", "cadence", "continuous", "batch", "overhead":
		return true
	}
	return false
}

func isBulkIssueMode(m string) bool {
	switch m {
	case "person", "line", "machine", "department":
		return true
	}
	return false
}