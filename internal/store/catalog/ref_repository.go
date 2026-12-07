package catalog

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type RefRepository struct{}

func NewRefRepository() *RefRepository { return &RefRepository{} }

// ── Categories ───────────────────────────────────────────────────────────────

func (r *RefRepository) CreateCategory(ctx context.Context, q db.DBTX, companyID int64, req CreateCategoryRequest) (*Category, error) {
	order := 100
	if req.DisplayOrder != nil {
		order = *req.DisplayOrder
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO categories (company_id, name, parent_id, default_item_class, default_issue_mode, display_order)
		VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING id
	`, companyID, req.Name, req.ParentID, req.DefaultItemClass, req.DefaultIssueMode, order).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrCategoryDuplicate
		}
		return nil, fmt.Errorf("insert category: %w", err)
	}
	return r.GetCategoryByID(ctx, q, companyID, id)
}

func (r *RefRepository) GetCategoryByID(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID) (*Category, error) {
	var c Category
	err := q.QueryRow(ctx, `
		SELECT id, company_id, name, parent_id, default_item_class, default_issue_mode,
		       display_order, is_active, created_at, updated_at
		FROM categories
		WHERE company_id = $1 AND id = $2
	`, companyID, id).Scan(
		&c.ID, &c.CompanyID, &c.Name, &c.ParentID, &c.DefaultItemClass, &c.DefaultIssueMode,
		&c.DisplayOrder, &c.IsActive, &c.CreatedAt, &c.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCategoryNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get category: %w", err)
	}
	return &c, nil
}

func (r *RefRepository) ListCategories(ctx context.Context, q db.DBTX, companyID int64, activeOnly bool) ([]*Category, error) {
	sql := `
		SELECT id, company_id, name, parent_id, default_item_class, default_issue_mode,
		       display_order, is_active, created_at, updated_at
		FROM categories
		WHERE company_id = $1`
	if activeOnly {
		sql += ` AND is_active = true`
	}
	sql += ` ORDER BY display_order ASC, name ASC`

	rows, err := q.Query(ctx, sql, companyID)
	if err != nil {
		return nil, fmt.Errorf("list categories: %w", err)
	}
	defer rows.Close()

	out := []*Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(
			&c.ID, &c.CompanyID, &c.Name, &c.ParentID, &c.DefaultItemClass, &c.DefaultIssueMode,
			&c.DisplayOrder, &c.IsActive, &c.CreatedAt, &c.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan category: %w", err)
		}
		out = append(out, &c)
	}
	return out, rows.Err()
}

func (r *RefRepository) UpdateCategory(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID, req UpdateCategoryRequest) (*Category, error) {
	tag, err := q.Exec(ctx, `
		UPDATE categories SET
			name               = COALESCE($3, name),
			parent_id          = COALESCE($4, parent_id),
			default_item_class = COALESCE($5, default_item_class),
			default_issue_mode = COALESCE($6, default_issue_mode),
			display_order      = COALESCE($7, display_order),
			is_active          = COALESCE($8, is_active),
			updated_at         = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, id, req.Name, req.ParentID, req.DefaultItemClass, req.DefaultIssueMode, req.DisplayOrder, req.IsActive)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrCategoryDuplicate
		}
		return nil, fmt.Errorf("update category: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrCategoryNotFound
	}
	return r.GetCategoryByID(ctx, q, companyID, id)
}

// ── Vendors ──────────────────────────────────────────────────────────────────

func (r *RefRepository) CreateVendor(ctx context.Context, q db.DBTX, companyID int64, req CreateVendorRequest) (*Vendor, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO vendors (company_id, name, phone, gstin, address)
		VALUES ($1,$2,$3,$4,$5)
		RETURNING id
	`, companyID, req.Name, req.Phone, req.GSTIN, req.Address).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrVendorDuplicate
		}
		return nil, fmt.Errorf("insert vendor: %w", err)
	}
	return r.GetVendorByID(ctx, q, companyID, id)
}

func (r *RefRepository) GetVendorByID(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID) (*Vendor, error) {
	var v Vendor
	err := q.QueryRow(ctx, `
		SELECT id, company_id, name, phone, gstin, address, is_active, created_at, updated_at
		FROM vendors
		WHERE company_id = $1 AND id = $2
	`, companyID, id).Scan(&v.ID, &v.CompanyID, &v.Name, &v.Phone, &v.GSTIN, &v.Address, &v.IsActive, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrVendorNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get vendor: %w", err)
	}
	return &v, nil
}

func (r *RefRepository) ListVendors(ctx context.Context, q db.DBTX, companyID int64, search string, activeOnly bool) ([]*Vendor, error) {
	where := []string{"company_id = $1"}
	args := []any{companyID}
	idx := 2
	if activeOnly {
		where = append(where, "is_active = true")
	}
	if search != "" {
		where = append(where, fmt.Sprintf("(name ILIKE $%d OR COALESCE(phone,'') ILIKE $%d)", idx, idx))
		args = append(args, "%"+search+"%")
	}

	rows, err := q.Query(ctx, `
		SELECT id, company_id, name, phone, gstin, address, is_active, created_at, updated_at
		FROM vendors
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list vendors: %w", err)
	}
	defer rows.Close()

	out := []*Vendor{}
	for rows.Next() {
		var v Vendor
		if err := rows.Scan(&v.ID, &v.CompanyID, &v.Name, &v.Phone, &v.GSTIN, &v.Address, &v.IsActive, &v.CreatedAt, &v.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan vendor: %w", err)
		}
		out = append(out, &v)
	}
	return out, rows.Err()
}

