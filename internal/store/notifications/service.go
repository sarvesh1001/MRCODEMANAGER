package notifications

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
)

type Service struct {
	db   *db.Client
	repo *Repository
	log  *slog.Logger
}

func NewService(dbClient *db.Client, repo *Repository, log *slog.Logger) *Service {
	return &Service{db: dbClient, repo: repo, log: log}
}

// Compile-time check that *Service satisfies ledger.StockEventHook.
var _ ledger.StockEventHook = (*Service)(nil)

func (s *Service) OnItemIssued(ctx context.Context, tx pgx.Tx, txn *ledger.StockTransaction, recipientUserID *uuid.UUID) error {
	if recipientUserID == nil || *recipientUserID == uuid.Nil {
		return nil
	}
	active, err := s.repo.IsUserActiveInCompany(ctx, tx, txn.CompanyID, *recipientUserID)
	if err != nil {
		return err
	}
	if !active {
		return nil
	}

	title := fmt.Sprintf("Item issued: %s", txn.ItemName)
	body := fmt.Sprintf("%.4g %s issued from %s", txn.Quantity, txn.UOM, txn.GodownName)
	if txn.BatchNo != nil && *txn.BatchNo != "" {
		body += fmt.Sprintf(" (Batch %s)", *txn.BatchNo)
	}

	payload, _ := json.Marshal(map[string]any{
		"txn_id":           txn.ID,
		"item_id":          txn.ItemID,
		"item_name":        txn.ItemName,
		"godown_id":        txn.GodownID,
		"godown_name":      txn.GodownName,
		"quantity":         txn.Quantity,
		"uom":              txn.UOM,
		"batch_no":         txn.BatchNo,
		"reference_no":     txn.ReferenceNo,
		"issued_to_type":   txn.IssuedToType,
		"issued_to_id":     txn.IssuedToID,
		"issued_to_name":   txn.IssuedToName,
		"issued_by":        txn.UserID,
		"server_timestamp": txn.ServerTimestamp,
	})

	_, err = s.repo.CreateNotificationWithDeliveries(
		ctx, tx, txn.CompanyID, recipientUserID,
		TypeItemIssued, title, body, payload,
	)
	return err
}

func (s *Service) OnLowStock(
	ctx context.Context,
	tx pgx.Tx,
	companyID, godownID int64,
	godownName string,
	item *ledger.ItemMeta,
	qtyOnHand float64,
) error {
	enabled, err := s.repo.IsReorderAlertsEnabledForPlan(ctx, tx, companyID)
	if err != nil {
		return err
	}
	if !enabled {
		return nil
	}

	threshold, acquired, err := s.repo.TryAcquireReorderAlertCooldown(
		ctx, tx, companyID, godownID, item.ID, item.ReorderPoint,
	)
	if err != nil {
		return err
	}
	if !acquired {
		return nil
	}

	recipients, err := s.repo.FindRecipientUsersByPermission(
		ctx, tx, companyID, &godownID,
		[]string{"store.reorder.view", "store.reorder.manage"},
	)
	if err != nil {
		return err
	}
	if len(recipients) == 0 {
		return nil
	}

	notifType := TypeReorder
	title := fmt.Sprintf("Low stock: %s (%s)", item.Name, godownName)
	if qtyOnHand <= 0 {
		notifType = TypeStockOutRisk
		title = fmt.Sprintf("Out of stock: %s (%s)", item.Name, godownName)
	}
	body := fmt.Sprintf(
		"%s in %s is at %.4g %s (reorder point: %.4g %s)",
		item.Name, godownName, qtyOnHand, item.BaseUOM, threshold, item.BaseUOM,
	)

	payload, _ := json.Marshal(map[string]any{
		"item_id":       item.ID,
		"item_name":     item.Name,
		"godown_id":     godownID,
		"godown_name":   godownName,
		"qty_on_hand":   qtyOnHand,
		"reorder_point": threshold,
		"uom":           item.BaseUOM,
	})

	for _, uid := range recipients {
		u := uid
		if _, err := s.repo.CreateNotificationWithDeliveries(
			ctx, tx, companyID, &u, notifType, title, body, payload,
		); err != nil {
			return err
		}
	}
	return nil
}

// NotifyUserInTx is a reusable helper for approvals and stock-take alerts.
func (s *Service) NotifyUserInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	recipientUserID uuid.UUID,
	notifType, title, body string,
	payloadObj any,
) error {
	active, err := s.repo.IsUserActiveInCompany(ctx, tx, companyID, recipientUserID)
	if err != nil || !active {
		return err
	}
	var payload []byte
	if payloadObj != nil {
		payload, _ = json.Marshal(payloadObj)
	}
	_, err = s.repo.CreateNotificationWithDeliveries(
		ctx, tx, companyID, &recipientUserID, notifType, title, body, payload,
	)
	return err
}

// NotifyUsersWithPermissionInTx notifies all active employees with any of permNames (optionally scoped to godownID).
func (s *Service) NotifyUsersWithPermissionInTx(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	godownID *int64,
	permNames []string,
	notifType, title, body string,
	payloadObj any,
) error {
	recipients, err := s.repo.FindRecipientUsersByPermission(ctx, tx, companyID, godownID, permNames)
	if err != nil || len(recipients) == 0 {
		return err
	}
	var payload []byte
	if payloadObj != nil {
		payload, _ = json.Marshal(payloadObj)
	}
	for _, uid := range recipients {
		u := uid
		if _, err := s.repo.CreateNotificationWithDeliveries(
			ctx, tx, companyID, &u, notifType, title, body, payload,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) List(ctx context.Context, actor auth.Actor, f ListFilter) (*ListResponse, error) {
	items, unread, total, err := s.repo.ListNotifications(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID, f)
	if err != nil {
		return nil, err
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	return &ListResponse{
		Items:       items,
		UnreadCount: unread,
		Total:       total,
		Limit:       f.Limit,
		Offset:      f.Offset,
		HasNext:     int64(f.Offset+f.Limit) < total,
		HasPrevious: f.Offset > 0,
	}, nil
}

func (s *Service) UnreadCount(ctx context.Context, actor auth.Actor) (int64, error) {
	return s.repo.CountUnread(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID)
}

func (s *Service) MarkRead(ctx context.Context, actor auth.Actor, id uuid.UUID) (*Notification, error) {
	return s.repo.MarkRead(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID, id)
}

func (s *Service) MarkAllRead(ctx context.Context, actor auth.Actor) (int64, error) {
	return s.repo.MarkAllRead(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID)
}

func (s *Service) RegisterPushToken(ctx context.Context, actor auth.Actor, req RegisterPushTokenRequest) error {
	token := strings.TrimSpace(req.PushToken)
	if token == "" {
		return apperr.Validation("MISSING_PUSH_TOKEN", "push_token is required")
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID == "" {
		deviceID = strings.TrimSpace(actor.DeviceID)
	}
	if deviceID == "" {
		return apperr.Validation("MISSING_DEVICE_ID", "X-Device-ID header or device_id is required")
	}
	return s.repo.RegisterPushToken(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID, deviceID, token)
}
