package companies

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
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/billing"
	"github.com/bhavikachhabra/mr-store-manager/internal/crypto"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/idempotency"
	"github.com/bhavikachhabra/mr-store-manager/internal/phone"
)

type Service struct {
	db         *db.Client
	repo       *Repository
	audit      *audit.Service
	crypto     *crypto.Manager
	billingSvc *billing.Service
	log        *slog.Logger
}

func NewService(
	dbClient *db.Client,
	repo *Repository,
	auditSvc *audit.Service,
	cm *crypto.Manager,
	billingSvc *billing.Service,
	log *slog.Logger,
) *Service {
	return &Service{
		db: dbClient, repo: repo, audit: auditSvc,
		crypto: cm, billingSvc: billingSvc, log: log,
	}
}

// ============================================================
// Create — also starts the trial subscription
// ============================================================

func (s *Service) Create(ctx context.Context, req CreateRequest, actor auth.Actor, ip, ua string) (*Company, error) {
	if err := validateCreate(&req); err != nil {
		return nil, err
	}
	if req.Plan == "" {
		req.Plan = "store"
	}
	if req.TrialDays <= 0 {
		req.TrialDays = 30
	}
	loc := *req.DefaultLocation
	loc.IsDefault = true

	fullNameSealed, err := s.crypto.Encrypt([]byte(req.Owner.FullName), "full_name")
	if err != nil {
		return nil, apperr.Internal(fmt.Errorf("encrypt full_name: %w", err))
	}
	phoneSealed, err := s.crypto.Encrypt([]byte(req.Owner.Phone), "phone")
	if err != nil {
		return nil, apperr.Internal(fmt.Errorf("encrypt phone: %w", err))
	}
	phoneHash := s.crypto.Hash([]byte(req.Owner.Phone))

	var ownerPassHash *string
	if req.Owner.Password != "" {
		h, err := auth.HashPassword(req.Owner.Password)
		if err != nil {
			return nil, err
		}
		ownerPassHash = &h
	}

	trialEndsAt := time.Now().AddDate(0, 0, req.TrialDays)
	createdByStr := actor.AdminID.String()

	idemKey := idempotencyKey(ctx)
	var result *Company

	err = s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		companyID, err := s.repo.CreateCompany(ctx, tx, CreateCompanyParams{
			Name:         req.Name,
			Slug:         req.Slug,
			GSTIN:        req.GSTIN,
			Plan:         req.Plan,
			Status:       "trial",
			TrialEndsAt:  &trialEndsAt,
			ContactName:  req.ContactName,
			ContactPhone: req.ContactPhone,
			ContactEmail: req.ContactEmail,
			CreatedBy:    &createdByStr,
		})
		if err != nil {
			return err
		}

		if err := s.repo.CreateCompanySettings(ctx, tx, companyID); err != nil {
			return err
		}

		roleIDByName := make(map[string]uuid.UUID, 5)
		for _, tmpl := range DefaultRoles() {
			roleID, err := s.repo.CreateCompanyRole(ctx, tx, companyID, tmpl.Name, tmpl.Level, tmpl.Description)
			if err != nil {
				return err
			}
			roleIDByName[tmpl.Name] = roleID
			if _, err := s.repo.GrantRolePermissions(ctx, tx, roleID, tmpl.Permissions, &actor.AdminID); err != nil {
				return err
			}
		}

		ownerUserID, created, err := s.repo.GetOrCreateCompanyUser(ctx, tx, CreateCompanyUserParams{
			Username:          req.Owner.Username,
			FullName:          req.Owner.FullName,
			FullNameEncrypted: fullNameSealed.Ciphertext,
			FullNameDEK:       fullNameSealed.WrappedDEK,
			FullNameKeyID:     fullNameSealed.KeyID,
			PhoneHash:         phoneHash,
			PhoneEncrypted:    phoneSealed.Ciphertext,
			PhoneDEK:          phoneSealed.WrappedDEK,
			PhoneKeyID:        phoneSealed.KeyID,
			PasswordHash:      ownerPassHash,
		})
		if err != nil {
			return err
		}

		locID, err := s.repo.CreateLocation(ctx, tx, companyID, loc)
		if err != nil {
			return err
		}

		if err := s.repo.CreateCompanyEmployee(
			ctx, tx, companyID, ownerUserID, roleIDByName["owner"], &locID, "all",
		); err != nil {
			return err
		}

		if _, err := s.billingSvc.StartTrialInTx(
			ctx, tx, companyID, billing.PlanCode(req.Plan), actor, ip, ua,
		); err != nil {
			return fmt.Errorf("start subscription: %w", err)
		}

		company, err := s.repo.GetByID(ctx, tx, companyID)
		if err != nil {
			return err
		}
		company.OwnerUserReused = !created
		result = company

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "company.create",
			EntityType: "company",
			EntityID:   company.CompanyUUID.String(),
			CompanyID:  &companyID,
			Actor:      actor,
			After:      auditJSON(company),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		s.finalizeIdemKey(ctx, tx, idemKey, 201, result)
		return nil
	})

	return result, err
}

