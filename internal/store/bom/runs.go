package bom

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
)

const eps = 0.0001

// ── Repository Helpers for Production Runs ──────────────────────────────────

func (r *Repository) ListRuns(ctx context.Context, q db.DBTX, companyID int64, godownID *int64, yieldStatus string, runDate string) ([]*ProductionRun, error) {
	where := []string{"pr.company_id = $1"}
	args := []any{companyID}
	idx := 2
	if godownID != nil && *godownID > 0 {
		where = append(where, fmt.Sprintf("pr.godown_id = $%d", idx))
		args = append(args, *godownID)
		idx++
	}
	if yieldStatus != "" && yieldStatus != "all" {
		if yieldStatus == "unresolved" {
			where = append(where, "pr.yield_status IN ('red_shortage', 'yellow_excess') AND pr.owner_resolved = false")
		} else {
			where = append(where, fmt.Sprintf("pr.yield_status = $%d", idx))
			args = append(args, yieldStatus)
			idx++
		}
	}
	if runDate != "" {
		where = append(where, fmt.Sprintf("pr.run_date = $%d::date", idx))
		args = append(args, runDate)
		idx++
	}

	rows, err := q.Query(ctx, `
		SELECT pr.id, pr.company_id, pr.godown_id, cl.name,
		       pr.line_id, cc.name,
		       pr.product_item_id, i.name, i.base_uom, i.item_type,
		       pr.bom_id, bh.name, pr.hold_id,
		       to_char(pr.run_date, 'YYYY-MM-DD'), pr.shift, pr.batch_no,
		       pr.expected_output, pr.actual_good_qty, pr.reported_wastage_qty, pr.approved_wastage_qty,
		       pr.wastage_reason, pr.yield_status, pr.owner_resolved,
		       pr.resolved_by, CASE WHEN pr.resolved_by IS NOT NULL THEN COALESCE(NULLIF(ru.full_name,''), ru.username, '') ELSE NULL END,
		       pr.resolved_at, pr.resolution_notes, pr.notes,
		       pr.started_by, COALESCE(NULLIF(su.full_name,''), su.username, ''),
		       pr.created_at, pr.updated_at
		FROM production_runs pr
		JOIN company_locations cl ON cl.id = pr.godown_id
		JOIN cost_centers cc ON cc.id = pr.line_id
		JOIN items i ON i.id = pr.product_item_id
		JOIN bom_headers bh ON bh.id = pr.bom_id
		LEFT JOIN company_users su ON su.user_id = pr.started_by
		LEFT JOIN company_users ru ON ru.user_id = pr.resolved_by
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY CASE WHEN pr.yield_status IN ('red_shortage', 'yellow_excess') AND pr.owner_resolved = false THEN 0 ELSE 1 END,
		         pr.run_date DESC, pr.created_at DESC
		LIMIT 100
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list production_runs: %w", err)
	}
	defer rows.Close()

	out := []*ProductionRun{}
	byID := map[uuid.UUID]*ProductionRun{}
	ids := []uuid.UUID{}
	for rows.Next() {
		var run ProductionRun
		if err := rows.Scan(
			&run.ID, &run.CompanyID, &run.GodownID, &run.GodownName,
			&run.LineID, &run.LineName,
			&run.ProductItemID, &run.ProductName, &run.ProductUOM, &run.ProductType,
			&run.BOMID, &run.BOMName, &run.HoldID,
			&run.RunDate, &run.Shift, &run.BatchNo,
			&run.ExpectedOutput, &run.ActualGoodQty, &run.ReportedWastageQty, &run.ApprovedWastageQty,
			&run.WastageReason, &run.YieldStatus, &run.OwnerResolved,
			&run.ResolvedBy, &run.ResolvedByName,
			&run.ResolvedAt, &run.ResolutionNotes, &run.Notes,
			&run.StartedBy, &run.StartedByName,
			&run.CreatedAt, &run.UpdatedAt,
		); err != nil {
			return nil, err
		}
		run.Materials = []RunMaterial{}
		run.OutputLogs = []RunOutputLog{}
		out = append(out, &run)
		byID[run.ID] = &run
		ids = append(ids, run.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return out, nil
	}

	mRows, err := q.Query(ctx, `
		SELECT prm.run_id, prm.item_id, i.name, i.base_uom, prm.issued_qty, prm.returned_qty
		FROM production_run_materials prm
		JOIN items i ON i.id = prm.item_id
		WHERE prm.run_id = ANY($1::uuid[])
		ORDER BY i.name ASC
	`, ids)
	if err != nil {
		return nil, err
	}
	defer mRows.Close()
	for mRows.Next() {
		var rid uuid.UUID
		var m RunMaterial
		if err := mRows.Scan(&rid, &m.ItemID, &m.ItemName, &m.ItemUOM, &m.IssuedQty, &m.ReturnedQty); err != nil {
			return nil, err
		}
		if run, ok := byID[rid]; ok {
			run.Materials = append(run.Materials, m)
		}
	}
	if err := mRows.Err(); err != nil {
		return nil, err
	}

	oRows, err := q.Query(ctx, `
		SELECT pro.id, pro.run_id, pro.item_id, i.name, i.base_uom,
		       pro.good_qty, pro.wastage_qty, pro.wastage_reason, pro.notes,
		       pro.entered_by, COALESCE(NULLIF(u.full_name,''), u.username, ''), pro.created_at
		FROM production_run_outputs pro
		JOIN items i ON i.id = pro.item_id
		LEFT JOIN company_users u ON u.user_id = pro.entered_by
		WHERE pro.run_id = ANY($1::uuid[])
		ORDER BY pro.created_at DESC
	`, ids)
	if err != nil {
		return nil, err
	}
	defer oRows.Close()
	for oRows.Next() {
		var o RunOutputLog
		if err := oRows.Scan(
			&o.ID, &o.RunID, &o.ItemID, &o.ItemName, &o.ItemUOM,
			&o.GoodQty, &o.WastageQty, &o.WastageReason, &o.Notes,
			&o.EnteredBy, &o.EnteredByName, &o.CreatedAt,
		); err != nil {
			return nil, err
		}
		if run, ok := byID[o.RunID]; ok {
			run.OutputLogs = append(run.OutputLogs, o)
		}
	}
	return out, oRows.Err()
}

func (r *Repository) GetRunByID(ctx context.Context, q db.DBTX, companyID int64, runID uuid.UUID) (*ProductionRun, error) {
	all, err := r.ListRuns(ctx, q, companyID, nil, "all", "")
	if err != nil {
		return nil, err
	}
	for _, run := range all {
		if run.ID == runID {
			return run, nil
		}
	}
	return nil, ErrRunNotFound
}

// ── Service Methods for Production Runs ─────────────────────────────────────

func (s *Service) ListRuns(ctx context.Context, companyID int64, godownID *int64, yieldStatus, runDate string) ([]*ProductionRun, error) {
	return s.repo.ListRuns(ctx, s.db.DBTX(), companyID, godownID, strings.TrimSpace(yieldStatus), strings.TrimSpace(runDate))
}

func (s *Service) StartRun(ctx context.Context, godownID int64, req StartRunRequest, actor auth.Actor, ip, ua string) (*ProductionRun, error) {
	if godownID <= 0 {
		return nil, apperr.Validation("GODOWN_REQUIRED", "select a specific godown to start a production run")
	}
	if req.LineID == uuid.Nil {
		return nil, apperr.Validation("MISSING_LINE_ID", "line_id is required")
	}
	if req.ProductItemID == uuid.Nil {
		return nil, apperr.Validation("MISSING_PRODUCT_ITEM", "product_item_id is required")
	}

	var runDate time.Time
	if strings.TrimSpace(req.RunDate) != "" {
		d, err := time.Parse("2006-01-02", strings.TrimSpace(req.RunDate))
		if err != nil {
			return nil, apperr.Validation("INVALID_RUN_DATE", "run_date must be YYYY-MM-DD")
		}
		runDate = d
	}

	var runID uuid.UUID
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if runDate.IsZero() {
			var tz string
			_ = tx.QueryRow(ctx, `SELECT timezone FROM company_settings WHERE company_id = $1`, actor.CompanyID).Scan(&tz)
			if tz == "" {
				tz = "Asia/Kolkata"
			}
			loc, lErr := time.LoadLocation(tz)
			if lErr != nil {
				loc = time.FixedZone("IST", 5*3600+30*60)
			}
			nowLoc := time.Now().In(loc)
			runDate = time.Date(nowLoc.Year(), nowLoc.Month(), nowLoc.Day(), 0, 0, 0, 0, time.UTC)
		}

		var lineName string
		if err := tx.QueryRow(ctx, `SELECT name FROM cost_centers WHERE company_id = $1 AND id = $2 AND is_active = true`, actor.CompanyID, req.LineID).Scan(&lineName); err != nil {
			return apperr.NotFound("LINE_NOT_FOUND", "line / machine not found")
		}

		allBOMs, err := s.repo.ListBOMs(ctx, tx, actor.CompanyID, nil, true)
		if err != nil {
			return err
		}
		bom, _ := selectBOMAndMap(allBOMs, req.ProductItemID, req.BOMID)
		if bom == nil {
			return ErrBOMNotFound
		}

		materials := req.Materials
		expectedOut := 0.0
		if req.ExpectedOutput != nil && *req.ExpectedOutput > 0 {
			expectedOut = *req.ExpectedOutput
		} else if req.TargetOutput != nil && *req.TargetOutput > 0 {
			expectedOut = *req.TargetOutput
		}

		runID = uuid.New()

		if req.HoldID != nil {
			var hGodown int64
			var hProduct uuid.UUID
			var hQty float64
			var hStatus string
			err := tx.QueryRow(ctx, `
				SELECT godown_id, product_item_id, hold_qty, status
				FROM production_holds
				WHERE company_id = $1 AND id = $2
				FOR UPDATE
			`, actor.CompanyID, *req.HoldID).Scan(&hGodown, &hProduct, &hQty, &hStatus)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrHoldNotFound
			}
			if err != nil {
				return err
			}
			if hStatus != "active" {
				return ErrHoldNotActive
			}
			if hGodown != godownID || hProduct != req.ProductItemID {
				return apperr.Validation("HOLD_MISMATCH", "hold godown and product must match this production run")
			}

			if len(materials) == 0 {
				aRows, err := tx.Query(ctx, `
					SELECT item_id, reserved_qty FROM production_hold_allocations
					WHERE hold_id = $1 AND status = 'active'
				`, *req.HoldID)
				if err != nil {
					return err
				}
				for aRows.Next() {
					var m RunMaterialInput
					if err := aRows.Scan(&m.ItemID, &m.Quantity); err != nil {
						aRows.Close()
						return err
					}
					materials = append(materials, m)
				}
				aRows.Close()
			}
			if expectedOut <= 0 {
				expectedOut = hQty
			}

			if _, err := tx.Exec(ctx, `
				UPDATE production_holds
				SET status = 'consumed', consumed_run_id = $2, updated_at = now()
				WHERE id = $1
			`, *req.HoldID, runID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE production_hold_allocations SET status = 'consumed' WHERE hold_id = $1 AND status = 'active'
			`, *req.HoldID); err != nil {
				return err
			}
		}

		if len(materials) == 0 {
			if expectedOut <= 0 {
				return apperr.Validation("MISSING_TARGET_OR_MATERIALS", "provide either target_output or materials")
			}
			scale := expectedOut / bom.OutputQty
			for _, in := range bom.Inputs {
				materials = append(materials, RunMaterialInput{
					ItemID:   in.ItemID,
					Quantity: round4(in.Quantity * scale),
				})
			}
		}

		if expectedOut <= 0 {
			bomQtyByItem := map[uuid.UUID]float64{}
			for _, in := range bom.Inputs {
				bomQtyByItem[in.ItemID] = in.Quantity
			}
			minPossible := math.MaxFloat64
			matched := false
			for _, m := range materials {
				if reqQty, ok := bomQtyByItem[m.ItemID]; ok && reqQty > 0 && m.Quantity > 0 {
					possible := (m.Quantity / reqQty) * bom.OutputQty
					if possible < minPossible {
						minPossible = possible
					}
					matched = true
				}
			}
			if !matched || minPossible <= 0 || minPossible == math.MaxFloat64 {
				return apperr.Validation("CANNOT_DERIVE_EXPECTED_OUTPUT", "provide expected_output or materials matching the BOM")
			}
			expectedOut = round4(minPossible)
		}

		batchNo := strings.ToUpper(strings.TrimSpace(req.BatchNo))
		if batchNo == "" {
			batchNo = fmt.Sprintf("RUN-%s-%s", runDate.Format("20060102"), strings.ToUpper(runID.String()[:4]))
		}

		_, err = tx.Exec(ctx, `
			INSERT INTO production_runs (
				id, company_id, godown_id, line_id, product_item_id, bom_id, hold_id,
				run_date, shift, batch_no, expected_output, yield_status, notes, started_by
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'in_progress',$12,$13)
		`,
			runID, actor.CompanyID, godownID, req.LineID, req.ProductItemID, bom.ID, req.HoldID,
			runDate, trimPtr(req.Shift), batchNo, round4(expectedOut), trimPtr(req.Notes), actor.UserID,
		)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return ErrDuplicateBatch
			}
			return fmt.Errorf("insert production_run: %w", err)
		}

		lineIDCopy := req.LineID
		noteText := fmt.Sprintf("Production run %s (%s)", batchNo, bom.ProductName)
		for _, m := range materials {
			if m.Quantity <= 0 {
				continue
			}
			txn, err := s.ledgerSvc.IssueInTx(ctx, tx, godownID, ledger.IssueRequest{
				ItemID:       m.ItemID,
				Quantity:     m.Quantity,
				IssuedToType: "line",
				IssuedToID:   &lineIDCopy,
				CostCenterID: &lineIDCopy,
				BatchNo:      &batchNo,
				Notes:        &noteText,
			}, actor)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO production_run_materials (run_id, item_id, issued_qty, last_txn_id)
				VALUES ($1, $2, $3, $4)
				ON CONFLICT (run_id, item_id) DO UPDATE SET
					issued_qty = production_run_materials.issued_qty + EXCLUDED.issued_qty,
					last_txn_id = EXCLUDED.last_txn_id
			`, runID, m.ItemID, round4(m.Quantity), txn.ID); err != nil {
				return err
			}
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "production_run.start", EntityType: "production_run", EntityID: runID.String(),
			CompanyID: &actor.CompanyID, Actor: actor,
			After: audit.JSONOf(map[string]any{
				"line": lineName, "product": bom.ProductName, "batch_no": batchNo, "expected_output": expectedOut,
			}),
			IPAddress: ip, UserAgent: ua,
		})
	})
	if err != nil {
		return nil, err
	}
	return s.repo.GetRunByID(ctx, s.db.DBTX(), actor.CompanyID, runID)
}

func (s *Service) AddRunMaterial(ctx context.Context, runID uuid.UUID, req AddRunMaterialRequest, actor auth.Actor, ip, ua string) (*ProductionRun, error) {
	if req.ItemID == uuid.Nil || req.Quantity <= 0 {
		return nil, apperr.Validation("INVALID_MATERIAL", "item_id and positive quantity are required")
	}

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		var godownID int64
		var lineID uuid.UUID
		var batchNo string
		var expectedOut, actualGood, approvedWastage float64
		err := tx.QueryRow(ctx, `
			SELECT godown_id, line_id, batch_no, expected_output, actual_good_qty, approved_wastage_qty
			FROM production_runs
			WHERE company_id = $1 AND id = $2
			FOR UPDATE
		`, actor.CompanyID, runID).Scan(&godownID, &lineID, &batchNo, &expectedOut, &actualGood, &approvedWastage)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunNotFound
		}
		if err != nil {
			return err
		}

		txn, err := s.ledgerSvc.IssueInTx(ctx, tx, godownID, ledger.IssueRequest{
			ItemID:       req.ItemID,
			Quantity:     req.Quantity,
			IssuedToType: "line",
			IssuedToID:   &lineID,
			CostCenterID: &lineID,
			BatchNo:      &batchNo,
			Notes:        req.Notes,
		}, actor)
		if err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO production_run_materials (run_id, item_id, issued_qty, last_txn_id)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (run_id, item_id) DO UPDATE SET
				issued_qty = production_run_materials.issued_qty + EXCLUDED.issued_qty,
				last_txn_id = EXCLUDED.last_txn_id
		`, runID, req.ItemID, round4(req.Quantity), txn.ID); err != nil {
			return err
		}

		if req.AddExpectedOutput != nil && *req.AddExpectedOutput > 0 {
			expectedOut = round4(expectedOut + *req.AddExpectedOutput)
			status, ownerResolved := evaluateYieldStatus(expectedOut, actualGood, approvedWastage, actualGood > 0)
			if _, err := tx.Exec(ctx, `
				UPDATE production_runs
				SET expected_output = $2, yield_status = $3, owner_resolved = $4, updated_at = now()
				WHERE id = $1
			`, runID, expectedOut, status, ownerResolved); err != nil {
				return err
			}
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "production_run.add_material", EntityType: "production_run", EntityID: runID.String(),
			CompanyID: &actor.CompanyID, Actor: actor,
			After: audit.JSONOf(map[string]any{"item_id": req.ItemID, "qty": req.Quantity, "expected_output": expectedOut}),
			IPAddress: ip, UserAgent: ua,
		})
	})
	if err != nil {
		return nil, err
	}
	return s.repo.GetRunByID(ctx, s.db.DBTX(), actor.CompanyID, runID)
}

