package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/bhavikachhabra/mr-store-manager/internal/apperr"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/crypto"
	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type Repository struct {
	crypto *crypto.Manager
}

func NewRepository(cm *crypto.Manager) *Repository {
	return &Repository{crypto: cm}
}

func (r *Repository) LockCompany(ctx context.Context, tx pgx.Tx, companyID int64) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, 1)`, companyID); err != nil {
		return fmt.Errorf("lock company: %w", err)
	}
	return nil
}

func (r *Repository) CountActiveEmployees(ctx context.Context, q db.DBTX, companyID int64) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `
		SELECT count(*) FROM company_employees
		WHERE company_id = $1 AND is_active = true
	`, companyID).Scan(&n)
	return n, err
}

func (r *Repository) CountActiveLocations(ctx context.Context, q db.DBTX, companyID int64) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `
		SELECT count(*) FROM company_locations
		WHERE company_id = $1 AND active = true
	`, companyID).Scan(&n)
	return n, err
}

func (r *Repository) CountUserActiveCompanies(ctx context.Context, q db.DBTX, userID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `
		SELECT count(*) FROM company_employees
		WHERE user_id = $1 AND is_active = true
	`, userID).Scan(&n)
	return n, err
}

func (r *Repository) GetActorRoleLevel(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID) (int, error) {
	var level int
	err := q.QueryRow(ctx, `
		SELECT cr.role_level
		FROM company_employees ce
		JOIN company_roles cr ON cr.role_id = ce.role_id
		WHERE ce.company_id = $1 AND ce.user_id = $2 AND ce.is_active = true
	`, companyID, userID).Scan(&level)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrUserNotFound
	}
	return level, err
}

func (r *Repository) GetRoleByID(ctx context.Context, q db.DBTX, companyID int64, roleID uuid.UUID) (*CompanyRole, error) {
	var role CompanyRole
	err := q.QueryRow(ctx, `
		SELECT role_id, company_id, role_name, role_level, is_system_role, description, created_at, updated_at
		FROM company_roles
		WHERE company_id = $1 AND role_id = $2
	`, companyID, roleID).Scan(
		&role.RoleID, &role.CompanyID, &role.RoleName, &role.RoleLevel,
		&role.IsSystemRole, &role.Description, &role.CreatedAt, &role.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRoleNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get company role: %w", err)
	}
	perms, err := r.listRolePermissionNames(ctx, q, role.RoleID)
	if err != nil {
		return nil, err
	}
	role.Permissions = perms
	return &role, nil
}

func (r *Repository) ListRoles(ctx context.Context, q db.DBTX, companyID int64) ([]*CompanyRole, error) {
	rows, err := q.Query(ctx, `
		SELECT role_id, company_id, role_name, role_level, is_system_role, description, created_at, updated_at
		FROM company_roles
		WHERE company_id = $1
		ORDER BY role_level ASC, role_name ASC
	`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list company roles: %w", err)
	}
	defer rows.Close()

	out := []*CompanyRole{}
	for rows.Next() {
		var role CompanyRole
		if err := rows.Scan(
			&role.RoleID, &role.CompanyID, &role.RoleName, &role.RoleLevel,
			&role.IsSystemRole, &role.Description, &role.CreatedAt, &role.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan company role: %w", err)
		}
		out = append(out, &role)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(out) > 0 {
		roleIDs := make([]uuid.UUID, len(out))
		byID := make(map[uuid.UUID]*CompanyRole, len(out))
		for i, role := range out {
			roleIDs[i] = role.RoleID
			role.Permissions = []string{}
			byID[role.RoleID] = role
		}
		pRows, err := q.Query(ctx, `
			SELECT crp.role_id, p.permission_name
			FROM company_role_permissions crp
			JOIN permissions p ON p.permission_id = crp.permission_id
			WHERE crp.role_id = ANY($1::uuid[])
			ORDER BY p.bit_index ASC
		`, roleIDs)
		if err != nil {
			return nil, fmt.Errorf("batch list role permissions: %w", err)
		}
		defer pRows.Close()
		for pRows.Next() {
			var rid uuid.UUID
			var pname string
			if err := pRows.Scan(&rid, &pname); err != nil {
				return nil, err
			}
			if rObj, ok := byID[rid]; ok {
				rObj.Permissions = append(rObj.Permissions, pname)
			}
		}
		if err := pRows.Err(); err != nil {
			return nil, err
		}
	}

	return out, nil
}

func (r *Repository) CreateRole(ctx context.Context, tx pgx.Tx, companyID int64, name string, level int, desc *string, perms []string, grantedBy uuid.UUID) (*CompanyRole, error) {
	var roleID uuid.UUID
	err := tx.QueryRow(ctx, `
		INSERT INTO company_roles (company_id, role_name, role_level, is_system_role, description)
		VALUES ($1, $2, $3, false, $4)
		RETURNING role_id
	`, companyID, name, level, desc).Scan(&roleID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrRoleDuplicate
		}
		return nil, fmt.Errorf("insert company_role: %w", err)
	}
	if err := r.replaceRolePermissions(ctx, tx, roleID, perms, grantedBy); err != nil {
		return nil, err
	}
	return r.GetRoleByID(ctx, tx, companyID, roleID)
}

func (r *Repository) ReplaceRolePermissions(ctx context.Context, tx pgx.Tx, companyID int64, roleID uuid.UUID, perms []string, grantedBy uuid.UUID) (*CompanyRole, error) {
	if err := r.replaceRolePermissions(ctx, tx, roleID, perms, grantedBy); err != nil {
		return nil, err
	}
	_, _ = tx.Exec(ctx, `UPDATE company_roles SET updated_at = now() WHERE role_id = $1`, roleID)
	return r.GetRoleByID(ctx, tx, companyID, roleID)
}

func (r *Repository) replaceRolePermissions(ctx context.Context, tx pgx.Tx, roleID uuid.UUID, perms []string, grantedBy uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM company_role_permissions WHERE role_id = $1`, roleID); err != nil {
		return fmt.Errorf("clear role permissions: %w", err)
	}
	if len(perms) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO company_role_permissions (role_id, permission_id, granted_by)
		SELECT $1, p.permission_id, $3
		FROM permissions p
		WHERE p.permission_name = ANY($2::text[])
		ON CONFLICT DO NOTHING
	`, roleID, perms, grantedBy)
	if err != nil {
		return fmt.Errorf("insert role permissions: %w", err)
	}
	return nil
}

func (r *Repository) listRolePermissionNames(ctx context.Context, q db.DBTX, roleID uuid.UUID) ([]string, error) {
	rows, err := q.Query(ctx, `
		SELECT p.permission_name
		FROM company_role_permissions crp
		JOIN permissions p ON p.permission_id = crp.permission_id
		WHERE crp.role_id = $1
		ORDER BY p.bit_index ASC
	`, roleID)
	if err != nil {
		return nil, fmt.Errorf("list role permission names: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

type CreateUserParams struct {
	Username          string
	FullName          string
	FullNameEncrypted []byte
	FullNameDEK       string
	FullNameKeyID     uuid.UUID
	PhoneHash         string
	PhoneEncrypted    []byte
	PhoneDEK          string
	PhoneKeyID        uuid.UUID
	PasswordHash      string
}

func (r *Repository) GetOrCreateCompanyUser(ctx context.Context, tx pgx.Tx, p CreateUserParams) (uuid.UUID, bool, error) {
	var existingID uuid.UUID
	var existingUsername string
	err := tx.QueryRow(ctx, `
		SELECT user_id, username FROM company_users WHERE phone_hash = $1
	`, p.PhoneHash).Scan(&existingID, &existingUsername)
	if err == nil {
		if p.Username != "" && p.Username != existingUsername {
			return uuid.Nil, false, ErrUsernameMismatch
		}
		return existingID, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, fmt.Errorf("lookup company_user: %w", err)
	}

	if p.Username == "" {
		return uuid.Nil, false, ErrUsernameRequired
	}
	if p.PasswordHash == "" {
		return uuid.Nil, false, ErrPasswordRequired
	}

	var insertedID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO company_users (
			username, full_name,
			full_name_encrypted, full_name_encrypted_dek, full_name_key_id,
			phone_hash, phone_encrypted, phone_encrypted_dek, phone_key_id,
			password_hash, password_updated_at, must_change_password
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now(),true)
		RETURNING user_id
	`,
		p.Username, p.FullName,
		p.FullNameEncrypted, p.FullNameDEK, p.FullNameKeyID,
		p.PhoneHash, p.PhoneEncrypted, p.PhoneDEK, p.PhoneKeyID,
		p.PasswordHash,
	).Scan(&insertedID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			strings.Contains(pgErr.ConstraintName, "username") {
			return uuid.Nil, false, ErrUsernameTaken
		}
		return uuid.Nil, false, fmt.Errorf("insert company_user: %w", err)
	}
	return insertedID, true, nil
}