// ============================================================
// CreateLocation — enforce plan limit
// ============================================================

func (s *Service) CreateLocation(ctx context.Context, companyUUID uuid.UUID, req CreateLocationRequest, actor auth.Actor, ip, ua string) (*CompanyLocation, error) {
	if err := normalizeAndValidateLocation(&req); err != nil {
		return nil, err
	}

	var result *CompanyLocation
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		company, err := s.repo.GetByUUID(ctx, tx, companyUUID)
		if err != nil {
			return err
		}

		limits, err := billing.ResolveLimits(ctx, tx, company.ID)
		if err != nil {
			return err
		}
		if limits.MaxLocations != -1 {
			count, err := s.repo.CountActiveLocations(ctx, tx, company.ID)
			if err != nil {
				return err
			}
			if count >= int64(limits.MaxLocations) {
				return billing.LimitError("LOCATION", limits.Plan, limits.MaxLocations, int(count))
			}
		}

		locID, err := s.repo.CreateLocation(ctx, tx, company.ID, req)
		if err != nil {
			return err
		}
		loc, err := s.repo.GetLocationByID(ctx, tx, company.ID, locID)
		if err != nil {
			return err
		}
		result = loc

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "location.create",
			EntityType: "company_location",
			EntityID:   fmt.Sprintf("%d", locID),
			CompanyID:  &company.ID,
			Actor:      actor,
			After:      auditJSONLocation(loc),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}
		return nil
	})

	return result, err
}

// ============================================================
// GetLimits — read-only. Returns effective limits + current usage.
// ============================================================

func (s *Service) GetLimits(ctx context.Context, companyUUID uuid.UUID) (*CompanyLimitsView, error) {
	company, err := s.repo.GetByUUID(ctx, s.db.DBTX(), companyUUID)
	if err != nil {
		return nil, err
	}
	limits, err := billing.ResolveLimits(ctx, s.db.DBTX(), company.ID)
	if err != nil {
		return nil, err
	}
	usage, err := billing.FetchUsage(ctx, s.db.DBTX(), company.ID)
	if err != nil {
		return nil, err
	}
	return &CompanyLimitsView{Limits: limits, Usage: usage}, nil
}

type CompanyLimitsView struct {
	Limits *billing.CompanyLimits
	Usage  *billing.UsageSnapshot
}

// ============================================================
// Update
// ============================================================

func (s *Service) Update(ctx context.Context, companyUUID uuid.UUID, req UpdateRequest, actor auth.Actor, ip, ua string) (*Company, error) {
	if isUpdateEmpty(req) {
		return nil, ErrNoFieldsToUpdate
	}
	if err := validateUpdate(req); err != nil {
		return nil, err
	}

	idemKey := idempotencyKey(ctx)
	var result *Company

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		before, err := s.repo.GetByUUID(ctx, tx, companyUUID)
		if err != nil {
			return err
		}

		if err := s.repo.Update(ctx, tx, before.ID, UpdateCompanyParams{
			Name:         req.Name,
			GSTIN:        req.GSTIN,
			Plan:         req.Plan,
			TrialEndsAt:  req.TrialEndsAt,
			ContactName:  req.ContactName,
			ContactPhone: req.ContactPhone,
			ContactEmail: req.ContactEmail,
		}); err != nil {
			return err
		}

		after, err := s.repo.GetByID(ctx, tx, before.ID)
		if err != nil {
			return err
		}
		result = after

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "company.update",
			EntityType: "company",
			EntityID:   after.CompanyUUID.String(),
			CompanyID:  &after.ID,
			Actor:      actor,
			Before:     auditJSON(before),
			After:      auditJSON(after),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		s.finalizeIdemKey(ctx, tx, idemKey, 200, result)
		return nil
	})

	return result, err
}

