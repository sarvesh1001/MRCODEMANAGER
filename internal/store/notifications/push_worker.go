package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const (
	pushPollInterval      = 5 * time.Second
	pushStalePollInterval = 2 * time.Minute
	pushStaleThreshold    = "2 minutes"
	pushBatchLimit        = 50
	expoMaxChunkSize      = 100
	expoPushURL           = "https://exp.pushservice.io/push/v2/send"
)

type PushWorker struct {
	db              *db.Client
	log             *slog.Logger
	mode            string // "all" | "expo" | "webpush" | "log"
	accessToken     string
	vapidPublicKey  string
	vapidPrivateKey string
	vapidSubject    string
	httpClient      *http.Client
	cancel          context.CancelFunc
	wg              sync.WaitGroup
}

func NewPushWorker(dbClient *db.Client, log *slog.Logger) *PushWorker {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("PUSH_MODE")))
	if mode == "" {
		mode = "log"
	}
	vapidSub := strings.TrimSpace(os.Getenv("VAPID_SUBJECT"))
	if vapidSub == "" {
		vapidSub = "mailto:admin@mrstore.app"
	}
	return &PushWorker{
		db:              dbClient,
		log:             log,
		mode:            mode,
		accessToken:     strings.TrimSpace(os.Getenv("EXPO_ACCESS_TOKEN")),
		vapidPublicKey:  strings.TrimSpace(os.Getenv("VAPID_PUBLIC_KEY")),
		vapidPrivateKey: strings.TrimSpace(os.Getenv("VAPID_PRIVATE_KEY")),
		vapidSubject:    vapidSub,
		httpClient:      &http.Client{Timeout: 10 * time.Second},
	}
}

func (w *PushWorker) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel

	// Recover any rows left in 'processing' if a previous pod crashed mid-send.
	if n, err := w.recoverStaleProcessing(ctx); err == nil && n > 0 {
		w.log.Warn("recovered stale push deliveries", "count", n)
	}

	// Periodic stale-delivery reaper.
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(pushStalePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if n, err := w.recoverStaleProcessing(ctx); err == nil && n > 0 {
					w.log.Warn("recovered stale push deliveries", "count", n)
				}
			}
		}
	}()

	// Main delivery loop.
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		ticker := time.NewTicker(pushPollInterval)
		defer ticker.Stop()

		for {
			for {
				if ctx.Err() != nil {
					return
				}
				processed, err := w.processBatch(ctx)
				if err != nil && ctx.Err() == nil {
					w.log.Error("push delivery worker batch failed", "err", err)
					break
				}
				if processed < pushBatchLimit {
					break
				}
			}

			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	w.log.Info(
		"push delivery worker started",
		"mode", w.mode,
		"vapid_enabled", w.vapidPublicKey != "" && w.vapidPrivateKey != "",
		"interval", pushPollInterval.String(),
	)
}

func (w *PushWorker) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
	w.log.Info("push delivery worker stopped")
}

