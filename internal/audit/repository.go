package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

// Repository is the data access layer for audit_log. Insert is the write
// path (called by Service.Log inside the business transaction). GetByID
// and List are the read path (called by the handler).
type Repository interface {
	Insert(ctx context.Context, q db.DBTX, log *Log) error
	GetByID(ctx context.Context, q db.DBTX, id int64) (*Log, error)
	List(ctx context.Context, q db.DBTX, f ListFilter) ([]*Log, int64, error)
}

// ListFilter describes the query parameters accepted by the list endpoint.
// All fields are optional — empty means "don't filter on this".
type ListFilter struct {
	CompanyID       *int64
	PlatformAdminID *uuid.UUID
	CompanyUserID   *uuid.UUID
	Action          string
	EntityType      string
	EntityID        string
	FromTime        *time.Time
	ToTime          *time.Time
	Limit           int // default 50, max 200
	Offset          int
}

// ============================================================
// Postgres implementation
// ============================================================

type postgresRepository struct{}

func NewPostgresRepository() Repository { return &postgresRepository{} }

// Insert writes one audit row. Caller passes the business transaction's tx.
// The audit row commits or rolls back with the business row.
func (r *postgresRepository) Insert(ctx context.Context, q db.DBTX, log *Log) error {
	if q == nil {
		return fmt.Errorf("audit: transaction required")
	}
	if log.Action == "" || log.EntityType == "" {
		return fmt.Errorf("audit: action and entity_type are required")
	}

	var beforeBytes, afterBytes []byte
	if log.BeforeJSON != nil {
		beforeBytes = *log.BeforeJSON
	}
	if log.AfterJSON != nil {
		afterBytes = *log.AfterJSON
	}

	var ipStr *string
	if log.IPAddress != nil {
		ipStr = log.IPAddress
	}

	_, err := q.Exec(ctx, `
		INSERT INTO audit_log (
			company_id, platform_admin_id, company_user_id, device_id,
			action, entity_type, entity_id,
			before_json, after_json,
			ip_address, user_agent
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
	`,
		log.CompanyID,
		log.PlatformAdminID,
		log.CompanyUserID,
		log.DeviceID,
		log.Action,
		log.EntityType,
		log.EntityID,
		beforeBytes,
		afterBytes,
		ipStr,
		log.UserAgent,
	)
	if err != nil {
		return fmt.Errorf("audit insert: %w", err)
	}
	return nil
}

func (r *postgresRepository) GetByID(ctx context.Context, q db.DBTX, id int64) (*Log, error) {
	row := q.QueryRow(ctx, `
		SELECT id, company_id, platform_admin_id, company_user_id, device_id,
		       action, entity_type, entity_id,
		       before_json, after_json,
		       ip_address::text, user_agent, created_at
		FROM audit_log
		WHERE id = $1
	`, id)
	return scanLog(row)
}

func (r *postgresRepository) List(ctx context.Context, q db.DBTX, f ListFilter) ([]*Log, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}

	where := []string{"1=1"}
	args := []any{}
	idx := 1

	if f.CompanyID != nil {
		where = append(where, fmt.Sprintf("company_id = $%d", idx))
		args = append(args, *f.CompanyID)
		idx++
	}
	if f.PlatformAdminID != nil {
		where = append(where, fmt.Sprintf("platform_admin_id = $%d", idx))
		args = append(args, *f.PlatformAdminID)
		idx++
	}
	if f.CompanyUserID != nil {
		where = append(where, fmt.Sprintf("company_user_id = $%d", idx))
		args = append(args, *f.CompanyUserID)
		idx++
	}
	if f.Action != "" {
		where = append(where, fmt.Sprintf("action = $%d", idx))
		args = append(args, f.Action)
		idx++
	}
	if f.EntityType != "" {
		where = append(where, fmt.Sprintf("entity_type = $%d", idx))
		args = append(args, f.EntityType)
		idx++
	}
	if f.EntityID != "" {
		where = append(where, fmt.Sprintf("entity_id = $%d", idx))
		args = append(args, f.EntityID)
		idx++
	}
	if f.FromTime != nil {
		where = append(where, fmt.Sprintf("created_at >= $%d", idx))
		args = append(args, *f.FromTime)
		idx++
	}
	if f.ToTime != nil {
		where = append(where, fmt.Sprintf("created_at <= $%d", idx))
		args = append(args, *f.ToTime)
		idx++
	}
	whereSQL := strings.Join(where, " AND ")

	var total int64
	if err := q.QueryRow(ctx,
		"SELECT COUNT(*) FROM audit_log WHERE "+whereSQL, args...,
	).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("audit count: %w", err)
	}
	if total == 0 {
		return []*Log{}, 0, nil
	}

	listSQL := fmt.Sprintf(`
		SELECT id, company_id, platform_admin_id, company_user_id, device_id,
		       action, entity_type, entity_id,
		       before_json, after_json,
		       ip_address::text, user_agent, created_at
		FROM audit_log
		WHERE %s
		ORDER BY created_at DESC, id DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, idx, idx+1)
	args = append(args, f.Limit, f.Offset)

	rows, err := q.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("audit list: %w", err)
	}
	defer rows.Close()

	out := make([]*Log, 0, f.Limit)
	for rows.Next() {
		l, err := scanLog(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("audit iterate: %w", err)
	}
	return out, total, nil
}

// scanLog works for both pgx.Row (QueryRow) and pgx.Rows (Query).
func scanLog(row interface{ Scan(...any) error }) (*Log, error) {
	var (
		l         Log
		beforeRaw []byte
		afterRaw  []byte
		companyID *int64
		adminID   *uuid.UUID
		userID    *uuid.UUID
		deviceID  *string
		entityID  *string
		ipAddr    *string
		userAgent *string
	)
	err := row.Scan(
		&l.ID, &companyID, &adminID, &userID, &deviceID,
		&l.Action, &l.EntityType, &entityID,
		&beforeRaw, &afterRaw,
		&ipAddr, &userAgent, &l.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrLogNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("audit scan: %w", err)
	}
	l.CompanyID = companyID
	l.PlatformAdminID = adminID
	l.CompanyUserID = userID
	l.DeviceID = deviceID
	l.EntityID = entityID
	l.IPAddress = ipAddr
	l.UserAgent = userAgent
	if len(beforeRaw) > 0 {
		rm := json.RawMessage(beforeRaw)
		l.BeforeJSON = &rm
	}
	if len(afterRaw) > 0 {
		rm := json.RawMessage(afterRaw)
		l.AfterJSON = &rm
	}
	return &l, nil
}