// ============================================================
// Read / Status / Location list
// ============================================================

func (s *Service) GetByUUID(ctx context.Context, companyUUID uuid.UUID) (*Company, error) {
	return s.repo.GetByUUID(ctx, s.db.DBTX(), companyUUID)
}

func (s *Service) List(ctx context.Context, f ListFilter) ([]*Company, int64, error) {
	return s.repo.List(ctx, s.db.DBTX(), f)
}

func (s *Service) ListLocations(ctx context.Context, companyUUID uuid.UUID) ([]*CompanyLocation, error) {
	c, err := s.repo.GetByUUID(ctx, s.db.DBTX(), companyUUID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListLocations(ctx, s.db.DBTX(), c.ID)
}

// ============================================================
// Company Users — list & update identity fields
// ============================================================

func (s *Service) ListUsers(ctx context.Context, companyUUID uuid.UUID) ([]CompanyUserResponse, error) {
	company, err := s.repo.GetByUUID(ctx, s.db.DBTX(), companyUUID)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.ListCompanyUsers(ctx, s.db.DBTX(), company.ID)
	if err != nil {
		return nil, err
	}

	out := make([]CompanyUserResponse, 0, len(rows))
	for _, row := range rows {
		resp, err := s.toCompanyUserResponse(row)
		if err != nil {
			return nil, err
		}
		out = append(out, *resp)
	}
	return out, nil
}

func (s *Service) UpdateUser(
	ctx context.Context,
	companyUUID, userID uuid.UUID,
	req UpdateCompanyUserRequest,
	actor auth.Actor,
	ip, ua string,
) (*CompanyUserResponse, error) {
	if req.Username == nil && req.FullName == nil && req.Phone == nil {
		return nil, ErrNoFieldsToUpdate
	}

	if req.Username != nil {
		u := strings.TrimSpace(*req.Username)
		if len(u) < 3 || len(u) > 100 {
			return nil, apperr.Validation("INVALID_USERNAME", "username must be 3-100 characters")
		}
		req.Username = &u
	}
	if req.FullName != nil {
		fn := strings.TrimSpace(*req.FullName)
		if len(fn) < 1 || len(fn) > 255 {
			return nil, apperr.Validation("INVALID_FULL_NAME", "full_name must be 1-255 characters")
		}
		req.FullName = &fn
	}
	if req.Phone != nil {
		p := strings.TrimSpace(*req.Phone)
		if !phone.IsValidIndiaMobile(p) {
			return nil, apperr.Validation("INVALID_PHONE",
				"phone must be a valid India mobile in E.164: +91 followed by 10 digits starting 6-9")
		}
		req.Phone = &p
	}

	var result *CompanyUserResponse
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		company, err := s.repo.GetByUUID(ctx, tx, companyUUID)
		if err != nil {
			return err
		}

		before, err := s.repo.GetCompanyUser(ctx, tx, company.ID, userID)
		if err != nil {
			return err
		}

		params := UpdateCompanyUserParams{
			Username: req.Username,
		}
		if req.FullName != nil {
			sealed, err := s.crypto.Encrypt([]byte(*req.FullName), "full_name")
			if err != nil {
				return apperr.Internal(fmt.Errorf("encrypt full_name: %w", err))
			}
			params.FullName = req.FullName
			params.FullNameEncrypted = sealed.Ciphertext
			params.FullNameDEK = &sealed.WrappedDEK
			params.FullNameKeyID = &sealed.KeyID
		}
		if req.Phone != nil {
			sealed, err := s.crypto.Encrypt([]byte(*req.Phone), "phone")
			if err != nil {
				return apperr.Internal(fmt.Errorf("encrypt phone: %w", err))
			}
			phoneHash := s.crypto.Hash([]byte(*req.Phone))
			params.PhoneHash = &phoneHash
			params.PhoneEncrypted = sealed.Ciphertext
			params.PhoneDEK = &sealed.WrappedDEK
			params.PhoneKeyID = &sealed.KeyID
		}

		if err := s.repo.UpdateCompanyUser(ctx, tx, userID, params); err != nil {
			return err
		}

		if req.Phone != nil || req.Username != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE device_sessions
				SET revoked_at = now()
				WHERE user_id = $1 AND revoked_at IS NULL
			`, userID); err != nil {
				return fmt.Errorf("revoke user sessions: %w", err)
			}
		}

		after, err := s.repo.GetCompanyUser(ctx, tx, company.ID, userID)
		if err != nil {
			return err
		}
		result, err = s.toCompanyUserResponse(after)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "company.user_update",
			EntityType: "company_user",
			EntityID:   userID.String(),
			CompanyID:  &company.ID,
			Actor:      actor,
			Before: audit.JSONOf(map[string]any{
				"username": before.Username,
			}),
			After: audit.JSONOf(map[string]any{
				"username":          after.Username,
				"full_name_changed": req.FullName != nil,
				"phone_changed":     req.Phone != nil,
			}),
			IPAddress: ip,
			UserAgent: ua,
		})
	})
	return result, err
}

func (s *Service) toCompanyUserResponse(row *CompanyUserRow) (*CompanyUserResponse, error) {
	fullName := row.FullName
	if len(row.FullNameEncrypted) > 0 && row.FullNameEncryptedDEK != nil && row.FullNameKeyID != nil {
		plain, err := s.crypto.Decrypt(crypto.SealedBytes{
			Ciphertext: row.FullNameEncrypted,
			WrappedDEK: *row.FullNameEncryptedDEK,
			KeyID:      *row.FullNameKeyID,
		}, "full_name")
		if err != nil {
			return nil, apperr.Internal(fmt.Errorf("decrypt full_name: %w", err))
		}
		fullName = string(plain)
	}

	var phonePlain string
	if len(row.PhoneEncrypted) > 0 && row.PhoneEncryptedDEK != nil && row.PhoneKeyID != nil {
		plain, err := s.crypto.Decrypt(crypto.SealedBytes{
			Ciphertext: row.PhoneEncrypted,
			WrappedDEK: *row.PhoneEncryptedDEK,
			KeyID:      *row.PhoneKeyID,
		}, "phone")
		if err != nil {
			return nil, apperr.Internal(fmt.Errorf("decrypt phone: %w", err))
		}
		phonePlain = string(plain)
	}

	return &CompanyUserResponse{
		UserID:    row.UserID,
		Username:  row.Username,
		FullName:  fullName,
		Phone:     phonePlain,
		RoleName:  row.RoleName,
		IsActive:  row.IsActive,
		LastLogin: row.LastLogin,
		JoinedAt:  row.JoinedAt,
	}, nil
}

func (s *Service) TransitionStatus(ctx context.Context, companyUUID uuid.UUID, req TransitionStatusRequest, actor auth.Actor, ip, ua string) (*Company, error) {
	if req.To == "" {
		return nil, apperr.Validation("MISSING_TO", "to is required")
	}

	idemKey := idempotencyKey(ctx)
	var result *Company

	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if hit, cached, err := s.reserveIdemKey(ctx, tx, idemKey); err != nil {
			return err
		} else if hit {
			result = cached
			return nil
		}

		before, err := s.repo.GetByUUID(ctx, tx, companyUUID)
		if err != nil {
			return err
		}

		reason := ""
		if req.Reason != nil {
			reason = *req.Reason
		}
		if err := s.repo.TransitionStatus(ctx, tx, before.ID, before.Status, req.To, reason, actor.AdminID.String()); err != nil {
			return err
		}

		after, err := s.repo.GetByID(ctx, tx, before.ID)
		if err != nil {
			return err
		}
		result = after

		if err := s.audit.Log(ctx, tx, audit.Entry{
			Action:     "company.status_change",
			EntityType: "company",
			EntityID:   after.CompanyUUID.String(),
			CompanyID:  &after.ID,
			Actor:      actor,
			Before:     auditJSON(before),
			After:      auditJSON(after),
			IPAddress:  ip,
			UserAgent:  ua,
		}); err != nil {
			return err
		}

		s.finalizeIdemKey(ctx, tx, idemKey, 200, result)
		return nil
	})

	return result, err
}

// ============================================================
// ResetOwnerPassword — admin-driven owner password reset
// ============================================================

func (s *Service) ResetOwnerPassword(
	ctx context.Context,
	companyUUID uuid.UUID,
	req ResetOwnerPasswordRequest,
	actor auth.Actor,
	ip, ua string,
) (uuid.UUID, error) {
	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		return uuid.Nil, err
	}
	mustChange := true
	if req.MustChangePassword != nil {
		mustChange = *req.MustChangePassword
	}

	var ownerUserID uuid.UUID
	err = s.db.WithTx(ctx, func(tx pgx.Tx) error {
		company, err := s.repo.GetByUUID(ctx, tx, companyUUID)
		if err != nil {
			return err
		}

		err = tx.QueryRow(ctx, `
			SELECT ce.user_id
			FROM company_employees ce
			JOIN company_roles cr ON cr.role_id = ce.role_id
			WHERE ce.company_id = $1
			  AND cr.role_name = 'owner'
			  AND ce.is_active = true
			ORDER BY ce.joined_at ASC
			LIMIT 1
		`, company.ID).Scan(&ownerUserID)
		if err != nil {
			if err == pgx.ErrNoRows {
				return ErrOwnerNotFound
			}
			return fmt.Errorf("lookup company owner: %w", err)
		}

		if _, err := tx.Exec(ctx, `
			UPDATE company_users
			SET password_hash = $2,
			    password_updated_at = now(),
			    must_change_password = $3,
			    failed_login_attempts = 0,
			    locked_until = NULL,
			    updated_at = now()
			WHERE user_id = $1
		`, ownerUserID, newHash, mustChange); err != nil {
			return fmt.Errorf("update owner password: %w", err)
		}

		if _, err := tx.Exec(ctx, `
			UPDATE device_sessions
			SET revoked_at = now()
			WHERE user_id = $1 AND revoked_at IS NULL
		`, ownerUserID); err != nil {
			return fmt.Errorf("revoke owner sessions: %w", err)
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "company.owner_password_reset",
			EntityType: "company_user",
			EntityID:   ownerUserID.String(),
			CompanyID:  &company.ID,
			Actor:      actor,
			After:      audit.JSONOf(map[string]any{"must_change_password": mustChange}),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return ownerUserID, err
}

// ============================================================
// UpdateLimits — admin override of plan-derived limits
// ============================================================

func (s *Service) UpdateLimits(
	ctx context.Context,
	companyUUID uuid.UUID,
	req UpdateLimitsRequest,
	actor auth.Actor,
	ip, ua string,
) (*CompanyLimitsView, error) {
	if req.MaxUsersOverride == nil && req.MaxLocationsOverride == nil && req.MaxItemsOverride == nil &&
		!req.ClearUsersOverride && !req.ClearLocationsOverride && !req.ClearItemsOverride {
		return nil, ErrNoFieldsToUpdate
	}
	for name, val := range map[string]*int{
		"max_users_override":     req.MaxUsersOverride,
		"max_locations_override": req.MaxLocationsOverride,
		"max_items_override":     req.MaxItemsOverride,
	} {
		if val != nil && *val != -1 && *val < 1 {
			return nil, apperr.Validation("INVALID_LIMIT_OVERRIDE",
				fmt.Sprintf("%s must be -1 (unlimited) or >= 1", name))
		}
	}

	var view *CompanyLimitsView
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		company, err := s.repo.GetByUUID(ctx, tx, companyUUID)
		if err != nil {
			return err
		}

		beforeLim, err := billing.ResolveLimits(ctx, tx, company.ID)
		if err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			UPDATE companies SET
				max_users_override     = CASE WHEN $2 THEN NULL ELSE COALESCE($3, max_users_override) END,
				max_locations_override = CASE WHEN $4 THEN NULL ELSE COALESCE($5, max_locations_override) END,
				max_items_override     = CASE WHEN $6 THEN NULL ELSE COALESCE($7, max_items_override) END,
				updated_at             = now()
			WHERE id = $1
		`,
			company.ID,
			req.ClearUsersOverride, req.MaxUsersOverride,
			req.ClearLocationsOverride, req.MaxLocationsOverride,
			req.ClearItemsOverride, req.MaxItemsOverride,
		); err != nil {
			return fmt.Errorf("update company limit overrides: %w", err)
		}

		afterLim, err := billing.ResolveLimits(ctx, tx, company.ID)
		if err != nil {
			return err
		}
		usage, err := billing.FetchUsage(ctx, tx, company.ID)
		if err != nil {
			return err
		}
		view = &CompanyLimitsView{Limits: afterLim, Usage: usage}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "company.limits_override",
			EntityType: "company",
			EntityID:   company.CompanyUUID.String(),
			CompanyID:  &company.ID,
			Actor:      actor,
			Before:     audit.JSONOf(beforeLim),
			After:      audit.JSONOf(map[string]any{"limits": afterLim, "reason": req.Reason}),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return view, err
}

