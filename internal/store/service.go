package store

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
		"github.com/bhavikachhabra/mr-store-manager/internal/store/ledger"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
"github.com/bhavikachhabra/mr-store-manager/internal/store/notifications"
	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/bhavikachhabra/mr-store-manager/internal/audit"
	"github.com/bhavikachhabra/mr-store-manager/internal/auth"
	"github.com/bhavikachhabra/mr-store-manager/internal/billing"
	"github.com/bhavikachhabra/mr-store-manager/internal/crypto"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
	"github.com/bhavikachhabra/mr-store-manager/internal/phone"
)

type Service struct {
	db     *db.Client
	repo   *Repository
	audit  *audit.Service
	ledgerSvc *ledger.Service
	crypto *crypto.Manager
	notif      *notifications.Service
	bulkWakeup func()
	log    *slog.Logger
}

func NewService(dbClient *db.Client, repo *Repository, auditSvc *audit.Service, cm *crypto.Manager, log *slog.Logger) *Service {
	return &Service{db: dbClient, repo: repo, audit: auditSvc, crypto: cm, log: log}
}

func (s *Service) MyLocations(ctx context.Context, actor auth.Actor) ([]*AccessibleLocation, error) {
	return s.repo.ListAccessibleLocations(ctx, s.db.DBTX(), actor.CompanyID, actor.UserID, actor.LocationScope, actor.PrimaryLocationID)
}

func (s *Service) ListLocations(ctx context.Context, actor auth.Actor, status string) ([]*Location, error) {
	return s.repo.ListLocationsByStatus(ctx, s.db.DBTX(), actor.CompanyID, status)
}

func (s *Service) UpdateLocation(ctx context.Context, locationID int64, req UpdateLocationRequest, actor auth.Actor, ip, ua string) (*Location, error) {
	if req.Name == nil && req.BranchCode == nil && req.Code == nil && req.Type == nil &&
		req.Address == nil && req.City == nil && req.State == nil && req.Pincode == nil && req.Active == nil {
		return nil, apperr.Validation("NO_FIELDS_TO_UPDATE", "at least one field must be provided")
	}

	if req.Name != nil {
		n := strings.TrimSpace(*req.Name)
		if len(n) < 2 || len(n) > 255 {
			return nil, apperr.Validation("INVALID_LOCATION_NAME", "name must be 2-255 characters")
		}
		req.Name = &n
	}
	if req.BranchCode != nil {
		bc := strings.ToUpper(strings.TrimSpace(*req.BranchCode))
		if len(bc) < 2 || len(bc) > 30 || !isValidCode(bc) {
			return nil, apperr.Validation("INVALID_BRANCH_CODE", "branch_code must be 2-30 alphanumeric/hyphen/underscore characters")
		}
		req.BranchCode = &bc
	}
	if req.Code != nil {
		c := strings.ToUpper(strings.TrimSpace(*req.Code))
		if len(c) < 1 || len(c) > 30 || !isValidCode(c) {
			return nil, apperr.Validation("INVALID_LOCATION_CODE", "code must be 1-30 alphanumeric/hyphen/underscore characters")
		}
		req.Code = &c
	}
	if req.Type != nil {
		t := strings.ToLower(strings.TrimSpace(*req.Type))
		switch t {
		case "godown", "factory", "office", "warehouse":
		default:
			return nil, apperr.Validation("INVALID_LOCATION_TYPE", "type must be godown, factory, office, or warehouse")
		}
		req.Type = &t
	}

	var updated *Location
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, actor.CompanyID); err != nil {
			return err
		}
		before, err := s.repo.GetLocationByID(ctx, tx, actor.CompanyID, locationID)
		if err != nil {
			return err
		}
		if before.IsDefault && req.Active != nil && !*req.Active {
			return apperr.Validation("CANNOT_DEACTIVATE_DEFAULT_LOCATION", "cannot deactivate the default godown")
		}
		if !before.Active && req.Active != nil && *req.Active {
			limits, err := billing.ResolveLimits(ctx, tx, actor.CompanyID)
			if err != nil {
				return err
			}
			if limits.MaxLocations != -1 {
				count, err := s.repo.CountActiveLocations(ctx, tx, actor.CompanyID)
				if err != nil {
					return err
				}
				if count >= int64(limits.MaxLocations) {
					return billing.LimitError("LOCATION", limits.Plan, limits.MaxLocations, int(count))
				}
			}
		}

		updated, err = s.repo.UpdateLocation(ctx, tx, actor.CompanyID, locationID, req)
		if err != nil {
			return err
		}
		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_location.update",
			EntityType: "company_location",
			EntityID:   fmt.Sprintf("%d", locationID),
			CompanyID:  &actor.CompanyID,
			Actor:      actor,
			Before:     audit.JSONOf(before),
			After:      audit.JSONOf(updated),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return updated, err
}
func (s *Service) CreateLocation(ctx context.Context, req CreateLocationRequest, actor auth.Actor, ip, ua string) (*Location, error) {
	if err := normalizeAndValidateStoreLocation(&req); err != nil {
		return nil, err
	}

	var loc *Location
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, actor.CompanyID); err != nil {
			return err
		}
		limits, err := billing.ResolveLimits(ctx, tx, actor.CompanyID)
		if err != nil {
			return err
		}
		if limits.MaxLocations != -1 {
			count, err := s.repo.CountActiveLocations(ctx, tx, actor.CompanyID)
			if err != nil {
				return err
			}
			if count >= int64(limits.MaxLocations) {
				return billing.LimitError("LOCATION", limits.Plan, limits.MaxLocations, int(count))
			}
		}

		loc, err = s.repo.CreateLocation(ctx, tx, actor.CompanyID, req)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_location.create",
			EntityType: "company_location",
			EntityID:   fmt.Sprintf("%d", loc.ID),
			CompanyID:  &actor.CompanyID,
			Actor:      actor,
			After:      audit.JSONOf(loc),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return loc, err
}

