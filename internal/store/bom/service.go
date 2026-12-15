package bom

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/notifications"
)

type Service struct {
	db        *db.Client
	repo      *Repository
	ledgerSvc *ledger.Service
	notifSvc  *notifications.Service
	audit     *audit.Service
	log       *slog.Logger
}

func NewService(
	dbClient *db.Client,
	repo *Repository,
	ledgerSvc *ledger.Service,
	notifSvc *notifications.Service,
	auditSvc *audit.Service,
	log *slog.Logger,
) *Service {
	return &Service{
		db:        dbClient,
		repo:      repo,
		ledgerSvc: ledgerSvc,
		notifSvc:  notifSvc,
		audit:     auditSvc,
		log:       log,
	}
}

func (s *Service) ListBOMs(ctx context.Context, companyID int64, productItemID *uuid.UUID) ([]*BOMHeader, error) {
	return s.repo.ListBOMs(ctx, s.db.DBTX(), companyID, productItemID, true)
}

func (s *Service) GetBOM(ctx context.Context, companyID int64, bomID uuid.UUID) (*BOMHeader, error) {
	return s.repo.GetBOMByID(ctx, s.db.DBTX(), companyID, bomID)
}

func (s *Service) CreateBOM(ctx context.Context, req CreateBOMRequest, actor auth.Actor, ip, ua string) (*BOMHeader, error) {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "Standard"
	}
	if req.ProductItemID == uuid.Nil {
		return nil, apperr.Validation("MISSING_PRODUCT_ITEM", "product_item_id is required")
	}
	if req.OutputQty <= 0 {
		return nil, apperr.Validation("INVALID_OUTPUT_QTY", "output_qty must be > 0")
	}
	if len(req.Inputs) == 0 {
		return nil, apperr.Validation("MISSING_INPUTS", "at least one input material is required")
	}
	if err := validateBOMItems(req.ProductItemID, req.Inputs, req.CoOutputs); err != nil {
		return nil, err
	}

	var out *BOMHeader
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.ensureActiveCompanyItems(ctx, tx, actor.CompanyID, req.ProductItemID, req.Inputs, req.CoOutputs); err != nil {
			return err
		}
		allBOMs, err := s.repo.ListBOMs(ctx, tx, actor.CompanyID, nil, true)
		if err != nil {
			return err
		}
		if hasCycleWithCandidate(allBOMs, req.ProductItemID, req.Inputs) {
			return ErrBOMCycle
		}
		hasExisting := false
		for _, b := range allBOMs {
			if b.ProductItemID == req.ProductItemID {
				hasExisting = true
				break
			}
		}
		if !hasExisting {
			req.IsDefault = true
		}

		out, err = s.repo.CreateBOM(ctx, tx, actor.CompanyID, actor.UserID, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "bom.create", EntityType: "bom_header", EntityID: out.ID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, After: audit.JSONOf(out), IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *Service) UpdateBOM(ctx context.Context, bomID uuid.UUID, req UpdateBOMRequest, actor auth.Actor, ip, ua string) (*BOMHeader, error) {
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if n == "" {
			return nil, apperr.Validation("INVALID_NAME", "name cannot be empty")
		}
		req.Name = &n
	}
	if req.OutputQty != nil && *req.OutputQty <= 0 {
		return nil, apperr.Validation("INVALID_OUTPUT_QTY", "output_qty must be > 0")
	}
	if req.Inputs != nil && len(req.Inputs) == 0 {
		return nil, apperr.Validation("MISSING_INPUTS", "at least one input material is required")
	}

	var after *BOMHeader
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		before, err := s.repo.GetBOMByID(ctx, tx, actor.CompanyID, bomID)
		if err != nil {
			return err
		}

		productID := before.ProductItemID
		if req.ProductItemID != nil {
			productID = *req.ProductItemID
		}

		effectiveInputs := req.Inputs
		if effectiveInputs == nil {
			effectiveInputs = make([]BOMInputRequest, len(before.Inputs))
			for i, in := range before.Inputs {
				so := in.SortOrder
				effectiveInputs[i] = BOMInputRequest{ItemID: in.ItemID, Quantity: in.Quantity, SortOrder: &so}
			}
		}
		effectiveCoOutputs := req.CoOutputs
		if effectiveCoOutputs == nil {
			effectiveCoOutputs = make([]BOMCoOutputRequest, len(before.CoOutputs))
			for i, co := range before.CoOutputs {
				effectiveCoOutputs[i] = BOMCoOutputRequest{ItemID: co.ItemID, Quantity: co.Quantity}
			}
		}

		if err := validateBOMItems(productID, effectiveInputs, effectiveCoOutputs); err != nil {
			return err
		}
		if err := s.ensureActiveCompanyItems(ctx, tx, actor.CompanyID, productID, effectiveInputs, effectiveCoOutputs); err != nil {
			return err
		}

		allBOMs, err := s.repo.ListBOMs(ctx, tx, actor.CompanyID, nil, true)
		if err != nil {
			return err
		}
		filtered := make([]*BOMHeader, 0, len(allBOMs))
		for _, b := range allBOMs {
			if b.ID != bomID {
				filtered = append(filtered, b)
			}
		}
		if hasCycleWithCandidate(filtered, productID, effectiveInputs) {
			return ErrBOMCycle
		}

		after, err = s.repo.UpdateBOM(ctx, tx, actor.CompanyID, bomID, req, before)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "bom.update", EntityType: "bom_header", EntityID: bomID.String(),
			CompanyID: &actor.CompanyID, Actor: actor,
			Before: audit.JSONOf(before), After: audit.JSONOf(after),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return after, err
}

