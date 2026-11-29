package approvals

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/notifications"
)

type StockTakeApprover interface {
	ApproveSessionInTx(ctx context.Context, tx pgx.Tx, companyID, godownID int64, sessionID uuid.UUID, actor auth.Actor, ip, ua string) error
	RejectSessionInTx(ctx context.Context, tx pgx.Tx, companyID, godownID int64, sessionID uuid.UUID, reason string, actor auth.Actor, ip, ua string) error
}

type Service struct {
	db                *db.Client
	repo              *Repository
	ledgerSvc         *ledger.Service
	notifSvc          *notifications.Service
	audit             *audit.Service
	stockTakeApprover StockTakeApprover
	log               *slog.Logger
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

func (s *Service) SetStockTakeApprover(st StockTakeApprover) {
	s.stockTakeApprover = st
}

// Compile-time check that *Service satisfies ledger.ApprovalHook.
var _ ledger.ApprovalHook = (*Service)(nil)

func (s *Service) MaybeCreateIssueApproval(ctx context.Context, tx pgx.Tx, txn *ledger.StockTransaction, actor auth.Actor) error {
	if actor.Mask.Has(auth.PermStoreIssueApprove) {
		return nil
	}
	settings, err := s.repo.GetSettings(ctx, tx, actor.CompanyID)
	if err != nil {
		return err
	}
	itemQtyThreshold, err := s.repo.GetItemApprovalThresholdQty(ctx, tx, actor.CompanyID, txn.ItemID)
	if err != nil {
		return err
	}

	effectiveQtyThreshold := settings.ApprovalThresholdQty
	if itemQtyThreshold != nil {
		effectiveQtyThreshold = itemQtyThreshold
	}

	qtyTrigger := effectiveQtyThreshold != nil && *effectiveQtyThreshold > 0 && txn.Quantity >= *effectiveQtyThreshold
	amtTrigger := settings.ApprovalThresholdAmount != nil && *settings.ApprovalThresholdAmount > 0 && txn.Value != nil && *txn.Value >= *settings.ApprovalThresholdAmount
	if !qtyTrigger && !amtTrigger {
		return nil
	}

	ar, err := s.repo.CreateInTx(ctx, tx, actor.CompanyID, ReqLargeIssue, RefStockTransaction, txn.ID, actor.UserID, txn.Notes)
	if err != nil {
		return err
	}

	if s.notifSvc != nil {
		godownID := txn.GodownID
		title := fmt.Sprintf("Large issue approval required: %s", txn.ItemName)
		body := fmt.Sprintf("%.4g %s issued from %s by %s — review required", txn.Quantity, txn.UOM, txn.GodownName, actor.Username)
		_ = s.notifSvc.NotifyUsersWithPermissionInTx(
			ctx, tx, actor.CompanyID, &godownID,
			[]string{"store.issue.approve"},
			notifications.TypeApprovalRequest, title, body,
			map[string]any{
				"approval_id":  ar.ID,
				"request_type": ReqLargeIssue,
				"txn_id":       txn.ID,
				"item_id":      txn.ItemID,
				"godown_id":    txn.GodownID,
				"quantity":     txn.Quantity,
				"value":        txn.Value,
			},
		)
	}
	return nil
}

func (s *Service) MaybeCreateAdjustmentApproval(ctx context.Context, tx pgx.Tx, txn *ledger.StockTransaction, actor auth.Actor) error {
	if actor.Mask.Has(auth.PermStoreAdjustmentApprove) {
		return nil
	}
	ar, err := s.repo.CreateInTx(ctx, tx, actor.CompanyID, ReqAdjustment, RefStockTransaction, txn.ID, actor.UserID, txn.Notes)
	if err != nil {
		return err
	}

	if s.notifSvc != nil {
		godownID := txn.GodownID
		title := fmt.Sprintf("Adjustment approval required: %s", txn.ItemName)
		body := fmt.Sprintf("%s adjustment of %.4g %s in %s by %s", txn.Direction, txn.Quantity, txn.UOM, txn.GodownName, actor.Username)
		_ = s.notifSvc.NotifyUsersWithPermissionInTx(
			ctx, tx, actor.CompanyID, &godownID,
			[]string{"store.adjustment.approve"},
			notifications.TypeApprovalRequest, title, body,
			map[string]any{
				"approval_id":  ar.ID,
				"request_type": ReqAdjustment,
				"txn_id":       txn.ID,
				"item_id":      txn.ItemID,
				"godown_id":    txn.GodownID,
				"direction":    txn.Direction,
				"quantity":     txn.Quantity,
				"reason_code":  txn.ReasonCode,
			},
		)
	}
	return nil
}

func (s *Service) GetSettings(ctx context.Context, companyID int64) (*CompanySettings, error) {
	return s.repo.GetSettings(ctx, s.db.DBTX(), companyID)
}

func (s *Service) UpdateSettings(ctx context.Context, req UpdateSettingsRequest, actor auth.Actor, ip, ua string) (*CompanySettings, error) {
	if req.Timezone == nil && req.FYStartMonth == nil &&
		req.ApprovalThresholdAmount == nil && req.ApprovalThresholdQty == nil &&
		!req.ClearThresholdAmount && !req.ClearThresholdQty {
		return nil, apperr.Validation("NO_FIELDS_TO_UPDATE", "at least one setting must be provided")
	}
	if req.Timezone != nil {
		tz := strings.TrimSpace(*req.Timezone)
		if _, err := time.LoadLocation(tz); err != nil {
			return nil, apperr.Validation("INVALID_TIMEZONE", "timezone must be a valid IANA timezone (e.g. Asia/Kolkata)")
		}
		req.Timezone = &tz
	}
	if req.FYStartMonth != nil && (*req.FYStartMonth < 1 || *req.FYStartMonth > 12) {
		return nil, apperr.Validation("INVALID_FY_START_MONTH", "fy_start_month must be between 1 and 12")
	}
	if req.ApprovalThresholdAmount != nil && *req.ApprovalThresholdAmount < 0 {
		return nil, apperr.Validation("INVALID_THRESHOLD_AMOUNT", "approval_threshold_amount must be >= 0")
	}
	if req.ApprovalThresholdQty != nil && *req.ApprovalThresholdQty < 0 {
		return nil, apperr.Validation("INVALID_THRESHOLD_QTY", "approval_threshold_qty must be >= 0")
	}

	var after *CompanySettings
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		before, err := s.repo.GetSettings(ctx, tx, actor.CompanyID)
		if err != nil {
			return err
		}
		after, err = s.repo.UpdateSettings(ctx, tx, actor.CompanyID, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "company_settings.update", EntityType: "company_settings",
			EntityID: fmt.Sprintf("%d", actor.CompanyID), CompanyID: &actor.CompanyID,
			Actor: actor, Before: audit.JSONOf(before), After: audit.JSONOf(after),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return after, err
}

func (s *Service) List(ctx context.Context, actor auth.Actor, f ListFilter) ([]*ApprovalRequest, int64, error) {
	allowed := allowedApprovalTypes(actor.Mask)
	f.ActorUserID = actor.UserID
	if len(allowed) == 0 {
		f.OwnOnly = true
	} else {
		f.AllowedTypes = allowed
	}
	return s.repo.List(ctx, s.db.DBTX(), actor.CompanyID, f)
}

func (s *Service) GetByID(ctx context.Context, actor auth.Actor, id uuid.UUID) (*ApprovalRequest, error) {
	ar, err := s.repo.GetByID(ctx, s.db.DBTX(), actor.CompanyID, id)
	if err != nil {
		return nil, err
	}
	if ar.RequestedBy != actor.UserID && !canReviewType(actor.Mask, ar.RequestType) {
		return nil, ErrApprovalPermDenied
	}
	return ar, nil
}

func (s *Service) Approve(ctx context.Context, id uuid.UUID, req ReviewRequest, actor auth.Actor, ip, ua string) (*ApprovalRequest, error) {
	var out *ApprovalRequest
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		ar, err := s.repo.GetByIDForUpdate(ctx, tx, actor.CompanyID, id)
		if err != nil {
			return err
		}
		if ar.Status != StatusPending {
			return ErrApprovalNotPending
		}
		if !canReviewType(actor.Mask, ar.RequestType) {
			return ErrApprovalPermDenied
		}

		if ar.RequestType == ReqStockTake {
			if s.stockTakeApprover == nil {
				return apperr.Internal(fmt.Errorf("stockTakeApprover not wired"))
			}
			if err := s.stockTakeApprover.ApproveSessionInTx(ctx, tx, actor.CompanyID, 0, ar.ReferenceID, actor, ip, ua); err != nil {
				return err
			}
			out, err = s.repo.GetByID(ctx, tx, actor.CompanyID, id)
			return err
		}

		out, err = s.repo.MarkStatusInTx(ctx, tx, actor.CompanyID, id, StatusApproved, actor.UserID, nil, trimPtr(req.Notes))
		if err != nil {
			return err
		}

		if s.notifSvc != nil {
			_ = s.notifSvc.NotifyUserInTx(
				ctx, tx, actor.CompanyID, ar.RequestedBy,
				notifications.TypeApprovalResult,
				fmt.Sprintf("Approved: %s", ar.RequestType),
				"Your request has been approved.",
				map[string]any{"approval_id": ar.ID, "request_type": ar.RequestType, "status": StatusApproved},
			)
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "approval.approve", EntityType: "approval_request", EntityID: id.String(),
			CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(ar), After: audit.JSONOf(out),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *Service) Reject(ctx context.Context, id uuid.UUID, req ReviewRequest, actor auth.Actor, ip, ua string) (*ApprovalRequest, error) {
	reason := strings.TrimSpace(req.RejectionReason)
	if reason == "" {
		return nil, apperr.Validation("MISSING_REJECTION_REASON", "rejection_reason is required")
	}

	var out *ApprovalRequest
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		ar, err := s.repo.GetByIDForUpdate(ctx, tx, actor.CompanyID, id)
		if err != nil {
			return err
		}
		if ar.Status != StatusPending {
			return ErrApprovalNotPending
		}
		if !canReviewType(actor.Mask, ar.RequestType) {
			return ErrApprovalPermDenied
		}

		if ar.RequestType == ReqStockTake {
			if s.stockTakeApprover == nil {
				return apperr.Internal(fmt.Errorf("stockTakeApprover not wired"))
			}
			if err := s.stockTakeApprover.RejectSessionInTx(ctx, tx, actor.CompanyID, 0, ar.ReferenceID, reason, actor, ip, ua); err != nil {
				return err
			}
			out, err = s.repo.GetByID(ctx, tx, actor.CompanyID, id)
			return err
		}

		// Reverse the referenced stock_transaction so stock_balance and consumption are restored.
		if ar.ReferenceType == RefStockTransaction && s.ledgerSvc != nil {
			if _, err := s.ledgerSvc.ReverseInTx(ctx, tx, 0, ar.ReferenceID, "approval rejected: "+reason, actor, ip, ua); err != nil {
				return err
			}
		}

		out, err = s.repo.MarkStatusInTx(ctx, tx, actor.CompanyID, id, StatusRejected, actor.UserID, &reason, trimPtr(req.Notes))
		if err != nil {
			return err
		}

		if s.notifSvc != nil {
			_ = s.notifSvc.NotifyUserInTx(
				ctx, tx, actor.CompanyID, ar.RequestedBy,
				notifications.TypeApprovalResult,
				fmt.Sprintf("Rejected: %s", ar.RequestType),
				fmt.Sprintf("Your request was rejected: %s", reason),
				map[string]any{"approval_id": ar.ID, "request_type": ar.RequestType, "status": StatusRejected, "reason": reason},
			)
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "approval.reject", EntityType: "approval_request", EntityID: id.String(),
			CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(ar), After: audit.JSONOf(out),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *Service) Cancel(ctx context.Context, id uuid.UUID, actor auth.Actor, ip, ua string) (*ApprovalRequest, error) {
	var out *ApprovalRequest
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		ar, err := s.repo.GetByIDForUpdate(ctx, tx, actor.CompanyID, id)
		if err != nil {
			return err
		}
		if ar.RequestedBy != actor.UserID {
			return ErrApprovalCancelOwner
		}
		if ar.Status != StatusPending {
			return ErrApprovalNotPending
		}

		if ar.RequestType == ReqStockTake {
			if s.stockTakeApprover == nil {
				return apperr.Internal(fmt.Errorf("stockTakeApprover not wired"))
			}
			if err := s.stockTakeApprover.RejectSessionInTx(ctx, tx, actor.CompanyID, 0, ar.ReferenceID, "cancelled by requester", actor, ip, ua); err != nil {
				return err
			}
		} else if ar.ReferenceType == RefStockTransaction && s.ledgerSvc != nil {
			if _, err := s.ledgerSvc.ReverseInTx(ctx, tx, 0, ar.ReferenceID, "approval cancelled by requester", actor, ip, ua); err != nil {
				return err
			}
		}

		reason := "cancelled by requester"
		out, err = s.repo.MarkStatusInTx(ctx, tx, actor.CompanyID, id, StatusCancelled, actor.UserID, &reason, nil)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "approval.cancel", EntityType: "approval_request", EntityID: id.String(),
			CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(ar), After: audit.JSONOf(out),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func allowedApprovalTypes(mask auth.Mask) []string {
	var out []string
	if mask.Has(auth.PermStoreIssueApprove) {
		out = append(out, ReqLargeIssue)
	}
	if mask.Has(auth.PermStoreAdjustmentApprove) {
		out = append(out, ReqAdjustment)
	}
	if mask.Has(auth.PermStoreCountApprove) {
		out = append(out, ReqStockTake)
	}
	return out
}

func canReviewType(mask auth.Mask, reqType string) bool {
	switch reqType {
	case ReqLargeIssue:
		return mask.Has(auth.PermStoreIssueApprove)
	case ReqAdjustment:
		return mask.Has(auth.PermStoreAdjustmentApprove)
	case ReqStockTake:
		return mask.Has(auth.PermStoreCountApprove)
	}
	return false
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