func (s *Service) ListRoles(ctx context.Context, actor auth.Actor) ([]*CompanyRole, error) {
	return s.repo.ListRoles(ctx, s.db.DBTX(), actor.CompanyID)
}

func (s *Service) CreateRole(ctx context.Context, req CreateRoleRequest, actor auth.Actor, ip, ua string) (*CompanyRole, error) {
	req.RoleName = strings.ToLower(strings.TrimSpace(req.RoleName))
	if len(req.RoleName) < 2 || len(req.RoleName) > 100 {
		return nil, apperr.Validation("INVALID_ROLE_NAME", "role_name must be 2-100 characters")
	}
	if req.RoleName == "owner" {
		return nil, ErrCannotAssignOwner
	}
	if err := validateStorePermissionsAllowed(req.Permissions, actor.Mask); err != nil {
		return nil, err
	}

	var created *CompanyRole
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		actorLevel, err := s.repo.GetActorRoleLevel(ctx, tx, actor.CompanyID, actor.UserID)
		if err != nil {
			return err
		}
		if req.RoleLevel <= actorLevel {
			return ErrInsufficientRoleLevel
		}

		created, err = s.repo.CreateRole(ctx, tx, actor.CompanyID, req.RoleName, req.RoleLevel, req.Description, req.Permissions, actor.UserID)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_role.create",
			EntityType: "company_role",
			EntityID:   created.RoleID.String(),
			CompanyID:  &actor.CompanyID,
			Actor:      actor,
			After:      audit.JSONOf(created),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return created, err
}

