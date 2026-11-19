package notifications

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const reorderAlertCooldown = 24 * time.Hour

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) IsUserActiveInCompany(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID) (bool, error) {
	var ok bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM company_employees ce
			JOIN company_users u ON u.user_id = ce.user_id
			WHERE ce.company_id = $1
			  AND ce.user_id = $2
			  AND ce.is_active = true
			  AND u.is_active = true
		)
	`, companyID, userID).Scan(&ok)
	return ok, err
}

func (r *Repository) IsReorderAlertsEnabledForPlan(ctx context.Context, q db.DBTX, companyID int64) (bool, error) {
	var enabled bool
	err := q.QueryRow(ctx, `
		SELECT COALESCE((p.features->>'reorder_alerts')::boolean, true)
		FROM companies c
		JOIN plans p ON p.code = c.plan
		WHERE c.id = $1
	`, companyID).Scan(&enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return enabled, err
}

// TryAcquireReorderAlertCooldown atomically stamps reorder_rules.last_alerted_at = now()
// if alert_enabled is true and no alert has been sent in the last 24 hours.
// If no reorder_rules row exists yet, it creates one seeded from fallbackReorderPoint.
func (r *Repository) TryAcquireReorderAlertCooldown(
	ctx context.Context,
	tx pgx.Tx,
	companyID, godownID int64,
	itemID uuid.UUID,
	fallbackReorderPoint float64,
) (effectiveThreshold float64, acquired bool, err error) {
	cutoff := time.Now().UTC().Add(-reorderAlertCooldown)
	err = tx.QueryRow(ctx, `
		INSERT INTO reorder_rules (
			company_id, item_id, godown_id, reorder_point, alert_enabled, last_alerted_at
		) VALUES ($1, $2, $3, $4, true, now())
		ON CONFLICT (company_id, item_id, godown_id) DO UPDATE SET
			last_alerted_at = now(),
			updated_at      = now()
		WHERE reorder_rules.alert_enabled = true
		  AND (reorder_rules.last_alerted_at IS NULL OR reorder_rules.last_alerted_at < $5)
		RETURNING reorder_point
	`, companyID, itemID, godownID, fallbackReorderPoint, cutoff).Scan(&effectiveThreshold)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("acquire reorder alert cooldown: %w", err)
	}
	return effectiveThreshold, true, nil
}

func (r *Repository) FindRecipientUsersByPermission(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	godownID *int64,
	permNames []string,
) ([]uuid.UUID, error) {
	if len(permNames) == 0 {
		return nil, nil
	}
	where := []string{
		"ce.company_id = $1",
		"ce.is_active = true",
		"u.is_active = true",
		"p.permission_name = ANY($2::text[])",
	}
	args := []any{companyID, permNames}
	if godownID != nil && *godownID > 0 {
		where = append(where, `(
			ce.location_access_scope = 'all'
			OR (ce.location_access_scope = 'primary' AND ce.primary_location_id = $3)
			OR (ce.location_access_scope = 'selected' AND EXISTS (
				SELECT 1 FROM employee_location_access ela
				WHERE ela.company_id = ce.company_id
				  AND ela.user_id = ce.user_id
				  AND ela.location_id = $3
			))
		)`)
		args = append(args, *godownID)
	}

	rows, err := q.Query(ctx, `
		SELECT DISTINCT ce.user_id
		FROM company_employees ce
		JOIN company_users u ON u.user_id = ce.user_id
		JOIN company_role_permissions crp ON crp.role_id = ce.role_id
		JOIN permissions p ON p.permission_id = crp.permission_id
		WHERE `+strings.Join(where, " AND "), args...)
	if err != nil {
		return nil, fmt.Errorf("find recipients by permission: %w", err)
	}
	defer rows.Close()

	var out []uuid.UUID
	for rows.Next() {
		var uid uuid.UUID
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

func (r *Repository) CreateNotificationWithDeliveries(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	recipientUserID *uuid.UUID,
	notifType, title, body string,
	payload []byte,
) (*Notification, error) {
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	if len(title) > 255 {
		title = title[:255]
	}

	var n Notification
	err := tx.QueryRow(ctx, `
		INSERT INTO notifications (company_id, recipient_user_id, type, title, body, payload)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)
		RETURNING id, company_id, recipient_user_id, type, title, body, payload, is_read, read_at, created_at
	`, companyID, recipientUserID, notifType, title, body, payload).Scan(
		&n.ID, &n.CompanyID, &n.RecipientUserID, &n.Type, &n.Title, &n.Body,
		&n.Payload, &n.IsRead, &n.ReadAt, &n.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert notification: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO notification_deliveries (notification_id, channel, status, sent_at)
		VALUES ($1, $2, $3, now())
	`, n.ID, ChannelInApp, DeliverySent); err != nil {
		return nil, fmt.Errorf("insert in_app delivery: %w", err)
	}

	if recipientUserID != nil {
		var hasPushToken bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM company_devices
				WHERE company_id = $1
				  AND user_id = $2
				  AND revoked_at IS NULL
				  AND push_token IS NOT NULL
				  AND push_token <> ''
			)
		`, companyID, *recipientUserID).Scan(&hasPushToken); err != nil {
			return nil, fmt.Errorf("check push token: %w", err)
		}
		if hasPushToken {
			if _, err := tx.Exec(ctx, `
				INSERT INTO notification_deliveries (notification_id, channel, status)
				VALUES ($1, $2, $3)
			`, n.ID, ChannelPush, DeliveryPending); err != nil {
				return nil, fmt.Errorf("insert push delivery: %w", err)
			}
		}
	}

	return &n, nil
}

func (r *Repository) ListNotifications(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID, f ListFilter) ([]*Notification, int64, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	unreadCount, err := r.CountUnread(ctx, q, companyID, userID)
	if err != nil {
		return nil, 0, 0, err
	}

	where := []string{"company_id = $1", "recipient_user_id = $2"}
	args := []any{companyID, userID}
	idx := 3
	if f.UnreadOnly {
		where = append(where, "is_read = false")
	}
	if f.Type != "" {
		where = append(where, fmt.Sprintf("type = $%d", idx))
		args = append(args, f.Type)
		idx++
	}
	whereSQL := strings.Join(where, " AND ")

	var total int64
	if err := q.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, 0, fmt.Errorf("count notifications: %w", err)
	}
	if total == 0 {
		return []*Notification{}, unreadCount, 0, nil
	}

	listSQL := fmt.Sprintf(`
		SELECT id, company_id, recipient_user_id, type, title, body, payload, is_read, read_at, created_at
		FROM notifications
		WHERE %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, idx, idx+1)
	args = append(args, f.Limit, f.Offset)

	rows, err := q.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("list notifications: %w", err)
	}
	defer rows.Close()

	out := make([]*Notification, 0, f.Limit)
	for rows.Next() {
		var n Notification
		if err := rows.Scan(
			&n.ID, &n.CompanyID, &n.RecipientUserID, &n.Type, &n.Title, &n.Body,
			&n.Payload, &n.IsRead, &n.ReadAt, &n.CreatedAt,
		); err != nil {
			return nil, 0, 0, fmt.Errorf("scan notification: %w", err)
		}
		out = append(out, &n)
	}
	return out, unreadCount, total, rows.Err()
}

