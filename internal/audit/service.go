package audit

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

// Service is the write path (used by other domains to record audit events)
// and the query path (used by the HTTP handler).
type Service struct {
	db   *db.Client
	repo Repository
}

func NewService(dbClient *db.Client, repo Repository) *Service {
	return &Service{db: dbClient, repo: repo}
}

// ============================================================
// Write path — used by other services inside their transaction
// ============================================================

// Entry is the shape other services fill in when recording audit events.
// Actor is mandatory — every audit row must be attributable.
type Entry struct {
	Action     string
	EntityType string
	EntityID   string
	CompanyID  *int64
	Actor      auth.Actor
	Before     []byte
	After      []byte
	DeviceID   string
	IPAddress  string
	UserAgent  string
}

// Log writes one audit row inside the caller's transaction. Called from
// business services — the audit row commits or rolls back with the
// business row, guaranteeing no successful business op without an audit
// trail.
func (s *Service) Log(ctx context.Context, tx pgx.Tx, e Entry) error {
	if e.Action == "" || e.EntityType == "" {
		return fmt.Errorf("audit: action and entity_type required")
	}

	row := &Log{
		CompanyID:  e.CompanyID,
		Action:     e.Action,
		EntityType: e.EntityType,
	}
	if e.EntityID != "" {
		row.EntityID = &e.EntityID
	}
	if e.DeviceID != "" {
		row.DeviceID = &e.DeviceID
	}
	if e.IPAddress != "" {
		row.IPAddress = &e.IPAddress
	}
	if e.UserAgent != "" {
		row.UserAgent = &e.UserAgent
	}
	if len(e.Before) > 0 {
		rm := json.RawMessage(e.Before)
		row.BeforeJSON = &rm
	}
	if len(e.After) > 0 {
		rm := json.RawMessage(e.After)
		row.AfterJSON = &rm
	}

	switch e.Actor.Kind {
	case auth.ActorKindPlatformAdmin:
		id := e.Actor.AdminID
		row.PlatformAdminID = &id
	case auth.ActorKindCompanyUser:
		id := e.Actor.UserID
		row.CompanyUserID = &id
	default:
		return fmt.Errorf("audit: unknown actor kind %d", e.Actor.Kind)
	}

	return s.repo.Insert(ctx, tx, row)
}

// LogStandalone opens its own tx — for events NOT tied to a business
// transaction (login success, failed auth). Use Log inside business
// transactions instead.
func (s *Service) LogStandalone(ctx context.Context, e Entry) error {
	return s.db.WithTx(ctx, func(tx pgx.Tx) error {
		return s.Log(ctx, tx, e)
	})
}

// ============================================================
// Query path — used by the HTTP handler
// ============================================================

func (s *Service) GetByID(ctx context.Context, id int64) (*Log, error) {
	return s.repo.GetByID(ctx, s.db.DBTX(), id)
}

func (s *Service) List(ctx context.Context, f ListFilter) ([]*Log, int64, error) {
	return s.repo.List(ctx, s.db.DBTX(), f)
}