func (s *Service) UpdateRolePermissions(ctx context.Context, roleID uuid.UUID, req UpdateRolePermissionsRequest, actor auth.Actor, ip, ua string) (*CompanyRole, error) {
	if err := validateStorePermissionsAllowed(req.Permissions, actor.Mask); err != nil {
		return nil, err
	}

	var updated *CompanyRole
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		actorLevel, err := s.repo.GetActorRoleLevel(ctx, tx, actor.CompanyID, actor.UserID)
		if err != nil {
			return err
		}
		before, err := s.repo.GetRoleByID(ctx, tx, actor.CompanyID, roleID)
		if err != nil {
			return err
		}
		if before.IsSystemRole {
			return ErrSystemRoleImmutable
		}
		if before.RoleLevel <= actorLevel {
			return ErrInsufficientRoleLevel
		}

		updated, err = s.repo.ReplaceRolePermissions(ctx, tx, actor.CompanyID, roleID, req.Permissions, actor.UserID)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_role.update_permissions",
			EntityType: "company_role",
			EntityID:   roleID.String(),
			CompanyID:  &actor.CompanyID,
			Actor:      actor,
			Before:     audit.JSONOf(before),
			After:      audit.JSONOf(updated),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return updated, err
}

func (s *Service) ListEmployees(
	ctx context.Context,
	actor auth.Actor,
	status string,
	search string,
) ([]*Employee, error) {

	employees, err := s.repo.ListEmployees(
		ctx,
		s.db.DBTX(),
		actor.CompanyID,
		status,
	)
	if err != nil {
		return nil, err
	}

	search = strings.ToLower(strings.TrimSpace(search))
	if search == "" {
		return employees, nil
	}

	// Names and phone numbers are encrypted, so search their
	// decrypted values after retrieving the company employees.
	digits := strings.NewReplacer(
		"+", "",
		" ", "",
		"-", "",
		"(", "",
		")", "",
	).Replace(search)

	filtered := make([]*Employee, 0)

	for _, emp := range employees {
		name := strings.ToLower(emp.FullName)
		username := strings.ToLower(emp.Username)
		phoneNumber := strings.ToLower(emp.Phone)

		normalizedPhone := strings.NewReplacer(
			"+", "",
			" ", "",
			"-", "",
			"(", "",
			")", "",
		).Replace(phoneNumber)

		if strings.Contains(name, search) ||
			strings.Contains(username, search) ||
			strings.Contains(phoneNumber, search) ||
			(digits != "" && strings.Contains(normalizedPhone, digits)) {

			filtered = append(filtered, emp)
		}
	}

	return filtered, nil
}
func (s *Service) CreateEmployee(ctx context.Context, req CreateEmployeeRequest, actor auth.Actor, ip, ua string) (*Employee, error) {
	if err := validateCreateEmployee(&req); err != nil {
		return nil, err
	}

	fnSealed, err := s.crypto.Encrypt([]byte(req.FullName), "full_name")
	if err != nil {
		return nil, apperr.Internal(err)
	}
	phSealed, err := s.crypto.Encrypt([]byte(req.Phone), "phone")
	if err != nil {
		return nil, apperr.Internal(err)
	}
	phoneHash := s.crypto.Hash([]byte(req.Phone))

	var passHash string
	if req.Password != "" {
		passHash, err = auth.HashPassword(req.Password)
		if err != nil {
			return nil, err
		}
	}

	var emp *Employee
	err = s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, actor.CompanyID); err != nil {
			return err
		}

		limits, err := billing.ResolveLimits(ctx, tx, actor.CompanyID)
		if err != nil {
			return err
		}
		if limits.MaxUsers != -1 {
			count, err := s.repo.CountActiveEmployees(ctx, tx, actor.CompanyID)
			if err != nil {
				return err
			}
			if count >= int64(limits.MaxUsers) {
				return billing.LimitError("USER", limits.Plan, limits.MaxUsers, int(count))
			}
		}

		actorLevel, err := s.repo.GetActorRoleLevel(ctx, tx, actor.CompanyID, actor.UserID)
		if err != nil {
			return err
		}
		role, err := s.repo.GetRoleByID(ctx, tx, actor.CompanyID, req.RoleID)
		if err != nil {
			return err
		}
		if role.RoleName == "owner" {
			return ErrCannotAssignOwner
		}
		if actorLevel > 0 && role.RoleLevel <= actorLevel {
			return ErrInsufficientRoleLevel
		}

		if err := s.validateEmployeeLocationScope(ctx, tx, actor, req.LocationScope, req.PrimaryLocationID, req.LocationGrants); err != nil {
			return err
		}

		userID, _, err := s.repo.GetOrCreateCompanyUser(ctx, tx, CreateUserParams{
			Username:          req.Username,
			FullName:          req.FullName,
			FullNameEncrypted: fnSealed.Ciphertext,
			FullNameDEK:       fnSealed.WrappedDEK,
			FullNameKeyID:     fnSealed.KeyID,
			PhoneHash:         phoneHash,
			PhoneEncrypted:    phSealed.Ciphertext,
			PhoneDEK:          phSealed.WrappedDEK,
			PhoneKeyID:        phSealed.KeyID,
			PasswordHash:      passHash,
		})
		if err != nil {
			return err
		}

		if err := s.repo.CreateEmployee(
			ctx, tx, actor.CompanyID, userID, req.RoleID,
			req.EmployeeCode, req.PrimaryLocationID, req.LocationScope, req.LocationGrants, actor.UserID,
		); err != nil {
			return err
		}

		emp, err = s.repo.GetEmployee(ctx, tx, actor.CompanyID, userID)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_user.create",
			EntityType: "company_user",
			EntityID:   userID.String(),
			CompanyID:  &actor.CompanyID,
			Actor:      actor,
			After:      audit.JSONOf(employeeAuditView(emp)),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return emp, err
}

