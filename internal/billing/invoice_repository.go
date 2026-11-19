package billing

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

type InvoiceRepository struct {
	client *db.Client
}

func NewInvoiceRepository(client *db.Client) *InvoiceRepository {
	return &InvoiceRepository{client: client}
}

func (r *InvoiceRepository) Client() *db.Client { return r.client }

type CreateInvoiceParams struct {
	CompanyID      int64
	SubscriptionID *uuid.UUID
	InvoiceNumber  string
	InvoiceDate    time.Time
	PeriodStart    *time.Time
	PeriodEnd      *time.Time
	Currency       string
	Subtotal       float64
	DiscountAmount float64
	TaxAmount      float64
	Total          float64
	Status         InvoiceStatus
	IssuedAt       *time.Time
	DueAt          *time.Time
	PaidAt         *time.Time
	CustomerGSTIN  *string
	PlaceOfSupply  *string
	TaxType        *TaxType
	Notes          *string
	Items          []CreateInvoiceItemParams
}

type CreateInvoiceItemParams struct {
	Description string
	PlanCode    *PlanCode
	Quantity    float64
	UnitPrice   float64
	Amount      float64
	TaxRate     float64
	TaxAmount   float64
	PeriodStart *time.Time
	PeriodEnd   *time.Time
}

const invoiceSelectCols = `
	invoice_id, company_id, subscription_id, invoice_number, invoice_date,
	period_start, period_end, currency, subtotal, discount_amount, tax_amount, total,
	status, issued_at, due_at, paid_at, voided_at,
	customer_gstin, place_of_supply, tax_type, pdf_url, notes,
	created_at, updated_at
`

// NextInvoiceNumber generates a sequential per-company invoice number
// (e.g. INV-2026-0001). Must be called inside a transaction; locks the company
// row FOR UPDATE to prevent concurrent collisions on (company_id, invoice_number).
func (r *InvoiceRepository) NextInvoiceNumber(ctx context.Context, tx pgx.Tx, companyID int64, now time.Time) (string, error) {
	var lockedID int64
	if err := tx.QueryRow(ctx, `SELECT id FROM companies WHERE id = $1 FOR UPDATE`, companyID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrCompanyNotFound
		}
		return "", fmt.Errorf("lock company for invoice number: %w", err)
	}

	prefix := fmt.Sprintf("INV-%d-", now.UTC().Year())
	var count int64
	err := tx.QueryRow(ctx, `
		SELECT COUNT(*) FROM subscription_invoices
		WHERE company_id = $1 AND invoice_number LIKE $2
	`, companyID, prefix+"%").Scan(&count)
	if err != nil {
		return "", fmt.Errorf("count invoices for sequence: %w", err)
	}
	return fmt.Sprintf("%s%04d", prefix, count+1), nil
}

