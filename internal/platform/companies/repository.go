package companies

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type Repository struct {
	client *db.Client
}

func NewRepository(client *db.Client) *Repository {
	return &Repository{client: client}
}

func (r *Repository) Client() *db.Client { return r.client }

type CreateCompanyParams struct {
	Name         string
	Slug         string
	GSTIN        *string
	Plan         string
	Status       string
	TrialEndsAt  *time.Time
	ContactName  *string
	ContactPhone *string
	ContactEmail *string
	CreatedBy    *string
}

func (r *Repository) CreateCompany(ctx context.Context, q db.DBTX, p CreateCompanyParams) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO companies (name, slug, gstin, status, plan, trial_ends_at,
			contact_name, contact_phone, contact_email, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		RETURNING id
	`, p.Name, p.Slug, p.GSTIN, p.Status, p.Plan, p.TrialEndsAt,
		p.ContactName, p.ContactPhone, p.ContactEmail, p.CreatedBy,
	).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "slug") {
				return 0, ErrCompanyDuplicateSlug
			}
			if strings.Contains(pgErr.ConstraintName, "name") {
				return 0, ErrCompanyDuplicateName
			}
		}
		return 0, fmt.Errorf("insert company: %w", err)
	}
	return id, nil
}

func (r *Repository) CreateCompanySettings(ctx context.Context, q db.DBTX, companyID int64) error {
	_, err := q.Exec(ctx, `
		INSERT INTO company_settings (company_id, timezone, currency, locale, fy_start_month)
		VALUES ($1, 'Asia/Kolkata', 'INR', 'en', 4)
	`, companyID)
	if err != nil {
		return fmt.Errorf("insert company_settings: %w", err)
	}
	return nil
}

func (r *Repository) CreateCompanyRole(ctx context.Context, q db.DBTX, companyID int64, name string, level int, description string) (uuid.UUID, error) {
	var roleID uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO company_roles (company_id, role_name, role_level, is_system_role, description)
		VALUES ($1, $2, $3, true, $4)
		RETURNING role_id
	`, companyID, name, level, description).Scan(&roleID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert company_role %s: %w", name, err)
	}
	return roleID, nil
}