// ============================================================
// Idempotency helpers
// ============================================================

func (s *Service) reserveIdemKey(ctx context.Context, q db.DBTX, key string) (bool, *Company, error) {
	if key == "" {
		return false, nil, nil
	}
	var status int
	var body []byte
	err := q.QueryRow(ctx, `
		INSERT INTO idempotency_keys (key, status_code, response, expires_at)
		VALUES ($1, 0, '{}'::jsonb, now() + interval '24 hours')
		ON CONFLICT (key) DO UPDATE SET key = idempotency_keys.key
		RETURNING status_code, response
	`, key).Scan(&status, &body)
	if err != nil {
		return false, nil, fmt.Errorf("reserve idempotency key: %w", err)
	}
	if status == 0 {
		return false, nil, nil
	}
	var cached Company
	if err := json.Unmarshal(body, &cached); err != nil {
		s.log.Warn("idem replay unmarshal failed — treating as miss", "key", key, "err", err)
		return false, nil, nil
	}
	return true, &cached, nil
}

func (s *Service) finalizeIdemKey(ctx context.Context, q db.DBTX, key string, statusCode int, c *Company) {
	if key == "" || c == nil {
		return
	}
	body, err := json.Marshal(c)
	if err != nil {
		s.log.Warn("idem response marshal failed", "key", key, "err", err)
		return
	}
	if _, err := q.Exec(ctx, `
		UPDATE idempotency_keys SET status_code = $1, response = $2 WHERE key = $3
	`, statusCode, body, key); err != nil {
		s.log.Warn("idem finalize failed", "key", key, "err", err)
	}
}