func (r *RefRepository) UpdateVendor(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID, req UpdateVendorRequest) (*Vendor, error) {
	tag, err := q.Exec(ctx, `
		UPDATE vendors SET
			name       = COALESCE($3, name),
			phone      = COALESCE($4, phone),
			gstin      = COALESCE($5, gstin),
			address    = COALESCE($6, address),
			is_active  = COALESCE($7, is_active),
			updated_at = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, id, req.Name, req.Phone, req.GSTIN, req.Address, req.IsActive)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrVendorDuplicate
		}
		return nil, fmt.Errorf("update vendor: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrVendorNotFound
	}
	return r.GetVendorByID(ctx, q, companyID, id)
}

// ── Cost Centers ─────────────────────────────────────────────────────────────

func (r *RefRepository) CreateCostCenter(ctx context.Context, q db.DBTX, companyID int64, req CreateCostCenterRequest) (*CostCenter, error) {
	order := 100
	if req.DisplayOrder != nil {
		order = *req.DisplayOrder
	}
	var id uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO cost_centers (company_id, name, code, type, parent_id, display_order)
		VALUES ($1,$2,$3,$4,$5,$6)
		RETURNING id
	`, companyID, req.Name, req.Code, req.Type, req.ParentID, order).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrCostCenterDuplicate
		}
		return nil, fmt.Errorf("insert cost_center: %w", err)
	}
	return r.GetCostCenterByID(ctx, q, companyID, id)
}

func (r *RefRepository) GetCostCenterByID(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID) (*CostCenter, error) {
	var cc CostCenter
	err := q.QueryRow(ctx, `
		SELECT id, company_id, name, code, type, parent_id, display_order, is_active, created_at, updated_at
		FROM cost_centers
		WHERE company_id = $1 AND id = $2
	`, companyID, id).Scan(
		&cc.ID, &cc.CompanyID, &cc.Name, &cc.Code, &cc.Type, &cc.ParentID,
		&cc.DisplayOrder, &cc.IsActive, &cc.CreatedAt, &cc.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCostCenterNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get cost_center: %w", err)
	}
	return &cc, nil
}