func (r *Repository) CreateEmployee(
	ctx context.Context,
	tx pgx.Tx,
	companyID int64,
	userID, roleID uuid.UUID,
	empCode *string,
	primaryLocID *int64,
	scope string,
	grants []LocationGrant,
	grantedBy uuid.UUID,
) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO company_employees (
			company_id, user_id, role_id, employee_code, primary_location_id, location_access_scope
		) VALUES ($1,$2,$3,$4,$5,$6)
	`, companyID, userID, roleID, empCode, primaryLocID, scope)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrEmployeeAlreadyExists
		}
		return fmt.Errorf("insert company_employee: %w", err)
	}
	if scope == "selected" {
		return r.ReplaceLocationGrants(ctx, tx, companyID, userID, grants, grantedBy)
	}
	return nil
}

func (r *Repository) ReplaceLocationGrants(ctx context.Context, tx pgx.Tx, companyID int64, userID uuid.UUID, grants []LocationGrant, grantedBy uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		DELETE FROM employee_location_access WHERE company_id = $1 AND user_id = $2
	`, companyID, userID); err != nil {
		return fmt.Errorf("clear employee_location_access: %w", err)
	}
	for _, g := range grants {
		if _, err := tx.Exec(ctx, `
			INSERT INTO employee_location_access (company_id, user_id, location_id, access_level, granted_by)
			VALUES ($1,$2,$3,$4,$5)
		`, companyID, userID, g.LocationID, g.AccessLevel, grantedBy); err != nil {
			return fmt.Errorf("insert employee_location_access: %w", err)
		}
	}
	return nil
}