// ============================================================
// Validation — single "store" plan
// ============================================================

func validateCreate(req *CreateRequest) error {
	if len(req.Name) < 2 || len(req.Name) > 255 {
		return apperr.Validation("INVALID_NAME", "name must be 2-255 characters")
	}
	if len(req.Slug) < 2 || len(req.Slug) > 100 {
		return apperr.Validation("INVALID_SLUG", "slug must be 2-100 characters")
	}
	if !isValidSlug(req.Slug) {
		return apperr.Validation("INVALID_SLUG", "slug must contain only lowercase letters, digits, and hyphens")
	}
	if req.Plan != "" && req.Plan != "store" {
		return apperr.Validation("INVALID_PLAN", "plan must be store")
	}
	if req.TrialDays < 0 || req.TrialDays > 365 {
		return apperr.Validation("INVALID_TRIAL_DAYS", "trial_days must be between 0 and 365")
	}
	if req.Owner.Username != "" && (len(req.Owner.Username) < 3 || len(req.Owner.Username) > 100) {
		return apperr.Validation("INVALID_OWNER_USERNAME", "owner username must be 3-100 characters")
	}
	if len(req.Owner.FullName) < 1 || len(req.Owner.FullName) > 255 {
		return apperr.Validation("INVALID_OWNER_FULL_NAME", "owner full_name must be 1-255 characters")
	}
	if !phone.IsValidIndiaMobile(req.Owner.Phone) {
		return apperr.Validation("INVALID_OWNER_PHONE",
			"owner phone must be a valid India mobile in E.164: +91 followed by 10 digits starting 6-9")
	}
	if req.Owner.Password != "" {
		if err := auth.ValidatePasswordStrength(req.Owner.Password); err != nil {
			return err
		}
	}
	if req.DefaultLocation == nil {
		return apperr.Validation("MISSING_DEFAULT_LOCATION",
			"default_location with branch_code and code is required")
	}
	if err := normalizeAndValidateLocation(req.DefaultLocation); err != nil {
		return err
	}
	return nil
}

