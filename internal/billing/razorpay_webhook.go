package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

type RazorpayWebhookService struct {
	db            *db.Client
	webhookSecret string
	invRepo       *InvoiceRepository
	payRepo       *PaymentRepository
	subRepo       *SubscriptionRepository
	paySvc        *PaymentService
	log           *slog.Logger
}

func NewRazorpayWebhookService(
	db *db.Client,
	webhookSecret string,
	invRepo *InvoiceRepository,
	payRepo *PaymentRepository,
	subRepo *SubscriptionRepository,
	paySvc *PaymentService,
	log *slog.Logger,
) *RazorpayWebhookService {
	return &RazorpayWebhookService{
		db:            db,
		webhookSecret: webhookSecret,
		invRepo:       invRepo,
		payRepo:       payRepo,
		subRepo:       subRepo,
		paySvc:        paySvc,
		log:           log,
	}
}

type razorpayWebhookEnvelope struct {
	Event   string `json:"event"`
	Payload struct {
		Payment *struct {
			Entity razorpayPaymentEntity `json:"entity"`
		} `json:"payment"`
		Refund *struct {
			Entity razorpayRefundEntity `json:"entity"`
		} `json:"refund"`
	} `json:"payload"`
}

type razorpayPaymentEntity struct {
	ID       string            `json:"id"`
	Amount   int64             `json:"amount"` // paise
	Currency string            `json:"currency"`
	Status   string            `json:"status"`
	OrderID  string            `json:"order_id"`
	Method   string            `json:"method"`
	Notes    map[string]string `json:"notes"`
}

type razorpayRefundEntity struct {
	ID        string `json:"id"`
	PaymentID string `json:"payment_id"`
	Amount    int64  `json:"amount"` // paise
	Status    string `json:"status"`
}

// VerifySignature validates X-Razorpay-Signature (HMAC-SHA256 hex digest of raw body).
func (w *RazorpayWebhookService) VerifySignature(rawBody []byte, signature string) error {
	if w.webhookSecret == "" {
		return fmt.Errorf("razorpay webhook secret is not configured")
	}
	if signature == "" {
		return ErrInvalidWebhookSignature
	}
	mac := hmac.New(sha256.New, []byte(w.webhookSecret))
	mac.Write(rawBody)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(strings.ToLower(strings.TrimSpace(signature)))) {
		return ErrInvalidWebhookSignature
	}
	return nil
}