func (s *Service) RecordRunOutput(ctx context.Context, runID uuid.UUID, req RecordRunOutputRequest, actor auth.Actor, ip, ua string) (*ProductionRun, error) {
	if req.GoodQty < 0 || req.WastageQty < 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "good_qty and wastage_qty must be >= 0")
	}
	if req.GoodQty == 0 && req.WastageQty == 0 && len(req.CoOutputs) == 0 {
		return nil, apperr.Validation("EMPTY_OUTPUT", "enter good_qty, wastage_qty, or co_outputs")
	}

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		var (
			godownID        int64
			productItemID   uuid.UUID
			batchNo         string
			expectedOut     float64
			actualGood      float64
			reportedWastage float64
			approvedWastage float64
		)
		err := tx.QueryRow(ctx, `
			SELECT godown_id, product_item_id, batch_no,
			       expected_output, actual_good_qty, reported_wastage_qty, approved_wastage_qty
			FROM production_runs
			WHERE company_id = $1 AND id = $2
			FOR UPDATE
		`, actor.CompanyID, runID).Scan(
			&godownID, &productItemID, &batchNo,
			&expectedOut, &actualGood, &reportedWastage, &approvedWastage,
		)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunNotFound
		}
		if err != nil {
			return err
		}

		var primaryTxnID *uuid.UUID
		if req.GoodQty > 0 {
			note := fmt.Sprintf("Production output from run %s", batchNo)
			txn, err := s.ledgerSvc.ReceiveProductionInTx(ctx, tx, godownID, productItemID, req.GoodQty, nil, batchNo, &note, actor)
			if err != nil {
				return err
			}
			primaryTxnID = &txn.ID
		}

		if req.GoodQty > 0 || req.WastageQty > 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO production_run_outputs (
					run_id, item_id, good_qty, wastage_qty, wastage_reason, notes, txn_id, entered_by
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			`, runID, productItemID, round4(req.GoodQty), round4(req.WastageQty), trimPtr(req.WastageReason), trimPtr(req.Notes), primaryTxnID, actor.UserID); err != nil {
				return err
			}
		}

		for _, co := range req.CoOutputs {
			if co.Quantity <= 0 || co.ItemID == uuid.Nil {
				continue
			}
			note := fmt.Sprintf("Co-product output from run %s", batchNo)
			coTxn, err := s.ledgerSvc.ReceiveProductionInTx(ctx, tx, godownID, co.ItemID, co.Quantity, nil, batchNo, &note, actor)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO production_run_outputs (
					run_id, item_id, good_qty, wastage_qty, notes, txn_id, entered_by
				) VALUES ($1,$2,$3,0,$4,$5,$6)
			`, runID, co.ItemID, round4(co.Quantity), trimPtr(req.Notes), coTxn.ID, actor.UserID); err != nil {
				return err
			}
		}

		newActualGood := round4(actualGood + req.GoodQty)
		newReportedWastage := round4(reportedWastage + req.WastageQty)
		newStatus, ownerResolved := evaluateYieldStatus(expectedOut, newActualGood, approvedWastage, true)

		if _, err := tx.Exec(ctx, `
			UPDATE production_runs
			SET actual_good_qty      = $2,
			    reported_wastage_qty = $3,
			    wastage_reason       = COALESCE($4, wastage_reason),
			    yield_status         = $5,
			    owner_resolved       = $6,
			    updated_at           = now()
			WHERE id = $1
		`, runID, newActualGood, newReportedWastage, trimPtr(req.WastageReason), newStatus, ownerResolved); err != nil {
			return err
		}

		if s.notifSvc != nil && (newStatus == YieldRedShortage || newStatus == YieldYellowExcess) {
			var prodName string
			_ = tx.QueryRow(ctx, `SELECT name FROM items WHERE id = $1`, productItemID).Scan(&prodName)
			title := fmt.Sprintf("LOW OUTPUT (RED): %s — %s", prodName, batchNo)
			body := fmt.Sprintf("Expected %.4g, got %.4g (shortage %.4g). Owner verification required.",
				expectedOut, newActualGood, round4(expectedOut-newActualGood))
			if newStatus == YieldYellowExcess {
				title = fmt.Sprintf("EXTRA OUTPUT (YELLOW): %s — %s", prodName, batchNo)
				body = fmt.Sprintf("Expected %.4g, got %.4g (+%.4g extra stored). Owner verification required.",
					expectedOut, newActualGood, round4(newActualGood-expectedOut))
			}
			_ = s.notifSvc.NotifyUsersWithPermissionInTx(
				ctx, tx, actor.CompanyID, &godownID,
				[]string{"store.production.resolve"},
				"production_alert", title, body,
				map[string]any{"run_id": runID, "batch_no": batchNo, "yield_status": newStatus},
			)
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "production_run.output", EntityType: "production_run", EntityID: runID.String(),
			CompanyID: &actor.CompanyID, Actor: actor,
			After: audit.JSONOf(map[string]any{
				"good_qty": req.GoodQty, "wastage_qty": req.WastageQty, "yield_status": newStatus,
			}),
			IPAddress: ip, UserAgent: ua,
		})
	})
	if err != nil {
		return nil, err
	}
	return s.repo.GetRunByID(ctx, s.db.DBTX(), actor.CompanyID, runID)
}

