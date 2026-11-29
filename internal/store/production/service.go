package production

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type Service struct {
	db    *db.Client
	repo  *Repository
	audit *audit.Service
	log   *slog.Logger
}

func NewService(dbClient *db.Client, repo *Repository, auditSvc *audit.Service, log *slog.Logger) *Service {
	return &Service{db: dbClient, repo: repo, audit: auditSvc, log: log}
}

func (s *Service) Create(ctx context.Context, req CreateOutputRequest, actor auth.Actor, ip, ua string) (*OutputEntry, error) {
	if req.LineID == uuid.Nil {
		return nil, apperr.Validation("MISSING_LINE_ID", "line_id is required")
	}
	if req.QuantityProduced < 0 || req.QuantityRejected < 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "quantity_produced and quantity_rejected must be >= 0")
	}
	if req.QuantityProduced == 0 && req.QuantityRejected == 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "at least one of quantity_produced or quantity_rejected must be > 0")
	}
	if req.Shift != nil && len(strings.TrimSpace(*req.Shift)) > 20 {
		return nil, apperr.Validation("INVALID_SHIFT", "shift must be <= 20 characters")
	}
	if req.StyleCode != nil && len(strings.TrimSpace(*req.StyleCode)) > 50 {
		return nil, apperr.Validation("INVALID_STYLE_CODE", "style_code must be <= 50 characters")
	}
	if req.BatchNo != nil && len(strings.TrimSpace(*req.BatchNo)) > 100 {
		return nil, apperr.Validation("INVALID_BATCH_NO", "batch_no must be <= 100 characters")
	}

	entryUUID := uuid.New()
	if req.ClientUUID != nil && *req.ClientUUID != uuid.Nil {
		entryUUID = *req.ClientUUID
	}
	devTS := time.Now().UTC()
	if req.DeviceTimestamp != nil {
		devTS = req.DeviceTimestamp.UTC()
	}

	var entryDate time.Time
	if strings.TrimSpace(req.EntryDate) != "" {
		d, err := time.Parse("2006-01-02", strings.TrimSpace(req.EntryDate))
		if err != nil {
			return nil, apperr.Validation("INVALID_ENTRY_DATE", "entry_date must be YYYY-MM-DD")
		}
		entryDate = d
	}

	var out *OutputEntry
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if req.ClientUUID != nil {
			if existing, err := s.repo.GetByUUID(ctx, tx, actor.CompanyID, entryUUID); err == nil {
				out = existing
				return nil
			} else if !errors.Is(err, ErrOutputNotFound) {
				return err
			}
		}

		if _, err := s.repo.ValidateActiveCostCenter(ctx, tx, actor.CompanyID, 0, req.LineID); err != nil {
			return err
		}

		if entryDate.IsZero() {
			var err error
			entryDate, err = s.repo.GetCompanyLocalToday(ctx, tx, actor.CompanyID)
			if err != nil {
				return err
			}
		}

		var devPtr *string
		if actor.DeviceID != "" {
			d := actor.DeviceID
			devPtr = &d
		}

		var err error
		out, err = s.repo.Create(ctx, tx, OutputEntry{
			ID:               entryUUID,
			CompanyID:        actor.CompanyID,
			LineID:           req.LineID,
			Shift:            trimPtr(req.Shift),
			StyleCode:        trimUpperPtr(req.StyleCode),
			BatchNo:          trimUpperPtr(req.BatchNo),
			QuantityProduced: req.QuantityProduced,
			QuantityRejected: req.QuantityRejected,
			Notes:            trimPtr(req.Notes),
			EnteredBy:        actor.UserID,
			DeviceID:         devPtr,
			DeviceTimestamp:  devTS,
			UUID:             entryUUID,
		}, entryDate)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "production_output.create", EntityType: "output_entry", EntityID: out.ID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, After: audit.JSONOf(out),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *Service) Update(ctx context.Context, id uuid.UUID, req UpdateOutputRequest, actor auth.Actor, ip, ua string) (*OutputEntry, error) {
	if req.QuantityProduced == nil && req.QuantityRejected == nil && req.Notes == nil {
		return nil, apperr.Validation("NO_FIELDS_TO_UPDATE", "at least one field must be provided")
	}
	if req.QuantityProduced != nil && *req.QuantityProduced < 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "quantity_produced must be >= 0")
	}
	if req.QuantityRejected != nil && *req.QuantityRejected < 0 {
		return nil, apperr.Validation("INVALID_QUANTITY", "quantity_rejected must be >= 0")
	}
	req.Notes = trimPtr(req.Notes)

	var after *OutputEntry
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		before, err := s.repo.GetByID(ctx, tx, actor.CompanyID, id)
		if err != nil {
			return err
		}
		after, err = s.repo.Update(ctx, tx, actor.CompanyID, id, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "production_output.update", EntityType: "output_entry", EntityID: id.String(),
			CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(before), After: audit.JSONOf(after),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return after, err
}

func (s *Service) GetByID(ctx context.Context, companyID int64, id uuid.UUID) (*OutputEntry, error) {
	return s.repo.GetByID(ctx, s.db.DBTX(), companyID, id)
}

func (s *Service) List(ctx context.Context, companyID int64, f ListFilter) ([]*OutputEntry, int64, int64, int64, error) {
	return s.repo.List(ctx, s.db.DBTX(), companyID, f)
}

func (s *Service) ListRecentBatches(ctx context.Context, companyID int64, search string, limit int) ([]BatchChoice, error) {
	return s.repo.ListRecentBatches(ctx, s.db.DBTX(), companyID, search, limit)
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