// Process verifies the Razorpay signature, deduplicates against webhook_events,
// and executes the matching state transition idempotently.
func (w *RazorpayWebhookService) Process(
	ctx context.Context,
	rawBody []byte,
	signature string,
	gatewayEventID string,
) (WebhookStatus, error) {
	if err := w.VerifySignature(rawBody, signature); err != nil {
		return "", err
	}

	var env razorpayWebhookEnvelope
	if err := json.Unmarshal(rawBody, &env); err != nil {
		return "", fmt.Errorf("decode webhook payload: %w", err)
	}
	if env.Event == "" {
		return "", fmt.Errorf("webhook event type is required")
	}

	if gatewayEventID == "" {
		sum := sha256.Sum256(rawBody)
		gatewayEventID = "sha256:" + hex.EncodeToString(sum[:])
	}

	// Step 1: Record receipt in webhook_events (persisted even if processing fails).
	var (
		dbEventID uuid.UUID
		curStatus string
	)
	err := w.db.WithTx(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO webhook_events (gateway, gateway_event_id, event_type, payload, status)
			VALUES ('razorpay', $1, $2, $3, 'pending')
			ON CONFLICT (gateway, gateway_event_id) DO UPDATE
				SET retry_count = webhook_events.retry_count + 1
			RETURNING event_id, status
		`, gatewayEventID, env.Event, rawBody).Scan(&dbEventID, &curStatus)
	})
	if err != nil {
		return "", fmt.Errorf("record webhook event: %w", err)
	}

	if curStatus == string(WebhookProcessed) || curStatus == string(WebhookIgnored) {
		w.log.Info("razorpay webhook already handled (idempotent skip)",
			"gateway_event_id", gatewayEventID, "status", curStatus)
		return WebhookStatus(curStatus), nil
	}

	// Step 2: Execute business handling inside its own transaction.
	var finalStatus WebhookStatus
	procErr := w.db.WithTx(ctx, func(tx pgx.Tx) error {
		switch env.Event {
		case "payment.captured":
			if env.Payload.Payment == nil {
				return fmt.Errorf("missing payment entity in payment.captured")
			}
			if err := w.handlePaymentCaptured(ctx, tx, env.Payload.Payment.Entity, rawBody); err != nil {
				return err
			}
			finalStatus = WebhookProcessed

		case "payment.failed":
			if env.Payload.Payment == nil {
				return fmt.Errorf("missing payment entity in payment.failed")
			}
			if err := w.handlePaymentFailed(ctx, tx, env.Payload.Payment.Entity, rawBody); err != nil {
				return err
			}
			finalStatus = WebhookProcessed

		case "refund.processed":
			if env.Payload.Refund == nil {
				return fmt.Errorf("missing refund entity in refund.processed")
			}
			if err := w.handleRefundProcessed(ctx, tx, env.Payload.Refund.Entity, rawBody); err != nil {
				return err
			}
			finalStatus = WebhookProcessed

		default:
			finalStatus = WebhookIgnored
		}
		return nil
	})

	// Step 3: Update webhook_events outcome.
	if procErr != nil {
		errMsg := procErr.Error()
		_, _ = w.db.DBTX().Exec(ctx, `
			UPDATE webhook_events
			SET status = 'failed', error = $2
			WHERE event_id = $1
		`, dbEventID, errMsg)
		return WebhookFailed, procErr
	}

	now := time.Now().UTC()
	if _, err := w.db.DBTX().Exec(ctx, `
		UPDATE webhook_events
		SET status = $2, processed_at = $3, error = NULL
		WHERE event_id = $1
	`, dbEventID, string(finalStatus), now); err != nil {
		w.log.Warn("failed to update webhook_events status", "event_id", dbEventID, "err", err)
	}

	return finalStatus, nil
}

func (w *RazorpayWebhookService) handlePaymentCaptured(
	ctx context.Context,
	tx pgx.Tx,
	ent razorpayPaymentEntity,
	rawBody []byte,
) error {
	if ent.ID == "" {
		return fmt.Errorf("razorpay payment id missing")
	}

	// Idempotency guard: already recorded?
	if existing, err := w.payRepo.GetByGatewayPaymentID(ctx, tx, GatewayRazorpay, ent.ID); err == nil && existing.Status == PaymentSucceeded {
		return nil
	} else if err != nil && !errors.Is(err, ErrPaymentNotFound) {
		return err
	}

	amountINR := round2(float64(ent.Amount) / 100.0)
	if amountINR <= 0 {
		return fmt.Errorf("invalid captured amount %d", ent.Amount)
	}

	var respMap map[string]any
	_ = json.Unmarshal(rawBody, &respMap)

	var methodPtr *PaymentMethod
	if m := PaymentMethod(ent.Method); m.Valid() {
		methodPtr = &m
	}

	now := time.Now().UTC()
	gw := GatewayRazorpay
	gwPayID := ent.ID

	var pay *Payment
	if ent.OrderID != "" {
		existing, err := w.payRepo.GetByGatewayOrderIDForUpdate(ctx, tx, GatewayRazorpay, ent.OrderID)
		if err == nil {
			if err := w.payRepo.UpdateStatus(ctx, tx, existing.PaymentID, UpdatePaymentStatusParams{
				Status:           PaymentSucceeded,
				Method:           methodPtr,
				GatewayPaymentID: &gwPayID,
				GatewayResponse:  respMap,
				PaidAt:           &now,
			}); err != nil {
				return err
			}
			pay, err = w.payRepo.GetByID(ctx, tx, existing.PaymentID)
			if err != nil {
				return err
			}
		} else if !errors.Is(err, ErrPaymentNotFound) {
			return err
		}
	}

	if pay == nil {
		companyID, invoiceID, err := w.resolveContextFromNotes(ctx, tx, ent.Notes)
		if err != nil {
			return err
		}
		var orderIDPtr *string
		if ent.OrderID != "" {
			orderIDPtr = &ent.OrderID
		}
		curr := ent.Currency
		if curr == "" {
			curr = "INR"
		}
		pay, err = w.payRepo.Create(ctx, tx, CreatePaymentParams{
			CompanyID:        companyID,
			InvoiceID:        invoiceID,
			Amount:           amountINR,
			Currency:         curr,
			Status:           PaymentSucceeded,
			Method:           methodPtr,
			Gateway:          &gw,
			GatewayOrderID:   orderIDPtr,
			GatewayPaymentID: &gwPayID,
			GatewayResponse:  respMap,
			InitiatedAt:      now,
			PaidAt:           &now,
		})
		if err != nil {
			return err
		}
	}

	if pay.InvoiceID != nil {
		inv, err := w.invRepo.GetByIDForUpdate(ctx, tx, *pay.InvoiceID)
		if err == nil && inv.Status != InvoicePaid && inv.Status != InvoiceVoid {
			if err := w.invRepo.MarkPaid(ctx, tx, inv.InvoiceID, now); err != nil {
				return err
			}
		} else if err != nil && !errors.Is(err, ErrInvoiceNotFound) {
			return err
		}
	}

	return w.paySvc.activateOrExtendSubInTx(ctx, tx, pay.CompanyID, pay.PaymentID, amountINR, ActorWebhook, nil, pay.InvoiceID)
}

func (w *RazorpayWebhookService) handlePaymentFailed(
	ctx context.Context,
	tx pgx.Tx,
	ent razorpayPaymentEntity,
	rawBody []byte,
) error {
	var respMap map[string]any
	_ = json.Unmarshal(rawBody, &respMap)

	var methodPtr *PaymentMethod
	if m := PaymentMethod(ent.Method); m.Valid() {
		methodPtr = &m
	}
	gwPayID := ent.ID

	var companyID int64
	if ent.OrderID != "" {
		existing, err := w.payRepo.GetByGatewayOrderIDForUpdate(ctx, tx, GatewayRazorpay, ent.OrderID)
		if err == nil {
			companyID = existing.CompanyID
			if err := w.payRepo.UpdateStatus(ctx, tx, existing.PaymentID, UpdatePaymentStatusParams{
				Status:           PaymentFailed,
				Method:           methodPtr,
				GatewayPaymentID: &gwPayID,
				GatewayResponse:  respMap,
			}); err != nil {
				return err
			}
		} else if !errors.Is(err, ErrPaymentNotFound) {
			return err
		}
	}

	if companyID == 0 {
		cid, invoiceID, err := w.resolveContextFromNotes(ctx, tx, ent.Notes)
		if err != nil {
			return err
		}
		companyID = cid
		amountINR := round2(float64(ent.Amount) / 100.0)
		if amountINR > 0 {
			gw := GatewayRazorpay
			var orderIDPtr *string
			if ent.OrderID != "" {
				orderIDPtr = &ent.OrderID
			}
			if _, err := w.payRepo.Create(ctx, tx, CreatePaymentParams{
				CompanyID:        companyID,
				InvoiceID:        invoiceID,
				Amount:           amountINR,
				Currency:         "INR",
				Status:           PaymentFailed,
				Method:           methodPtr,
				Gateway:          &gw,
				GatewayOrderID:   orderIDPtr,
				GatewayPaymentID: &gwPayID,
				GatewayResponse:  respMap,
			}); err != nil && !errors.Is(err, ErrDuplicatePayment) {
				return err
			}
		}
	}

	sub, err := w.subRepo.GetActiveByCompanyIDForUpdate(ctx, tx, companyID)
	if err != nil {
		if errors.Is(err, ErrNoActiveSubscription) {
			return nil
		}
		return err
	}

	return w.subRepo.AppendEvent(ctx, tx, AppendEventParams{
		SubscriptionID: sub.SubscriptionID,
		CompanyID:      companyID,
		EventType:      EventPaymentFailed,
		FromStatus:     strPtr(string(sub.Status)),
		ToStatus:       strPtr(string(sub.Status)),
		FromPlanCode:   strPtr(string(sub.PlanCode)),
		ToPlanCode:     strPtr(string(sub.PlanCode)),
		Metadata: map[string]any{
			"gateway_payment_id": ent.ID,
			"gateway_order_id":   ent.OrderID,
		},
		ActorType: ActorWebhook,
		ActorID:   nil,
	})
}

func (w *RazorpayWebhookService) handleRefundProcessed(
	ctx context.Context,
	tx pgx.Tx,
	ent razorpayRefundEntity,
	rawBody []byte,
) error {
	if ent.PaymentID == "" || ent.ID == "" {
		return fmt.Errorf("razorpay refund missing id or payment_id")
	}

	// Deduplicate by gateway_refund_id.
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM refunds WHERE gateway_refund_id = $1)
	`, ent.ID).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}

	pay, err := w.payRepo.GetByGatewayPaymentID(ctx, tx, GatewayRazorpay, ent.PaymentID)
	if err != nil {
		return err
	}

	var respMap map[string]any
	_ = json.Unmarshal(rawBody, &respMap)

	now := time.Now().UTC()
	gwRefundID := ent.ID
	_, err = w.payRepo.CreateRefundInTx(ctx, tx, CreateRefundParams{
		PaymentID:       pay.PaymentID,
		CompanyID:       pay.CompanyID,
		Amount:          round2(float64(ent.Amount) / 100.0),
		Reason:          "gateway refund processed",
		Status:          RefundSucceeded,
		GatewayRefundID: &gwRefundID,
		GatewayResponse: respMap,
		ProcessedAt:     &now,
	})
	return err
}