func (s *Service) UpdateEmployee(ctx context.Context, targetUserID uuid.UUID, req UpdateEmployeeRequest, actor auth.Actor, ip, ua string) (*Employee, error) {
	if req.Username == nil && req.FullName == nil && req.Phone == nil &&
		req.RoleID == nil && req.EmployeeCode == nil && req.IsActive == nil &&
		req.PrimaryLocationID == nil && req.LocationScope == nil && req.LocationGrants == nil {
		return nil, apperr.Validation("NO_FIELDS_TO_UPDATE", "at least one field must be provided")
	}
	if req.IsActive != nil && !*req.IsActive && targetUserID == actor.UserID {
		return nil, ErrCannotDeactivateSelf
	}

	var userUpd UpdateUserParams
	editingIdentity := false

	if req.Username != nil {
		u := strings.TrimSpace(*req.Username)
		if len(u) < 3 || len(u) > 100 {
			return nil, apperr.Validation("INVALID_USERNAME", "username must be 3-100 characters")
		}
		userUpd.Username = &u
		editingIdentity = true
	}
	if req.FullName != nil {
		fn := strings.TrimSpace(*req.FullName)
		if len(fn) < 1 || len(fn) > 255 {
			return nil, apperr.Validation("INVALID_FULL_NAME", "full_name must be 1-255 characters")
		}
		fnSealed, err := s.crypto.Encrypt([]byte(fn), "full_name")
		if err != nil {
			return nil, apperr.Internal(err)
		}
		userUpd.FullName = &fn
		userUpd.FullNameEncrypted = fnSealed.Ciphertext
		userUpd.FullNameDEK = &fnSealed.WrappedDEK
		userUpd.FullNameKeyID = &fnSealed.KeyID
		editingIdentity = true
	}
	if req.Phone != nil {
		rawPhone := strings.TrimSpace(*req.Phone)
		normalized, ok := phone.NormalizeIndiaMobile(rawPhone)
		if !ok {
			return nil, apperr.Validation("INVALID_PHONE", "phone must be a valid India mobile number")
		}
		phSealed, err := s.crypto.Encrypt([]byte(normalized), "phone")
		if err != nil {
			return nil, apperr.Internal(err)
		}
		phHash := s.crypto.Hash([]byte(normalized))
		userUpd.PhoneHash = &phHash
		userUpd.PhoneEncrypted = phSealed.Ciphertext
		userUpd.PhoneDEK = &phSealed.WrappedDEK
		userUpd.PhoneKeyID = &phSealed.KeyID
		editingIdentity = true
	}

	var after *Employee
	err := s.db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := s.repo.LockCompany(ctx, tx, actor.CompanyID); err != nil {
			return err
		}
		actorLevel, err := s.repo.GetActorRoleLevel(ctx, tx, actor.CompanyID, actor.UserID)
		if err != nil {
			return err
		}
		before, err := s.repo.GetEmployee(ctx, tx, actor.CompanyID, targetUserID)
		if err != nil {
			return err
		}
		if before.RoleName == "owner" && targetUserID != actor.UserID {
			return ErrInsufficientRoleLevel
		}
		if actorLevel > 0 && before.RoleLevel <= actorLevel && targetUserID != actor.UserID {
			return ErrInsufficientRoleLevel
		}

		if editingIdentity {
			companyCount, err := s.repo.CountUserActiveCompanies(ctx, tx, targetUserID)
			if err != nil {
				return err
			}
			if companyCount > 1 {
				return apperr.Forbidden(
					"USER_MULTI_COMPANY_EDIT_BLOCK",
					"cannot change username, name, or phone of a user belonging to multiple companies",
				)
			}
			if err := s.repo.UpdateCompanyUser(ctx, tx, targetUserID, userUpd); err != nil {
				return err
			}
		}

		if req.RoleID != nil {
			newRole, err := s.repo.GetRoleByID(ctx, tx, actor.CompanyID, *req.RoleID)
			if err != nil {
				return err
			}
			if newRole.RoleName == "owner" && before.RoleName != "owner" {
				return ErrCannotAssignOwner
			}
			if before.RoleName == "owner" && newRole.RoleName != "owner" {
				return ErrCannotAssignOwner
			}
			if actorLevel > 0 && newRole.RoleLevel <= actorLevel {
				return ErrInsufficientRoleLevel
			}
		}

		// Re-check user limit if reactivating an inactive employee.
		if req.IsActive != nil && *req.IsActive && !before.IsActive {
			limits, err := billing.ResolveLimits(ctx, tx, actor.CompanyID)
			if err != nil {
				return err
			}
			if limits.MaxUsers != -1 {
				count, err := s.repo.CountActiveEmployees(ctx, tx, actor.CompanyID)
				if err != nil {
					return err
				}
				if count >= int64(limits.MaxUsers) {
					return billing.LimitError("USER", limits.Plan, limits.MaxUsers, int(count))
				}
			}
		}

		effectiveScope := before.LocationScope
		if req.LocationScope != nil {
			effectiveScope = *req.LocationScope
		}
		effectivePrimary := before.PrimaryLocationID
		if req.PrimaryLocationID != nil {
			effectivePrimary = req.PrimaryLocationID
		}
		effectiveGrants := before.LocationGrants
		if req.LocationGrants != nil {
			effectiveGrants = req.LocationGrants
		}
		if req.LocationScope != nil || req.PrimaryLocationID != nil || req.LocationGrants != nil {
			if err := s.validateEmployeeLocationScope(ctx, tx, actor, effectiveScope, effectivePrimary, effectiveGrants); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `
			UPDATE company_employees SET
				role_id               = COALESCE($3, role_id),
				employee_code         = COALESCE($4, employee_code),
				is_active             = COALESCE($5, is_active),
				primary_location_id   = COALESCE($6, primary_location_id),
				location_access_scope = COALESCE($7, location_access_scope),
				updated_at            = now()
			WHERE company_id = $1 AND user_id = $2
		`, actor.CompanyID, targetUserID, req.RoleID, req.EmployeeCode, req.IsActive, req.PrimaryLocationID, req.LocationScope); err != nil {
			return fmt.Errorf("update company_employee: %w", err)
		}

		if effectiveScope == "selected" && (req.LocationGrants != nil || req.LocationScope != nil) {
			if err := s.repo.ReplaceLocationGrants(ctx, tx, actor.CompanyID, targetUserID, effectiveGrants, actor.UserID); err != nil {
				return err
			}
		} else if req.LocationScope != nil && *req.LocationScope != "selected" {
			if err := s.repo.ReplaceLocationGrants(ctx, tx, actor.CompanyID, targetUserID, nil, actor.UserID); err != nil {
				return err
			}
		}

		if req.IsActive != nil && !*req.IsActive {
			if _, err := tx.Exec(ctx, `
				UPDATE device_sessions SET revoked_at = now()
				WHERE company_id = $1 AND user_id = $2 AND revoked_at IS NULL
			`, actor.CompanyID, targetUserID); err != nil {
				return err
			}
		}

		after, err = s.repo.GetEmployee(ctx, tx, actor.CompanyID, targetUserID)
		if err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_user.update",
			EntityType: "company_user",
			EntityID:   targetUserID.String(),
			CompanyID:  &actor.CompanyID,
			Actor:      actor,
			Before:     audit.JSONOf(employeeAuditView(before)),
			After:      audit.JSONOf(employeeAuditView(after)),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
	return after, err
}