func (r *Repository) CountUnread(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `
		SELECT count(*)
		FROM notifications
		WHERE company_id = $1 AND recipient_user_id = $2 AND is_read = false
	`, companyID, userID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count unread notifications: %w", err)
	}
	return n, nil
}

func (r *Repository) MarkRead(ctx context.Context, q db.DBTX, companyID int64, userID, notificationID uuid.UUID) (*Notification, error) {
	var n Notification
	err := q.QueryRow(ctx, `
		UPDATE notifications
		SET is_read = true,
		    read_at = COALESCE(read_at, now())
		WHERE company_id = $1 AND recipient_user_id = $2 AND id = $3
		RETURNING id, company_id, recipient_user_id, type, title, body, payload, is_read, read_at, created_at
	`, companyID, userID, notificationID).Scan(
		&n.ID, &n.CompanyID, &n.RecipientUserID, &n.Type, &n.Title, &n.Body,
		&n.Payload, &n.IsRead, &n.ReadAt, &n.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotificationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("mark notification read: %w", err)
	}
	return &n, nil
}

func (r *Repository) MarkAllRead(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID) (int64, error) {
	tag, err := q.Exec(ctx, `
		UPDATE notifications
		SET is_read = true,
		    read_at = now()
		WHERE company_id = $1 AND recipient_user_id = $2 AND is_read = false
	`, companyID, userID)
	if err != nil {
		return 0, fmt.Errorf("mark all notifications read: %w", err)
	}
	return tag.RowsAffected(), nil
}

func (r *Repository) RegisterPushToken(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID, deviceID, pushToken string) error {
	tag, err := q.Exec(ctx, `
		UPDATE company_devices
		SET push_token            = $4,
		    push_token_updated_at = now(),
		    last_seen_at          = now()
		WHERE id = $1
		  AND company_id = $2
		  AND user_id = $3
		  AND revoked_at IS NULL
	`, deviceID, companyID, userID, pushToken)
	if err != nil {
		return fmt.Errorf("register push token: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrDeviceNotFound
	}
	return nil
}
