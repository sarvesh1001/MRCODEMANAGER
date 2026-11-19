package stocktake

import (
	"context"
	"errors"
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
	"github.com/bhavikachhabra/mr-store-manager/internal/store/approvals"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/notifications"
)

type Service struct {
	db            *db.Client
	repo          *Repository
	ledgerRepo    *ledger.Repository
	ledgerSvc     *ledger.Service
	approvalsRepo *approvals.Repository
	notifSvc      *notifications.Service
	audit         *audit.Service
	log           *slog.Logger
}

func NewService(
	dbClient *db.Client,
	repo *Repository,
	ledgerRepo *ledger.Repository,
	ledgerSvc *ledger.Service,
	approvalsRepo *approvals.Repository,
	notifSvc *notifications.Service,
	auditSvc *audit.Service,
	log *slog.Logger,
) *Service {
	return &Service{
		db:            dbClient,
		repo:          repo,
		ledgerRepo:    ledgerRepo,
		ledgerSvc:     ledgerSvc,
		approvalsRepo: approvalsRepo,
		notifSvc:      notifSvc,
		audit:         auditSvc,
		log:           log,
	}
}

// Compile-time check that *Service satisfies approvals.StockTakeApprover.
var _ approvals.StockTakeApprover = (*Service)(nil)

func (s *Service) StartSession(ctx context.Context, godownID int64, req StartSessionRequest, actor auth.Actor) (*StockTakeSession, error) {
	sessionUUID := uuid.New()
	if req.ClientUUID != nil && *req.ClientUUID != uuid.Nil {
		sessionUUID = *req.ClientUUID
	}
	devTS := time.Now().UTC()
	if req.DeviceTimestamp != nil {
		devTS = req.DeviceTimestamp.UTC()
	}

	var out *StockTakeSession
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		enabled, err := s.repo.IsStockTakeEnabledForPlan(ctx, tx, actor.CompanyID)
		if err != nil {
			return err
		}
		if !enabled {
			return ErrFeatureNotInPlan
		}

		if req.ClientUUID != nil {
			if existing, err := s.repo.GetSessionByUUID(ctx, tx, actor.CompanyID, sessionUUID); err == nil {
				out = existing
				return nil
			} else if !errors.Is(err, ErrSessionNotFound) {
				return err
			}
		}

		if _, err := s.ledgerRepo.ValidateActiveGodown(ctx, tx, actor.CompanyID, godownID); err != nil {
			return err
		}

		var devPtr *string
		if actor.DeviceID != "" {
			d := actor.DeviceID
			devPtr = &d
		}

		created, err := s.repo.CreateSession(ctx, tx, StockTakeSession{
			ID:              sessionUUID,
			CompanyID:       actor.CompanyID,
			GodownID:        godownID,
			StartedBy:       actor.UserID,
			StartedAt:       time.Now().UTC(),
			Status:          StatusOpen,
			Notes:           trimPtr(req.Notes),
			DeviceID:        devPtr,
			DeviceTimestamp: devTS,
			UUID:            sessionUUID,
		})
		if err != nil {
			return err
		}

		if req.PreloadItems {
			if err := s.repo.PreloadGodownItems(ctx, tx, actor.CompanyID, godownID, created.ID); err != nil {
				return err
			}
		}

		out, err = s.repo.GetSessionByID(ctx, tx, actor.CompanyID, created.ID, true)
		return err
	})
	return out, err
}

func (s *Service) UpsertLines(ctx context.Context, godownID, sessionID_ignored int64, sessionID uuid.UUID, req UpsertLinesRequest, actor auth.Actor) (*StockTakeSession, error) {
	_ = sessionID_ignored
	return s.upsertLines(ctx, godownID, sessionID, req, actor)
}

func (s *Service) UpsertSessionLines(ctx context.Context, godownID int64, sessionID uuid.UUID, req UpsertLinesRequest, actor auth.Actor) (*StockTakeSession, error) {
	return s.upsertLines(ctx, godownID, sessionID, req, actor)
}

