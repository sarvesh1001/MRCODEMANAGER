package ledger

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type StockEventHook interface {
	OnItemIssued(ctx context.Context, tx pgx.Tx, txn *StockTransaction, recipientUserID *uuid.UUID) error
	OnLowStock(ctx context.Context, tx pgx.Tx, companyID, godownID int64, godownName string, item *ItemMeta, qtyOnHand float64) error
}

type ApprovalHook interface {
	MaybeCreateIssueApproval(ctx context.Context, tx pgx.Tx, txn *StockTransaction, actor auth.Actor) error
	MaybeCreateAdjustmentApproval(ctx context.Context, tx pgx.Tx, txn *StockTransaction, actor auth.Actor) error
}

type Service struct {
	db           *db.Client
	repo         *Repository
	audit        *audit.Service
	hook         StockEventHook
	approvalHook ApprovalHook
	exportWakeup func()
	log          *slog.Logger
}

func NewService(dbClient *db.Client, repo *Repository, auditSvc *audit.Service, log *slog.Logger) *Service {
	return &Service{db: dbClient, repo: repo, audit: auditSvc, log: log}
}

func (s *Service) SetEventHook(h StockEventHook) {
	s.hook = h
}

func (s *Service) SetApprovalHook(h ApprovalHook) {
	s.approvalHook = h
}

func (s *Service) Opening(ctx context.Context, godownID int64, req ReceiveRequest, actor auth.Actor) (*StockTransaction, error) {
	txn, _, err := s.stockIn(ctx, godownID, TxnOpening, req, actor)
	return txn, err
}

func (s *Service) OpeningWithStatus(ctx context.Context, godownID int64, req ReceiveRequest, actor auth.Actor) (*StockTransaction, bool, error) {
	return s.stockIn(ctx, godownID, TxnOpening, req, actor)
}

func (s *Service) Receive(ctx context.Context, godownID int64, req ReceiveRequest, actor auth.Actor) (*StockTransaction, error) {
	txn, _, err := s.stockIn(ctx, godownID, TxnReceipt, req, actor)
	return txn, err
}

func (s *Service) ReceiveWithStatus(ctx context.Context, godownID int64, req ReceiveRequest, actor auth.Actor) (*StockTransaction, bool, error) {
	return s.stockIn(ctx, godownID, TxnReceipt, req, actor)
}

func (s *Service) stockIn(ctx context.Context, godownID int64, txnType string, req ReceiveRequest, actor auth.Actor) (*StockTransaction, bool, error) {
	if req.ItemID == uuid.Nil {
		return nil, false, apperr.Validation("MISSING_ITEM_ID", "item_id is required")
	}
	if req.Quantity <= 0 {
		return nil, false, apperr.Validation("INVALID_QUANTITY", "quantity must be > 0")
	}
	if req.Rate != nil && *req.Rate < 0 {
		return nil, false, apperr.Validation("INVALID_RATE", "rate must be >= 0")
	}

	txnID := uuid.New()
	if req.ClientTxnID != nil && *req.ClientTxnID != uuid.Nil {
		txnID = *req.ClientTxnID
	}
	devTS := time.Now().UTC()
	if req.DeviceTimestamp != nil {
		devTS = req.DeviceTimestamp.UTC()
	}

	var out *StockTransaction
	var wasDuplicate bool
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if req.ClientTxnID != nil {
			if existing, err := s.repo.GetTxnByID(ctx, tx, actor.CompanyID, txnID); err == nil {
				out = existing
				wasDuplicate = true
				return nil
			} else if !errors.Is(err, ErrTransactionNotFound) {
				return err
			}
		}

		item, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, req.ItemID)
		if err != nil {
			return err
		}
		baseQty, notesSuffix, err := convertToBaseQty(req.Quantity, req.UOM, item)
		if err != nil {
			return err
		}
		companyQtyBefore, err := s.repo.SumCompanyItemQty(ctx, tx, actor.CompanyID, item.ID)
		if err != nil {
			return err
		}
		snap, err := s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, godownID, item.ID)
		if err != nil {
			return err
		}

		var ratePtr, valPtr *float64
		newVal := snap.ValueOnHand
		if req.Rate != nil {
			r := *req.Rate
			v := round2(baseQty * r)
			ratePtr = &r
			valPtr = &v
			newVal = round2(snap.ValueOnHand + v)
		}
		newQty := round4(snap.QtyOnHand + baseQty)

		if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, godownID, item.ID, newQty, newVal, txnID); err != nil {
			return err
		}

		var lastRatePtr, newAvgPtr *float64
		if req.Rate != nil {
			r := *req.Rate
			newAvg := r
			if item.MovingAvgRate != nil && companyQtyBefore > 0 {
				newAvg = round4(((companyQtyBefore * *item.MovingAvgRate) + (baseQty * r)) / (companyQtyBefore + baseQty))
			}
			lastRatePtr = &r
			newAvgPtr = &newAvg
			if req.VendorID != nil {
				_, _ = tx.Exec(ctx, `
					INSERT INTO item_vendors (item_id, vendor_id, last_rate, last_purchase_at, is_preferred)
					VALUES ($1, $2, $3, now(), false)
					ON CONFLICT (item_id, vendor_id) DO UPDATE SET
						last_rate        = EXCLUDED.last_rate,
						last_purchase_at = now()
				`, item.ID, *req.VendorID, r)
			}
		}

		var issuedToType *string
		var issuedToName *string
		if req.VendorID != nil {
			info, err := s.repo.ResolveRecipient(ctx, tx, actor.CompanyID, "vendor", *req.VendorID)
			if err != nil {
				return err
			}
			vt := "vendor"
			issuedToType = &vt
			issuedToName = &info.Name
		}

		notes := mergeNotes(req.Notes, notesSuffix)
		var devPtr *string
		if actor.DeviceID != "" {
			d := actor.DeviceID
			devPtr = &d
		}

		out, err = s.repo.InsertTxn(ctx, tx, StockTransaction{
			ID:              txnID,
			CompanyID:       actor.CompanyID,
			GodownID:        godownID,
			ItemID:          item.ID,
			TxnType:         txnType,
			Direction:       DirIn,
			Quantity:        baseQty,
			UOM:             item.BaseUOM,
			Rate:            ratePtr,
			Value:           valPtr,
			IssuedToType:    issuedToType,
			IssuedToID:      req.VendorID,
			IssuedToName:    issuedToName,
			ReferenceNo:     trimPtr(req.ReferenceNo),
			InvoiceNo:       trimPtr(req.InvoiceNo),
			PhotoURL:        trimPtr(req.PhotoURL),
			Notes:           notes,
			DeviceTimestamp: devTS,
			UserID:          actor.UserID,
			DeviceID:        devPtr,
		})
		if err != nil {
			return err
		}

		return s.repo.UpdateItemOnReceive(ctx, tx, actor.CompanyID, item.ID, lastRatePtr, newAvgPtr, out.ServerTimestamp)
	})
	return out, wasDuplicate, err
}

func (s *Service) Issue(ctx context.Context, godownID int64, req IssueRequest, actor auth.Actor) (*StockTransaction, error) {
	txn, _, err := s.IssueWithStatus(ctx, godownID, req, actor)
	return txn, err
}