func (w *PushWorker) recoverStaleProcessing(ctx context.Context) (int64, error) {
	tag, err := w.db.DBTX().Exec(ctx, `
		UPDATE notification_deliveries
		SET status = 'pending', claimed_at = NULL
		WHERE status = 'processing'
		  AND claimed_at < now() - $1::interval
	`, pushStaleThreshold)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

type pendingPushRow struct {
	DeliveryID      uuid.UUID
	NotificationID  uuid.UUID
	CompanyID       int64
	RecipientUserID *uuid.UUID
	Type            string
	Title           string
	Body            string
	Payload         json.RawMessage
	Tokens          []string
}

type deliveryOutcome struct {
	DeliveryID uuid.UUID
	CompanyID  int64
	Status     string // "sent" | "failed"
	TicketID   string
	ErrMsg     string
	BadTokens  []string
}

type expoMessage struct {
	To       string         `json:"to"`
	Title    string         `json:"title"`
	Body     string         `json:"body"`
	Data     map[string]any `json:"data,omitempty"`
	Sound    string         `json:"sound,omitempty"`
	Priority string         `json:"priority,omitempty"`
}

type queuedExpoMsg struct {
	RowIdx int
	Token  string
	Msg    expoMessage
}

type expoTicket struct {
	Status  string `json:"status"`
	ID      string `json:"id"`
	Message string `json:"message"`
	Details struct {
		Error string `json:"error"`
	} `json:"details"`
}

type expoResponse struct {
	Data []expoTicket `json:"data"`
}

func (w *PushWorker) processBatch(ctx context.Context) (int, error) {
	// ── Phase 1: Claim batch in a short transaction (<5ms) ──────────────────
	batch, err := w.claimBatch(ctx)
	if err != nil {
		return 0, err
	}
	if len(batch) == 0 {
		return 0, nil
	}

	// ── Phase 2: Deliver outside any DB transaction / row lock ──────────────
	outcomes := w.deliverBatch(ctx, batch)

	// ── Phase 3: Persist outcomes in a short batch transaction ──────────────
	// Use WithoutCancel so deliveries that already left over HTTP are still
	// marked sent/failed even if shutdown is triggered mid-batch.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if err := w.persistOutcomes(persistCtx, outcomes); err != nil {
		return len(batch), fmt.Errorf("persist push outcomes: %w", err)
	}
	return len(batch), nil
}