func (s *Service) ListStockAvailability(ctx context.Context, companyID int64, godownID *int64, search, itemType string) ([]*GodownStockAvailability, error) {
	return s.repo.ListStockAvailability(ctx, s.db.DBTX(), companyID, godownID, strings.TrimSpace(search), strings.TrimSpace(itemType))
}

func (s *Service) CalculateATP(ctx context.Context, companyID, godownID int64, req CalculateATPRequest) (*ATPResult, error) {
	if godownID <= 0 {
		return nil, apperr.Validation("GODOWN_REQUIRED", "select a specific godown to calculate availability")
	}
	if req.ProductItemID == uuid.Nil {
		return nil, apperr.Validation("MISSING_PRODUCT_ITEM", "product_item_id is required")
	}
	if req.TargetQty != nil && *req.TargetQty <= 0 {
		return nil, apperr.Validation("INVALID_TARGET_QTY", "target_qty must be > 0")
	}
	return s.computeATP(ctx, s.db.DBTX(), companyID, godownID, req.ProductItemID, req.BOMID, req.TargetQty)
}

func (s *Service) ListHolds(ctx context.Context, companyID int64, godownID *int64, status string) ([]*ProductionHold, error) {
	return s.repo.ListHolds(ctx, s.db.DBTX(), companyID, godownID, strings.TrimSpace(status))
}