func (r *RefRepository) ListCostCenters(ctx context.Context, q db.DBTX, companyID int64, ccType string, activeOnly bool) ([]*CostCenter, error) {
	where := []string{"company_id = $1"}
	args := []any{companyID}
	idx := 2
	if activeOnly {
		where = append(where, "is_active = true")
	}
	if ccType != "" {
		where = append(where, fmt.Sprintf("type = $%d", idx))
		args = append(args, ccType)
	}

	rows, err := q.Query(ctx, `
		SELECT id, company_id, name, code, type, parent_id, display_order, is_active, created_at, updated_at
		FROM cost_centers
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY display_order ASC, type ASC, name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list cost_centers: %w", err)
	}
	defer rows.Close()

	out := []*CostCenter{}
	for rows.Next() {
		var cc CostCenter
		if err := rows.Scan(
			&cc.ID, &cc.CompanyID, &cc.Name, &cc.Code, &cc.Type, &cc.ParentID,
			&cc.DisplayOrder, &cc.IsActive, &cc.CreatedAt, &cc.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan cost_center: %w", err)
		}
		out = append(out, &cc)
	}
	return out, rows.Err()
}

func (r *RefRepository) UpdateCostCenter(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID, req UpdateCostCenterRequest) (*CostCenter, error) {
	tag, err := q.Exec(ctx, `
		UPDATE cost_centers SET
			name          = COALESCE($3, name),
			code          = COALESCE($4, code),
			type          = COALESCE($5, type),
			parent_id     = COALESCE($6, parent_id),
			display_order = COALESCE($7, display_order),
			is_active     = COALESCE($8, is_active),
			updated_at    = now()
		WHERE company_id = $1 AND id = $2
	`, companyID, id, req.Name, req.Code, req.Type, req.ParentID, req.DisplayOrder, req.IsActive)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrCostCenterDuplicate
		}
		return nil, fmt.Errorf("update cost_center: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrCostCenterNotFound
	}
	return r.GetCostCenterByID(ctx, q, companyID, id)
}

// ── Persons (backed by company_employees) ──────────────────────────────────

func (r *RefRepository) ListPersonsForGodown(ctx context.Context, q db.DBTX, companyID int64, search string, godownID *int64, activeOnly bool) ([]*Person, error) {
	where := []string{"ce.company_id = $1"}
	args := []any{companyID}
	idx := 2
	if activeOnly {
		where = append(where, "ce.is_active = true", "u.is_active = true")
	}
	if godownID != nil && *godownID > 0 {
		where = append(where, fmt.Sprintf(`(
			ce.location_access_scope = 'all'
			OR (ce.location_access_scope = 'primary' AND ce.primary_location_id = $%d)
			OR (ce.location_access_scope = 'selected' AND EXISTS (
				SELECT 1 FROM employee_location_access ela
				WHERE ela.company_id = ce.company_id AND ela.user_id = ce.user_id AND ela.location_id = $%d
			))
		)`, idx, idx))
		args = append(args, *godownID)
		idx++
	}
	if search != "" {
		where = append(where, fmt.Sprintf(
			"(COALESCE(NULLIF(u.full_name,''), u.username) ILIKE $%d OR u.username ILIKE $%d OR COALESCE(ce.employee_code,'') ILIKE $%d)",
			idx, idx, idx,
		))
		args = append(args, "%"+search+"%")
		idx++
	}

	rows, err := q.Query(ctx, `
		SELECT ce.user_id,
		       ce.company_id,
		       COALESCE(NULLIF(u.full_name, ''), u.username) AS name,
		       ce.employee_code,
		       NULL::uuid AS cost_center_id,
		       cr.role_name AS role_name,
		       ce.user_id,
		       u.username,
		       (ce.is_active AND u.is_active) AS is_active,
		       ce.joined_at,
		       GREATEST(ce.updated_at, u.updated_at)
		FROM company_employees ce
		JOIN company_users u ON u.user_id = ce.user_id
		JOIN company_roles cr ON cr.role_id = ce.role_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY CASE WHEN cr.role_name = 'person' THEN 0 ELSE 1 END, name ASC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list team persons: %w", err)
	}
	defer rows.Close()

	out := []*Person{}
	for rows.Next() {
		var p Person
		if err := rows.Scan(
			&p.ID, &p.CompanyID, &p.Name, &p.EmployeeCode, &p.CostCenterID, &p.CostCenterName,
			&p.UserID, &p.Username, &p.IsActive, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan team person: %w", err)
		}
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (r *RefRepository) ListVendorItems(ctx context.Context, q db.DBTX, companyID int64, vendorID uuid.UUID) ([]*ItemVendor, error) {
	rows, err := q.Query(ctx, `
		SELECT iv.item_id, i.name, i.base_uom, iv.vendor_id, v.name, iv.last_rate, iv.last_purchase_at,
		       iv.lead_time_days, iv.is_preferred
		FROM item_vendors iv
		JOIN items i ON i.id = iv.item_id
		JOIN vendors v ON v.id = iv.vendor_id
		WHERE i.company_id = $1 AND v.company_id = $1 AND iv.vendor_id = $2 AND i.is_active = true
		ORDER BY iv.is_preferred DESC, i.name ASC
	`, companyID, vendorID)
	if err != nil {
		return nil, fmt.Errorf("list vendor items: %w", err)
	}
	defer rows.Close()

	out := []*ItemVendor{}
	for rows.Next() {
		var iv ItemVendor
		if err := rows.Scan(
			&iv.ItemID, &iv.ItemName, &iv.BaseUOM, &iv.VendorID, &iv.VendorName,
			&iv.LastRate, &iv.LastPurchaseAt, &iv.LeadTimeDays, &iv.IsPreferred,
		); err != nil {
			return nil, fmt.Errorf("scan vendor item: %w", err)
		}
		out = append(out, &iv)
	}
	return out, rows.Err()
}