func (s *Service) IssueWithStatus(ctx context.Context, godownID int64, req IssueRequest, actor auth.Actor) (*StockTransaction, bool, error) {
	if req.ItemID == uuid.Nil {
		return nil, false, apperr.Validation("MISSING_ITEM_ID", "item_id is required")
	}
	if req.Quantity <= 0 {
		return nil, false, apperr.Validation("INVALID_QUANTITY", "quantity must be > 0")
	}
	if !isValidIssuedToType(req.IssuedToType) {
		return nil, false, apperr.Validation("INVALID_ISSUED_TO_TYPE", "invalid issued_to_type")
	}

	txnID := uuid.New()
	if req.ClientTxnID != nil && *req.ClientTxnID != uuid.Nil {
		txnID = *req.ClientTxnID
	}
	devTS := time.Now().UTC()
	if req.DeviceTimestamp != nil {
		devTS = req.DeviceTimestamp.UTC()
	}

	var out *StockTransaction
	var wasDuplicate bool
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if req.ClientTxnID != nil {
			if existing, err := s.repo.GetTxnByID(ctx, tx, actor.CompanyID, txnID); err == nil {
				out = existing
				wasDuplicate = true
				return nil
			} else if !errors.Is(err, ErrTransactionNotFound) {
				return err
			}
		}

		godownName, err := s.repo.ValidateActiveGodown(ctx, tx, actor.CompanyID, godownID)
		if err != nil {
			return err
		}
		item, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, req.ItemID)
		if err != nil {
			return err
		}
		baseQty, notesSuffix, err := convertToBaseQty(req.Quantity, req.UOM, item)
		if err != nil {
			return err
		}

		recipientName := trimPtr(req.IssuedToName)
		var recipientUserID *uuid.UUID
		var recipientCostCenterID *uuid.UUID
		if req.IssuedToID != nil {
			info, err := s.repo.ResolveRecipient(ctx, tx, actor.CompanyID, req.IssuedToType, *req.IssuedToID)
			if err != nil {
				return err
			}
			recipientUserID = info.UserID
			recipientCostCenterID = info.CostCenterID
			if recipientName == nil && info.Name != "" {
				recipientName = &info.Name
			}
		}
		if req.CostCenterID != nil && *req.CostCenterID != uuid.Nil {
			if err := s.repo.ValidateActiveCostCenter(ctx, tx, actor.CompanyID, *req.CostCenterID); err != nil {
				return err
			}
			recipientCostCenterID = req.CostCenterID
		}

		snap, err := s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, godownID, item.ID)
		if err != nil {
			return err
		}
		reserved, err := s.repo.GetActiveReservedQty(ctx, tx, actor.CompanyID, godownID, item.ID)
		if err != nil {
			return err
		}
		available := snap.QtyOnHand - reserved
		if snap.QtyOnHand+0.00001 < baseQty {
			return ErrInsufficientStock
		}
		if available+0.00001 < baseQty {
			return apperr.Conflict("STOCK_ON_HOLD",
				fmt.Sprintf("cannot issue %.4g %s of %s: only %.4g %s available (%.4g %s is On Hold)",
					baseQty, item.BaseUOM, item.Name, math.Max(0, available), item.BaseUOM, reserved, item.BaseUOM))
		}

		ratePtr, valPtr := resolveIssueValuation(baseQty, item)
		newQty := round4(math.Max(0, snap.QtyOnHand-baseQty))
		newVal := snap.ValueOnHand
		if valPtr != nil {
			newVal = round2(math.Max(0, snap.ValueOnHand-*valPtr))
		}
		if newQty == 0 {
			newVal = 0
		}

		if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, godownID, item.ID, newQty, newVal, txnID); err != nil {
			return err
		}

		itType := req.IssuedToType
		var devPtr *string
		if actor.DeviceID != "" {
			d := actor.DeviceID
			devPtr = &d
		}

		out, err = s.repo.InsertTxn(ctx, tx, StockTransaction{
			ID:              txnID,
			CompanyID:       actor.CompanyID,
			GodownID:        godownID,
			ItemID:          item.ID,
			TxnType:         TxnIssue,
			Direction:       DirOut,
			Quantity:        baseQty,
			UOM:             item.BaseUOM,
			Rate:            ratePtr,
			Value:           valPtr,
			IssuedToType:    &itType,
			IssuedToID:      req.IssuedToID,
			IssuedToName:    recipientName,
			CostCenterID:    recipientCostCenterID,
			BatchNo:         trimUpperPtr(req.BatchNo),
			ReferenceNo:     trimPtr(req.ReferenceNo),
			InvoiceNo:       trimPtr(req.InvoiceNo),
			PhotoURL:        trimPtr(req.PhotoURL),
			Notes:           mergeNotes(req.Notes, notesSuffix),
			DeviceTimestamp: devTS,
			UserID:          actor.UserID,
			DeviceID:        devPtr,
		})
		if err != nil {
			return err
		}

		if err := s.repo.TouchItemLastIssued(ctx, tx, actor.CompanyID, item.ID, out.ServerTimestamp); err != nil {
			return err
		}

		day, monthStart, err := s.repo.GetCompanyLocalDay(ctx, tx, actor.CompanyID, out.ServerTimestamp)
		if err != nil {
			return err
		}
		if err := s.repo.UpsertConsumptionInTx(ctx, tx, ConsumptionDelta{
			CompanyID:         actor.CompanyID,
			Day:               day,
			MonthStart:        monthStart,
			ItemID:            item.ID,
			GodownID:          godownID,
			CostCenterID:      recipientCostCenterID,
			QtyIssued:         baseQty,
			ValueIssued:       valOrZero(valPtr),
			UnpricedQtyIssued: unpricedOrZero(baseQty, valPtr),
		}); err != nil {
			return err
		}

		if s.hook != nil {
			if err := s.hook.OnItemIssued(ctx, tx, out, recipientUserID); err != nil {
				return err
			}
			thresh, alertOn, err := s.repo.GetEffectiveReorderThreshold(ctx, tx, actor.CompanyID, godownID, item)
			if err != nil {
				return err
			}
			if alertOn && thresh > 0 && newQty <= thresh {
				if err := s.hook.OnLowStock(ctx, tx, actor.CompanyID, godownID, godownName, item, newQty); err != nil {
					return err
				}
			}
		}

		if s.approvalHook != nil {
			if err := s.approvalHook.MaybeCreateIssueApproval(ctx, tx, out, actor); err != nil {
				return err
			}
		}
		return nil
	})
	return out, wasDuplicate, err
}

