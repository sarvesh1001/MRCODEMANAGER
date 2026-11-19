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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bhavikachhabra/mr-store-manager/internal/db"
)

const (
	pushPollInterval = 5 * time.Second
	pushBatchLimit   = 50
	expoPushURL      = "https://exp.pushservice.io/push/v2/send"
)

type PushWorker struct {
	db          *db.Client
	log         *slog.Logger
	mode        string // "expo" | "log"
	accessToken string
	httpClient  *http.Client
	cancel      context.CancelFunc
	wg          sync.WaitGroup
}

func NewPushWorker(dbClient *db.Client, log *slog.Logger) *PushWorker {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("PUSH_MODE")))
	if mode == "" {
		mode = "log"
	}
	return &PushWorker{
		db:          dbClient,
		log:         log,
		mode:        mode,
		accessToken: strings.TrimSpace(os.Getenv("EXPO_ACCESS_TOKEN")),
		httpClient:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (w *PushWorker) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	w.cancel = cancel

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
	w.log.Info("push delivery worker started", "mode", w.mode, "interval", pushPollInterval.String())
}

func (w *PushWorker) Stop() {
	if w.cancel != nil {
		w.cancel()
	}
	w.wg.Wait()
	w.log.Info("push delivery worker stopped")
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

type expoMessage struct {
	To       string         `json:"to"`
	Title    string         `json:"title"`
	Body     string         `json:"body"`
	Data     map[string]any `json:"data,omitempty"`
	Sound    string         `json:"sound,omitempty"`
	Priority string         `json:"priority,omitempty"`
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
	processed := 0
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

		var batch []pendingPushRow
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
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		processed = len(batch)
		if processed == 0 {
			return nil
		}

		for _, item := range batch {
			if len(item.Tokens) == 0 {
				_, _ = tx.Exec(ctx, `
					UPDATE notification_deliveries
					SET status = 'failed', error_message = 'no active device push token'
					WHERE id = $1
				`, item.DeliveryID)
				continue
			}

			if w.mode != "expo" {
				w.log.Info("push notification (dev-log)",
					"delivery_id", item.DeliveryID,
					"type", item.Type,
					"title", item.Title,
					"tokens", len(item.Tokens),
				)
				_, _ = tx.Exec(ctx, `
					UPDATE notification_deliveries
					SET status = 'sent', provider_message_id = 'dev-log', sent_at = now()
					WHERE id = $1
				`, item.DeliveryID)
				continue
			}

			ticketID, badTokens, sendErr := w.sendExpo(ctx, item)
			for _, badTok := range badTokens {
				_, _ = tx.Exec(ctx, `
					UPDATE company_devices
					SET push_token = NULL, push_token_updated_at = now()
					WHERE company_id = $1 AND push_token = $2
				`, item.CompanyID, badTok)
			}

			if sendErr != nil {
				msg := sendErr.Error()
				if len(msg) > 500 {
					msg = msg[:500]
				}
				_, _ = tx.Exec(ctx, `
					UPDATE notification_deliveries
					SET status = 'failed', error_message = $2
					WHERE id = $1
				`, item.DeliveryID, msg)
				continue
			}

			_, _ = tx.Exec(ctx, `
				UPDATE notification_deliveries
				SET status = 'sent', provider_message_id = $2, sent_at = now()
				WHERE id = $1
			`, item.DeliveryID, ticketID)
		}
		return nil
	})
	return processed, err
}

func (w *PushWorker) sendExpo(ctx context.Context, item pendingPushRow) (ticketID string, unregisteredTokens []string, err error) {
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

	msgs := make([]expoMessage, 0, len(item.Tokens))
	sentTokens := make([]string, 0, len(item.Tokens))
	for _, tok := range item.Tokens {
		if strings.HasPrefix(tok, "ExponentPushToken[") || strings.HasPrefix(tok, "ExpoPushToken[") {
			msgs = append(msgs, expoMessage{
				To:       tok,
				Title:    item.Title,
				Body:     item.Body,
				Data:     data,
				Sound:    "default",
				Priority: "high",
			})
			sentTokens = append(sentTokens, tok)
		}
	}
	if len(msgs) == 0 {
		return "", nil, fmt.Errorf("no valid Expo push tokens for recipient")
	}

	rawBody, err := json.Marshal(msgs)
	if err != nil {
		return "", nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, expoPushURL, bytes.NewReader(rawBody))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if w.accessToken != "" {
		req.Header.Set("Authorization", "Bearer "+w.accessToken)
	}

	resp, err := w.httpClient.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("expo push request: %w", err)
	}
	defer resp.Body.Close()

	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, fmt.Errorf("expo push HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var expoResp expoResponse
	if err := json.Unmarshal(respBytes, &expoResp); err != nil {
		return "", nil, fmt.Errorf("decode expo response: %w", err)
	}

	var firstErr string
	for i, t := range expoResp.Data {
		if t.Status == "ok" && ticketID == "" {
			ticketID = t.ID
		} else if t.Status == "error" {
			if t.Details.Error == "DeviceNotRegistered" && i < len(sentTokens) {
				unregisteredTokens = append(unregisteredTokens, sentTokens[i])
			}
			if firstErr == "" {
				firstErr = t.Message
				if firstErr == "" {
					firstErr = t.Details.Error
				}
			}
		}
	}
	if ticketID == "" {
		if firstErr == "" {
			firstErr = "expo returned no ok tickets"
		}
		return "", unregisteredTokens, fmt.Errorf("%s", firstErr)
	}
	return ticketID, unregisteredTokens, nil
}