func (r *Repository) GetEmployee(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID) (*Employee, error) {
	row := q.QueryRow(ctx, `
		SELECT ce.user_id, ce.company_id, u.username, u.full_name,
		       u.full_name_encrypted, u.full_name_encrypted_dek, u.full_name_key_id,
		       u.phone_encrypted, u.phone_encrypted_dek, u.phone_key_id,
		       cr.role_id, cr.role_name, cr.role_level,
		       ce.employee_code, ce.primary_location_id, ce.location_access_scope,
		       ce.is_active, ce.joined_at, u.last_login
		FROM company_employees ce
		JOIN company_users u ON u.user_id = ce.user_id
		JOIN company_roles cr ON cr.role_id = ce.role_id
		WHERE ce.company_id = $1 AND ce.user_id = $2
	`, companyID, userID)

	emp, err := r.scanEmployee(row)
	if err != nil {
		return nil, err
	}
	if emp.LocationScope == "selected" {
		grants, err := r.listLocationGrants(ctx, q, companyID, userID)
		if err != nil {
			return nil, err
		}
		emp.LocationGrants = grants
	}
	return emp, nil
}

func (r *Repository) ListEmployees(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	status string,
) ([]*Employee, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = "active"
	}

	switch status {
	case "active", "inactive", "all":
	default:
		return nil, fmt.Errorf("invalid employee status: %s", status)
	}

	rows, err := q.Query(ctx, `
		SELECT
			ce.user_id,
			ce.company_id,
			u.username,
			u.full_name,
			u.full_name_encrypted,
			u.full_name_encrypted_dek,
			u.full_name_key_id,
			u.phone_encrypted,
			u.phone_encrypted_dek,
			u.phone_key_id,
			cr.role_id,
			cr.role_name,
			cr.role_level,
			ce.employee_code,
			ce.primary_location_id,
			ce.location_access_scope,
			ce.is_active,
			ce.joined_at,
			u.last_login
		FROM company_employees ce
		JOIN company_users u
			ON u.user_id = ce.user_id
		JOIN company_roles cr
			ON cr.role_id = ce.role_id
		WHERE ce.company_id = $1
		  AND (
				$2 = 'all'
				OR ($2 = 'active' AND ce.is_active = true)
				OR ($2 = 'inactive' AND ce.is_active = false)
		  )
		ORDER BY
			cr.role_level ASC,
			ce.joined_at ASC
	`, companyID, status)
	if err != nil {
		return nil, fmt.Errorf("list employees: %w", err)
	}
	defer rows.Close()

	out := make([]*Employee, 0)

	for rows.Next() {
		emp, err := r.scanEmployee(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, emp)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate employees: %w", err)
	}

	var selectedUserIDs []uuid.UUID
	empByID := make(map[uuid.UUID]*Employee)
	for _, emp := range out {
		if emp.LocationScope == "selected" {
			emp.LocationGrants = []LocationGrant{}
			selectedUserIDs = append(selectedUserIDs, emp.UserID)
			empByID[emp.UserID] = emp
		}
	}
	if len(selectedUserIDs) > 0 {
		gRows, err := q.Query(ctx, `
			SELECT user_id, location_id, access_level
			FROM employee_location_access
			WHERE company_id = $1 AND user_id = ANY($2::uuid[])
			ORDER BY location_id ASC
		`, companyID, selectedUserIDs)
		if err != nil {
			return nil, fmt.Errorf("batch list location grants: %w", err)
		}
		defer gRows.Close()
		for gRows.Next() {
			var uid uuid.UUID
			var g LocationGrant
			if err := gRows.Scan(&uid, &g.LocationID, &g.AccessLevel); err != nil {
				return nil, err
			}
			if emp, ok := empByID[uid]; ok {
				emp.LocationGrants = append(emp.LocationGrants, g)
			}
		}
		if err := gRows.Err(); err != nil {
			return nil, err
		}
	}

	return out, nil
}