// IssueInTx executes a stock issue inside an existing pgx.Tx (used by Production Runs).
func (s *Service) IssueInTx(ctx context.Context, tx pgx.Tx, godownID int64, req IssueRequest, actor auth.Actor) (*StockTransaction, error) {
	if req.ItemID == uuid.Nil {
		return nil, apperr.Validation("MISSING_ITEM_ID", "item_id is required")
	}
	if req.Quantity <= 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "quantity must be > 0")
	}
	if !isValidIssuedToType(req.IssuedToType) {
		return nil, apperr.Validation("INVALID_ISSUED_TO_TYPE", "invalid issued_to_type")
	}

	godownName, err := s.repo.ValidateActiveGodown(ctx, tx, actor.CompanyID, godownID)
	if err != nil {
		return nil, err
	}
	item, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, req.ItemID)
	if err != nil {
		return nil, err
	}
	baseQty, notesSuffix, err := convertToBaseQty(req.Quantity, req.UOM, item)
	if err != nil {
		return nil, err
	}

	recipientName := trimPtr(req.IssuedToName)
	var recipientCostCenterID *uuid.UUID
	if req.IssuedToID != nil {
		info, err := s.repo.ResolveRecipient(ctx, tx, actor.CompanyID, req.IssuedToType, *req.IssuedToID)
		if err != nil {
			return nil, err
		}
		recipientCostCenterID = info.CostCenterID
		if recipientName == nil && info.Name != "" {
			recipientName = &info.Name
		}
	}
	if req.CostCenterID != nil && *req.CostCenterID != uuid.Nil {
		if err := s.repo.ValidateActiveCostCenter(ctx, tx, actor.CompanyID, *req.CostCenterID); err != nil {
			return nil, err
		}
		recipientCostCenterID = req.CostCenterID
	}

	snap, err := s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, godownID, item.ID)
	if err != nil {
		return nil, err
	}
	reserved, err := s.repo.GetActiveReservedQty(ctx, tx, actor.CompanyID, godownID, item.ID)
	if err != nil {
		return nil, err
	}
	available := snap.QtyOnHand - reserved
	if snap.QtyOnHand+0.00001 < baseQty {
		return nil, ErrInsufficientStock
	}
	if available+0.00001 < baseQty {
		return nil, apperr.Conflict("STOCK_ON_HOLD",
			fmt.Sprintf("cannot issue %.4g %s of %s: only %.4g %s available (%.4g %s is On Hold)",
				baseQty, item.BaseUOM, item.Name, math.Max(0, available), item.BaseUOM, reserved, item.BaseUOM))
	}

	ratePtr, valPtr := resolveIssueValuation(baseQty, item)
	newQty := round4(math.Max(0, snap.QtyOnHand-baseQty))
	newVal := snap.ValueOnHand
	if valPtr != nil {
		newVal = round2(math.Max(0, snap.ValueOnHand-*valPtr))
	}
	if newQty == 0 {
		newVal = 0
	}

	txnID := uuid.New()
	if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, godownID, item.ID, newQty, newVal, txnID); err != nil {
		return nil, err
	}

	itType := req.IssuedToType
	var devPtr *string
	if actor.DeviceID != "" {
		d := actor.DeviceID
		devPtr = &d
	}

	out, err := s.repo.InsertTxn(ctx, tx, StockTransaction{
		ID: txnID, CompanyID: actor.CompanyID, GodownID: godownID, ItemID: item.ID,
		TxnType: TxnIssue, Direction: DirOut, Quantity: baseQty, UOM: item.BaseUOM,
		Rate: ratePtr, Value: valPtr, IssuedToType: &itType, IssuedToID: req.IssuedToID,
		IssuedToName: recipientName, CostCenterID: recipientCostCenterID,
		BatchNo: trimUpperPtr(req.BatchNo), ReferenceNo: trimPtr(req.ReferenceNo),
		InvoiceNo: trimPtr(req.InvoiceNo), Notes: mergeNotes(req.Notes, notesSuffix),
		DeviceTimestamp: time.Now().UTC(), UserID: actor.UserID, DeviceID: devPtr,
	})
	if err != nil {
		return nil, err
	}

	if err := s.repo.TouchItemLastIssued(ctx, tx, actor.CompanyID, item.ID, out.ServerTimestamp); err != nil {
		return nil, err
	}
	day, monthStart, err := s.repo.GetCompanyLocalDay(ctx, tx, actor.CompanyID, out.ServerTimestamp)
	if err != nil {
		return nil, err
	}
	if err := s.repo.UpsertConsumptionInTx(ctx, tx, ConsumptionDelta{
		CompanyID: actor.CompanyID, Day: day, MonthStart: monthStart,
		ItemID: item.ID, GodownID: godownID, CostCenterID: recipientCostCenterID,
		QtyIssued: baseQty, ValueIssued: valOrZero(valPtr), UnpricedQtyIssued: unpricedOrZero(baseQty, valPtr),
	}); err != nil {
		return nil, err
	}

	if s.hook != nil {
		thresh, alertOn, err := s.repo.GetEffectiveReorderThreshold(ctx, tx, actor.CompanyID, godownID, item)
		if err == nil && alertOn && thresh > 0 && newQty <= thresh {
			_ = s.hook.OnLowStock(ctx, tx, actor.CompanyID, godownID, godownName, item, newQty)
		}
	}
	return out, nil
}

// ReceiveProductionInTx adds produced semi-finished or finished goods into stock_balance inside an existing tx.
func (s *Service) ReceiveProductionInTx(
	ctx context.Context,
	tx pgx.Tx,
	godownID int64,
	itemID uuid.UUID,
	baseQty float64,
	rate *float64,
	batchNo string,
	notes *string,
	actor auth.Actor,
) (*StockTransaction, error) {
	if baseQty <= 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "produced quantity must be > 0")
	}
	item, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, itemID)
	if err != nil {
		return nil, err
	}
	snap, err := s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, godownID, item.ID)
	if err != nil {
		return nil, err
	}

	var ratePtr, valPtr *float64
	newVal := snap.ValueOnHand
	if rate != nil && *rate >= 0 {
		r := *rate
		v := round2(baseQty * r)
		ratePtr = &r
		valPtr = &v
		newVal = round2(snap.ValueOnHand + v)
	}
	newQty := round4(snap.QtyOnHand + baseQty)
	txnID := uuid.New()

	if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, godownID, item.ID, newQty, newVal, txnID); err != nil {
		return nil, err
	}

	var devPtr *string
	if actor.DeviceID != "" {
		d := actor.DeviceID
		devPtr = &d
	}
	bn := strings.ToUpper(strings.TrimSpace(batchNo))
	var bnPtr *string
	if bn != "" {
		bnPtr = &bn
	}

	return s.repo.InsertTxn(ctx, tx, StockTransaction{
		ID: txnID, CompanyID: actor.CompanyID, GodownID: godownID, ItemID: item.ID,
		TxnType: TxnProductionIn, Direction: DirIn, Quantity: round4(baseQty), UOM: item.BaseUOM,
		Rate: ratePtr, Value: valPtr, BatchNo: bnPtr, Notes: trimPtr(notes),
		DeviceTimestamp: time.Now().UTC(), UserID: actor.UserID, DeviceID: devPtr,
	})
}

func (s *Service) Return(ctx context.Context, godownID int64, req ReturnRequest, actor auth.Actor) (*StockTransaction, error) {
	txn, _, err := s.ReturnWithStatus(ctx, godownID, req, actor)
	return txn, err
}

