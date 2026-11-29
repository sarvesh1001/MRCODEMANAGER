package sync

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/notifications"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/production"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/stocktake"
)

type Service struct {
	db            *db.Client
	repo          *Repository
	deviceRepo    *auth.DeviceRepository
	ledgerSvc     *ledger.Service
	productionSvc *production.Service
	stockTakeSvc  *stocktake.Service
	notifSvc      *notifications.Service
	wakeupFn      func()
	log           *slog.Logger
}

func NewService(
	dbClient *db.Client,
	repo *Repository,
	deviceRepo *auth.DeviceRepository,
	ledgerSvc *ledger.Service,
	productionSvc *production.Service,
	stockTakeSvc *stocktake.Service,
	notifSvc *notifications.Service,
	log *slog.Logger,
) *Service {
	return &Service{
		db:            dbClient,
		repo:          repo,
		deviceRepo:    deviceRepo,
		ledgerSvc:     ledgerSvc,
		productionSvc: productionSvc,
		stockTakeSvc:  stockTakeSvc,
		notifSvc:      notifSvc,
		log:           log,
	}
}

func (s *Service) SetWakeup(fn func()) {
	s.wakeupFn = fn
}

// GetSnapshot returns full bootstrap data (or delta changes since updatedAfter)
// so the mobile app can run 100% offline in a factory with zero signal.

// EnqueueBatch durably persists up to 100 offline operations in a single fast DB tx
// and wakes up the background worker pool.
func (s *Service) EnqueueBatch(ctx context.Context, godownID int64, req BatchRequest, actor auth.Actor) (*BatchAcceptedResponse, error) {
	if godownID <= 0 {
		return nil, ErrGodownRequired
	}
	if req.ClientBatchID == uuid.Nil {
		return nil, apperr.Validation("MISSING_CLIENT_BATCH_ID", "client_batch_id is required")
	}
	if len(req.Operations) == 0 || len(req.Operations) > 100 {
		return nil, ErrInvalidBatchSize
	}

	for i, op := range req.Operations {
		if !isValidOpType(op.OpType) {
			return nil, apperr.Validation("INVALID_OP_TYPE", fmt.Sprintf("operations[%d].op_type %q is unsupported", i, op.OpType))
		}
		if op.ClientTxnID == uuid.Nil {
			return nil, apperr.Validation("MISSING_CLIENT_TXN_ID", fmt.Sprintf("operations[%d].client_txn_id is required", i))
		}
		if len(op.Payload) == 0 || !json.Valid(op.Payload) {
			return nil, apperr.Validation("INVALID_PAYLOAD", fmt.Sprintf("operations[%d].payload must be valid JSON", i))
		}
	}

	var batch *SyncBatch
	var alreadyExisted bool
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		ok, err := s.repo.HasManageAccessOnGodown(
			ctx, tx, actor.CompanyID, actor.UserID,
			actor.LocationScope, actor.PrimaryLocationID, godownID,
		)
		if err != nil {
			return err
		}
		if !ok {
			return ErrLocationAccessDenied
		}

		if existing, err := s.repo.GetBatchByClientID(ctx, tx, actor.CompanyID, req.ClientBatchID); err == nil {
			batch = existing
			alreadyExisted = true
			return nil
		}

		batch, alreadyExisted, err = s.repo.CreateBatchInTx(
			ctx, tx, actor.CompanyID, godownID, actor.UserID, actor.DeviceID, req.ClientBatchID, req.Operations,
		)
		return err
	})
	if err != nil {
		return nil, err
	}

	if !alreadyExisted && s.wakeupFn != nil {
		s.wakeupFn()
	}

	return &BatchAcceptedResponse{
		Batch:       batch,
		PollAfterMs: 1000,
	}, nil
}

func (s *Service) GetBatch(ctx context.Context, actor auth.Actor, batchID uuid.UUID) (*SyncBatch, error) {
	b, err := s.repo.GetBatchByID(ctx, s.db.DBTX(), actor.CompanyID, batchID, true)
	if err != nil {
		return nil, err
	}
	if b.UserID != actor.UserID && !actor.Mask.Has(auth.PermStoreUserView) && !actor.Mask.Has(auth.PermStoreIssueViewAll) {
		return nil, ErrBatchNotFound
	}
	return b, nil
}

