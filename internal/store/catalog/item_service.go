package catalog

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/billing"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type ItemService struct {
	db      *db.Client
	repo    *ItemRepository
	refRepo *RefRepository
	audit   *audit.Service
}

func NewItemService(dbClient *db.Client, repo *ItemRepository, refRepo *RefRepository, auditSvc *audit.Service) *ItemService {
	return &ItemService{db: dbClient, repo: repo, refRepo: refRepo, audit: auditSvc}
}

func (s *ItemService) Create(ctx context.Context, req CreateItemRequest, actor auth.Actor, ip, ua string) (*Item, error) {
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 1 || len(req.Name) > 255 {
		return nil, apperr.Validation("INVALID_NAME", "item name must be 1-255 characters")
	}
	req.BaseUOM = strings.ToLower(strings.TrimSpace(req.BaseUOM))
	if !isValidUOM(req.BaseUOM) {
		return nil, apperr.Validation("INVALID_BASE_UOM", "base_uom must be one of pcs, kg, g, litre, ml, metre, box, pack, roll, cone, drum, set")
	}
	if strings.TrimSpace(req.IssueUOM) == "" {
		req.IssueUOM = req.BaseUOM
	} else {
		req.IssueUOM = strings.ToLower(strings.TrimSpace(req.IssueUOM))
	}
	if req.ConversionFactor != nil && *req.ConversionFactor <= 0 {
		return nil, apperr.Validation("INVALID_CONVERSION_FACTOR", "conversion_factor must be > 0")
	}
	if req.ApprovalThresholdQty != nil && *req.ApprovalThresholdQty < 0 {
		return nil, apperr.Validation("INVALID_APPROVAL_THRESHOLD_QTY", "approval_threshold_qty must be >= 0")
	}
	if req.ItemType == "" {
		req.ItemType = "consumable"
	} else if !isValidItemType(req.ItemType) {
		return nil, apperr.Validation("INVALID_ITEM_TYPE", "item_type must be consumable, raw_material, semi_finished, finished_good, or spare_part")
	}
	if req.ItemClass != "" && !isValidItemClass(req.ItemClass) {
		return nil, apperr.Validation("INVALID_ITEM_CLASS", "invalid item_class")
	}
	if req.DefaultIssueMode != "" && !isValidIssueMode(req.DefaultIssueMode) {
		return nil, apperr.Validation("INVALID_ISSUE_MODE", "invalid default_issue_mode")
	}
	req.QRToken = strings.TrimSpace(req.QRToken)
	if req.QRToken == "" {
		tok, err := generateQRToken()
		if err != nil {
			return nil, apperr.Internal(err)
		}
		req.QRToken = tok
	} else if len(req.QRToken) > 50 {
		return nil, apperr.Validation("INVALID_QR_TOKEN", "qr_token must be at most 50 characters")
	}

	var out *Item
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, actor.CompanyID); err != nil {
			return err
		}

		limits, err := billing.ResolveLimits(ctx, tx, actor.CompanyID)
		if err != nil {
			return err
		}
		if limits.MaxItems != -1 {
			count, err := s.repo.CountActiveItems(ctx, tx, actor.CompanyID)
			if err != nil {
				return err
			}
			if count >= int64(limits.MaxItems) {
				return billing.LimitError("ITEM", limits.Plan, limits.MaxItems, int(count))
			}
		}

		// Inherit defaults from category if provided and item_class / issue_mode omitted.
		if req.CategoryID != nil {
			cat, err := s.refRepo.GetCategoryByID(ctx, tx, actor.CompanyID, *req.CategoryID)
			if err != nil {
				return err
			}
			if req.ItemClass == "" && cat.DefaultItemClass != nil {
				req.ItemClass = *cat.DefaultItemClass
			}
			if req.DefaultIssueMode == "" && cat.DefaultIssueMode != nil {
				req.DefaultIssueMode = *cat.DefaultIssueMode
			}
		}
		if req.ItemClass == "" {
			req.ItemClass = "overhead"
		}
		if req.DefaultIssueMode == "" {
			req.DefaultIssueMode = "department"
		}

		if req.PreferredVendorID != nil {
			if _, err := s.refRepo.GetVendorByID(ctx, tx, actor.CompanyID, *req.PreferredVendorID); err != nil {
				return err
			}
		}

		out, err = s.repo.Create(ctx, tx, actor.CompanyID, req)
		if err != nil {
			return err
		}

		if req.PreferredVendorID != nil {
			if err := s.repo.UpsertItemVendor(ctx, tx, actor.CompanyID, out.ID, *req.PreferredVendorID, UpsertItemVendorRequest{
				LastRate:     req.LastPurchaseRate,
				LeadTimeDays: req.LeadTimeDays,
				IsPreferred:  true,
			}); err != nil {
				return err
			}
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "item.create", EntityType: "item", EntityID: out.ID.String(),
			CompanyID: &actor.CompanyID, Actor: actor, After: audit.JSONOf(out), IPAddress: ip, UserAgent: ua,
		})
	})
	return out, err
}