func (s *Service) ReturnWithStatus(ctx context.Context, godownID int64, req ReturnRequest, actor auth.Actor) (*StockTransaction, bool, error) {
	if req.ItemID == uuid.Nil {
		return nil, false, apperr.Validation("MISSING_ITEM_ID", "item_id is required")
	}
	if req.Quantity <= 0 {
		return nil, false, apperr.Validation("INVALID_QUANTITY", "quantity must be > 0")
	}
	if req.IssuedToType != nil && !isValidIssuedToType(*req.IssuedToType) {
		return nil, false, apperr.Validation("INVALID_ISSUED_TO_TYPE", "invalid issued_to_type")
	}
	if req.ReasonCode != nil && !isValidReasonCode(*req.ReasonCode) {
		return nil, false, apperr.Validation("INVALID_REASON_CODE", "invalid reason_code")
	}

	txnID := uuid.New()
	if req.ClientTxnID != nil && *req.ClientTxnID != uuid.Nil {
		txnID = *req.ClientTxnID
	}
	devTS := time.Now().UTC()
	if req.DeviceTimestamp != nil {
		devTS = req.DeviceTimestamp.UTC()
	}

	var out *StockTransaction
	var wasDuplicate bool
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if req.ClientTxnID != nil {
			if existing, err := s.repo.GetTxnByID(ctx, tx, actor.CompanyID, txnID); err == nil {
				out = existing
				wasDuplicate = true
				return nil
			} else if !errors.Is(err, ErrTransactionNotFound) {
				return err
			}
		}

		item, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, req.ItemID)
		if err != nil {
			return err
		}
		baseQty, notesSuffix, err := convertToBaseQty(req.Quantity, req.UOM, item)
		if err != nil {
			return err
		}

		recipientName := trimPtr(req.IssuedToName)
		var recipientCostCenterID *uuid.UUID
		if req.IssuedToType != nil && req.IssuedToID != nil {
			info, err := s.repo.ResolveRecipient(ctx, tx, actor.CompanyID, *req.IssuedToType, *req.IssuedToID)
			if err != nil {
				return err
			}
			recipientCostCenterID = info.CostCenterID
			if recipientName == nil && info.Name != "" {
				recipientName = &info.Name
			}
		}
		if req.CostCenterID != nil && *req.CostCenterID != uuid.Nil {
			if err := s.repo.ValidateActiveCostCenter(ctx, tx, actor.CompanyID, *req.CostCenterID); err != nil {
				return err
			}
			recipientCostCenterID = req.CostCenterID
		}

		snap, err := s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, godownID, item.ID)
		if err != nil {
			return err
		}

		batchPtr := trimUpperPtr(req.BatchNo)

		// 1. Cannot return more than net issued in this godown
		netGodown, err := s.repo.GetNetIssuedQty(ctx, tx, actor.CompanyID, godownID, item.ID, nil, nil, nil)
		if err != nil {
			return err
		}
		if netGodown+0.00001 < baseQty {
			return apperr.Conflict(
				"RETURN_EXCEEDS_ISSUED",
				fmt.Sprintf("cannot return %.4g %s; only %.4g %s net issued in this godown", baseQty, item.BaseUOM, math.Max(0, netGodown), item.BaseUOM),
			)
		}

		// 2. If batch_no is specified, cannot return more than net issued for that batch
		if batchPtr != nil {
			netBatch, err := s.repo.GetNetIssuedQty(ctx, tx, actor.CompanyID, godownID, item.ID, nil, nil, batchPtr)
			if err != nil {
				return err
			}
			if netBatch+0.00001 < baseQty {
				return apperr.Conflict(
					"RETURN_EXCEEDS_ISSUED",
					fmt.Sprintf("cannot return %.4g %s; only %.4g %s net issued for batch %s", baseQty, item.BaseUOM, math.Max(0, netBatch), item.BaseUOM, *batchPtr),
				)
			}
		}

		// 3. If recipient is specified, cannot return more than net issued to that recipient (and batch if given)
		if req.IssuedToType != nil && req.IssuedToID != nil {
			netRecipient, err := s.repo.GetNetIssuedQty(ctx, tx, actor.CompanyID, godownID, item.ID, req.IssuedToType, req.IssuedToID, batchPtr)
			if err != nil {
				return err
			}
			if netRecipient+0.00001 < baseQty {
				if batchPtr != nil {
					return apperr.Conflict(
						"RETURN_EXCEEDS_ISSUED",
						fmt.Sprintf("cannot return %.4g %s; recipient only has %.4g %s net issued for batch %s", baseQty, item.BaseUOM, math.Max(0, netRecipient), item.BaseUOM, *batchPtr),
					)
				}
				return apperr.Conflict(
					"RETURN_EXCEEDS_ISSUED",
					fmt.Sprintf("cannot return %.4g %s; recipient only has %.4g %s net issued", baseQty, item.BaseUOM, math.Max(0, netRecipient), item.BaseUOM),
				)
			}
		}

		ratePtr, valPtr := resolveIssueValuation(baseQty, item)
		newQty := round4(snap.QtyOnHand + baseQty)
		newVal := snap.ValueOnHand
		if valPtr != nil {
			newVal = round2(snap.ValueOnHand + *valPtr)
		}

		if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, godownID, item.ID, newQty, newVal, txnID); err != nil {
			return err
		}

		var devPtr *string
		if actor.DeviceID != "" {
			d := actor.DeviceID
			devPtr = &d
		}

		out, err = s.repo.InsertTxn(ctx, tx, StockTransaction{
			ID:              txnID,
			CompanyID:       actor.CompanyID,
			GodownID:        godownID,
			ItemID:          item.ID,
			TxnType:         TxnReturn,
			Direction:       DirIn,
			Quantity:        baseQty,
			UOM:             item.BaseUOM,
			Rate:            ratePtr,
			Value:           valPtr,
			IssuedToType:    req.IssuedToType,
			IssuedToID:      req.IssuedToID,
			IssuedToName:    recipientName,
			CostCenterID:    recipientCostCenterID,
			ReasonCode:      req.ReasonCode,
			BatchNo:         batchPtr,
			ReferenceNo:     trimPtr(req.ReferenceNo),
			InvoiceNo:       trimPtr(req.InvoiceNo),
			Notes:           mergeNotes(req.Notes, notesSuffix),
			DeviceTimestamp: devTS,
			UserID:          actor.UserID,
			DeviceID:        devPtr,
		})
		if err != nil {
			return err
		}

		day, monthStart, err := s.repo.GetCompanyLocalDay(ctx, tx, actor.CompanyID, out.ServerTimestamp)
		if err != nil {
			return err
		}
		return s.repo.UpsertConsumptionInTx(ctx, tx, ConsumptionDelta{
			CompanyID:           actor.CompanyID,
			Day:                 day,
			MonthStart:          monthStart,
			ItemID:              item.ID,
			GodownID:            godownID,
			CostCenterID:        recipientCostCenterID,
			QtyReturned:         baseQty,
			ValueReturned:       valOrZero(valPtr),
			UnpricedQtyReturned: unpricedOrZero(baseQty, valPtr),
		})
	})
	return out, wasDuplicate, err
}

func (s *Service) Adjust(ctx context.Context, godownID int64, req AdjustRequest, actor auth.Actor, ip, ua string) (*StockTransaction, error) {
	txn, _, err := s.AdjustWithStatus(ctx, godownID, req, actor, ip, ua)
	return txn, err
}