func (s *Service) CreateHold(ctx context.Context, godownID int64, req CreateHoldRequest, actor auth.Actor, ip, ua string) (*ProductionHold, error) {
	if godownID <= 0 {
		return nil, apperr.Validation("GODOWN_REQUIRED", "select a specific godown to put stock on hold")
	}
	if req.ProductItemID == uuid.Nil {
		return nil, apperr.Validation("MISSING_PRODUCT_ITEM", "product_item_id is required")
	}
	if req.HoldQty <= 0 {
		return nil, apperr.Validation("INVALID_HOLD_QTY", "hold_qty must be > 0")
	}

	var holdID uuid.UUID
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		_, _ = tx.Exec(ctx, `SELECT 1 FROM stock_balance WHERE company_id = $1 AND godown_id = $2 FOR UPDATE`, actor.CompanyID, godownID)
		_, _ = tx.Exec(ctx, `SELECT 1 FROM production_holds WHERE company_id = $1 AND godown_id = $2 AND status = 'active' FOR UPDATE`, actor.CompanyID, godownID)

		qty := req.HoldQty
		atp, err := s.computeATP(ctx, tx, actor.CompanyID, godownID, req.ProductItemID, req.BOMID, &qty)
		if err != nil {
			return err
		}
		if atp.CanProduceTarget != nil && !*atp.CanProduceTarget {
			bName := "materials"
			if atp.BottleneckItemName != nil {
				bName = *atp.BottleneckItemName
			}
			return apperr.Conflict("INSUFFICIENT_AVAILABLE_STOCK",
				fmt.Sprintf("cannot hold %.4g %s of %s; max available without hold is %.4g (bottleneck: %s)",
					req.HoldQty, atp.ProductUOM, atp.ProductName, atp.MaxTotalProducible, bName))
		}

		allBOMs, err := s.repo.ListBOMs(ctx, tx, actor.CompanyID, nil, true)
		if err != nil {
			return err
		}
		snapMap, err := s.repo.LoadGodownItemAvailabilityMap(ctx, tx, actor.CompanyID, godownID)
		if err != nil {
			return err
		}
		bom, defaultByProd := selectBOMAndMap(allBOMs, req.ProductItemID, req.BOMID)
		if bom == nil {
			return ErrBOMNotFound
		}

		avail := make(map[uuid.UUID]float64, len(snapMap))
		for id, st := range snapMap {
			avail[id] = math.Max(0, st.OnHand-st.OnHold)
		}
		work := cloneFloatMap(avail)
		ok, _ := simulateProduce(bom, req.HoldQty, defaultByProd, work, true, map[uuid.UUID]bool{})
		if !ok {
			return ErrInsufficientAvail
		}

		err = tx.QueryRow(ctx, `
			INSERT INTO production_holds (
				company_id, godown_id, product_item_id, bom_id, hold_qty, status, reference_no, notes, created_by
			) VALUES ($1,$2,$3,$4,$5,'active',$6,$7,$8)
			RETURNING id
		`, actor.CompanyID, godownID, req.ProductItemID, bom.ID, round4(req.HoldQty), trimPtr(req.ReferenceNo), trimPtr(req.Notes), actor.UserID).Scan(&holdID)
		if err != nil {
			return fmt.Errorf("insert production_hold: %w", err)
		}

		for itemID, startQty := range avail {
			used := round4(startQty - work[itemID])
			if used > 0.00001 {
				if _, err := tx.Exec(ctx, `
					INSERT INTO production_hold_allocations (hold_id, company_id, godown_id, item_id, reserved_qty, status)
					VALUES ($1,$2,$3,$4,$5,'active')
				`, holdID, actor.CompanyID, godownID, itemID, used); err != nil {
					return fmt.Errorf("insert hold allocation: %w", err)
				}
			}
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "production_hold.create", EntityType: "production_hold", EntityID: holdID.String(),
			CompanyID: &actor.CompanyID, Actor: actor,
			After: audit.JSONOf(map[string]any{"product_item_id": req.ProductItemID, "hold_qty": req.HoldQty, "godown_id": godownID}),
			IPAddress: ip, UserAgent: ua,
		})
	})
	if err != nil {
		return nil, err
	}
	return s.repo.GetHoldByID(ctx, s.db.DBTX(), actor.CompanyID, holdID)
}