func normalizeAndValidateLocation(req *CreateLocationRequest) error {
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 2 || len(req.Name) > 255 {
		return apperr.Validation("INVALID_LOCATION_NAME", "location name must be 2-255 characters")
	}

	if req.BranchCode == nil || strings.TrimSpace(*req.BranchCode) == "" {
		return apperr.Validation("MISSING_BRANCH_CODE", "branch_code is required (e.g. YNR, JGD)")
	}
	bc := strings.ToUpper(strings.TrimSpace(*req.BranchCode))
	if !isValidLocationCode(bc, 2, 30) {
		return apperr.Validation("INVALID_BRANCH_CODE", "branch_code must be 2-30 alphanumeric/hyphen/underscore characters")
	}
	req.BranchCode = &bc

	if req.Code == nil || strings.TrimSpace(*req.Code) == "" {
		return apperr.Validation("MISSING_LOCATION_CODE", "code is required (e.g. 1001, 1002)")
	}
	code := strings.ToUpper(strings.TrimSpace(*req.Code))
	if !isValidLocationCode(code, 1, 30) {
		return apperr.Validation("INVALID_LOCATION_CODE", "code must be 1-30 alphanumeric/hyphen/underscore characters")
	}
	req.Code = &code

	if req.Type == "" {
		req.Type = "godown"
	}
	validTypes := map[string]bool{"godown": true, "factory": true, "office": true, "warehouse": true}
	if !validTypes[req.Type] {
		return apperr.Validation("INVALID_LOCATION_TYPE", "type must be godown, factory, office, or warehouse")
	}
	return nil
}