func (s *Service) AdjustWithStatus(ctx context.Context, godownID int64, req AdjustRequest, actor auth.Actor, ip, ua string) (*StockTransaction, bool, error) {
	if req.ItemID == uuid.Nil {
		return nil, false, apperr.Validation("MISSING_ITEM_ID", "item_id is required")
	}
	if req.Quantity <= 0 {
		return nil, false, apperr.Validation("INVALID_QUANTITY", "quantity must be > 0")
	}
	if req.Direction != DirIn && req.Direction != DirOut {
		return nil, false, apperr.Validation("INVALID_DIRECTION", "direction must be in or out")
	}
	if !isValidReasonCode(req.ReasonCode) {
		return nil, false, apperr.Validation("INVALID_REASON_CODE", "valid reason_code is required for adjustment")
	}

	txnID := uuid.New()
	if req.ClientTxnID != nil && *req.ClientTxnID != uuid.Nil {
		txnID = *req.ClientTxnID
	}
	devTS := time.Now().UTC()
	if req.DeviceTimestamp != nil {
		devTS = req.DeviceTimestamp.UTC()
	}

	var out *StockTransaction
	var wasDuplicate bool
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if req.ClientTxnID != nil {
			if existing, err := s.repo.GetTxnByID(ctx, tx, actor.CompanyID, txnID); err == nil {
				out = existing
				wasDuplicate = true
				return nil
			} else if !errors.Is(err, ErrTransactionNotFound) {
				return err
			}
		}

		godownName, err := s.repo.ValidateActiveGodown(ctx, tx, actor.CompanyID, godownID)
		if err != nil {
			return err
		}
		item, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, req.ItemID)
		if err != nil {
			return err
		}
		baseQty, notesSuffix, err := convertToBaseQty(req.Quantity, req.UOM, item)
		if err != nil {
			return err
		}
		snap, err := s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, godownID, item.ID)
		if err != nil {
			return err
		}

		ratePtr, valPtr := resolveIssueValuation(baseQty, item)
		var newQty, newVal float64
		if req.Direction == DirIn {
			newQty = round4(snap.QtyOnHand + baseQty)
			newVal = snap.ValueOnHand
			if valPtr != nil {
				newVal = round2(snap.ValueOnHand + *valPtr)
			}
		} else {
			reserved, err := s.repo.GetActiveReservedQty(ctx, tx, actor.CompanyID, godownID, item.ID)
			if err != nil {
				return err
			}
			available := snap.QtyOnHand - reserved
			if snap.QtyOnHand+0.00001 < baseQty {
				return ErrInsufficientStock
			}
			if available+0.00001 < baseQty {
				return apperr.Conflict("STOCK_ON_HOLD",
					fmt.Sprintf("cannot adjust out %.4g %s of %s: only %.4g %s available (%.4g %s is On Hold)",
						baseQty, item.BaseUOM, item.Name, math.Max(0, available), item.BaseUOM, reserved, item.BaseUOM))
			}
			newQty = round4(math.Max(0, snap.QtyOnHand-baseQty))
			newVal = snap.ValueOnHand
			if valPtr != nil {
				newVal = round2(math.Max(0, snap.ValueOnHand-*valPtr))
			}
			if newQty == 0 {
				newVal = 0
			}
		}

		if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, godownID, item.ID, newQty, newVal, txnID); err != nil {
			return err
		}

		rc := req.ReasonCode
		var devPtr *string
		if actor.DeviceID != "" {
			d := actor.DeviceID
			devPtr = &d
		}

		out, err = s.repo.InsertTxn(ctx, tx, StockTransaction{
			ID:              txnID,
			CompanyID:       actor.CompanyID,
			GodownID:        godownID,
			ItemID:          item.ID,
			TxnType:         TxnAdjustment,
			Direction:       req.Direction,
			Quantity:        baseQty,
			UOM:             item.BaseUOM,
			Rate:            ratePtr,
			Value:           valPtr,
			ReasonCode:      &rc,
			ReferenceNo:     trimPtr(req.ReferenceNo),
			InvoiceNo:       trimPtr(req.InvoiceNo),
			PhotoURL:        trimPtr(req.PhotoURL),
			Notes:           mergeNotes(req.Notes, notesSuffix),
			DeviceTimestamp: devTS,
			UserID:          actor.UserID,
			DeviceID:        devPtr,
		})
		if err != nil {
			return err
		}

		day, monthStart, err := s.repo.GetCompanyLocalDay(ctx, tx, actor.CompanyID, out.ServerTimestamp)
		if err != nil {
			return err
		}
		adjQty := baseQty
		adjVal := valOrZero(valPtr)
		adjUnpriced := unpricedOrZero(baseQty, valPtr)
		if req.Direction == DirIn {
			adjQty = -adjQty
			adjVal = -adjVal
			adjUnpriced = -adjUnpriced
		}
		if err := s.repo.UpsertConsumptionInTx(ctx, tx, ConsumptionDelta{
			CompanyID:           actor.CompanyID,
			Day:                 day,
			MonthStart:          monthStart,
			ItemID:              item.ID,
			GodownID:            godownID,
			QtyAdjusted:         adjQty,
			ValueAdjusted:       adjVal,
			UnpricedQtyAdjusted: adjUnpriced,
		}); err != nil {
			return err
		}

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action: "stock.adjust", EntityType: "stock_transaction", EntityID: out.ID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, After: audit.JSONOf(out), IPAddress: ip, UserAgent: ua,
		}); err != nil {
			return err
		}

		if s.hook != nil && req.Direction == DirOut {
			thresh, alertOn, err := s.repo.GetEffectiveReorderThreshold(ctx, tx, actor.CompanyID, godownID, item)
			if err != nil {
				return err
			}
			if alertOn && thresh > 0 && newQty <= thresh {
				if err := s.hook.OnLowStock(ctx, tx, actor.CompanyID, godownID, godownName, item, newQty); err != nil {
					return err
				}
			}
		}

		if s.approvalHook != nil {
			if err := s.approvalHook.MaybeCreateAdjustmentApproval(ctx, tx, out, actor); err != nil {
				return err
			}
		}
		return nil
	})
	return out, wasDuplicate, err
}

