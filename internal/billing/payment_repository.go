package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type PaymentRepository struct {
	client *db.Client
}

func NewPaymentRepository(client *db.Client) *PaymentRepository {
	return &PaymentRepository{client: client}
}

func (r *PaymentRepository) Client() *db.Client { return r.client }

type CreatePaymentParams struct {
	CompanyID        int64
	InvoiceID        *uuid.UUID
	Amount           float64
	Currency         string
	Status           PaymentStatus
	Method           *PaymentMethod
	Gateway          *Gateway
	GatewayOrderID   *string
	GatewayPaymentID *string
	GatewaySignature *string
	GatewayResponse  map[string]any
	ReferenceNumber  *string
	Notes            *string
	InitiatedAt      time.Time
	PaidAt           *time.Time
	RecordedBy       *uuid.UUID
}

const paymentSelectCols = `
	payment_id, company_id, invoice_id, amount, currency, status,
	method, gateway, gateway_order_id, gateway_payment_id, gateway_signature, gateway_response,
	reference_number, notes, initiated_at, paid_at, refunded_at, refund_reason,
	recorded_by, created_at, updated_at
`

func (r *PaymentRepository) Create(ctx context.Context, q db.DBTX, p CreatePaymentParams) (*Payment, error) {
	if p.Currency == "" {
		p.Currency = "INR"
	}
	if p.Status == "" {
		p.Status = PaymentCreated
	}
	if p.InitiatedAt.IsZero() {
		p.InitiatedAt = time.Now().UTC()
	}

	var methodStr *string
	if p.Method != nil {
		s := string(*p.Method)
		methodStr = &s
	}
	var respBytes []byte
	if p.GatewayResponse != nil {
		b, err := json.Marshal(p.GatewayResponse)
		if err != nil {
			return nil, fmt.Errorf("marshal payment gateway_response: %w", err)
		}
		respBytes = b
	}

	var paymentID uuid.UUID
	err := q.QueryRow(ctx, `
		INSERT INTO payments (
			company_id, invoice_id, amount, currency, status,
			method, gateway, gateway_order_id, gateway_payment_id, gateway_signature, gateway_response,
			reference_number, notes, initiated_at, paid_at, recorded_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		RETURNING payment_id
	`,
		p.CompanyID, p.InvoiceID, p.Amount, p.Currency, string(p.Status),
		methodStr, gatewayStr(p.Gateway), p.GatewayOrderID, p.GatewayPaymentID, p.GatewaySignature, respBytes,
		p.ReferenceNumber, p.Notes, p.InitiatedAt, p.PaidAt, p.RecordedBy,
	).Scan(&paymentID)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			strings.Contains(pgErr.ConstraintName, "gateway") {
			return nil, ErrDuplicatePayment
		}
		return nil, fmt.Errorf("insert payment: %w", err)
	}
	return r.GetByID(ctx, q, paymentID)
}

func (r *PaymentRepository) GetByID(ctx context.Context, q db.DBTX, paymentID uuid.UUID) (*Payment, error) {
	row := q.QueryRow(ctx, `
		SELECT `+paymentSelectCols+` FROM payments WHERE payment_id = $1
	`, paymentID)
	return scanPayment(row)
}

func (r *PaymentRepository) GetByIDForUpdate(ctx context.Context, tx pgx.Tx, paymentID uuid.UUID) (*Payment, error) {
	row := tx.QueryRow(ctx, `
		SELECT `+paymentSelectCols+` FROM payments WHERE payment_id = $1 FOR UPDATE
	`, paymentID)
	return scanPayment(row)
}

func (r *PaymentRepository) GetByGatewayPaymentID(ctx context.Context, q db.DBTX, gw Gateway, gatewayPaymentID string) (*Payment, error) {
	row := q.QueryRow(ctx, `
		SELECT `+paymentSelectCols+`
		FROM payments
		WHERE gateway = $1 AND gateway_payment_id = $2
	`, string(gw), gatewayPaymentID)
	return scanPayment(row)
}