func (s *Service) upsertLines(ctx context.Context, godownID int64, sessionID uuid.UUID, req UpsertLinesRequest, actor auth.Actor) (*StockTakeSession, error) {
	if len(req.Lines) == 0 {
		return nil, apperr.Validation("EMPTY_LINES", "at least one line is required")
	}

	var out *StockTakeSession
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		sess, err := s.repo.GetSessionForUpdate(ctx, tx, actor.CompanyID, godownID, sessionID)
		if err != nil {
			return err
		}
		if sess.Status != StatusOpen {
			return ErrSessionNotOpen
		}
		if sess.StartedBy != actor.UserID && !actor.Mask.Has(auth.PermStoreCountApprove) {
			return apperr.Forbidden("STOCK_TAKE_OWNER_ONLY", "only the session starter or an approver can edit lines")
		}

		for _, line := range req.Lines {
			if line.ItemID == uuid.Nil {
				return apperr.Validation("MISSING_ITEM_ID", "item_id is required on each line")
			}
			if line.CountedQty < 0 {
				return apperr.Validation("INVALID_COUNTED_QTY", "counted_qty must be >= 0")
			}
			if _, err := s.ledgerRepo.GetActiveItem(ctx, tx, actor.CompanyID, line.ItemID); err != nil {
				return err
			}

			expectedQty, err := s.repo.GetExpectedQty(ctx, tx, actor.CompanyID, godownID, line.ItemID)
			if err != nil {
				return err
			}
			counted := round4(line.CountedQty)
			variance := round4(counted - expectedQty)

			rc := trimPtr(line.ReasonCode)
			if variance != 0 {
				if rc == nil || !isValidStockTakeReason(*rc) {
					return apperr.Validation("REASON_REQUIRED_FOR_VARIANCE", "valid reason_code is required when counted_qty differs from expected_qty")
				}
			} else if rc != nil && !isValidStockTakeReason(*rc) {
				return apperr.Validation("INVALID_REASON_CODE", "invalid stock take reason_code")
			}

			if err := s.repo.UpsertLine(
				ctx, tx, sess.ID, line.ItemID, expectedQty, counted, variance,
				rc, trimPtr(line.PhotoURL), trimPtr(line.Notes),
			); err != nil {
				return err
			}
		}

		out, err = s.repo.GetSessionByID(ctx, tx, actor.CompanyID, sess.ID, true)
		return err
	})
	return out, err
}