// ApplyStockTakeAdjustmentInTx posts a variance adjustment from an approved stock take session.
func (s *Service) ApplyStockTakeAdjustmentInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID, godownID int64,
	itemID uuid.UUID,
	direction string,
	baseQty float64,
	reasonCode string,
	sessionID uuid.UUID,
	photoURL, notes *string,
	actor auth.Actor,
) (*StockTransaction, error) {
	if baseQty <= 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "adjustment quantity must be > 0")
	}
	godownName, err := s.repo.ValidateActiveGodown(ctx, tx, companyID, godownID)
	if err != nil {
		return nil, err
	}
	item, err := s.repo.GetActiveItem(ctx, tx, companyID, itemID)
	if err != nil {
		return nil, err
	}
	snap, err := s.repo.EnsureAndLockBalance(ctx, tx, companyID, godownID, item.ID)
	if err != nil {
		return nil, err
	}

	ratePtr, valPtr := resolveIssueValuation(baseQty, item)
	var newQty, newVal float64
	if direction == DirIn {
		newQty = round4(snap.QtyOnHand + baseQty)
		newVal = snap.ValueOnHand
		if valPtr != nil {
			newVal = round2(snap.ValueOnHand + *valPtr)
		}
	} else {
		if snap.QtyOnHand+0.00001 < baseQty {
			return nil, ErrInsufficientStock
		}
		newQty = round4(math.Max(0, snap.QtyOnHand-baseQty))
		newVal = snap.ValueOnHand
		if valPtr != nil {
			newVal = round2(math.Max(0, snap.ValueOnHand-*valPtr))
		}
		if newQty == 0 {
			newVal = 0
		}
	}

	txnID := uuid.New()
	if err := s.repo.UpdateBalance(ctx, tx, companyID, godownID, item.ID, newQty, newVal, txnID); err != nil {
		return nil, err
	}

	refNo := fmt.Sprintf("ST-%s", sessionID.String()[:8])
	rc := reasonCode
	if !isValidReasonCode(rc) {
		rc = "correction"
	}
	var devPtr *string
	if actor.DeviceID != "" {
		d := actor.DeviceID
		devPtr = &d
	}

	out, err := s.repo.InsertTxn(ctx, tx, StockTransaction{
		ID:              txnID,
		CompanyID:       companyID,
		GodownID:        godownID,
		ItemID:          item.ID,
		TxnType:         TxnAdjustment,
		Direction:       direction,
		Quantity:        baseQty,
		UOM:             item.BaseUOM,
		Rate:            ratePtr,
		Value:           valPtr,
		ReasonCode:      &rc,
		ReferenceNo:     &refNo,
		PhotoURL:        trimPtr(photoURL),
		Notes:           trimPtr(notes),
		DeviceTimestamp: time.Now().UTC(),
		UserID:          actor.UserID,
		DeviceID:        devPtr,
	})
	if err != nil {
		return nil, err
	}

	day, monthStart, err := s.repo.GetCompanyLocalDay(ctx, tx, companyID, out.ServerTimestamp)
	if err != nil {
		return nil, err
	}
	adjQty := baseQty
	adjVal := valOrZero(valPtr)
	adjUnpriced := unpricedOrZero(baseQty, valPtr)
	if direction == DirIn {
		adjQty = -adjQty
		adjVal = -adjVal
		adjUnpriced = -adjUnpriced
	}
	if err := s.repo.UpsertConsumptionInTx(ctx, tx, ConsumptionDelta{
		CompanyID:           companyID,
		Day:                 day,
		MonthStart:          monthStart,
		ItemID:              item.ID,
		GodownID:            godownID,
		QtyAdjusted:         adjQty,
		ValueAdjusted:       adjVal,
		UnpricedQtyAdjusted: adjUnpriced,
	}); err != nil {
		return nil, err
	}

	if s.hook != nil && direction == DirOut {
		thresh, alertOn, err := s.repo.GetEffectiveReorderThreshold(ctx, tx, companyID, godownID, item)
		if err != nil {
			return nil, err
		}
		if alertOn && thresh > 0 && newQty <= thresh {
			if err := s.hook.OnLowStock(ctx, tx, companyID, godownID, godownName, item, newQty); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (s *Service) Transfer(ctx context.Context, fromGodownID int64, req TransferRequest, actor auth.Actor) (*TransferResult, error) {
	if req.ItemID == uuid.Nil {
		return nil, apperr.Validation("MISSING_ITEM_ID", "item_id is required")
	}
	if req.ToGodownID <= 0 {
		return nil, apperr.Validation("MISSING_TO_GODOWN", "to_godown_id is required")
	}
	if fromGodownID == req.ToGodownID {
		return nil, ErrSameGodownTransfer
	}
	if req.Quantity <= 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "quantity must be > 0")
	}

	devTS := time.Now().UTC()
	if req.DeviceTimestamp != nil {
		devTS = req.DeviceTimestamp.UTC()
	}

	var res *TransferResult
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		fromName, err := s.repo.ValidateActiveGodown(ctx, tx, actor.CompanyID, fromGodownID)
		if err != nil {
			return err
		}
		if _, err := s.repo.ValidateActiveGodown(ctx, tx, actor.CompanyID, req.ToGodownID); err != nil {
			return err
		}
		item, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, req.ItemID)
		if err != nil {
			return err
		}
		baseQty, notesSuffix, err := convertToBaseQty(req.Quantity, req.UOM, item)
		if err != nil {
			return err
		}

		var fromSnap, toSnap BalanceSnapshot
		if fromGodownID < req.ToGodownID {
			fromSnap, err = s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, fromGodownID, item.ID)
			if err != nil {
				return err
			}
			toSnap, err = s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, req.ToGodownID, item.ID)
			if err != nil {
				return err
			}
		} else {
			toSnap, err = s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, req.ToGodownID, item.ID)
			if err != nil {
				return err
			}
			fromSnap, err = s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, fromGodownID, item.ID)
			if err != nil {
				return err
			}
		}

		reserved, err := s.repo.GetActiveReservedQty(ctx, tx, actor.CompanyID, fromGodownID, item.ID)
		if err != nil {
			return err
		}
		available := fromSnap.QtyOnHand - reserved
		if fromSnap.QtyOnHand+0.00001 < baseQty {
			return ErrInsufficientStock
		}
		if available+0.00001 < baseQty {
			return apperr.Conflict("STOCK_ON_HOLD",
				fmt.Sprintf("cannot transfer %.4g %s of %s: only %.4g %s available (%.4g %s is On Hold)",
					baseQty, item.BaseUOM, item.Name, math.Max(0, available), item.BaseUOM, reserved, item.BaseUOM))
		}

		ratePtr, valPtr := resolveIssueValuation(baseQty, item)
		outID := uuid.New()
		inID := uuid.New()

		newFromQty := round4(math.Max(0, fromSnap.QtyOnHand-baseQty))
		newFromVal := fromSnap.ValueOnHand
		newToQty := round4(toSnap.QtyOnHand + baseQty)
		newToVal := toSnap.ValueOnHand
		if valPtr != nil {
			newFromVal = round2(math.Max(0, fromSnap.ValueOnHand-*valPtr))
			newToVal = round2(toSnap.ValueOnHand + *valPtr)
		}
		if newFromQty == 0 {
			newFromVal = 0
		}

		if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, fromGodownID, item.ID, newFromQty, newFromVal, outID); err != nil {
			return err
		}
		if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, req.ToGodownID, item.ID, newToQty, newToVal, inID); err != nil {
			return err
		}

		var devPtr *string
		if actor.DeviceID != "" {
			d := actor.DeviceID
			devPtr = &d
		}
		notes := mergeNotes(req.Notes, notesSuffix)

		txnOut, err := s.repo.InsertTxn(ctx, tx, StockTransaction{
			ID: outID, CompanyID: actor.CompanyID, GodownID: fromGodownID, ItemID: item.ID,
			TxnType: TxnTransferOut, Direction: DirOut, Quantity: baseQty, UOM: item.BaseUOM,
			Rate: ratePtr, Value: valPtr, ReferenceNo: trimPtr(req.ReferenceNo), InvoiceNo: trimPtr(req.InvoiceNo),
			Notes: notes, DeviceTimestamp: devTS, UserID: actor.UserID, DeviceID: devPtr,
		})
		if err != nil {
			return err
		}

		txnIn, err := s.repo.InsertTxn(ctx, tx, StockTransaction{
			ID: inID, CompanyID: actor.CompanyID, GodownID: req.ToGodownID, ItemID: item.ID,
			TxnType: TxnTransferIn, Direction: DirIn, Quantity: baseQty, UOM: item.BaseUOM,
			Rate: ratePtr, Value: valPtr, ReferenceNo: trimPtr(req.ReferenceNo), InvoiceNo: trimPtr(req.InvoiceNo),
			Notes: notes, DeviceTimestamp: devTS, UserID: actor.UserID, DeviceID: devPtr,
		})
		if err != nil {
			return err
		}

		if s.hook != nil {
			thresh, alertOn, err := s.repo.GetEffectiveReorderThreshold(ctx, tx, actor.CompanyID, fromGodownID, item)
			if err != nil {
				return err
			}
			if alertOn && thresh > 0 && newFromQty <= thresh {
				if err := s.hook.OnLowStock(ctx, tx, actor.CompanyID, fromGodownID, fromName, item, newFromQty); err != nil {
					return err
				}
			}
		}

		res = &TransferResult{Out: txnOut, In: txnIn}
		return nil
	})
	return res, err
}

func (s *Service) Reverse(ctx context.Context, godownID int64, origID uuid.UUID, actor auth.Actor, ip, ua string) (*StockTransaction, error) {
	var rev *StockTransaction
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		var err error
		rev, err = s.ReverseInTx(ctx, tx, godownID, origID, "", actor, ip, ua)
		return err
	})
	return rev, err
}