func (s *ItemService) GetByID(ctx context.Context, companyID int64, id uuid.UUID) (*Item, error) {
	return s.repo.GetByID(ctx, s.db.DBTX(), companyID, id)
}

func (s *ItemService) GetByQR(ctx context.Context, companyID int64, qrToken string) (*Item, error) {
	limits, err := billing.ResolveLimits(ctx, s.db.DBTX(), companyID)
	if err != nil {
		return nil, err
	}
	if !limits.HasFeature(billing.FeatureQRScan) {
		return nil, billing.ErrFeatureNotAvailable
	}
	return s.repo.GetByQR(ctx, s.db.DBTX(), companyID, strings.TrimSpace(qrToken))
}

func (s *ItemService) List(ctx context.Context, companyID int64, f ListItemsFilter) ([]*Item, int64, error) {
	f.Search = strings.TrimSpace(f.Search)
	return s.repo.List(ctx, s.db.DBTX(), companyID, f)
}

func (s *ItemService) Update(ctx context.Context, id uuid.UUID, req UpdateItemRequest, actor auth.Actor, ip, ua string) (*Item, error) {
	if isItemUpdateEmpty(req) {
		return nil, ErrNoFieldsToUpdate
	}
	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if len(n) < 1 || len(n) > 255 {
			return nil, apperr.Validation("INVALID_NAME", "item name must be 1-255 characters")
		}
		req.Name = &n
	}
	if req.BaseUOM != nil {
		u := strings.ToLower(strings.TrimSpace(*req.BaseUOM))
		if !isValidUOM(u) {
			return nil, apperr.Validation("INVALID_BASE_UOM", "invalid base_uom")
		}
		req.BaseUOM = &u
	}
	if req.ConversionFactor != nil && *req.ConversionFactor <= 0 {
		return nil, apperr.Validation("INVALID_CONVERSION_FACTOR", "conversion_factor must be > 0")
	}
	if req.ApprovalThresholdQty != nil && *req.ApprovalThresholdQty < 0 {
		return nil, apperr.Validation("INVALID_APPROVAL_THRESHOLD_QTY", "approval_threshold_qty must be >= 0")
	}
	if req.ItemClass != nil && !isValidItemClass(*req.ItemClass) {
		return nil, apperr.Validation("INVALID_ITEM_CLASS", "invalid item_class")
	}
	if req.DefaultIssueMode != nil && !isValidIssueMode(*req.DefaultIssueMode) {
		return nil, apperr.Validation("INVALID_ISSUE_MODE", "invalid default_issue_mode")
	}
	if req.ItemType != nil && !isValidItemType(*req.ItemType) {
		return nil, apperr.Validation("INVALID_ITEM_TYPE", "invalid item_type")
	}

	var after *Item
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, actor.CompanyID); err != nil {
			return err
		}
		before, err := s.repo.GetByID(ctx, tx, actor.CompanyID, id)
		if err != nil {
			return err
		}

		// Re-check item limit if reactivating an inactive item.
		if req.IsActive != nil && *req.IsActive && !before.IsActive {
			limits, err := billing.ResolveLimits(ctx, tx, actor.CompanyID)
			if err != nil {
				return err
			}
			if limits.MaxItems != -1 {
				count, err := s.repo.CountActiveItems(ctx, tx, actor.CompanyID)
				if err != nil {
					return err
				}
				if count >= int64(limits.MaxItems) {
					return billing.LimitError("ITEM", limits.Plan, limits.MaxItems, int(count))
				}
			}
		}

		if req.CategoryID != nil {
			if _, err := s.refRepo.GetCategoryByID(ctx, tx, actor.CompanyID, *req.CategoryID); err != nil {
				return err
			}
		}
		if req.PreferredVendorID != nil {
			if _, err := s.refRepo.GetVendorByID(ctx, tx, actor.CompanyID, *req.PreferredVendorID); err != nil {
				return err
			}
		}

		after, err = s.repo.Update(ctx, tx, actor.CompanyID, id, req)
		if err != nil {
			return err
		}

		if req.PreferredVendorID != nil {
			if err := s.repo.UpsertItemVendor(ctx, tx, actor.CompanyID, id, *req.PreferredVendorID, UpsertItemVendorRequest{
				LastRate:     req.LastPurchaseRate,
				LeadTimeDays: req.LeadTimeDays,
				IsPreferred:  true,
			}); err != nil {
				return err
			}
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action: "item.update", EntityType: "item", EntityID: id.String(),
			CompanyID: &actor.CompanyID, Actor: actor, Before: audit.JSONOf(before), After: audit.JSONOf(after),
			IPAddress: ip, UserAgent: ua,
		})
	})
	return after, err
}