func (s *Service) ListBatches(ctx context.Context, actor auth.Actor, status string, limit, offset int) ([]*SyncBatch, int64, error) {
	var userPtr *uuid.UUID
	if !actor.Mask.Has(auth.PermStoreUserView) && !actor.Mask.Has(auth.PermStoreIssueViewAll) {
		uid := actor.UserID
		userPtr = &uid
	}
	return s.repo.ListBatches(ctx, s.db.DBTX(), actor.CompanyID, userPtr, strings.TrimSpace(status), limit, offset)
}

// ProcessClaimedBatch executes all pending items inside a claimed batch in strict
// (device_timestamp, seq) order.
// GetSnapshot returns full bootstrap data (or delta changes since updatedAfter)
// so the mobile app can run 100% offline in a factory with zero signal.
//
// All reads here go through the read pool (ReadDBTX) — snapshotting is a pure
// read path and has no business consuming write-pool capacity on a busy primary.
func (s *Service) GetSnapshot(ctx context.Context, actor auth.Actor, updatedAfter *time.Time) (*SnapshotResponse, error) {
	serverTime := time.Now().UTC()
	q := s.db.ReadDBTX()

	settings, err := s.repo.GetSnapshotSettings(ctx, q, actor.CompanyID)
	if err != nil {
		return nil, err
	}
	locations, err := s.repo.ListAccessibleLocations(ctx, q, actor)
	if err != nil {
		return nil, err
	}
	locIDs := make([]int64, len(locations))
	for i, l := range locations {
		locIDs[i] = l.ID
	}

	categories, err := s.repo.ListSnapshotCategories(ctx, q, actor.CompanyID, updatedAfter)
	if err != nil {
		return nil, err
	}
	vendors, err := s.repo.ListSnapshotVendors(ctx, q, actor.CompanyID, updatedAfter)
	if err != nil {
		return nil, err
	}
	costCenters, err := s.repo.ListSnapshotCostCenters(ctx, q, actor.CompanyID, updatedAfter)
	if err != nil {
		return nil, err
	}
	persons, err := s.repo.ListSnapshotPersons(ctx, q, actor.CompanyID, updatedAfter)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.ListSnapshotItems(ctx, q, actor.CompanyID, updatedAfter)
	if err != nil {
		return nil, err
	}
	rules, err := s.repo.ListSnapshotReorderRules(ctx, q, actor.CompanyID, locIDs, updatedAfter)
	if err != nil {
		return nil, err
	}
	balances, err := s.repo.ListSnapshotBalances(ctx, q, actor.CompanyID, locIDs, updatedAfter)
	if err != nil {
		return nil, err
	}

	return &SnapshotResponse{
		ServerTime: serverTime,
		IsDelta:    updatedAfter != nil,
		Actor: SnapshotActor{
			UserID:            actor.UserID,
			Username:          actor.Username,
			RoleName:          actor.RoleName,
			CompanyUUID:       actor.CompanyUUID,
			PrimaryLocationID: actor.PrimaryLocationID,
			LocationScope:     actor.LocationScope,
			Permissions:       auth.NamesFromMask(actor.Mask),
		},
		Settings:     settings,
		Locations:    locations,
		Categories:   categories,
		Vendors:      vendors,
		CostCenters:  costCenters,
		Persons:      persons,
		Items:        items,
		ReorderRules: rules,
		Balances:     balances,
	}, nil
}