func (r *Repository) GrantRolePermissions(ctx context.Context, q db.DBTX, roleID uuid.UUID, permissionNames []string, grantedBy *uuid.UUID) (int, error) {
	if len(permissionNames) == 0 {
		return 0, nil
	}
	tag, err := q.Exec(ctx, `
		INSERT INTO company_role_permissions (role_id, permission_id, granted_by)
		SELECT $1, p.permission_id, $3
		FROM permissions p
		WHERE p.permission_name = ANY($2::text[])
		ON CONFLICT (role_id, permission_id) DO NOTHING
	`, roleID, permissionNames, grantedBy)
	if err != nil {
		return 0, fmt.Errorf("grant role permissions: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

type CreateCompanyUserParams struct {
	Username          string
	FullName          string
	FullNameEncrypted []byte
	FullNameDEK       string
	FullNameKeyID     uuid.UUID
	PhoneHash         string
	PhoneEncrypted    []byte
	PhoneDEK          string
	PhoneKeyID        uuid.UUID
	PasswordHash      *string
}

func (r *Repository) CreateCompanyUser(ctx context.Context, q db.DBTX, p CreateCompanyUserParams) (uuid.UUID, error) {
	var userID uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO company_users (
			username, full_name,
			full_name_encrypted, full_name_encrypted_dek, full_name_key_id,
			phone_hash, phone_encrypted, phone_encrypted_dek, phone_key_id,
			password_hash, password_updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10, CASE WHEN $10::text IS NOT NULL THEN now() ELSE NULL END)
		RETURNING user_id
	`, p.Username, p.FullName,
		p.FullNameEncrypted, p.FullNameDEK, p.FullNameKeyID,
		p.PhoneHash, p.PhoneEncrypted, p.PhoneDEK, p.PhoneKeyID,
		p.PasswordHash,
	).Scan(&userID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			switch {
			case strings.Contains(pgErr.ConstraintName, "username"):
				return uuid.Nil, ErrOwnerUsernameTaken
			case strings.Contains(pgErr.ConstraintName, "phone_hash"):
				return uuid.Nil, ErrOwnerPhoneTaken
			}
		}
		return uuid.Nil, fmt.Errorf("insert company_user: %w", err)
	}
	return userID, nil
}

func (r *Repository) GetOrCreateCompanyUser(
	ctx context.Context,
	q db.DBTX,
	p CreateCompanyUserParams,
) (uuid.UUID, bool, error) {
	var existingID uuid.UUID
	var existingUsername string
	err := q.QueryRow(ctx,
		`SELECT user_id, username FROM company_users WHERE phone_hash = $1`,
		p.PhoneHash,
	).Scan(&existingID, &existingUsername)
	if err == nil {
		if p.Username == "" || p.Username == existingUsername {
			return existingID, false, nil
		}
		return uuid.Nil, false, ErrOwnerUsernameMismatch
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, fmt.Errorf("lookup by phone_hash: %w", err)
	}

	if p.Username == "" {
		return uuid.Nil, false, ErrOwnerUsernameRequired
	}
	if p.PasswordHash == nil || *p.PasswordHash == "" {
		return uuid.Nil, false, ErrOwnerPasswordRequired
	}

	var insertedID uuid.UUID
	err = q.QueryRow(ctx, `
		INSERT INTO company_users (
			username, full_name,
			full_name_encrypted, full_name_encrypted_dek, full_name_key_id,
			phone_hash, phone_encrypted, phone_encrypted_dek, phone_key_id,
			password_hash, password_updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10, now())
		ON CONFLICT (phone_hash) DO NOTHING
		RETURNING user_id
	`, p.Username, p.FullName,
		p.FullNameEncrypted, p.FullNameDEK, p.FullNameKeyID,
		p.PhoneHash, p.PhoneEncrypted, p.PhoneDEK, p.PhoneKeyID,
		p.PasswordHash,
	).Scan(&insertedID)
	if err == nil {
		return insertedID, true, nil
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
		strings.Contains(pgErr.ConstraintName, "username") {
		return uuid.Nil, false, ErrOwnerUsernameTaken
	}

	if errors.Is(err, pgx.ErrNoRows) {
		err = q.QueryRow(ctx,
			`SELECT user_id, username FROM company_users WHERE phone_hash = $1`,
			p.PhoneHash,
		).Scan(&existingID, &existingUsername)
		if err != nil {
			return uuid.Nil, false, fmt.Errorf("re-lookup after race: %w", err)
		}
		if p.Username != existingUsername {
			return uuid.Nil, false, ErrOwnerUsernameMismatch
		}
		return existingID, false, nil
	}

	return uuid.Nil, false, fmt.Errorf("insert company_user: %w", err)
}

func (r *Repository) CreateCompanyEmployee(
	ctx context.Context,
	q db.DBTX,
	companyID int64,
	userID, roleID uuid.UUID,
	primaryLocationID *int64,
	locationScope string,
) error {
	if locationScope == "" {
		locationScope = "all"
	}
	_, err := q.Exec(ctx, `
		INSERT INTO company_employees (company_id, user_id, role_id, primary_location_id, location_access_scope)
		VALUES ($1, $2, $3, $4, $5)
	`, companyID, userID, roleID, primaryLocationID, locationScope)
	if err != nil {
		return fmt.Errorf("insert company_employee: %w", err)
	}
	return nil
}

const companyUserSelectCols = `
	cu.user_id, cu.username, cu.full_name,
	cu.full_name_encrypted, cu.full_name_encrypted_dek, cu.full_name_key_id,
	cu.phone_encrypted, cu.phone_encrypted_dek, cu.phone_key_id,
	cr.role_name, ce.is_active, cu.last_login, ce.joined_at
`

func (r *Repository) ListCompanyUsers(ctx context.Context, q db.DBTX, companyID int64) ([]*CompanyUserRow, error) {
	rows, err := q.Query(ctx, `
		SELECT `+companyUserSelectCols+`
		FROM company_employees ce
		JOIN company_users cu ON cu.user_id = ce.user_id
		JOIN company_roles cr ON cr.role_id = ce.role_id
		WHERE ce.company_id = $1
		ORDER BY cr.role_level ASC, ce.joined_at ASC
	`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list company users: %w", err)
	}
	defer rows.Close()

	out := make([]*CompanyUserRow, 0, 8)
	for rows.Next() {
		u, err := scanCompanyUserRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r *Repository) GetCompanyUser(ctx context.Context, q db.DBTX, companyID int64, userID uuid.UUID) (*CompanyUserRow, error) {
	row := q.QueryRow(ctx, `
		SELECT `+companyUserSelectCols+`
		FROM company_employees ce
		JOIN company_users cu ON cu.user_id = ce.user_id
		JOIN company_roles cr ON cr.role_id = ce.role_id
		WHERE ce.company_id = $1 AND ce.user_id = $2
	`, companyID, userID)
	return scanCompanyUserRow(row)
}

type UpdateCompanyUserParams struct {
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

func (r *Repository) UpdateCompanyUser(ctx context.Context, q db.DBTX, userID uuid.UUID, p UpdateCompanyUserParams) error {
	tag, err := q.Exec(ctx, `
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
	`, userID,
		p.Username,
		p.FullName, p.FullNameEncrypted, p.FullNameDEK, p.FullNameKeyID,
		p.PhoneHash, p.PhoneEncrypted, p.PhoneDEK, p.PhoneKeyID,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			switch {
			case strings.Contains(pgErr.ConstraintName, "username"):
				return ErrOwnerUsernameTaken
			case strings.Contains(pgErr.ConstraintName, "phone_hash"):
				return ErrOwnerPhoneTaken
			}
		}
		return fmt.Errorf("update company_user: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrCompanyUserNotFound
	}
	return nil
}

func (r *Repository) CreateLocation(ctx context.Context, q db.DBTX, companyID int64, p CreateLocationRequest) (int64, error) {
	var id int64
	err := q.QueryRow(ctx, `
		INSERT INTO company_locations (company_id, name, branch_code, code, type, address, city, state, pincode, is_default, active)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,true)
		RETURNING id
	`, companyID, p.Name, p.BranchCode, p.Code, p.Type, p.Address, p.City, p.State, p.Pincode, p.IsDefault).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "branch_code") {
				return 0, ErrLocationDuplicateCode
			}
			if strings.Contains(pgErr.ConstraintName, "name") {
				return 0, ErrLocationDuplicateName
			}
		}
		return 0, fmt.Errorf("insert location: %w", err)
	}
	return id, nil
}

const companySelectCols = `
	c.id, c.company_uuid, c.name, c.slug, c.gstin, c.status, COALESCE(c.plan, ''), c.trial_ends_at,
	c.contact_name, c.contact_phone, c.contact_email, c.created_at, c.updated_at, c.created_by,
	c.subscription_status, c.current_period_end
`
const companyAggregatesSQL = `
	(SELECT count(*) FROM company_locations WHERE company_id = c.id AND active = true) AS loc_count,
	(SELECT count(*) FROM company_roles WHERE company_id = c.id) AS role_count,
	(SELECT count(*) FROM company_employees WHERE company_id = c.id AND is_active = true) AS user_count
`

func (r *Repository) GetByID(ctx context.Context, q db.DBTX, id int64) (*Company, error) {
	row := q.QueryRow(ctx, `
		SELECT `+companySelectCols+`, `+companyAggregatesSQL+`
		FROM companies c WHERE c.id = $1
	`, id)
	return scanCompany(row)
}

func (r *Repository) GetByUUID(ctx context.Context, q db.DBTX, companyUUID uuid.UUID) (*Company, error) {
	row := q.QueryRow(ctx, `
		SELECT `+companySelectCols+`, `+companyAggregatesSQL+`
		FROM companies c WHERE c.company_uuid = $1
	`, companyUUID)
	return scanCompany(row)
}

func (r *Repository) List(ctx context.Context, q db.DBTX, f ListFilter) ([]*Company, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 20
	}
	if f.Limit > 100 {
		f.Limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	where := []string{"c.plan IS NOT NULL"}
	args := []any{}
	idx := 1

	if f.Status != nil {
		where = append(where, fmt.Sprintf("c.status = $%d", idx))
		args = append(args, *f.Status)
		idx++
	}
	if f.Plan != nil {
		where = append(where, fmt.Sprintf("c.plan = $%d", idx))
		args = append(args, *f.Plan)
		idx++
	}
	if f.Search != "" {
		where = append(where, fmt.Sprintf("(c.name ILIKE $%d OR c.slug ILIKE $%d)", idx, idx))
		args = append(args, "%"+f.Search+"%")
		idx++
	}
	whereSQL := strings.Join(where, " AND ")

	var total int64
	if err := q.QueryRow(ctx, "SELECT COUNT(*) FROM companies c WHERE "+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count companies: %w", err)
	}
	if total == 0 {
		return []*Company{}, 0, nil
	}

	listSQL := fmt.Sprintf(`
		SELECT `+companySelectCols+`, `+companyAggregatesSQL+`
		FROM companies c
		WHERE %s
		ORDER BY c.created_at DESC, c.id DESC
		LIMIT $%d OFFSET $%d
	`, whereSQL, idx, idx+1)
	args = append(args, f.Limit, f.Offset)

	rows, err := q.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list companies: %w", err)
	}
	defer rows.Close()

	out := make([]*Company, 0, f.Limit)
	for rows.Next() {
		c, err := scanCompany(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, c)
	}
	return out, total, rows.Err()
}

func (r *Repository) ListLocations(ctx context.Context, q db.DBTX, companyID int64) ([]*CompanyLocation, error) {
	rows, err := q.Query(ctx, `
		SELECT id, company_id, name, branch_code, code, type, address, city, state, pincode,
		       is_default, active, created_at, updated_at
		FROM company_locations
		WHERE company_id = $1
		ORDER BY is_default DESC, created_at ASC
	`, companyID)
	if err != nil {
		return nil, fmt.Errorf("list locations: %w", err)
	}
	defer rows.Close()
	out := make([]*CompanyLocation, 0, 4)
	for rows.Next() {
		l, err := scanLocation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *Repository) GetLocationByID(ctx context.Context, q db.DBTX, companyID, locID int64) (*CompanyLocation, error) {
	row := q.QueryRow(ctx, `
		SELECT id, company_id, name, branch_code, code, type, address, city, state, pincode,
		       is_default, active, created_at, updated_at
		FROM company_locations WHERE id = $1 AND company_id = $2
	`, locID, companyID)
	return scanLocation(row)
}

type UpdateCompanyParams struct {
	Name         *string
	GSTIN        *string
	Plan         *string
	TrialEndsAt  *time.Time
	ContactName  *string
	ContactPhone *string
	ContactEmail *string
}

func (r *Repository) Update(ctx context.Context, q db.DBTX, id int64, p UpdateCompanyParams) error {
	tag, err := q.Exec(ctx, `
		UPDATE companies SET
		    name          = COALESCE($2, name),
		    gstin         = COALESCE($3, gstin),
		    plan          = COALESCE($4, plan),
		    trial_ends_at = COALESCE($5, trial_ends_at),
		    contact_name  = COALESCE($6, contact_name),
		    contact_phone = COALESCE($7, contact_phone),
		    contact_email = COALESCE($8, contact_email),
		    updated_at    = now()
		WHERE id = $1
	`,
		id,
		p.Name,
		p.GSTIN,
		p.Plan,
		p.TrialEndsAt,
		p.ContactName,
		p.ContactPhone,
		p.ContactEmail,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			strings.Contains(pgErr.ConstraintName, "name") {
			return ErrCompanyDuplicateName
		}
		return fmt.Errorf("update company: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrCompanyNotFound
	}
	return nil
}

func (r *Repository) TransitionStatus(ctx context.Context, q db.DBTX, companyID int64, fromStatus, toStatus, reason string, changedBy string) error {
	if !isValidStatusTransition(fromStatus, toStatus) {
		return ErrInvalidStatusTransition
	}

	tag, err := q.Exec(ctx, `
		UPDATE companies SET status = $2, updated_at = now()
		WHERE id = $1 AND status = $3
	`, companyID, toStatus, fromStatus)
	if err != nil {
		return fmt.Errorf("update status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrStatusChanged
	}

	_, err = q.Exec(ctx, `
		INSERT INTO company_status_history (company_id, from_status, to_status, reason, changed_by)
		VALUES ($1, $2, $3, $4, $5)
	`, companyID, fromStatus, toStatus, reason, changedBy)
	if err != nil {
		return fmt.Errorf("insert status history: %w", err)
	}
	return nil
}

func isValidStatusTransition(from, to string) bool {
	valid := map[string][]string{
		"trial":     {"active", "suspended", "closed"},
		"active":    {"suspended", "closed"},
		"suspended": {"active", "closed"},
		"closed":    {},
	}
	allowed, ok := valid[from]
	if !ok {
		return false
	}
	for _, s := range allowed {
		if s == to {
			return true
		}
	}
	return false
}

func scanCompany(row interface{ Scan(...any) error }) (*Company, error) {
	var c Company
	var gstin, contactName, contactPhone, contactEmail, createdBy *string
	var subscriptionStatus *string
	var trialEndsAt, currentPeriodEnd *time.Time

	err := row.Scan(
		&c.ID, &c.CompanyUUID, &c.Name, &c.Slug, &gstin, &c.Status, &c.Plan, &trialEndsAt,
		&contactName, &contactPhone, &contactEmail, &c.CreatedAt, &c.UpdatedAt, &createdBy,
		&subscriptionStatus, &currentPeriodEnd,
		&c.LocationCount, &c.RoleCount, &c.UserCount,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCompanyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan company: %w", err)
	}
	c.GSTIN = gstin
	c.TrialEndsAt = trialEndsAt
	c.ContactName = contactName
	c.ContactPhone = contactPhone
	c.ContactEmail = contactEmail
	c.CreatedBy = createdBy
	if subscriptionStatus != nil {
		c.SubscriptionStatus = *subscriptionStatus
	}
	c.CurrentPeriodEnd = currentPeriodEnd
	return &c, nil
}

func scanLocation(row interface{ Scan(...any) error }) (*CompanyLocation, error) {
	var l CompanyLocation
	var branchCode, code, address, city, state, pincode *string
	err := row.Scan(
		&l.ID, &l.CompanyID, &l.Name, &branchCode, &code, &l.Type,
		&address, &city, &state, &pincode,
		&l.IsDefault, &l.Active, &l.CreatedAt, &l.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrLocationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan location: %w", err)
	}
	l.BranchCode = branchCode
	l.Code = code
	l.Address = address
	l.City = city
	l.State = state
	l.Pincode = pincode
	return &l, nil
}

func scanCompanyUserRow(row interface{ Scan(...any) error }) (*CompanyUserRow, error) {
	var u CompanyUserRow
	err := row.Scan(
		&u.UserID, &u.Username, &u.FullName,
		&u.FullNameEncrypted, &u.FullNameEncryptedDEK, &u.FullNameKeyID,
		&u.PhoneEncrypted, &u.PhoneEncryptedDEK, &u.PhoneKeyID,
		&u.RoleName, &u.IsActive, &u.LastLogin, &u.JoinedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCompanyUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan company user: %w", err)
	}
	return &u, nil
}

func (r *Repository) CountActiveLocations(ctx context.Context, q db.DBTX, companyID int64) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `
		SELECT count(*) FROM company_locations
		WHERE company_id = $1 AND active = true
	`, companyID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count active locations: %w", err)
	}
	return n, nil
}

func (r *Repository) CountActiveEmployees(ctx context.Context, q db.DBTX, companyID int64) (int64, error) {
	var n int64
	err := q.QueryRow(ctx, `
		SELECT count(*) FROM company_employees
		WHERE company_id = $1 AND is_active = true
	`, companyID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count active employees: %w", err)
	}
	return n, nil
}