// reset the password of a lower-ranked employee in the SAME company, provided the
// target user does not belong to multiple companies.
func (s *Service) ResetEmployeePassword(
	ctx context.Context,
	targetUserID uuid.UUID,
	req ResetEmployeePasswordRequest,
	actor auth.Actor,
	ip, ua string,
) error {
	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		return err
	}
	mustChange := true
	if req.MustChangePassword != nil {
		mustChange = *req.MustChangePassword
	}

	return s.db.WithTx(ctx, func(tx pgx.Tx) error {
		actorLevel, err := s.repo.GetActorRoleLevel(ctx, tx, actor.CompanyID, actor.UserID)
		if err != nil {
			return err
		}
		target, err := s.repo.GetEmployee(ctx, tx, actor.CompanyID, targetUserID)
		if err != nil {
			return err
		}
		if target.RoleName == "owner" {
			return apperr.Forbidden("OWNER_RESET_PLATFORM_ONLY", "company owner password can only be reset by platform admin")
		}
		if target.RoleLevel <= actorLevel {
			return ErrInsufficientRoleLevel
		}

		companyCount, err := s.repo.CountUserActiveCompanies(ctx, tx, targetUserID)
		if err != nil {
			return err
		}
		if companyCount > 1 {
			return ErrUserMultiCompanyResetBlock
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
		`, targetUserID, newHash, mustChange); err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `
			UPDATE device_sessions SET revoked_at = now()
			WHERE user_id = $1 AND revoked_at IS NULL
		`, targetUserID); err != nil {
			return err
		}

		return s.audit.Log(ctx, tx, audit.Entry{
			Action:     "store_user.password_reset",
			EntityType: "company_user",
			EntityID:   targetUserID.String(),
			CompanyID:  &actor.CompanyID,
			Actor:      actor,
			After:      audit.JSONOf(map[string]any{"must_change_password": mustChange}),
			IPAddress:  ip,
			UserAgent:  ua,
		})
	})
}

func (s *Service) validateEmployeeLocationScope(
	ctx context.Context,
	tx pgx.Tx,
	actor auth.Actor,
	scope string,
	primaryLocID *int64,
	grants []LocationGrant,
) error {
	switch scope {
	case "all":
		if actor.LocationScope != "all" {
			return apperr.Forbidden("LOCATION_SCOPE_ESCALATION", "cannot grant 'all' location scope without holding 'all' scope yourself")
		}
	case "primary":
		if primaryLocID == nil || *primaryLocID <= 0 {
			return apperr.Validation("MISSING_PRIMARY_LOCATION", "primary_location_id is required for primary scope")
		}
	case "selected":
		if len(grants) == 0 {
			return apperr.Validation("MISSING_LOCATION_GRANTS", "location_grants is required for selected scope")
		}
		for _, g := range grants {
			if g.AccessLevel != "view" && g.AccessLevel != "manage" {
				return apperr.Validation("INVALID_ACCESS_LEVEL", "access_level must be view or manage")
			}
			if err := s.repo.ValidateActiveLocation(ctx, tx, actor.CompanyID, g.LocationID); err != nil {
				return err
			}
		}
	default:
		return apperr.Validation("INVALID_LOCATION_SCOPE", "location_access_scope must be all, primary, or selected")
	}

	if primaryLocID != nil && *primaryLocID > 0 {
		if err := s.repo.ValidateActiveLocation(ctx, tx, actor.CompanyID, *primaryLocID); err != nil {
			return err
		}
	}
	return nil
}

func validateCreateEmployee(req *CreateEmployeeRequest) error {
	req.Username = strings.TrimSpace(req.Username)
	req.FullName = strings.TrimSpace(req.FullName)
	req.Phone = strings.TrimSpace(req.Phone)
	if req.Username != "" && (len(req.Username) < 3 || len(req.Username) > 100) {
		return apperr.Validation("INVALID_USERNAME", "username must be 3-100 characters")
	}
	if len(req.FullName) < 1 || len(req.FullName) > 255 {
		return apperr.Validation("INVALID_FULL_NAME", "full_name must be 1-255 characters")
	}
	normalized, ok := phone.NormalizeIndiaMobile(req.Phone)
	if !ok {
		return apperr.Validation("INVALID_PHONE", "phone must be a valid India mobile number")
	}
	req.Phone = normalized
	if req.RoleID == uuid.Nil {
		return apperr.Validation("MISSING_ROLE_ID", "role_id is required")
	}
	if req.Password != "" {
		if err := auth.ValidatePasswordStrength(req.Password); err != nil {
			return err
		}
	}
	if req.LocationScope == "" {
		if req.PrimaryLocationID != nil {
			req.LocationScope = "primary"
		} else if len(req.LocationGrants) > 0 {
			req.LocationScope = "selected"
		} else {
			req.LocationScope = "all"
		}
	}
	return nil
}

func validateStorePermissionsAllowed(perms []string, actorMask auth.Mask) error {
	for _, p := range perms {
		if !strings.HasPrefix(p, "store.") {
			return ErrPermissionEscalation
		}
		bit, ok := auth.PermFromName(p)
		if !ok {
			return apperr.Validation("UNKNOWN_PERMISSION", fmt.Sprintf("unknown permission %q", p))
		}
		if !actorMask.Has(bit) {
			return ErrPermissionEscalation
		}
	}
	return nil
}

func normalizeAndValidateStoreLocation(req *CreateLocationRequest) error {
	req.Name = strings.TrimSpace(req.Name)
	if len(req.Name) < 2 || len(req.Name) > 255 {
		return apperr.Validation("INVALID_LOCATION_NAME", "name must be 2-255 characters")
	}
	req.BranchCode = strings.ToUpper(strings.TrimSpace(req.BranchCode))
	if len(req.BranchCode) < 2 || len(req.BranchCode) > 30 || !isValidCode(req.BranchCode) {
		return apperr.Validation("INVALID_BRANCH_CODE", "branch_code must be 2-30 alphanumeric/hyphen/underscore characters")
	}
	req.Code = strings.ToUpper(strings.TrimSpace(req.Code))
	if len(req.Code) < 1 || len(req.Code) > 30 || !isValidCode(req.Code) {
		return apperr.Validation("INVALID_LOCATION_CODE", "code must be 1-30 alphanumeric/hyphen/underscore characters")
	}
	if req.Type == "" {
		req.Type = "godown"
	}
	switch req.Type {
	case "godown", "factory", "office", "warehouse":
	default:
		return apperr.Validation("INVALID_LOCATION_TYPE", "type must be godown, factory, office, or warehouse")
	}
	return nil
}

func isValidCode(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func employeeAuditView(e *Employee) map[string]any {
	if e == nil {
		return nil
	}
	return map[string]any{
		"user_id":               e.UserID,
		"company_id":            e.CompanyID,
		"username":              e.Username,
		"role_id":               e.RoleID,
		"role_name":             e.RoleName,
		"primary_location_id":   e.PrimaryLocationID,
		"location_access_scope": e.LocationScope,
		"location_grants":       e.LocationGrants,
		"is_active":             e.IsActive,
	}
}
func (s *Service) SetLedger(l *ledger.Service) {
    s.ledgerSvc = l
}