func (r *Repository) listLocationGrants(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID) ([]LocationGrant, error) {
	rows, err := q.Query(ctx, `
		SELECT location_id, access_level
		FROM employee_location_access
		WHERE company_id = $1 AND user_id = $2
		ORDER BY location_id ASC
	`, companyID, userID)
	if err != nil {
		return nil, fmt.Errorf("list location grants: %w", err)
	}
	defer rows.Close()
	out := []LocationGrant{}
	for rows.Next() {
		var g LocationGrant
		if err := rows.Scan(&g.LocationID, &g.AccessLevel); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r *Repository) ValidateActiveLocation(ctx context.Context, q db.DBTX, companyID, locationID int64) error {
	var ok bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM company_locations
			WHERE id = $1 AND company_id = $2 AND active = true
		)
	`, locationID, companyID).Scan(&ok)
	if err != nil {
		return fmt.Errorf("validate location: %w", err)
	}
	if !ok {
		return ErrLocationNotFound
	}
	return nil
}

func (r *Repository) ListLocations(ctx context.Context, q db.DBTX, companyID int64) ([]*Location, error) {
	rows, err := q.Query(ctx, `
		SELECT id, company_id, name, branch_code, code, type, address, city, state, pincode,
		       is_default, active, created_at, updated_at
		FROM company_locations
		WHERE company_id = $1 AND active = true
		ORDER BY is_default DESC, branch_code ASC, code ASC
	`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list store locations: %w", err)
	}
	defer rows.Close()
	out := []*Location{}
	for rows.Next() {
		l, err := scanStoreLocation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *Repository) ListAccessibleLocations(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID, scope string, primaryLocID int64) ([]*AccessibleLocation, error) {
	switch scope {
	case "all":
		locs, err := r.ListLocations(ctx, q, companyID)
		if err != nil {
			return nil, err
		}
		out := make([]*AccessibleLocation, len(locs))
		for i, l := range locs {
			out[i] = &AccessibleLocation{Location: *l, AccessLevel: "manage"}
		}
		return out, nil

	case "primary":
		if primaryLocID <= 0 {
			return []*AccessibleLocation{}, nil
		}
		row := q.QueryRow(ctx, `
			SELECT id, company_id, name, branch_code, code, type, address, city, state, pincode,
			       is_default, active, created_at, updated_at
			FROM company_locations
			WHERE id = $1 AND company_id = $2 AND active = true
		`, primaryLocID, companyID)
		l, err := scanStoreLocation(row)
		if errors.Is(err, ErrLocationNotFound) {
			return []*AccessibleLocation{}, nil
		}
		if err != nil {
			return nil, err
		}
		return []*AccessibleLocation{{Location: *l, AccessLevel: "manage"}}, nil

	case "selected":
		rows, err := q.Query(ctx, `
			SELECT cl.id, cl.company_id, cl.name, cl.branch_code, cl.code, cl.type,
			       cl.address, cl.city, cl.state, cl.pincode,
			       cl.is_default, cl.active, cl.created_at, cl.updated_at,
			       ela.access_level
			FROM employee_location_access ela
			JOIN company_locations cl ON cl.id = ela.location_id
			WHERE ela.company_id = $1 AND ela.user_id = $2 AND cl.active = true
			ORDER BY cl.is_default DESC, cl.branch_code ASC, cl.code ASC
		`, companyID, userID)
		if err != nil {
			return nil, fmt.Errorf("list accessible locations: %w", err)
		}
		defer rows.Close()
		out := []*AccessibleLocation{}
		for rows.Next() {
			var l Location
			var lvl string
			if err := rows.Scan(
				&l.ID, &l.CompanyID, &l.Name, &l.BranchCode, &l.Code, &l.Type,
				&l.Address, &l.City, &l.State, &l.Pincode,
				&l.IsDefault, &l.Active, &l.CreatedAt, &l.UpdatedAt,
				&lvl,
			); err != nil {
				return nil, fmt.Errorf("scan accessible location: %w", err)
			}
			out = append(out, &AccessibleLocation{Location: l, AccessLevel: lvl})
		}
		return out, rows.Err()
	}
	return []*AccessibleLocation{}, nil
}

func (r *Repository) CreateLocation(ctx context.Context, tx pgx.Tx, companyID int64, req CreateLocationRequest) (*Location, error) {
	var id int64
	err := tx.QueryRow(ctx, `
		INSERT INTO company_locations (company_id, name, branch_code, code, type, address, city, state, pincode, is_default, active)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,false,true)
		RETURNING id
	`, companyID, req.Name, req.BranchCode, req.Code, req.Type, req.Address, req.City, req.State, req.Pincode).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "P0001" {
				return nil, ErrLocationLimitReached
			}
			if pgErr.Code == "23505" {
				if strings.Contains(pgErr.ConstraintName, "branch_code") {
					return nil, ErrLocationDuplicateCode
				}
				if strings.Contains(pgErr.ConstraintName, "name") {
					return nil, ErrLocationDuplicateName
				}
			}
		}
		return nil, fmt.Errorf("insert store location: %w", err)
	}
	row := tx.QueryRow(ctx, `
		SELECT id, company_id, name, branch_code, code, type, address, city, state, pincode,
		       is_default, active, created_at, updated_at
		FROM company_locations WHERE id = $1 AND company_id = $2
	`, id, companyID)
	return scanStoreLocation(row)
}

func (r *Repository) scanEmployee(row interface{ Scan(...any) error }) (*Employee, error) {
	var (
		e          Employee
		legacyName *string
		fnCipher   []byte
		fnDEK      *string
		fnKeyID    *uuid.UUID
		phCipher   []byte
		phDEK      *string
		phKeyID    *uuid.UUID
		lastLogin  *time.Time
	)
	err := row.Scan(
		&e.UserID, &e.CompanyID, &e.Username, &legacyName,
		&fnCipher, &fnDEK, &fnKeyID,
		&phCipher, &phDEK, &phKeyID,
		&e.RoleID, &e.RoleName, &e.RoleLevel,
		&e.EmployeeCode, &e.PrimaryLocationID, &e.LocationScope,
		&e.IsActive, &e.JoinedAt, &lastLogin,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan employee: %w", err)
	}

	if len(fnCipher) > 0 && fnDEK != nil && fnKeyID != nil {
		if plain, decErr := r.crypto.Decrypt(crypto.SealedBytes{
			Ciphertext: fnCipher, WrappedDEK: *fnDEK, KeyID: *fnKeyID,
		}, "full_name"); decErr == nil {
			e.FullName = string(plain)
		} else {
			slog.Warn("decrypt employee full_name failed", "user_id", e.UserID, "err", decErr)
		}
	} else if legacyName != nil {
		e.FullName = *legacyName
	}

	if len(phCipher) > 0 && phDEK != nil && phKeyID != nil {
		if plain, decErr := r.crypto.Decrypt(crypto.SealedBytes{
			Ciphertext: phCipher, WrappedDEK: *phDEK, KeyID: *phKeyID,
		}, "phone"); decErr == nil {
			e.Phone = string(plain)
		}
	}

	e.LastLogin = lastLogin
	return &e, nil
}

func scanStoreLocation(row interface{ Scan(...any) error }) (*Location, error) {
	var l Location
	err := row.Scan(
		&l.ID, &l.CompanyID, &l.Name, &l.BranchCode, &l.Code, &l.Type,
		&l.Address, &l.City, &l.State, &l.Pincode,
		&l.IsDefault, &l.Active, &l.CreatedAt, &l.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrLocationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan store location: %w", err)
	}
	return &l, nil
}

type UpdateUserParams struct {
	Username          *string
	FullName          *string
	FullNameEncrypted []byte
	FullNameDEK       *string
	FullNameKeyID     *uuid.UUID
	PhoneHash         *string
	PhoneEncrypted    []byte
	PhoneDEK          *string
	PhoneKeyID        *uuid.UUID
}

func (r *Repository) UpdateCompanyUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID, p UpdateUserParams) error {
	_, err := tx.Exec(ctx, `
		UPDATE company_users SET
			username                = COALESCE($2, username),
			full_name               = COALESCE($3, full_name),
			full_name_encrypted     = COALESCE($4, full_name_encrypted),
			full_name_encrypted_dek = COALESCE($5, full_name_encrypted_dek),
			full_name_key_id        = COALESCE($6, full_name_key_id),
			phone_hash              = COALESCE($7, phone_hash),
			phone_encrypted         = COALESCE($8, phone_encrypted),
			phone_encrypted_dek     = COALESCE($9, phone_encrypted_dek),
			phone_key_id            = COALESCE($10, phone_key_id),
			updated_at              = now()
		WHERE user_id = $1
	`,
		userID,
		p.Username,
		p.FullName, p.FullNameEncrypted, p.FullNameDEK, p.FullNameKeyID,
		p.PhoneHash, p.PhoneEncrypted, p.PhoneDEK, p.PhoneKeyID,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "username") {
				return ErrUsernameTaken
			}
			if strings.Contains(pgErr.ConstraintName, "phone_hash") {
				return apperr.Conflict("PHONE_ALREADY_IN_USE", "another user with this phone number already exists")
			}
		}
		return fmt.Errorf("update company_user: %w", err)
	}
	return nil
}

func (r *Repository) ListLocationsByStatus(ctx context.Context, q db.DBTX, companyID int64, status string) ([]*Location, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	if status == "" {
		status = "active"
	}
	rows, err := q.Query(ctx, `
		SELECT id, company_id, name, branch_code, code, type, address, city, state, pincode,
		       is_default, active, created_at, updated_at
		FROM company_locations
		WHERE company_id = $1
		  AND (
		      $2 = 'all'
		      OR ($2 = 'active' AND active = true)
		      OR ($2 = 'inactive' AND active = false)
		  )
		ORDER BY is_default DESC, branch_code ASC, code ASC
	`, companyID, status)
	if err != nil {
		return nil, fmt.Errorf("list store locations: %w", err)
	}
	defer rows.Close()
	out := []*Location{}
	for rows.Next() {
		l, err := scanStoreLocation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *Repository) GetLocationByID(ctx context.Context, q db.DBTX, companyID, locationID int64) (*Location, error) {
	row := q.QueryRow(ctx, `
		SELECT id, company_id, name, branch_code, code, type, address, city, state, pincode,
		       is_default, active, created_at, updated_at
		FROM company_locations
		WHERE company_id = $1 AND id = $2
	`, companyID, locationID)
	return scanStoreLocation(row)
}

func (r *Repository) UpdateLocation(ctx context.Context, tx pgx.Tx, companyID, locationID int64, req UpdateLocationRequest) (*Location, error) {
	_, err := tx.Exec(ctx, `
		UPDATE company_locations SET
			name        = COALESCE($3, name),
			branch_code = COALESCE($4, branch_code),
			code        = COALESCE($5, code),
			type        = COALESCE($6, type),
			address     = COALESCE($7, address),
			city        = COALESCE($8, city),
			state       = COALESCE($9, state),
			pincode     = COALESCE($10, pincode),
			active      = COALESCE($11, active),
			updated_at  = now()
		WHERE company_id = $1 AND id = $2
	`,
		companyID, locationID,
		req.Name, req.BranchCode, req.Code, req.Type,
		req.Address, req.City, req.State, req.Pincode, req.Active,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			if pgErr.Code == "P0001" {
				return nil, ErrLocationLimitReached
			}
			if pgErr.Code == "23505" {
				if strings.Contains(pgErr.ConstraintName, "branch_code") {
					return nil, ErrLocationDuplicateCode
				}
				if strings.Contains(pgErr.ConstraintName, "name") {
					return nil, ErrLocationDuplicateName
				}
			}
		}
		return nil, fmt.Errorf("update store location: %w", err)
	}
	return r.GetLocationByID(ctx, tx, companyID, locationID)
}