func (s *ItemService) SoftDelete(ctx context.Context, id uuid.UUID, actor auth.Actor, ip, ua string) error {
	f := false
	_, err := s.Update(ctx, id, UpdateItemRequest{IsActive: &f}, actor, ip, ua)
	return err
}

func (s *ItemService) UpsertItemVendor(ctx context.Context, itemID, vendorID uuid.UUID, req UpsertItemVendorRequest, actor auth.Actor) error {
	return s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := s.repo.GetByID(ctx, tx, actor.CompanyID, itemID); err != nil {
			return err
		}
		if _, err := s.refRepo.GetVendorByID(ctx, tx, actor.CompanyID, vendorID); err != nil {
			return err
		}
		return s.repo.UpsertItemVendor(ctx, tx, actor.CompanyID, itemID, vendorID, req)
	})
}

func (s *ItemService) ListItemVendors(ctx context.Context, companyID int64, itemID uuid.UUID) ([]*ItemVendor, error) {
	if _, err := s.repo.GetByID(ctx, s.db.DBTX(), companyID, itemID); err != nil {
		return nil, err
	}
	return s.repo.ListItemVendors(ctx, s.db.DBTX(), itemID)
}

func generateQRToken() (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "ITM-" + strings.ToUpper(hex.EncodeToString(b)), nil
}

func isValidUOM(u string) bool {
	switch u {
	case "pcs", "kg", "g", "litre", "ml", "metre", "box", "pack", "roll", "cone", "drum", "set":
		return true
	}
	return false
}

func isValidItemType(t string) bool {
	switch t {
	case "consumable", "raw_material", "semi_finished", "finished_good", "spare_part":
		return true
	}
	return false
}
func (s *ItemService) DeleteItemVendor(ctx context.Context, itemID, vendorID uuid.UUID, actor auth.Actor) error {
	return s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := s.repo.GetByID(ctx, tx, actor.CompanyID, itemID); err != nil {
			return err
		}
		return s.repo.DeleteItemVendor(ctx, tx, actor.CompanyID, itemID, vendorID)
	})
}
func isItemUpdateEmpty(r UpdateItemRequest) bool {
	return r.SKU == nil && r.Name == nil && r.ShortName == nil && r.CategoryID == nil &&
		r.ItemClass == nil && r.DefaultIssueMode == nil && r.ItemType == nil &&
		r.BaseUOM == nil && r.IssueUOM == nil && r.ConversionFactor == nil &&
		r.GramsPerIssueUnit == nil && r.PiecesPerIssueUnit == nil &&
		r.ReorderPoint == nil && r.MinLevel == nil && r.MaxLevel == nil &&
		r.SafetyStock == nil && r.LeadTimeDays == nil && r.PreferredVendorID == nil &&
		r.LastPurchaseRate == nil && r.ShelfLifeDays == nil && r.DefaultQty == nil &&
		r.ApprovalThresholdQty == nil && !r.ClearApprovalThresholdQty &&
		r.PhotoURL == nil && r.Notes == nil && r.IsActive == nil
}