func (s *Service) SubmitSession(ctx context.Context, godownID int64, sessionID uuid.UUID, req SubmitSessionRequest, actor auth.Actor, ip, ua string) (*StockTakeSession, error) {
	var out *StockTakeSession
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		sess, err := s.repo.GetSessionForUpdate(ctx, tx, actor.CompanyID, godownID, sessionID)
		if err != nil {
			return err
		}
		if sess.Status != StatusOpen {
			return ErrSessionNotOpen
		}
		if sess.StartedBy != actor.UserID && !actor.Mask.Has(auth.PermStoreCountApprove) {
			return apperr.Forbidden("STOCK_TAKE_OWNER_ONLY", "only the session starter or an approver can submit")
		}

		lines, err := s.repo.ListLines(ctx, tx, sess.ID)
		if err != nil {
			return err
		}
		if len(lines) == 0 {
			return ErrEmptySession
		}

		if err := s.repo.MarkSubmitted(ctx, tx, sess.ID, trimPtr(req.Notes)); err != nil {
			return err
		}

		varianceCount := 0
		for _, l := range lines {
			if l.VarianceQty != 0 {
				varianceCount++
			}
		}

		if s.approvalsRepo != nil {
			ar, err := s.approvalsRepo.CreateInTx(
				ctx, tx, actor.CompanyID,
				approvals.ReqStockTake, approvals.RefStockTakeSession,
				sess.ID, actor.UserID, trimPtr(req.Notes),
			)
			if err != nil {
				return err
			}

			if s.notifSvc != nil {
				godownName, _ := s.ledgerRepo.ValidateActiveGodown(ctx, tx, actor.CompanyID, godownID)
				notifType := notifications.TypeApprovalRequest
				title := fmt.Sprintf("Stock take submitted: %s", godownName)
				body := fmt.Sprintf("%d items counted (%d with variance) by %s", len(lines), varianceCount, actor.Username)
				if varianceCount > 0 {
					notifType = notifications.TypeVarianceAlert
					title = fmt.Sprintf("Stock variance alert: %s", godownName)
				}
				_ = s.notifSvc.NotifyUsersWithPermissionInTx(
					ctx, tx, actor.CompanyID, &godownID,
					[]string{"store.count.approve"},
					notifType, title, body,
					map[string]any{
						"approval_id":    ar.ID,
						"session_id":     sess.ID,
						"godown_id":      godownID,
						"godown_name":    godownName,
						"total_items":    len(lines),
						"variance_items": varianceCount,
					},
				)
			}
		}

		out, err = s.repo.GetSessionByID(ctx, tx, actor.CompanyID, sess.ID, true)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "stock_take.submit", EntityType: "stock_take_session", EntityID: sess.ID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, After: audit.JSONOf(out),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *Service) ApproveSession(ctx context.Context, godownID int64, sessionID uuid.UUID, actor auth.Actor, ip, ua string) (*StockTakeSession, error) {
	var out *StockTakeSession
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.ApproveSessionInTx(ctx, tx, actor.CompanyID, godownID, sessionID, actor, ip, ua); err != nil {
			return err
		}
		var err error
		out, err = s.repo.GetSessionByID(ctx, tx, actor.CompanyID, sessionID, true)
		return err
	})
	return out, err
}