func (s *Service) ReverseInTx(
	ctx context.Context,
	tx pgx.Tx,
	godownID int64,
	origID uuid.UUID,
	reason string,
	actor auth.Actor,
	ip, ua string,
) (*StockTransaction, error) {
	orig, err := s.repo.GetTxnByID(ctx, tx, actor.CompanyID, origID)
	if err != nil {
		return nil, err
	}
	if godownID > 0 && orig.GodownID != godownID {
		return nil, ErrTransactionNotFound
	}
	already, err := s.repo.HasReversal(ctx, tx, actor.CompanyID, origID)
	if err != nil {
		return nil, err
	}
	if already {
		return nil, ErrAlreadyReversed
	}

	snap, err := s.repo.EnsureAndLockBalance(ctx, tx, actor.CompanyID, orig.GodownID, orig.ItemID)
	if err != nil {
		return nil, err
	}

	revDir := DirIn
	if orig.Direction == DirIn {
		revDir = DirOut
		if snap.QtyOnHand+0.00001 < orig.Quantity {
			return nil, ErrInsufficientStock
		}
	}

	newQty := round4(snap.QtyOnHand + orig.Quantity)
	newVal := snap.ValueOnHand
	if revDir == DirOut {
		newQty = round4(math.Max(0, snap.QtyOnHand-orig.Quantity))
		if orig.Value != nil {
			newVal = round2(math.Max(0, snap.ValueOnHand-*orig.Value))
		}
		if newQty == 0 {
			newVal = 0
		}
	} else if orig.Value != nil {
		newVal = round2(snap.ValueOnHand + *orig.Value)
	}

	revID := uuid.New()
	if err := s.repo.UpdateBalance(ctx, tx, actor.CompanyID, orig.GodownID, orig.ItemID, newQty, newVal, revID); err != nil {
		return nil, err
	}

	rc := "correction"
	note := fmt.Sprintf("Reversal of %s (%s)", orig.TxnType, orig.ID)
	if strings.TrimSpace(reason) != "" {
		note += ": " + strings.TrimSpace(reason)
	}
	var devPtr *string
	if actor.DeviceID != "" {
		d := actor.DeviceID
		devPtr = &d
	}

	rev, err := s.repo.InsertTxn(ctx, tx, StockTransaction{
		ID: revID, CompanyID: actor.CompanyID, GodownID: orig.GodownID, ItemID: orig.ItemID,
		TxnType: TxnAdjustment, Direction: revDir, Quantity: orig.Quantity, UOM: orig.UOM,
		Rate: orig.Rate, Value: orig.Value, IssuedToType: orig.IssuedToType, IssuedToID: orig.IssuedToID,
		IssuedToName: orig.IssuedToName, CostCenterID: orig.CostCenterID, ReasonCode: &rc, BatchNo: orig.BatchNo,
		ReferenceNo: orig.ReferenceNo, InvoiceNo: orig.InvoiceNo, Notes: &note, DeviceTimestamp: time.Now().UTC(),
		UserID: actor.UserID, DeviceID: devPtr, ReversalOf: &orig.ID,
	})
	if err != nil {
		return nil, err
	}

	if orig.TxnType == TxnIssue || orig.TxnType == TxnReturn || orig.TxnType == TxnAdjustment {
		var costCenterID *uuid.UUID
		if orig.CostCenterID != nil {
			costCenterID = orig.CostCenterID
		} else if orig.IssuedToType != nil && orig.IssuedToID != nil {
			if info, rErr := s.repo.ResolveRecipient(ctx, tx, actor.CompanyID, *orig.IssuedToType, *orig.IssuedToID); rErr == nil {
				costCenterID = info.CostCenterID
			} else {
				switch *orig.IssuedToType {
				case "line", "machine", "department", "shift", "office", "maintenance":
					cc := *orig.IssuedToID
					costCenterID = &cc
				}
			}
		}

		day, monthStart, err := s.repo.GetCompanyLocalDay(ctx, tx, actor.CompanyID, rev.ServerTimestamp)
		if err != nil {
			return nil, err
		}
		adjQty := orig.Quantity
		adjVal := valOrZero(orig.Value)
		adjUnpriced := unpricedOrZero(orig.Quantity, orig.Value)
		if revDir == DirIn {
			adjQty = -adjQty
			adjVal = -adjVal
			adjUnpriced = -adjUnpriced
		}
		if err := s.repo.UpsertConsumptionInTx(ctx, tx, ConsumptionDelta{
			CompanyID:           actor.CompanyID,
			Day:                 day,
			MonthStart:          monthStart,
			ItemID:              orig.ItemID,
			GodownID:            orig.GodownID,
			CostCenterID:        costCenterID,
			QtyAdjusted:         adjQty,
			ValueAdjusted:       adjVal,
			UnpricedQtyAdjusted: adjUnpriced,
		}); err != nil {
			return nil, err
		}
	}

	if err := s.audit.Log(ctx, tx, audit.Entry{
		Action: "stock.reverse", EntityType: "stock_transaction", EntityID: rev.ID.String(),
		CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(orig), After: audit.JSONOf(rev),
		IPAddress: ip, UserAgent: ua,
	}); err != nil {
		return nil, err
	}
	return rev, nil
}

func (s *Service) UpsertReorderRule(ctx context.Context, godownID int64, req UpsertReorderRuleRequest, actor auth.Actor) (*ReorderRule, error) {
	if req.ItemID == uuid.Nil {
		return nil, apperr.Validation("MISSING_ITEM_ID", "item_id is required")
	}
	if req.ReorderPoint < 0 {
		return nil, apperr.Validation("INVALID_REORDER_POINT", "reorder_point must be >= 0")
	}
	var out *ReorderRule
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := s.repo.ValidateActiveGodown(ctx, tx, actor.CompanyID, godownID); err != nil {
			return err
		}
		if _, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, req.ItemID); err != nil {
			return err
		}
		var err error
		out, err = s.repo.UpsertReorderRule(ctx, tx, actor.CompanyID, godownID, req)
		return err
	})
	return out, err
}

func (s *Service) ListReorderRules(ctx context.Context, companyID int64, godownID *int64, itemID *uuid.UUID) ([]*ReorderRule, error) {
	return s.repo.ListReorderRules(ctx, s.db.DBTX(), companyID, godownID, itemID)
}

func (s *Service) ListBalances(ctx context.Context, companyID int64, godownID *int64, search string, lowOnly bool) ([]*StockBalance, error) {
	return s.repo.ListBalances(ctx, s.db.DBTX(), companyID, godownID, strings.TrimSpace(search), lowOnly)
}

func (s *Service) ListLowStock(ctx context.Context, companyID int64, godownID *int64) ([]*LowStockItem, error) {
	return s.repo.ListLowStock(ctx, s.db.DBTX(), companyID, godownID)
}

func (s *Service) ListTransactions(ctx context.Context, actor auth.Actor, f ListTransactionsFilter) ([]*StockTransaction, int64, bool, error) {
	f.Search = strings.TrimSpace(f.Search)
	f.BatchNo = strings.TrimSpace(f.BatchNo)
	if !actor.Mask.Has(auth.PermStoreIssueViewAll) {
		f.OwnOnly = true
		f.ActorUserID = actor.UserID
		pid, err := s.repo.GetPersonIDByUserID(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID)
		if err != nil {
			return nil, 0, false, err
		}
		f.OwnPersonID = pid
	}
	items, total, hasNext, err := s.repo.ListTransactions(ctx, s.db.DBTX(), actor.CompanyID, f)
	if err != nil {
		return nil, 0, false, err
	}
	if !CanSeePrices(actor.RoleName) {
		for _, it := range items {
			it.Rate = nil
			it.Value = nil
		}
	}
	return items, total, hasNext, nil
}