// ProcessClaimedBatch executes all pending items inside a claimed batch in strict
// (device_timestamp, seq) order.
//
// The heartbeat is throttled to once every 15 items — one UPDATE per item was
// pure overhead on long batches and generated write-pool churn for no benefit.
// The batch was already claimed at t=0, so we have the full reaper window to
// burn through the first 15 items before the next heartbeat fires.
func (s *Service) ProcessClaimedBatch(ctx context.Context, cb *ClaimedBatch) {
	items, err := s.repo.ListBatchItems(ctx, s.db.DBTX(), cb.ID, true)
	if err != nil {
		s.log.Error("sync worker list pending items failed", "batch_id", cb.ID, "err", err)
		return
	}

	// Reconstruct fresh actor from DB so deactivated users/revoked permissions cannot execute stale queued ops.
	actor, actorErr := s.buildFreshActor(ctx, cb.CompanyID, cb.UserID, cb.DeviceID)

	for idx, item := range items {
		if idx > 0 && idx%15 == 0 {
			s.repo.TouchBatchHeartbeat(ctx, s.db.DBTX(), cb.ID)
		}

		if actorErr != nil {
			code := apperr.CodeOf(actorErr)
			msg := apperr.MessageOf(actorErr)
			_ = s.repo.MarkBatchItemResult(ctx, s.db.DBTX(), item.ID, ItemRejected, nil, &code, &msg)
			continue
		}

		hasAccess, accErr := s.repo.HasManageAccessOnGodown(
			ctx, s.db.DBTX(), cb.CompanyID, cb.UserID,
			actor.LocationScope, actor.PrimaryLocationID, cb.GodownID,
		)
		if accErr != nil || !hasAccess {
			code := "LOCATION_ACCESS_DENIED"
			msg := "user no longer has manage access to this godown"
			_ = s.repo.MarkBatchItemResult(ctx, s.db.DBTX(), item.ID, ItemRejected, nil, &code, &msg)
			continue
		}

		resStatus, resID, execErr := s.executeSingleOp(ctx, cb.GodownID, item, actor)
		if execErr != nil {
			code := apperr.CodeOf(execErr)
			msg := apperr.MessageOf(execErr)
			_ = s.repo.MarkBatchItemResult(ctx, s.db.DBTX(), item.ID, ItemRejected, nil, &code, &msg)
			continue
		}
		_ = s.repo.MarkBatchItemResult(ctx, s.db.DBTX(), item.ID, resStatus, resID, nil, nil)
	}

	finalBatch, err := s.repo.FinalizeBatch(ctx, s.db.DBTX(), cb.ID)
	if err != nil {
		s.log.Error("sync worker finalize batch failed", "batch_id", cb.ID, "err", err)
		return
	}

	if finalBatch.RejectedCount > 0 && s.notifSvc != nil {
		_ = s.db.WithTx(ctx, func(tx pgx.Tx) error {
			title := fmt.Sprintf("Offline sync: %d item(s) rejected", finalBatch.RejectedCount)
			body := fmt.Sprintf(
				"Batch synced %d item(s) (%d duplicate), but %d item(s) could not be applied. Review in Needs Attention.",
				finalBatch.SyncedCount, finalBatch.DuplicateCount, finalBatch.RejectedCount,
			)
			return s.notifSvc.NotifyUserInTx(
				ctx, tx, cb.CompanyID, cb.UserID,
				notifications.TypeSyncFailure, title, body,
				map[string]any{
					"batch_id":        finalBatch.ID,
					"godown_id":       finalBatch.GodownID,
					"synced_count":    finalBatch.SyncedCount,
					"duplicate_count": finalBatch.DuplicateCount,
					"rejected_count":  finalBatch.RejectedCount,
				},
			)
		})
	}
}
func (s *Service) buildFreshActor(ctx context.Context, companyID int64, userID uuid.UUID, deviceID string) (auth.Actor, error) {
	m, err := s.deviceRepo.LoadCompanyMembershipByID(ctx, s.db.DBTX(), userID, companyID)
	if err != nil {
		return auth.Actor{}, err
	}
	if m.CompanyStatus == "suspended" || m.CompanyStatus == "closed" || m.CompanyStatus == "expired" {
		return auth.Actor{}, apperr.Forbidden("COMPANY_INACTIVE", "company is not active")
	}
	return auth.Actor{
		Kind:              auth.ActorKindCompanyUser,
		CompanyID:         m.CompanyID,
		CompanyUUID:       m.CompanyUUID,
		UserID:            m.UserID,
		RoleName:          m.RoleName,
		Mask:              m.Mask,
		Username:          m.Username,
		DeviceID:          deviceID,
		PrimaryLocationID: m.PrimaryLocationID,
		LocationScope:     m.LocationScope,
	}, nil
}