func (s *Service) ApproveSessionInTx(ctx context.Context, tx pgx.Tx, companyID, godownID int64, sessionID uuid.UUID, actor auth.Actor, ip, ua string) error {
	sess, err := s.repo.GetSessionForUpdate(ctx, tx, companyID, godownID, sessionID)
	if err != nil {
		return err
	}
	if sess.Status != StatusSubmitted {
		return ErrSessionNotSubmitted
	}

	lines, err := s.repo.ListLines(ctx, tx, sess.ID)
	if err != nil {
		return err
	}

	for _, l := range lines {
		if l.VarianceQty == 0 {
			continue
		}
		dir := ledger.DirIn
		qty := l.VarianceQty
		if l.VarianceQty < 0 {
			dir = ledger.DirOut
			qty = -l.VarianceQty
		}
		rc := "correction"
		if l.ReasonCode != nil {
			rc = *l.ReasonCode
		}
		txn, err := s.ledgerSvc.ApplyStockTakeAdjustmentInTx(
			ctx, tx, companyID, sess.GodownID, l.ItemID, dir, qty, rc,
			sess.ID, l.PhotoURL, l.Notes, actor,
		)
		if err != nil {
			return err
		}
		if err := s.repo.SetLineAdjustmentTxn(ctx, tx, l.ID, txn.ID); err != nil {
			return err
		}
	}

	if err := s.repo.MarkApproved(ctx, tx, sess.ID, actor.UserID); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE approval_requests
		SET status = 'approved',
		    reviewed_by = $3,
		    reviewed_at = now(),
		    updated_at = now()
		WHERE company_id = $1 AND reference_type = 'stock_take_session' AND reference_id = $2 AND status = 'pending'
	`, companyID, sess.ID, actor.UserID); err != nil {
		return fmt.Errorf("update stock_take approval_request: %w", err)
	}

	if s.notifSvc != nil {
		_ = s.notifSvc.NotifyUserInTx(
			ctx, tx, companyID, sess.StartedBy,
			notifications.TypeApprovalResult,
			"Stock take approved",
			"Your stock take session has been approved and stock balances updated.",
			map[string]any{"session_id": sess.ID, "godown_id": sess.GodownID, "status": StatusApproved},
		)
	}

	return s.audit.Log(ctx, tx, audit.Entry{
		Action: "stock_take.approve", EntityType: "stock_take_session", EntityID: sess.ID.String(),
		CompanyID: &companyID, Actor: actor, IPAddress: ip, UserAgent: ua,
	})
}

func (s *Service) RejectSession(ctx context.Context, godownID int64, sessionID uuid.UUID, req RejectSessionRequest, actor auth.Actor, ip, ua string) (*StockTakeSession, error) {
	reason := strings.TrimSpace(req.RejectionReason)
	if reason == "" {
		return nil, apperr.Validation("MISSING_REJECTION_REASON", "rejection_reason is required")
	}
	var out *StockTakeSession
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.RejectSessionInTx(ctx, tx, actor.CompanyID, godownID, sessionID, reason, actor, ip, ua); err != nil {
			return err
		}
		var err error
		out, err = s.repo.GetSessionByID(ctx, tx, actor.CompanyID, sessionID, true)
		return err
	})
	return out, err
}

func (s *Service) RejectSessionInTx(ctx context.Context, tx pgx.Tx, companyID, godownID int64, sessionID uuid.UUID, reason string, actor auth.Actor, ip, ua string) error {
	sess, err := s.repo.GetSessionForUpdate(ctx, tx, companyID, godownID, sessionID)
	if err != nil {
		return err
	}
	if sess.Status != StatusSubmitted {
		return ErrSessionNotSubmitted
	}

	if err := s.repo.MarkRejected(ctx, tx, sess.ID, actor.UserID, reason); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE approval_requests
		SET status = CASE WHEN status = 'pending' THEN 'rejected' ELSE status END,
		    reviewed_by = $3,
		    reviewed_at = now(),
		    rejection_reason = $4,
		    updated_at = now()
		WHERE company_id = $1 AND reference_type = 'stock_take_session' AND reference_id = $2 AND status = 'pending'
	`, companyID, sess.ID, actor.UserID, reason); err != nil {
		return fmt.Errorf("reject stock_take approval_request: %w", err)
	}

	if s.notifSvc != nil {
		_ = s.notifSvc.NotifyUserInTx(
			ctx, tx, companyID, sess.StartedBy,
			notifications.TypeApprovalResult,
			"Stock take rejected",
			fmt.Sprintf("Your stock take session was rejected: %s", reason),
			map[string]any{"session_id": sess.ID, "godown_id": sess.GodownID, "status": StatusRejected, "reason": reason},
		)
	}

	return s.audit.Log(ctx, tx, audit.Entry{
		Action: "stock_take.reject", EntityType: "stock_take_session", EntityID: sess.ID.String(),
		CompanyID: &companyID, Actor: actor, After: audit.JSONOf(map[string]any{"rejection_reason": reason}),
		IPAddress: ip, UserAgent: ua,
	})
}

func (s *Service) ListSessions(ctx context.Context, actor auth.Actor, f ListFilter) ([]*StockTakeSession, int64, error) {
	if !actor.Mask.Has(auth.PermStoreCountApprove) {
		f.OwnOnly = true
		f.ActorUserID = actor.UserID
	}
	return s.repo.ListSessions(ctx, s.db.DBTX(), actor.CompanyID, f)
}

func (s *Service) GetSession(ctx context.Context, actor auth.Actor, godownID *int64, id uuid.UUID) (*StockTakeSession, error) {
	sess, err := s.repo.GetSessionByID(ctx, s.db.DBTX(), actor.CompanyID, id, true)
	if err != nil {
		return nil, err
	}
	if godownID != nil && sess.GodownID != *godownID {
		return nil, ErrSessionNotFound
	}
	if !actor.Mask.Has(auth.PermStoreCountApprove) && sess.StartedBy != actor.UserID {
		return nil, ErrSessionNotFound
	}
	return sess, nil
}

func isValidStockTakeReason(rc string) bool {
	switch rc {
	case "damaged", "expired", "over_issue", "unknown",
		"scrap", "correction", "unrecorded_issue", "unrecorded_receipt":
		return true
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