func (s *Service) GetTransactionDetail(ctx context.Context, actor auth.Actor, godownID *int64, txnID uuid.UUID) (*TransactionDetail, error) {
	canSeePrices := CanSeePrices(actor.RoleName)
	detail, err := s.repo.GetTransactionDetail(ctx, s.db.DBTX(), actor.CompanyID, txnID, canSeePrices)
	if err != nil {
		return nil, err
	}
	if godownID != nil && *godownID > 0 && detail.Transaction.GodownID != *godownID {
		return nil, ErrTransactionNotFound
	}
	if !actor.Mask.Has(auth.PermStoreIssueViewAll) {
		isCreator := detail.Transaction.UserID == actor.UserID
		isRecipient := detail.Transaction.IssuedToType != nil &&
			*detail.Transaction.IssuedToType == "person" &&
			detail.Transaction.IssuedToID != nil &&
			*detail.Transaction.IssuedToID == actor.UserID
		if !isCreator && !isRecipient {
			return nil, ErrTransactionNotFound
		}
	}
	if !canSeePrices {
		detail.Transaction.Rate = nil
		detail.Transaction.Value = nil
	}
	return detail, nil
}

func (s *Service) SearchStockItems(ctx context.Context, companyID int64, f StockItemSearchFilter) ([]*StockItemSearchResult, error) {
	f.Search = strings.TrimSpace(f.Search)
	return s.repo.SearchStockItems(ctx, s.db.DBTX(), companyID, f)
}

func convertToBaseQty(qty float64, uom string, item *ItemMeta) (float64, string, error) {
	u := strings.ToLower(strings.TrimSpace(uom))
	if u == "" || u == item.BaseUOM {
		return round4(qty), "", nil
	}
	if u == item.IssueUOM {
		baseQty := round4(qty * item.ConversionFactor)
		return baseQty, fmt.Sprintf("entered %.4g %s", qty, u), nil
	}
	return 0, "", ErrInvalidUOM
}

func resolveIssueValuation(baseQty float64, item *ItemMeta) (*float64, *float64) {
	var rate *float64
	if item.MovingAvgRate != nil {
		r := *item.MovingAvgRate
		rate = &r
	} else if item.LastPurchaseRate != nil {
		r := *item.LastPurchaseRate
		rate = &r
	}
	if rate == nil {
		return nil, nil
	}
	val := round2(baseQty * *rate)
	return rate, &val
}

func valOrZero(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func unpricedOrZero(qty float64, val *float64) float64 {
	if val == nil {
		return qty
	}
	return 0
}

func mergeNotes(orig *string, suffix string) *string {
	if suffix == "" {
		return trimPtr(orig)
	}
	if orig == nil || strings.TrimSpace(*orig) == "" {
		return &suffix
	}
	s := strings.TrimSpace(*orig) + " (" + suffix + ")"
	return &s
}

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

func trimUpperPtr(p *string) *string {
	if p == nil {
		return nil
	}
	s := strings.ToUpper(strings.TrimSpace(*p))
	if s == "" {
		return nil
	}
	return &s
}

func isValidIssuedToType(t string) bool {
	switch t {
	case "person", "line", "machine", "department", "shift",
		"supervisor", "sample_room", "maintenance", "office",
		"project", "vendor", "scrap":
		return true
	}
	return false
}

func isValidReasonCode(rc string) bool {
	switch rc {
	case "damaged", "expired", "over_issue", "unknown", "scrap",
		"correction", "return_to_vendor", "wrong_item",
		"unrecorded_issue", "unrecorded_receipt", "sample_use":
		return true
	}
	return false
}

func (s *Service) RemoveGodownItem(ctx context.Context, godownID int64, itemID uuid.UUID, actor auth.Actor, ip, ua string) error {
	if itemID == uuid.Nil {
		return apperr.Validation("MISSING_ITEM_ID", "item_id is required")
	}
	return s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := s.repo.ValidateActiveGodown(ctx, tx, actor.CompanyID, godownID); err != nil {
			return err
		}
		item, err := s.repo.GetActiveItem(ctx, tx, actor.CompanyID, itemID)
		if err != nil {
			return err
		}
		qty, exists, err := s.repo.LockBalanceForRemoval(ctx, tx, actor.CompanyID, godownID, itemID)
		if err != nil {
			return err
		}
		if exists && math.Abs(qty) > 0.00001 {
			return apperr.Conflict(
				"NON_ZERO_STOCK",
				fmt.Sprintf("cannot remove %s from godown while %.4g %s is still in stock", item.Name, qty, item.BaseUOM),
			)
		}
		if err := s.repo.DisableGodownItemAndDeleteZeroBalance(ctx, tx, actor.CompanyID, godownID, itemID, item.ReorderPoint); err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "stock.godown_item.remove",
			EntityType: "stock_balance",
			EntityID:   fmt.Sprintf("%d:%s", godownID, itemID),
			CompanyID:  &actor.CompanyID,
			Actor:      actor,
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }

func CanSeePrices(roleName string) bool {
	switch strings.ToLower(strings.TrimSpace(roleName)) {
	case "owner", "admin", "supervisor":
		return true
	}
	return false
}

func (s *Service) GenerateBalancesPDF(ctx context.Context, actor auth.Actor, godownID *int64, search string, lowOnly bool) ([]byte, string, error) {
	trimmedSearch := strings.TrimSpace(search)
	rows, err := s.repo.ListBalances(ctx, s.db.DBTX(), actor.CompanyID, godownID, trimmedSearch, lowOnly)
	if err != nil {
		return nil, "", err
	}

	var companyName string
	_ = s.db.DBTX().QueryRow(ctx, `SELECT name FROM companies WHERE id = $1`, actor.CompanyID).Scan(&companyName)

	godownLabel := "All Godowns"
	if godownID != nil && *godownID > 0 {
		var gName string
		if err := s.db.DBTX().QueryRow(ctx, `SELECT name FROM company_locations WHERE company_id = $1 AND id = $2`, actor.CompanyID, *godownID).Scan(&gName); err == nil && gName != "" {
			godownLabel = gName
		}
	}

	var filters []string
	if lowOnly {
		filters = append(filters, "Low Stock Only")
	} else {
		filters = append(filters, "All Stock Items")
	}
	if trimmedSearch != "" {
		filters = append(filters, "Search: "+trimmedSearch)
	}

	loc := s.companyLocation(ctx, actor.CompanyID)
	now := time.Now().UTC()

	pdfBytes, err := renderBalancesPDF(rows, balancesPDFMeta{
		CompanyName:   companyName,
		GodownLabel:   godownLabel,
		FilterSummary: strings.Join(filters, " | "),
		GeneratedAt:   now,
		Timezone:      loc,
		IncludePrices: CanSeePrices(actor.RoleName),
	})
	if err != nil {
		return nil, "", err
	}

	filename := fmt.Sprintf("current-stock-%s.pdf", now.In(loc).Format("2006-01-02"))
	return pdfBytes, filename, nil
}