func (s *Service) executeSingleOp(ctx context.Context, godownID int64, item *SyncBatchItem, actor auth.Actor) (status string, resultID *uuid.UUID, err error) {
	if !hasOpPermission(actor.Mask, item.OpType) {
		return ItemRejected, nil, apperr.Forbidden("FORBIDDEN", "missing permission for "+item.OpType)
	}

	switch item.OpType {
	case OpStockOpening, OpStockReceive:
		if existingID, ok, err := s.repo.FindExistingStockTxn(ctx, s.db.DBTX(), actor.CompanyID, item.ClientTxnID); err != nil {
			return ItemRejected, nil, err
		} else if ok {
			return ItemDuplicate, existingID, nil
		}
		var req ledger.ReceiveRequest
		if err := json.Unmarshal(item.Payload, &req); err != nil {
			return ItemRejected, nil, apperr.Validation("INVALID_PAYLOAD", "invalid receive payload")
		}
		cid := item.ClientTxnID
		ts := item.DeviceTimestamp
		req.ClientTxnID = &cid
		req.DeviceTimestamp = &ts

		var out *ledger.StockTransaction
		if item.OpType == OpStockOpening {
			out, err = s.ledgerSvc.Opening(ctx, godownID, req, actor)
		} else {
			out, err = s.ledgerSvc.Receive(ctx, godownID, req, actor)
		}
		if err != nil {
			return ItemRejected, nil, err
		}
		return ItemSynced, &out.ID, nil

	case OpStockIssue:
		if existingID, ok, err := s.repo.FindExistingStockTxn(ctx, s.db.DBTX(), actor.CompanyID, item.ClientTxnID); err != nil {
			return ItemRejected, nil, err
		} else if ok {
			return ItemDuplicate, existingID, nil
		}
		var req ledger.IssueRequest
		if err := json.Unmarshal(item.Payload, &req); err != nil {
			return ItemRejected, nil, apperr.Validation("INVALID_PAYLOAD", "invalid issue payload")
		}
		cid := item.ClientTxnID
		ts := item.DeviceTimestamp
		req.ClientTxnID = &cid
		req.DeviceTimestamp = &ts

		out, err := s.ledgerSvc.Issue(ctx, godownID, req, actor)
		if err != nil {
			return ItemRejected, nil, err
		}
		return ItemSynced, &out.ID, nil

	case OpStockReturn:
		if existingID, ok, err := s.repo.FindExistingStockTxn(ctx, s.db.DBTX(), actor.CompanyID, item.ClientTxnID); err != nil {
			return ItemRejected, nil, err
		} else if ok {
			return ItemDuplicate, existingID, nil
		}
		var req ledger.ReturnRequest
		if err := json.Unmarshal(item.Payload, &req); err != nil {
			return ItemRejected, nil, apperr.Validation("INVALID_PAYLOAD", "invalid return payload")
		}
		cid := item.ClientTxnID
		ts := item.DeviceTimestamp
		req.ClientTxnID = &cid
		req.DeviceTimestamp = &ts

		out, err := s.ledgerSvc.Return(ctx, godownID, req, actor)
		if err != nil {
			return ItemRejected, nil, err
		}
		return ItemSynced, &out.ID, nil

	case OpStockAdjust:
		if existingID, ok, err := s.repo.FindExistingStockTxn(ctx, s.db.DBTX(), actor.CompanyID, item.ClientTxnID); err != nil {
			return ItemRejected, nil, err
		} else if ok {
			return ItemDuplicate, existingID, nil
		}
		var req ledger.AdjustRequest
		if err := json.Unmarshal(item.Payload, &req); err != nil {
			return ItemRejected, nil, apperr.Validation("INVALID_PAYLOAD", "invalid adjust payload")
		}
		cid := item.ClientTxnID
		ts := item.DeviceTimestamp
		req.ClientTxnID = &cid
		req.DeviceTimestamp = &ts

		out, err := s.ledgerSvc.Adjust(ctx, godownID, req, actor, "", "offline-sync")
		if err != nil {
			return ItemRejected, nil, err
		}
		return ItemSynced, &out.ID, nil

	case OpStockTransfer:
		if existingID, ok, err := s.repo.FindPriorSyncedItem(ctx, s.db.DBTX(), actor.CompanyID, item.ClientTxnID); err != nil {
			return ItemRejected, nil, err
		} else if ok {
			return ItemDuplicate, existingID, nil
		}
		var req ledger.TransferRequest
		if err := json.Unmarshal(item.Payload, &req); err != nil {
			return ItemRejected, nil, apperr.Validation("INVALID_PAYLOAD", "invalid transfer payload")
		}
		ts := item.DeviceTimestamp
		req.DeviceTimestamp = &ts

		res, err := s.ledgerSvc.Transfer(ctx, godownID, req, actor)
		if err != nil {
			return ItemRejected, nil, err
		}
		return ItemSynced, &res.Out.ID, nil

	case OpProductionOutput:
		if existingID, ok, err := s.repo.FindExistingOutputEntry(ctx, s.db.DBTX(), actor.CompanyID, item.ClientTxnID); err != nil {
			return ItemRejected, nil, err
		} else if ok {
			return ItemDuplicate, existingID, nil
		}
		var req production.CreateOutputRequest
		if err := json.Unmarshal(item.Payload, &req); err != nil {
			return ItemRejected, nil, apperr.Validation("INVALID_PAYLOAD", "invalid production.output payload")
		}
		cid := item.ClientTxnID
		ts := item.DeviceTimestamp
		req.ClientUUID = &cid
		req.DeviceTimestamp = &ts

		out, err := s.productionSvc.Create(ctx, req, actor, "", "offline-sync")
		if err != nil {
			return ItemRejected, nil, err
		}
		return ItemSynced, &out.ID, nil

	case OpStockTakeSync:
		if existingID, ok, err := s.repo.FindExistingStockTakeSession(ctx, s.db.DBTX(), actor.CompanyID, item.ClientTxnID); err != nil {
			return ItemRejected, nil, err
		} else if ok {
			return ItemDuplicate, existingID, nil
		}
		var p StockTakeSyncPayload
		if err := json.Unmarshal(item.Payload, &p); err != nil {
			return ItemRejected, nil, apperr.Validation("INVALID_PAYLOAD", "invalid stock_take.sync payload")
		}
		cid := item.ClientTxnID
		ts := item.DeviceTimestamp
		if p.DeviceTimestamp != nil {
			ts = p.DeviceTimestamp.UTC()
		}
		sess, err := s.stockTakeSvc.StartSession(ctx, godownID, stocktake.StartSessionRequest{
			ClientUUID:      &cid,
			Notes:           p.Notes,
			PreloadItems:    p.PreloadItems,
			DeviceTimestamp: &ts,
		}, actor)
		if err != nil {
			return ItemRejected, nil, err
		}
		if len(p.Lines) > 0 {
			sess, err = s.stockTakeSvc.UpsertSessionLines(ctx, godownID, sess.ID, stocktake.UpsertLinesRequest{Lines: p.Lines}, actor)
			if err != nil {
				return ItemRejected, nil, err
			}
		}
		if p.Submit {
			sess, err = s.stockTakeSvc.SubmitSession(ctx, godownID, sess.ID, stocktake.SubmitSessionRequest{Notes: p.Notes}, actor, "", "offline-sync")
			if err != nil {
				return ItemRejected, nil, err
			}
		}
		return ItemSynced, &sess.ID, nil
	}

	return ItemRejected, nil, ErrInvalidOpType
}

func isValidOpType(op string) bool {
	switch op {
	case OpStockOpening, OpStockReceive, OpStockIssue, OpStockReturn,
		OpStockAdjust, OpStockTransfer, OpProductionOutput, OpStockTakeSync:
		return true
	}
	return false
}

func hasOpPermission(mask auth.Mask, op string) bool {
	switch op {
	case OpStockOpening:
		return mask.HasAny(auth.PermStoreAdjustmentCreate | auth.PermStoreReceiveCreate)
	case OpStockReceive:
		return mask.Has(auth.PermStoreReceiveCreate)
	case OpStockIssue:
		return mask.Has(auth.PermStoreIssueCreate)
	case OpStockReturn:
		return mask.Has(auth.PermStoreReturnCreate)
	case OpStockAdjust:
		return mask.Has(auth.PermStoreAdjustmentCreate)
	case OpStockTransfer:
		return mask.HasAny(auth.PermStoreIssueCreate | auth.PermStoreAdjustmentCreate)
	case OpProductionOutput:
		return mask.Has(auth.PermStoreOutputCreate)
	case OpStockTakeSync:
		return mask.Has(auth.PermStoreCountCreate)
	}
	return false
}