func (s *Service) ReleaseHold(ctx context.Context, holdID uuid.UUID, actor auth.Actor, ip, ua string) (*ProductionHold, error) {
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		var status string
		err := tx.QueryRow(ctx, `
			SELECT status FROM production_holds
			WHERE company_id = $1 AND id = $2
			FOR UPDATE
		`, actor.CompanyID, holdID).Scan(&status)
		if err == pgx.ErrNoRows {
			return ErrHoldNotFound
		}
		if err != nil {
			return err
		}
		if status != "active" {
			return ErrHoldNotActive
		}
		if _, err := tx.Exec(ctx, `
			UPDATE production_holds
			SET status = 'released', released_by = $3, released_at = now(), updated_at = now()
			WHERE company_id = $1 AND id = $2
		`, actor.CompanyID, holdID, actor.UserID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE production_hold_allocations
			SET status = 'released'
			WHERE hold_id = $1 AND status = 'active'
		`, holdID); err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "production_hold.release", EntityType: "production_hold", EntityID: holdID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, IPAddress: ip, UserAgent: ua,
		})
	})
	if err != nil {
		return nil, err
	}
	return s.repo.GetHoldByID(ctx, s.db.DBTX(), actor.CompanyID, holdID)
}

// ── Multi-level ATP Simulator ───────────────────────────────────────────────

func (s *Service) computeATP(
	ctx context.Context,
	q db.DBTX,
	companyID, godownID int64,
	productItemID uuid.UUID,
	bomID *uuid.UUID,
	targetQty *float64,
) (*ATPResult, error) {
	var godownName string
	if err := q.QueryRow(ctx, `SELECT name FROM company_locations WHERE company_id = $1 AND id = $2 AND active = true`, companyID, godownID).Scan(&godownName); err != nil {
		return nil, apperr.NotFound("GODOWN_NOT_FOUND", "godown not found")
	}

	allBOMs, err := s.repo.ListBOMs(ctx, q, companyID, nil, true)
	if err != nil {
		return nil, err
	}
	bom, defaultByProd := selectBOMAndMap(allBOMs, productItemID, bomID)
	if bom == nil {
		return nil, ErrBOMNotFound
	}

	snapMap, err := s.repo.LoadGodownItemAvailabilityMap(ctx, q, companyID, godownID)
	if err != nil {
		return nil, err
	}

	avail := make(map[uuid.UUID]float64, len(snapMap))
	for id, st := range snapMap {
		avail[id] = math.Max(0, st.OnHand-st.OnHold)
	}

	maxDirect := maxProducibleBinarySearch(bom, defaultByProd, avail, false)
	maxTotal := maxProducibleBinarySearch(bom, defaultByProd, avail, true)

	step := 1.0
	if maxTotal < 1 {
		step = 0.01
	}
	probeWork := cloneFloatMap(avail)
	_, bottleneckID := simulateProduce(bom, maxTotal+step, defaultByProd, probeWork, true, map[uuid.UUID]bool{})
	var bottleneckName *string
	if bottleneckID != nil {
		if st, ok := snapMap[*bottleneckID]; ok {
			n := st.Name
			bottleneckName = &n
		}
	}

	levelMap := map[uuid.UUID]int{}
	collectBOMTreeLevels(bom, 1, defaultByProd, levelMap, map[uuid.UUID]bool{})

	var canProduceTarget *bool
	neededByItem := map[uuid.UUID]float64{}
	shortageByItem := map[uuid.UUID]float64{}

	if targetQty != nil {
		t := *targetQty
		tWork := cloneFloatMap(avail)
		ok, _ := simulateProduce(bom, t, defaultByProd, tWork, true, map[uuid.UUID]bool{})
		canProduceTarget = &ok

		accumulateDemand(bom, t, defaultByProd, avail, neededByItem, shortageByItem, map[uuid.UUID]bool{})
	}

	breakdown := make([]ATPItemBreakdown, 0, len(levelMap))
	for itemID, lvl := range levelMap {
		st := snapMap[itemID]
		_, hasChild := defaultByProd[itemID]
		breakdown = append(breakdown, ATPItemBreakdown{
			ItemID:            itemID,
			ItemName:          st.Name,
			ItemType:          st.ItemType,
			UOM:               st.BaseUOM,
			Level:             lvl,
			HasChildBOM:       hasChild,
			QtyOnHand:         round4(st.OnHand),
			QtyOnHold:         round4(st.OnHold),
			QtyAvailable:      round4(math.Max(0, st.OnHand-st.OnHold)),
			NeededForTarget:   round4(neededByItem[itemID]),
			ShortageForTarget: round4(shortageByItem[itemID]),
		})
	}

	return &ATPResult{
		GodownID:                 godownID,
		GodownName:               godownName,
		ProductItemID:            bom.ProductItemID,
		ProductName:              bom.ProductName,
		ProductUOM:               bom.ProductUOM,
		BOMID:                    bom.ID,
		BOMName:                  bom.Name,
		BOMOutputQty:             bom.OutputQty,
		MaxFromReadySemiFinished: maxDirect,
		MaxTotalProducible:       maxTotal,
		BottleneckItemID:         bottleneckID,
		BottleneckItemName:       bottleneckName,
		TargetQty:                targetQty,
		CanProduceTarget:         canProduceTarget,
		Breakdown:                breakdown,
	}, nil
}

func selectBOMAndMap(all []*BOMHeader, productID uuid.UUID, explicitBOMID *uuid.UUID) (*BOMHeader, map[uuid.UUID]*BOMHeader) {
	defaultByProd := map[uuid.UUID]*BOMHeader{}
	var chosen *BOMHeader
	for _, b := range all {
		if _, exists := defaultByProd[b.ProductItemID]; !exists || b.IsDefault {
			defaultByProd[b.ProductItemID] = b
		}
		if explicitBOMID != nil && b.ID == *explicitBOMID && b.ProductItemID == productID {
			chosen = b
		}
	}
	if chosen == nil && explicitBOMID == nil {
		chosen = defaultByProd[productID]
	}
	return chosen, defaultByProd
}

func maxProducibleBinarySearch(bom *BOMHeader, defaultByProd map[uuid.UUID]*BOMHeader, avail map[uuid.UUID]float64, allowChildren bool) float64 {
	hi := 1.0
	for i := 0; i < 32; i++ {
		w := cloneFloatMap(avail)
		ok, _ := simulateProduce(bom, hi, defaultByProd, w, allowChildren, map[uuid.UUID]bool{})
		if !ok {
			break
		}
		hi *= 2
		if hi > 1e9 {
			return 1e9
		}
	}
	lo := 0.0
	for i := 0; i < 45; i++ {
		mid := (lo + hi) / 2
		w := cloneFloatMap(avail)
		ok, _ := simulateProduce(bom, mid, defaultByProd, w, allowChildren, map[uuid.UUID]bool{})
		if ok {
			lo = mid
		} else {
			hi = mid
		}
	}
	rounded := round4(lo)
	nearestInt := math.Round(rounded)
	if math.Abs(rounded-nearestInt) < 0.005 {
		w := cloneFloatMap(avail)
		if ok, _ := simulateProduce(bom, nearestInt, defaultByProd, w, allowChildren, map[uuid.UUID]bool{}); ok {
			return nearestInt
		}
	}
	return rounded
}

func simulateProduce(
	bom *BOMHeader,
	targetQty float64,
	defaultByProd map[uuid.UUID]*BOMHeader,
	work map[uuid.UUID]float64,
	allowChildren bool,
	visiting map[uuid.UUID]bool,
) (bool, *uuid.UUID) {
	if targetQty <= 1e-6 {
		return true, nil
	}
	if visiting[bom.ProductItemID] {
		id := bom.ProductItemID
		return false, &id
	}
	visiting[bom.ProductItemID] = true
	defer delete(visiting, bom.ProductItemID)

	scale := targetQty / bom.OutputQty
	for _, in := range bom.Inputs {
		needed := in.Quantity * scale
		availHere := math.Max(0, work[in.ItemID])
		usedShelf := math.Min(availHere, needed)
		work[in.ItemID] = availHere - usedShelf
		rem := needed - usedShelf
		if rem > 1e-6 {
			if allowChildren {
				if childBOM, ok := defaultByProd[in.ItemID]; ok {
					okChild, bn := simulateProduce(childBOM, rem, defaultByProd, work, true, visiting)
					if !okChild {
						return false, bn
					}
					continue
				}
			}
			id := in.ItemID
			return false, &id
		}
	}
	return true, nil
}

func collectBOMTreeLevels(bom *BOMHeader, level int, defaultByProd map[uuid.UUID]*BOMHeader, out map[uuid.UUID]int, visiting map[uuid.UUID]bool) {
	if visiting[bom.ProductItemID] || level > 10 {
		return
	}
	visiting[bom.ProductItemID] = true
	defer delete(visiting, bom.ProductItemID)

	for _, in := range bom.Inputs {
		if prev, exists := out[in.ItemID]; !exists || level < prev {
			out[in.ItemID] = level
		}
		if child, ok := defaultByProd[in.ItemID]; ok {
			collectBOMTreeLevels(child, level+1, defaultByProd, out, visiting)
		}
	}
}

func accumulateDemand(
	bom *BOMHeader,
	targetQty float64,
	defaultByProd map[uuid.UUID]*BOMHeader,
	availSnapshot map[uuid.UUID]float64,
	needed map[uuid.UUID]float64,
	shortage map[uuid.UUID]float64,
	visiting map[uuid.UUID]bool,
) {
	work := cloneFloatMap(availSnapshot)
	var walk func(b *BOMHeader, qty float64)
	walk = func(b *BOMHeader, qty float64) {
		if visiting[b.ProductItemID] || qty <= 1e-6 {
			return
		}
		visiting[b.ProductItemID] = true
		defer delete(visiting, b.ProductItemID)

		scale := qty / b.OutputQty
		for _, in := range b.Inputs {
			req := in.Quantity * scale
			needed[in.ItemID] += req
			here := math.Max(0, work[in.ItemID])
			used := math.Min(here, req)
			work[in.ItemID] = here - used
			rem := req - used
			if rem > 1e-6 {
				if child, ok := defaultByProd[in.ItemID]; ok {
					walk(child, rem)
				} else {
					shortage[in.ItemID] += rem
				}
			}
		}
	}
	walk(bom, targetQty)
}

func (s *Service) ensureActiveCompanyItems(ctx context.Context, q db.DBTX, companyID int64, productID uuid.UUID, inputs []BOMInputRequest, coOutputs []BOMCoOutputRequest) error {
	ids := []uuid.UUID{productID}
	for _, in := range inputs {
		ids = append(ids, in.ItemID)
	}
	for _, co := range coOutputs {
		ids = append(ids, co.ItemID)
	}
	var count int
	if err := q.QueryRow(ctx, `
		SELECT count(DISTINCT id) FROM items
		WHERE company_id = $1 AND is_active = true AND id = ANY($2::uuid[])
	`, companyID, ids).Scan(&count); err != nil {
		return err
	}
	uniq := map[uuid.UUID]bool{}
	for _, id := range ids {
		uniq[id] = true
	}
	if count != len(uniq) {
		return apperr.NotFound("ITEM_NOT_FOUND", "one or more selected items were not found or are inactive")
	}
	return nil
}

func validateBOMItems(productID uuid.UUID, inputs []BOMInputRequest, coOutputs []BOMCoOutputRequest) error {
	seenIn := map[uuid.UUID]bool{}
	for _, in := range inputs {
		if in.ItemID == uuid.Nil {
			return apperr.Validation("MISSING_INPUT_ITEM", "input item_id is required")
		}
		if in.ItemID == productID {
			return ErrBOMCycle
		}
		if in.Quantity <= 0 {
			return apperr.Validation("INVALID_INPUT_QTY", "input quantity must be > 0")
		}
		if seenIn[in.ItemID] {
			return apperr.Validation("DUPLICATE_BOM_INPUT", "duplicate input item in BOM")
		}
		seenIn[in.ItemID] = true
	}
	seenCo := map[uuid.UUID]bool{}
	for _, co := range coOutputs {
		if co.ItemID == uuid.Nil || co.ItemID == productID || seenCo[co.ItemID] {
			return apperr.Validation("INVALID_CO_OUTPUT", "invalid or duplicate co_output item")
		}
		if co.Quantity <= 0 {
			return apperr.Validation("INVALID_CO_OUTPUT_QTY", "co_output quantity must be > 0")
		}
		seenCo[co.ItemID] = true
	}
	return nil
}

func hasCycleWithCandidate(existing []*BOMHeader, productID uuid.UUID, inputs []BOMInputRequest) bool {
	adj := map[uuid.UUID][]uuid.UUID{}
	for _, b := range existing {
		for _, in := range b.Inputs {
			adj[b.ProductItemID] = append(adj[b.ProductItemID], in.ItemID)
		}
	}
	for _, in := range inputs {
		adj[productID] = append(adj[productID], in.ItemID)
	}
	var dfs func(cur uuid.UUID, seen map[uuid.UUID]bool) bool
	dfs = func(cur uuid.UUID, seen map[uuid.UUID]bool) bool {
		if cur == productID {
			return true
		}
		if seen[cur] {
			return false
		}
		seen[cur] = true
		for _, nxt := range adj[cur] {
			if dfs(nxt, seen) {
				return true
			}
		}
		return false
	}
	for _, in := range inputs {
		if dfs(in.ItemID, map[uuid.UUID]bool{}) {
			return true
		}
	}
	return false
}

func cloneFloatMap(m map[uuid.UUID]float64) map[uuid.UUID]float64 {
	out := make(map[uuid.UUID]float64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func trimPtr(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return nil
	}
	return &s
}