func (s *Service) ResolveRun(ctx context.Context, runID uuid.UUID, req ResolveRunRequest, actor auth.Actor, ip, ua string) (*ProductionRun, error) {
	if strings.ToLower(strings.TrimSpace(actor.RoleName)) != "owner" || !actor.Mask.Has(auth.PermStoreProductionResolve) {
		return nil, ErrOwnerOnlyResolve
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "accept_wastage" && action != "reject_wastage" && action != "accept_excess" {
		return nil, apperr.Validation("INVALID_RESOLUTION_ACTION", "action must be accept_wastage, reject_wastage, or accept_excess")
	}

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		var expectedOut, actualGood, reportedWastage, approvedWastage float64
		var yieldStatus string
		err := tx.QueryRow(ctx, `
			SELECT expected_output, actual_good_qty, reported_wastage_qty, approved_wastage_qty, yield_status
			FROM production_runs
			WHERE company_id = $1 AND id = $2
			FOR UPDATE
		`, actor.CompanyID, runID).Scan(&expectedOut, &actualGood, &reportedWastage, &approvedWastage, &yieldStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunNotFound
		}
		if err != nil {
			return err
		}

		switch action {
		case "accept_wastage":
			wQty := round4(math.Max(0, expectedOut-actualGood))
			if req.ApprovedWastageQty != nil && *req.ApprovedWastageQty >= 0 {
				wQty = round4(*req.ApprovedWastageQty)
			}
			newStatus, resolved := evaluateYieldStatus(expectedOut, actualGood, wQty, true)
			if newStatus == YieldGreenOK {
				resolved = true
			}

			// Pass nullable pointers directly instead of CASE … ELSE NULL.
			// The previous CASE expression caused:
			//   SQLSTATE 42804: column "resolved_by" is of type uuid but expression is of type text
			// because pgx resolved $5 as text (untyped NULL in the ELSE branch).
			var resolvedBy *uuid.UUID
			var resolvedAt *time.Time
			if resolved {
				rb := actor.UserID
				ra := time.Now().UTC()
				resolvedBy = &rb
				resolvedAt = &ra
			}

			if _, err := tx.Exec(ctx, `
				UPDATE production_runs
				SET approved_wastage_qty = $2,
				    yield_status         = $3,
				    owner_resolved       = $4,
				    resolved_by          = $5,
				    resolved_at          = $6,
				    resolution_notes     = COALESCE($7, resolution_notes),
				    updated_at           = now()
				WHERE id = $1
			`, runID, wQty, newStatus, resolved, resolvedBy, resolvedAt, trimPtr(req.Notes)); err != nil {
				return err
			}

		case "reject_wastage":
			newStatus, _ := evaluateYieldStatus(expectedOut, actualGood, approvedWastage, true)
			if _, err := tx.Exec(ctx, `
				UPDATE production_runs
				SET reported_wastage_qty = 0,
				    yield_status         = $2,
				    owner_resolved       = false,
				    resolution_notes     = COALESCE($3, resolution_notes),
				    updated_at           = now()
				WHERE id = $1
			`, runID, newStatus, trimPtr(req.Notes)); err != nil {
				return err
			}

		case "accept_excess":
			// Explicit ::uuid cast defends against the same class of type-inference
			// bug that affected accept_wastage's old CASE expression.
			if _, err := tx.Exec(ctx, `
				UPDATE production_runs
				SET yield_status     = 'green_ok',
				    owner_resolved   = true,
				    resolved_by      = $2::uuid,
				    resolved_at      = now(),
				    resolution_notes = COALESCE($3, resolution_notes),
				    updated_at       = now()
				WHERE id = $1
			`, runID, actor.UserID, trimPtr(req.Notes)); err != nil {
				return err
			}
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "production_run.resolve", EntityType: "production_run", EntityID: runID.String(),
			CompanyID: &actor.CompanyID, Actor: actor,
			After: audit.JSONOf(map[string]any{"action": action, "notes": req.Notes}),
			IPAddress: ip, UserAgent: ua,
		})
	})
	if err != nil {
		return nil, err
	}
	return s.repo.GetRunByID(ctx, s.db.DBTX(), actor.CompanyID, runID)
}

func evaluateYieldStatus(expected, actualGood, approvedWastage float64, hasOutput bool) (status string, ownerResolved bool) {
	if !hasOutput && actualGood == 0 && approvedWastage == 0 {
		return YieldInProgress, false
	}
	if actualGood > expected+eps {
		return YieldYellowExcess, false
	}
	accounted := actualGood + approvedWastage
	if accounted+eps < expected {
		return YieldRedShortage, false
	}
	return YieldGreenOK, true
}