func isValidLocationCode(s string, minLen, maxLen int) bool {
	if len(s) < minLen || len(s) > maxLen {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func isUpdateEmpty(req UpdateRequest) bool {
	return req.Name == nil && req.GSTIN == nil && req.Plan == nil &&
		req.TrialEndsAt == nil && req.ContactName == nil &&
		req.ContactPhone == nil && req.ContactEmail == nil
}

func validateUpdate(req UpdateRequest) error {
	if req.Name != nil {
		if len(*req.Name) < 2 || len(*req.Name) > 255 {
			return apperr.Validation("INVALID_NAME", "name must be 2-255 characters")
		}
	}
	if req.Plan != nil && *req.Plan != "store" {
		return apperr.Validation("INVALID_PLAN", "plan must be store")
	}
	if req.GSTIN != nil && *req.GSTIN != "" && !isValidGSTIN(*req.GSTIN) {
		return apperr.Validation("INVALID_GSTIN", "gstin must be 15 characters")
	}
	if req.ContactPhone != nil && *req.ContactPhone != "" && !phone.IsValidIndiaMobile(*req.ContactPhone) {
		return apperr.Validation("INVALID_CONTACT_PHONE",
			"contact_phone must be a valid India mobile in E.164")
	}
	return nil
}

func isValidSlug(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func isValidGSTIN(s string) bool {
	if len(s) != 15 {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func idempotencyKey(ctx context.Context) string {
	return idempotency.KeyFromContext(ctx)
}

// ============================================================
// Audit redaction
// ============================================================

func auditJSON(c *Company) []byte {
	if c == nil {
		return nil
	}
	view := map[string]any{
		"id":                  c.ID,
		"company_uuid":        c.CompanyUUID,
		"name":                c.Name,
		"slug":                c.Slug,
		"gstin":               c.GSTIN,
		"status":              c.Status,
		"plan":                c.Plan,
		"trial_ends_at":       c.TrialEndsAt,
		"contact_name":        c.ContactName,
		"contact_phone":       "[REDACTED]",
		"contact_email":       c.ContactEmail,
		"location_count":      c.LocationCount,
		"role_count":          c.RoleCount,
		"user_count":          c.UserCount,
		"owner_user_reused":   c.OwnerUserReused,
		"subscription_status": c.SubscriptionStatus,
		"current_period_end":  c.CurrentPeriodEnd,
	}
	b, _ := json.Marshal(view)
	return b
}

func auditJSONLocation(l *CompanyLocation) []byte {
	if l == nil {
		return nil
	}
	b, _ := json.Marshal(l)
	return b
}