func (r *PaymentRepository) GetByGatewayOrderIDForUpdate(ctx context.Context, tx pgx.Tx, gw Gateway, gatewayOrderID string) (*Payment, error) {
	row := tx.QueryRow(ctx, `
		SELECT `+paymentSelectCols+`
		FROM payments
		WHERE gateway = $1 AND gateway_order_id = $2
		ORDER BY created_at DESC
		LIMIT 1
		FOR UPDATE
	`, string(gw), gatewayOrderID)
	return scanPayment(row)
}

func (r *PaymentRepository) ListByCompanyID(ctx context.Context, q db.DBTX, companyID int64, limit, offset int) ([]*Payment, int64, error) {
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
		SELECT COUNT(*) FROM payments WHERE company_id = $1
	`, companyID).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count payments: %w", err)
	}
	if total == 0 {
		return []*Payment{}, 0, nil
	}

	rows, err := q.Query(ctx, `
		SELECT `+paymentSelectCols+`
		FROM payments
		WHERE company_id = $1
		ORDER BY created_at DESC
		LIMIT $2 OFFSET $3
	`, companyID, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("list payments: %w", err)
	}
	defer rows.Close()

	out := make([]*Payment, 0, limit)
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

type UpdatePaymentStatusParams struct {
	Status           PaymentStatus
	Method           *PaymentMethod
	GatewayPaymentID *string
	GatewaySignature *string
	GatewayResponse  map[string]any
	PaidAt           *time.Time
	Notes            *string
}

func (r *PaymentRepository) UpdateStatus(ctx context.Context, q db.DBTX, paymentID uuid.UUID, p UpdatePaymentStatusParams) error {
	var methodStr *string
	if p.Method != nil {
		s := string(*p.Method)
		methodStr = &s
	}
	var respBytes []byte
	if p.GatewayResponse != nil {
		b, err := json.Marshal(p.GatewayResponse)
		if err != nil {
			return fmt.Errorf("marshal gateway_response: %w", err)
		}
		respBytes = b
	}

	tag, err := q.Exec(ctx, `
		UPDATE payments SET
			status             = $2,
			method             = COALESCE($3, method),
			gateway_payment_id = COALESCE($4, gateway_payment_id),
			gateway_signature  = COALESCE($5, gateway_signature),
			gateway_response   = COALESCE($6, gateway_response),
			paid_at            = COALESCE($7, paid_at),
			notes              = COALESCE($8, notes),
			updated_at         = now()
		WHERE payment_id = $1
	`,
		paymentID, string(p.Status), methodStr,
		p.GatewayPaymentID, p.GatewaySignature, respBytes,
		p.PaidAt, p.Notes,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" &&
			strings.Contains(pgErr.ConstraintName, "gateway") {
			return ErrDuplicatePayment
		}
		return fmt.Errorf("update payment status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrPaymentNotFound
	}
	return nil
}

type CreateRefundParams struct {
	PaymentID       uuid.UUID
	CompanyID       int64
	Amount          float64
	Reason          string
	Status          RefundStatus
	GatewayRefundID *string
	GatewayResponse map[string]any
	InitiatedBy     *uuid.UUID
	ProcessedAt     *time.Time
}

// CreateRefundInTx validates refundable balance under row lock on the parent
// payment, inserts the refund record, and updates payment status atomically.
func (r *PaymentRepository) CreateRefundInTx(ctx context.Context, tx pgx.Tx, p CreateRefundParams) (*Refund, error) {
	pay, err := r.GetByIDForUpdate(ctx, tx, p.PaymentID)
	if err != nil {
		return nil, err
	}
	if pay.Status != PaymentSucceeded && pay.Status != PaymentPartiallyRefunded {
		return nil, ErrPaymentNotRefundable
	}

	var refundedSoFar float64
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount), 0)
		FROM refunds
		WHERE payment_id = $1 AND status IN ('pending', 'succeeded')
	`, p.PaymentID).Scan(&refundedSoFar); err != nil {
		return nil, fmt.Errorf("sum existing refunds: %w", err)
	}

	if refundedSoFar+p.Amount > pay.Amount+0.0001 {
		return nil, ErrRefundExceedsPayment
	}

	if p.Status == "" {
		p.Status = RefundPending
	}
	var respBytes []byte
	if p.GatewayResponse != nil {
		b, err := json.Marshal(p.GatewayResponse)
		if err != nil {
			return nil, fmt.Errorf("marshal refund gateway_response: %w", err)
		}
		respBytes = b
	}

	var refundID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO refunds (
			payment_id, company_id, amount, reason, status,
			gateway_refund_id, gateway_response, initiated_by, processed_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		RETURNING refund_id
	`,
		p.PaymentID, pay.CompanyID, p.Amount, p.Reason, string(p.Status),
		p.GatewayRefundID, respBytes, p.InitiatedBy, p.ProcessedAt,
	).Scan(&refundID)
	if err != nil {
		return nil, fmt.Errorf("insert refund: %w", err)
	}

	newPayStatus := PaymentPartiallyRefunded
	if refundedSoFar+p.Amount >= pay.Amount-0.0001 {
		newPayStatus = PaymentRefunded
	}
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx, `
		UPDATE payments
		SET status = $2, refunded_at = $3, refund_reason = $4, updated_at = now()
		WHERE payment_id = $1
	`, p.PaymentID, string(newPayStatus), now, p.Reason); err != nil {
		return nil, fmt.Errorf("update payment refund status: %w", err)
	}

	return r.GetRefundByID(ctx, tx, refundID)
}

func (r *PaymentRepository) GetRefundByID(ctx context.Context, q db.DBTX, refundID uuid.UUID) (*Refund, error) {
	row := q.QueryRow(ctx, `
		SELECT refund_id, payment_id, company_id, amount, reason, status,
		       gateway_refund_id, gateway_response, initiated_by, processed_at, created_at
		FROM refunds
		WHERE refund_id = $1
	`, refundID)
	return scanRefund(row)
}

func (r *PaymentRepository) ListRefundsByPaymentID(ctx context.Context, q db.DBTX, paymentID uuid.UUID) ([]*Refund, error) {
	rows, err := q.Query(ctx, `
		SELECT refund_id, payment_id, company_id, amount, reason, status,
		       gateway_refund_id, gateway_response, initiated_by, processed_at, created_at
		FROM refunds
		WHERE payment_id = $1
		ORDER BY created_at DESC
	`, paymentID)
	if err != nil {
		return nil, fmt.Errorf("list refunds: %w", err)
	}
	defer rows.Close()

	out := []*Refund{}
	for rows.Next() {
		rf, err := scanRefund(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rf)
	}
	return out, rows.Err()
}

func scanPayment(row interface{ Scan(...any) error }) (*Payment, error) {
	var (
		p          Payment
		statusStr  string
		methodStr  *string
		gatewayStr *string
		respBytes  []byte
	)
	err := row.Scan(
		&p.PaymentID, &p.CompanyID, &p.InvoiceID, &p.Amount, &p.Currency, &statusStr,
		&methodStr, &gatewayStr, &p.GatewayOrderID, &p.GatewayPaymentID, &p.GatewaySignature, &respBytes,
		&p.ReferenceNumber, &p.Notes, &p.InitiatedAt, &p.PaidAt, &p.RefundedAt, &p.RefundReason,
		&p.RecordedBy, &p.CreatedAt, &p.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrPaymentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan payment: %w", err)
	}
	p.Status = PaymentStatus(statusStr)
	if methodStr != nil {
		m := PaymentMethod(*methodStr)
		p.Method = &m
	}
	if gatewayStr != nil {
		g := Gateway(*gatewayStr)
		p.Gateway = &g
	}
	if len(respBytes) > 0 {
		_ = json.Unmarshal(respBytes, &p.GatewayResponse)
	}
	return &p, nil
}

func scanRefund(row interface{ Scan(...any) error }) (*Refund, error) {
	var (
		rf        Refund
		statusStr string
		respBytes []byte
	)
	err := row.Scan(
		&rf.RefundID, &rf.PaymentID, &rf.CompanyID, &rf.Amount, &rf.Reason, &statusStr,
		&rf.GatewayRefundID, &respBytes, &rf.InitiatedBy, &rf.ProcessedAt, &rf.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrPaymentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan refund: %w", err)
	}
	rf.Status = RefundStatus(statusStr)
	if len(respBytes) > 0 {
		_ = json.Unmarshal(respBytes, &rf.GatewayResponse)
	}
	return &rf, nil
}