func (w *PushWorker) claimBatch(ctx context.Context) ([]pendingPushRow, error) {
	var batch []pendingPushRow
	err := w.db.WithTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT nd.id, nd.notification_id, n.company_id, n.recipient_user_id,
			       n.type, n.title, n.body, n.payload,
			       COALESCE(
			           ARRAY(
			               SELECT DISTINCT cd.push_token
			               FROM company_devices cd
			               WHERE cd.company_id = n.company_id
			                 AND cd.user_id = n.recipient_user_id
			                 AND cd.revoked_at IS NULL
			                 AND cd.push_token IS NOT NULL
			                 AND cd.push_token <> ''
			           ),
			           '{}'::text[]
			       ) AS push_tokens
			FROM notification_deliveries nd
			JOIN notifications n ON n.id = nd.notification_id
			WHERE nd.channel = 'push' AND nd.status = 'pending'
			ORDER BY nd.created_at ASC
			LIMIT $1
			FOR UPDATE OF nd SKIP LOCKED
		`, pushBatchLimit)
		if err != nil {
			return fmt.Errorf("select pending push deliveries: %w", err)
		}

		ids := make([]uuid.UUID, 0, pushBatchLimit)
		for rows.Next() {
			var r pendingPushRow
			if err := rows.Scan(
				&r.DeliveryID, &r.NotificationID, &r.CompanyID, &r.RecipientUserID,
				&r.Type, &r.Title, &r.Body, &r.Payload, &r.Tokens,
			); err != nil {
				rows.Close()
				return fmt.Errorf("scan pending push delivery: %w", err)
			}
			batch = append(batch, r)
			ids = append(ids, r.DeliveryID)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		if len(ids) == 0 {
			return nil
		}

		if _, err := tx.Exec(ctx, `
			UPDATE notification_deliveries
			SET status = 'processing', claimed_at = now()
			WHERE id = ANY($1::uuid[])
		`, ids); err != nil {
			return fmt.Errorf("mark push deliveries processing: %w", err)
		}
		return nil
	})
	return batch, err
}

func (w *PushWorker) deliverBatch(ctx context.Context, batch []pendingPushRow) []deliveryOutcome {
	outcomes := make([]deliveryOutcome, len(batch))
	for i, item := range batch {
		outcomes[i] = deliveryOutcome{
			DeliveryID: item.DeliveryID,
			CompanyID:  item.CompanyID,
		}
	}

	if w.mode == "log" {
		for i, item := range batch {
			if len(item.Tokens) == 0 {
				outcomes[i].Status = "failed"
				outcomes[i].ErrMsg = "no active device push token"
				continue
			}
			w.log.Info("push notification (dev-log)",
				"delivery_id", item.DeliveryID,
				"type", item.Type,
				"title", item.Title,
				"tokens", len(item.Tokens),
			)
			outcomes[i].Status = "sent"
			outcomes[i].TicketID = "dev-log"
		}
		return outcomes
	}

	allowExpo := w.mode == "expo" || w.mode == "all"
	allowWebPush := (w.mode == "webpush" || w.mode == "all" || w.mode == "expo") &&
		w.vapidPublicKey != "" && w.vapidPrivateKey != ""

	var queued []queuedExpoMsg
	for i, item := range batch {
		if len(item.Tokens) == 0 {
			outcomes[i].Status = "failed"
			outcomes[i].ErrMsg = "no active device push token"
			continue
		}

		data := buildExpoData(item)
		validForRow := 0

		for _, rawTok := range item.Tokens {
			tok := strings.TrimSpace(rawTok)

			if allowExpo && (strings.HasPrefix(tok, "ExponentPushToken[") || strings.HasPrefix(tok, "ExpoPushToken[")) {
				queued = append(queued, queuedExpoMsg{
					RowIdx: i,
					Token:  tok,
					Msg: expoMessage{
						To:       tok,
						Title:    item.Title,
						Body:     item.Body,
						Data:     data,
						Sound:    "default",
						Priority: "high",
					},
				})
				validForRow++
				continue
			}

			if allowWebPush && strings.HasPrefix(tok, "{") {
				var sub webpush.Subscription
				if err := json.Unmarshal([]byte(tok), &sub); err == nil && sub.Endpoint != "" {
					validForRow++
					w.sendWebPush(item, tok, &sub, data, &outcomes[i])
				}
			}
		}

		if validForRow == 0 {
			outcomes[i].Status = "failed"
			outcomes[i].ErrMsg = "no valid Expo or WebPush tokens for recipient"
		}
	}

	// Send Expo messages in chunks of up to 100 (Expo API limit).
	for start := 0; start < len(queued); start += expoMaxChunkSize {
		end := start + expoMaxChunkSize
		if end > len(queued) {
			end = len(queued)
		}
		chunk := queued[start:end]

		tickets, sendErr := w.sendExpoChunk(ctx, chunk)
		if sendErr != nil {
			errMsg := truncateErr(sendErr.Error(), 500)
			for _, qm := range chunk {
				out := &outcomes[qm.RowIdx]
				if out.ErrMsg == "" {
					out.ErrMsg = errMsg
				}
			}
			continue
		}

		for j, qm := range chunk {
			out := &outcomes[qm.RowIdx]
			if j >= len(tickets) {
				if out.ErrMsg == "" {
					out.ErrMsg = "expo response missing ticket"
				}
				continue
			}
			t := tickets[j]
			if t.Status == "ok" {
				if out.TicketID == "" {
					out.TicketID = t.ID
				}
			} else if t.Status == "error" {
				if t.Details.Error == "DeviceNotRegistered" {
					out.BadTokens = append(out.BadTokens, qm.Token)
				}
				if out.ErrMsg == "" {
					msg := t.Message
					if msg == "" {
						msg = t.Details.Error
					}
					if msg == "" {
						msg = "expo push error"
					}
					out.ErrMsg = truncateErr(msg, 500)
				}
			}
		}
	}

	for i := range outcomes {
		if outcomes[i].Status != "" {
			continue
		}
		if outcomes[i].TicketID != "" {
			outcomes[i].Status = "sent"
		} else {
			outcomes[i].Status = "failed"
			if outcomes[i].ErrMsg == "" {
				outcomes[i].ErrMsg = "push delivery returned no ok tickets"
			}
		}
	}

	return outcomes
}

func (w *PushWorker) sendWebPush(
	item pendingPushRow,
	rawTok string,
	sub *webpush.Subscription,
	data map[string]any,
	out *deliveryOutcome,
) {
	payloadBytes, err := json.Marshal(map[string]any{
		"title": item.Title,
		"body":  item.Body,
		"data":  data,
	})
	if err != nil {
		if out.ErrMsg == "" {
			out.ErrMsg = truncateErr(err.Error(), 500)
		}
		return
	}

	resp, err := webpush.SendNotification(payloadBytes, sub, &webpush.Options{
		HTTPClient:      w.httpClient,
		Subscriber:      w.vapidSubject,
		VAPIDPublicKey:  w.vapidPublicKey,
		VAPIDPrivateKey: w.vapidPrivateKey,
		TTL:             86400,
		Urgency:         webpush.UrgencyHigh,
	})
	if err != nil {
		if out.ErrMsg == "" {
			out.ErrMsg = truncateErr(fmt.Sprintf("webpush send: %v", err), 500)
		}
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if out.TicketID == "" {
			out.TicketID = "webpush"
		}
		return
	}

	if resp.StatusCode == http.StatusGone || resp.StatusCode == http.StatusNotFound {
		out.BadTokens = append(out.BadTokens, rawTok)
	}
	if out.ErrMsg == "" {
		out.ErrMsg = truncateErr(
			fmt.Sprintf("webpush HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody))),
			500,
		)
	}
}

func (w *PushWorker) sendExpoChunk(ctx context.Context, chunk []queuedExpoMsg) ([]expoTicket, error) {
	msgs := make([]expoMessage, len(chunk))
	for i, qm := range chunk {
		msgs[i] = qm.Msg
	}

	rawBody, err := json.Marshal(msgs)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, expoPushURL, bytes.NewReader(rawBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if w.accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+w.accessToken)
	}

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("expo push request: %w", err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("expo push HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var expoResp expoResponse
	if err := json.Unmarshal(respBytes, &expoResp); err != nil {
		return nil, fmt.Errorf("decode expo response: %w", err)
	}
	return expoResp.Data, nil
}

func (w *PushWorker) persistOutcomes(ctx context.Context, outcomes []deliveryOutcome) error {
	return w.db.WithTx(ctx, func(tx pgx.Tx) error {
		pgBatch := &pgx.Batch{}
		queuedOps := 0

		for _, out := range outcomes {
			for _, badTok := range out.BadTokens {
				pgBatch.Queue(`
					UPDATE company_devices
					SET push_token = NULL, push_token_updated_at = now()
					WHERE company_id = $1 AND push_token = $2
				`, out.CompanyID, badTok)
				queuedOps++
			}

			if out.Status == "sent" {
				pgBatch.Queue(`
					UPDATE notification_deliveries
					SET status = 'sent', provider_message_id = $2, error_message = NULL, sent_at = now(), claimed_at = NULL
					WHERE id = $1
				`, out.DeliveryID, out.TicketID)
			} else {
				pgBatch.Queue(`
					UPDATE notification_deliveries
					SET status = 'failed', error_message = $2, claimed_at = NULL
					WHERE id = $1
				`, out.DeliveryID, truncateErr(out.ErrMsg, 500))
			}
			queuedOps++
		}

		if queuedOps == 0 {
			return nil
		}

		br := tx.SendBatch(ctx, pgBatch)
		for i := 0; i < queuedOps; i++ {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return err
			}
		}
		return br.Close()
	})
}

func buildExpoData(item pendingPushRow) map[string]any {
	data := map[string]any{
		"notification_id": item.NotificationID.String(),
		"type":            item.Type,
	}
	if len(item.Payload) > 0 {
		var parsed map[string]any
		if json.Unmarshal(item.Payload, &parsed) == nil {
			for k, v := range parsed {
				data[k] = v
			}
		}
	}
	return data
}

func truncateErr(msg string, max int) string {
	if len(msg) <= max {
		return msg
	}
	return msg[:max]
}
