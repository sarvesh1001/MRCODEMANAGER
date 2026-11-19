package production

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

type Repository struct{}

func NewRepository() *Repository { return &Repository{} }

func (r *Repository) ValidateActiveCostCenter(ctx context.Context, q db.DBTX, companyID, lineID_ignored int64, lineID uuid.UUID) (string, error) {
	_ = lineID_ignored
	var name string
	err := q.QueryRow(ctx, `
		SELECT name FROM cost_centers
		WHERE company_id = $1 AND id = $2 AND is_active = true
	`, companyID, lineID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrLineNotFound
	}
	return name, err
}

func (r *Repository) GetCompanyLocalToday(ctx context.Context, q db.DBTX, companyID int64) (time.Time, error) {
	var tz string
	_ = q.QueryRow(ctx, `SELECT timezone FROM company_settings WHERE company_id = $1`, companyID).Scan(&tz)
	if tz == "" {
		tz = "Asia/Kolkata"
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.FixedZone("IST", 5*3600+30*60)
	}
	nowLocal := time.Now().In(loc)
	return time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, time.UTC), nil
}

func (r *Repository) GetByUUID(ctx context.Context, q db.DBTX, companyID int64, u uuid.UUID) (*OutputEntry, error) {
	row := q.QueryRow(ctx, baseSelectSQL+` WHERE oe.company_id = $1 AND oe.uuid = $2`, companyID, u)
	return scanOutput(row)
}

func (r *Repository) GetByID(ctx context.Context, q db.DBTX, companyID int64, id uuid.UUID) (*OutputEntry, error) {
	row := q.QueryRow(ctx, baseSelectSQL+` WHERE oe.company_id = $1 AND oe.id = $2`, companyID, id)
	return scanOutput(row)
}

func (r *Repository) Create(ctx context.Context, tx pgx.Tx, e OutputEntry, entryDate time.Time) (*OutputEntry, error) {
	_, err := tx.Exec(ctx, `
		INSERT INTO output_entries (
			id, company_id, line_id, entry_date, shift, style_code,
			quantity_produced, quantity_rejected, notes,
			entered_by, device_id, device_timestamp, uuid
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
	`,
		e.ID, e.CompanyID, e.LineID, entryDate, e.Shift, e.StyleCode,
		e.QuantityProduced, e.QuantityRejected, e.Notes,
		e.EnteredBy, e.DeviceID, e.DeviceTimestamp, e.UUID,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return nil, ErrDuplicateOutputEntry
		}
		return nil, fmt.Errorf("insert output_entry: %w", err)
	}
	return r.GetByID(ctx, tx, e.CompanyID, e.ID)
}

func (r *Repository) Update(ctx context.Context, tx pgx.Tx, companyID int64, id uuid.UUID, req UpdateOutputRequest) (*OutputEntry, error) {
	tag, err := tx.Exec(ctx, `
		UPDATE output_entries
		SET quantity_produced = COALESCE($3, quantity_produced),
		    quantity_rejected = COALESCE($4, quantity_rejected),
		    notes             = COALESCE($5, notes)
		WHERE company_id = $1 AND id = $2
	`, companyID, id, req.QuantityProduced, req.QuantityRejected, req.Notes)
	if err != nil {
		return nil, fmt.Errorf("update output_entry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrOutputNotFound
	}
	return r.GetByID(ctx, tx, companyID, id)
}

func (r *Repository) List(ctx context.Context, q db.DBTX, companyID int64, f ListFilter) ([]*OutputEntry, int64, int64, int64, error) {
	if f.Limit <= 0 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	if f.Offset < 0 {
		f.Offset = 0
	}

	where := []string{"oe.company_id = $1"}
	args := []any{companyID}
	idx := 2

	if f.LineID != nil {
		where = append(where, fmt.Sprintf("oe.line_id = $%d", idx))
		args = append(args, *f.LineID)
		idx++
	}
	if f.From != nil {
		where = append(where, fmt.Sprintf("oe.entry_date >= $%d", idx))
		args = append(args, *f.From)
		idx++
	}
	if f.To != nil {
		where = append(where, fmt.Sprintf("oe.entry_date <= $%d", idx))
		args = append(args, *f.To)
		idx++
	}
	if f.Shift != "" {
		where = append(where, fmt.Sprintf("oe.shift = $%d", idx))
		args = append(args, f.Shift)
		idx++
	}
	if f.StyleCode != "" {
		where = append(where, fmt.Sprintf("oe.style_code = $%d", idx))
		args = append(args, strings.ToUpper(f.StyleCode))
		idx++
	}

	whereSQL := strings.Join(where, " AND ")
	var total, totalProduced, totalRejected int64
	if err := q.QueryRow(ctx, `
		SELECT count(*), COALESCE(SUM(oe.quantity_produced), 0), COALESCE(SUM(oe.quantity_rejected), 0)
		FROM output_entries oe
		WHERE `+whereSQL, args...,
	).Scan(&total, &totalProduced, &totalRejected); err != nil {
		return nil, 0, 0, 0, fmt.Errorf("sum output_entries: %w", err)
	}
	if total == 0 {
		return []*OutputEntry{}, 0, 0, 0, nil
	}

	listSQL := fmt.Sprintf(`
		%s
		WHERE %s
		ORDER BY oe.entry_date DESC, oe.created_at DESC
		LIMIT $%d OFFSET $%d
	`, baseSelectSQL, whereSQL, idx, idx+1)
	args = append(args, f.Limit, f.Offset)

	rows, err := q.Query(ctx, listSQL, args...)
	if err != nil {
		return nil, 0, 0, 0, fmt.Errorf("list output_entries: %w", err)
	}
	defer rows.Close()

	out := make([]*OutputEntry, 0, f.Limit)
	for rows.Next() {
		e, err := scanOutput(rows)
		if err != nil {
			return nil, 0, 0, 0, err
		}
		out = append(out, e)
	}
	return out, totalProduced, totalRejected, total, rows.Err()
}

const baseSelectSQL = `
	SELECT oe.id, oe.company_id, oe.line_id, cc.name,
	       to_char(oe.entry_date, 'YYYY-MM-DD'), oe.shift, oe.style_code,
	       oe.quantity_produced, oe.quantity_rejected, oe.notes,
	       oe.entered_by, COALESCE(NULLIF(u.full_name, ''), u.username),
	       oe.device_id, oe.device_timestamp, oe.server_timestamp, oe.uuid, oe.created_at
	FROM output_entries oe
	JOIN cost_centers cc ON cc.id = oe.line_id
	JOIN company_users u ON u.user_id = oe.entered_by
`

func scanOutput(row interface{ Scan(...any) error }) (*OutputEntry, error) {
	var e OutputEntry
	err := row.Scan(
		&e.ID, &e.CompanyID, &e.LineID, &e.LineName,
		&e.EntryDate, &e.Shift, &e.StyleCode,
		&e.QuantityProduced, &e.QuantityRejected, &e.Notes,
		&e.EnteredBy, &e.EnteredByName,
		&e.DeviceID, &e.DeviceTimestamp, &e.ServerTimestamp, &e.UUID, &e.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrOutputNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan output_entry: %w", err)
	}
	return &e, nil
}