func (w *RazorpayWebhookService) resolveContextFromNotes(
	ctx context.Context,
	tx pgx.Tx,
	notes map[string]string,
) (int64, *uuid.UUID, error) {
	var companyID int64
	if raw := notes["company_id"]; raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			return 0, nil, fmt.Errorf("invalid notes.company_id %q", raw)
		}
		companyID = id
	} else if rawUUID := notes["company_uuid"]; rawUUID != "" {
		cu, err := uuid.Parse(rawUUID)
		if err != nil {
			return 0, nil, fmt.Errorf("invalid notes.company_uuid %q", rawUUID)
		}
		if err := tx.QueryRow(ctx, `SELECT id FROM companies WHERE company_uuid = $1`, cu).Scan(&companyID); err != nil {
			return 0, nil, fmt.Errorf("resolve company_uuid %q: %w", rawUUID, err)
		}
	} else {
		return 0, nil, fmt.Errorf("razorpay payment notes missing company_id/company_uuid")
	}

	var invoiceID *uuid.UUID
	if rawInv := notes["invoice_id"]; rawInv != "" {
		id, err := uuid.Parse(rawInv)
		if err != nil {
			return 0, nil, fmt.Errorf("invalid notes.invoice_id %q", rawInv)
		}
		invoiceID = &id
	}
	return companyID, invoiceID, nil
}
