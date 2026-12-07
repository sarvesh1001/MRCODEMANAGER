package catalog

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type RefService struct {
	db    *db.Client
	repo  *RefRepository
	audit *audit.Service
}

func NewRefService(dbClient *db.Client, repo *RefRepository, auditSvc *audit.Service) *RefService {
	return &RefService{db: dbClient, repo: repo, audit: auditSvc}
}

func (s *RefService) ListCategories(ctx context.Context, companyID int64, activeOnly bool) ([]*Category, error) {
	return s.repo.ListCategories(ctx, s.db.DBTX(), companyID, activeOnly)
}

func (s *RefService) CreateCategory(ctx context.Context, req CreateCategoryRequest, actor auth.Actor, ip, ua string) (*Category, error) {
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 1 || len(req.Name) > 100 {
		return nil, apperr.Validation("INVALID_NAME", "category name must be 1-100 characters")
	}
	if req.DefaultItemClass != nil && !isValidItemClass(*req.DefaultItemClass) {
		return nil, apperr.Validation("INVALID_ITEM_CLASS", "default_item_class must be intensity, cadence, continuous, batch, or overhead")
	}
	if req.DefaultIssueMode != nil && !isValidIssueMode(*req.DefaultIssueMode) {
		return nil, apperr.Validation("INVALID_ISSUE_MODE", "default_issue_mode must be person, line, machine, or department")
	}

	var out *Category
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if req.ParentID != nil {
			if _, err := s.repo.GetCategoryByID(ctx, tx, actor.CompanyID, *req.ParentID); err != nil {
				return err
			}
		}
		var err error
		out, err = s.repo.CreateCategory(ctx, tx, actor.CompanyID, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "category.create", EntityType: "category", EntityID: out.ID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, After: audit.JSONOf(out), IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *RefService) UpdateCategory(ctx context.Context, id uuid.UUID, req UpdateCategoryRequest, actor auth.Actor, ip, ua string) (*Category, error) {
	if req.Name == nil && req.ParentID == nil && req.DefaultItemClass == nil &&
		req.DefaultIssueMode == nil && req.DisplayOrder == nil && req.IsActive == nil {
		return nil, ErrNoFieldsToUpdate
	}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if len(n) < 1 || len(n) > 100 {
			return nil, apperr.Validation("INVALID_NAME", "category name must be 1-100 characters")
		}
		req.Name = &n
	}
	if req.ParentID != nil && *req.ParentID == id {
		return nil, ErrSelfParent
	}
	if req.DefaultItemClass != nil && !isValidItemClass(*req.DefaultItemClass) {
		return nil, apperr.Validation("INVALID_ITEM_CLASS", "invalid default_item_class")
	}
	if req.DefaultIssueMode != nil && !isValidIssueMode(*req.DefaultIssueMode) {
		return nil, apperr.Validation("INVALID_ISSUE_MODE", "invalid default_issue_mode")
	}

	var after *Category
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		before, err := s.repo.GetCategoryByID(ctx, tx, actor.CompanyID, id)
		if err != nil {
			return err
		}
		if req.ParentID != nil {
			if _, err := s.repo.GetCategoryByID(ctx, tx, actor.CompanyID, *req.ParentID); err != nil {
				return err
			}
		}
		after, err = s.repo.UpdateCategory(ctx, tx, actor.CompanyID, id, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "category.update", EntityType: "category", EntityID: id.String(),
			CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(before), After: audit.JSONOf(after),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return after, err
}

func (s *RefService) ListVendors(ctx context.Context, companyID int64, search string, activeOnly bool) ([]*Vendor, error) {
	return s.repo.ListVendors(ctx, s.db.DBTX(), companyID, strings.TrimSpace(search), activeOnly)
}

func (s *RefService) CreateVendor(ctx context.Context, req CreateVendorRequest, actor auth.Actor, ip, ua string) (*Vendor, error) {
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 1 || len(req.Name) > 255 {
		return nil, apperr.Validation("INVALID_NAME", "vendor name must be 1-255 characters")
	}

	var out *Vendor
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = s.repo.CreateVendor(ctx, tx, actor.CompanyID, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "vendor.create", EntityType: "vendor", EntityID: out.ID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, After: audit.JSONOf(out), IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *RefService) UpdateVendor(ctx context.Context, id uuid.UUID, req UpdateVendorRequest, actor auth.Actor, ip, ua string) (*Vendor, error) {
	if req.Name == nil && req.Phone == nil && req.GSTIN == nil && req.Address == nil && req.IsActive == nil {
		return nil, ErrNoFieldsToUpdate
	}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if len(n) < 1 || len(n) > 255 {
			return nil, apperr.Validation("INVALID_NAME", "vendor name must be 1-255 characters")
		}
		req.Name = &n
	}

	var after *Vendor
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		before, err := s.repo.GetVendorByID(ctx, tx, actor.CompanyID, id)
		if err != nil {
			return err
		}
		after, err = s.repo.UpdateVendor(ctx, tx, actor.CompanyID, id, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "vendor.update", EntityType: "vendor", EntityID: id.String(),
			CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(before), After: audit.JSONOf(after),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return after, err
}

func (s *RefService) ListCostCenters(ctx context.Context, companyID int64, ccType string, activeOnly bool) ([]*CostCenter, error) {
	return s.repo.ListCostCenters(ctx, s.db.DBTX(), companyID, strings.TrimSpace(ccType), activeOnly)
}

func (s *RefService) CreateCostCenter(ctx context.Context, req CreateCostCenterRequest, actor auth.Actor, ip, ua string) (*CostCenter, error) {
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 1 || len(req.Name) > 255 {
		return nil, apperr.Validation("INVALID_NAME", "cost center name must be 1-255 characters")
	}
	if req.Type == "" {
		req.Type = "department"
	}
	if !isValidCostCenterType(req.Type) {
		return nil, apperr.Validation("INVALID_TYPE", "type must be department, line, machine, shift, office, or maintenance")
	}

	var out *CostCenter
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if req.ParentID != nil {
			if _, err := s.repo.GetCostCenterByID(ctx, tx, actor.CompanyID, *req.ParentID); err != nil {
				return err
			}
		}
		var err error
		out, err = s.repo.CreateCostCenter(ctx, tx, actor.CompanyID, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "cost_center.create", EntityType: "cost_center", EntityID: out.ID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, After: audit.JSONOf(out), IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *RefService) UpdateCostCenter(ctx context.Context, id uuid.UUID, req UpdateCostCenterRequest, actor auth.Actor, ip, ua string) (*CostCenter, error) {
	if req.Name == nil && req.Code == nil && req.Type == nil && req.ParentID == nil && req.DisplayOrder == nil && req.IsActive == nil {
		return nil, ErrNoFieldsToUpdate
	}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if len(n) < 1 || len(n) > 255 {
			return nil, apperr.Validation("INVALID_NAME", "cost center name must be 1-255 characters")
		}
		req.Name = &n
	}
	if req.ParentID != nil && *req.ParentID == id {
		return nil, ErrSelfParent
	}
	if req.Type != nil && !isValidCostCenterType(*req.Type) {
		return nil, apperr.Validation("INVALID_TYPE", "invalid cost center type")
	}

	var after *CostCenter
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		before, err := s.repo.GetCostCenterByID(ctx, tx, actor.CompanyID, id)
		if err != nil {
			return err
		}
		if req.ParentID != nil {
			if _, err := s.repo.GetCostCenterByID(ctx, tx, actor.CompanyID, *req.ParentID); err != nil {
				return err
			}
		}
		after, err = s.repo.UpdateCostCenter(ctx, tx, actor.CompanyID, id, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "cost_center.update", EntityType: "cost_center", EntityID: id.String(),
			CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(before), After: audit.JSONOf(after),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return after, err
}

func (s *RefService) ListPersons(ctx context.Context, companyID int64, search string, godownID *int64, activeOnly bool) ([]*Person, error) {
	return s.repo.ListPersonsForGodown(ctx, s.db.DBTX(), companyID, strings.TrimSpace(search), godownID, activeOnly)
}

func isValidItemClass(s string) bool {
	switch s {
	case "intensity", "cadence", "continuous", "batch", "overhead":
		return true
	}
	return false
}

func isValidIssueMode(s string) bool {
	switch s {
	case "person", "line", "machine", "department":
		return true
	}
	return false
}

func isValidCostCenterType(s string) bool {
	switch s {
	case "department", "line", "machine", "shift", "office", "maintenance":
		return true
	}
	return false
}

func (s *RefService) ListVendorItems(ctx context.Context, companyID int64, vendorID uuid.UUID) ([]*ItemVendor, error) {
	if _, err := s.repo.GetVendorByID(ctx, s.db.DBTX(), companyID, vendorID); err != nil {
		return nil, err
	}
	return s.repo.ListVendorItems(ctx, s.db.DBTX(), companyID, vendorID)
}