func (r *InvoiceRepository) Create(ctx context.Context, q db.DBTX, p CreateInvoiceParams) (*SubscriptionInvoice, error) {
	if p.Currency == "" {
		p.Currency = "INR"
	}
	if p.Status == "" {
		p.Status = InvoiceDraft
	}
	if p.InvoiceDate.IsZero() {
		p.InvoiceDate = time.Now().UTC()
	}

	var taxTypeStr *string
	if p.TaxType != nil {
		s := string(*p.TaxType)
		taxTypeStr = &s
	}

	var invoiceID uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO subscription_invoices (
			company_id, subscription_id, invoice_number, invoice_date,
			period_start, period_end, currency,
			subtotal, discount_amount, tax_amount, total,
			status, issued_at, due_at, paid_at,
			customer_gstin, place_of_supply, tax_type, notes
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
		RETURNING invoice_id
	`,
		p.CompanyID, p.SubscriptionID, p.InvoiceNumber, p.InvoiceDate,
		p.PeriodStart, p.PeriodEnd, p.Currency,
		p.Subtotal, p.DiscountAmount, p.TaxAmount, p.Total,
		string(p.Status), p.IssuedAt, p.DueAt, p.PaidAt,
		p.CustomerGSTIN, p.PlaceOfSupply, taxTypeStr, p.Notes,
	).Scan(&invoiceID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			strings.Contains(pgErr.ConstraintName, "invoice_number") {
			return nil, fmt.Errorf("duplicate invoice number %q: %w", p.InvoiceNumber, err)
		}
		return nil, fmt.Errorf("insert invoice: %w", err)
	}

	for _, it := range p.Items {
		var planCodeStr *string
		if it.PlanCode != nil {
			s := string(*it.PlanCode)
			planCodeStr = &s
		}
		if _, err := q.Exec(ctx, `
			INSERT INTO subscription_invoice_items (
				invoice_id, description, plan_code, quantity, unit_price,
				amount, tax_rate, tax_amount, period_start, period_end
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
		`,
			invoiceID, it.Description, planCodeStr, it.Quantity, it.UnitPrice,
			it.Amount, it.TaxRate, it.TaxAmount, it.PeriodStart, it.PeriodEnd,
		); err != nil {
			return nil, fmt.Errorf("insert invoice item: %w", err)
		}
	}

	return r.GetByID(ctx, q, invoiceID)
}

func (r *InvoiceRepository) GetByID(ctx context.Context, q db.DBTX, invoiceID uuid.UUID) (*SubscriptionInvoice, error) {
	row := q.QueryRow(ctx, `
		SELECT `+invoiceSelectCols+`
		FROM subscription_invoices
		WHERE invoice_id = $1
	`, invoiceID)
	return scanInvoice(row)
}

func (r *InvoiceRepository) GetByIDForUpdate(ctx context.Context, tx pgx.Tx, invoiceID uuid.UUID) (*SubscriptionInvoice, error) {
	row := tx.QueryRow(ctx, `
		SELECT `+invoiceSelectCols+`
		FROM subscription_invoices
		WHERE invoice_id = $1
		FOR UPDATE
	`, invoiceID)
	return scanInvoice(row)
}

func (r *InvoiceRepository) ListByCompanyID(ctx context.Context, q db.DBTX, companyID int64, limit, offset int) ([]*SubscriptionInvoice, int64, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	var total int64
	if err := q.QueryRow(ctx, `
		SELECT COUNT(*) FROM subscription_invoices WHERE company_id = $1
	`, companyID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count invoices: %w", err)
	}
	if total == 0 {
		return []*SubscriptionInvoice{}, 0, nil
	}

	rows, err := q.Query(ctx, `
		SELECT `+invoiceSelectCols+`
		FROM subscription_invoices
		WHERE company_id = $1
		ORDER BY invoice_date DESC, created_at DESC
		LIMIT $2 OFFSET $3
	`, companyID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list invoices: %w", err)
	}
	defer rows.Close()

	out := make([]*SubscriptionInvoice, 0, limit)
	for rows.Next() {
		inv, err := scanInvoice(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, inv)
	}
	return out, total, rows.Err()
}

func (r *InvoiceRepository) ListItems(ctx context.Context, q db.DBTX, invoiceID uuid.UUID) ([]*InvoiceItem, error) {
	rows, err := q.Query(ctx, `
		SELECT item_id, invoice_id, description, plan_code, quantity, unit_price,
		       amount, tax_rate, tax_amount, period_start, period_end, created_at
		FROM subscription_invoice_items
		WHERE invoice_id = $1
		ORDER BY created_at ASC
	`, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("list invoice items: %w", err)
	}
	defer rows.Close()

	out := []*InvoiceItem{}
	for rows.Next() {
		var (
			it          InvoiceItem
			planCodeStr *string
		)
		if err := rows.Scan(
			&it.ItemID, &it.InvoiceID, &it.Description, &planCodeStr,
			&it.Quantity, &it.UnitPrice, &it.Amount, &it.TaxRate, &it.TaxAmount,
			&it.PeriodStart, &it.PeriodEnd, &it.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan invoice item: %w", err)
		}
		if planCodeStr != nil {
			pc := PlanCode(*planCodeStr)
			it.PlanCode = &pc
		}
		out = append(out, &it)
	}
	return out, rows.Err()
}

func (r *InvoiceRepository) MarkPaid(ctx context.Context, q db.DBTX, invoiceID uuid.UUID, paidAt time.Time) error {
	tag, err := q.Exec(ctx, `
		UPDATE subscription_invoices
		SET status = 'paid', paid_at = $2, updated_at = now()
		WHERE invoice_id = $1 AND status IN ('draft', 'open', 'uncollectible')
	`, invoiceID, paidAt)
	if err != nil {
		return fmt.Errorf("mark invoice paid: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvoiceNotPayable
	}
	return nil
}

func (r *InvoiceRepository) MarkVoid(ctx context.Context, q db.DBTX, invoiceID uuid.UUID, voidedAt time.Time) error {
	tag, err := q.Exec(ctx, `
		UPDATE subscription_invoices
		SET status = 'void', voided_at = $2, updated_at = now()
		WHERE invoice_id = $1 AND status IN ('draft', 'open')
	`, invoiceID, voidedAt)
	if err != nil {
		return fmt.Errorf("void invoice: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrInvoiceNotFound
	}
	return nil
}

func scanInvoice(row interface{ Scan(...any) error }) (*SubscriptionInvoice, error) {
	var (
		inv       SubscriptionInvoice
		statusStr string
		taxStr    *string
	)
	err := row.Scan(
		&inv.InvoiceID, &inv.CompanyID, &inv.SubscriptionID, &inv.InvoiceNumber, &inv.InvoiceDate,
		&inv.PeriodStart, &inv.PeriodEnd, &inv.Currency,
		&inv.Subtotal, &inv.DiscountAmount, &inv.TaxAmount, &inv.Total,
		&statusStr, &inv.IssuedAt, &inv.DueAt, &inv.PaidAt, &inv.VoidedAt,
		&inv.CustomerGSTIN, &inv.PlaceOfSupply, &taxStr, &inv.PDFURL, &inv.Notes,
		&inv.CreatedAt, &inv.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrInvoiceNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan invoice: %w", err)
	}
	inv.Status = InvoiceStatus(statusStr)
	if taxStr != nil {
		tt := TaxType(*taxStr)
		inv.TaxType = &tt
	}
	return &inv, nil
}
