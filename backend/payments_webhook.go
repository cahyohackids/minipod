package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Sumopod sends webhooks through Svix. The signature covers
// "<svix-id>.<svix-timestamp>.<raw body>" with HMAC-SHA256, using the
// base64 secret after the "whsec_" prefix (Sumopod Quick Start, 2026-12-11).

const (
	webhookMaxBodySize   = 64 * 1024
	webhookTimestampSkew = 5 * time.Minute
)

var (
	ErrWebhookMissingHeaders = errors.New("missing svix headers")
	ErrWebhookBadTimestamp   = errors.New("svix timestamp outside tolerance")
	ErrWebhookBadSignature   = errors.New("svix signature mismatch")
	ErrWebhookBadSecret      = errors.New("webhook secret is not a valid whsec_ value")
)

// verifySvixSignature checks that the request really came from Sumopod and
// is recent. now is passed in so tests can use fixed timestamps.
func verifySvixSignature(
	secret, svixID, svixTimestamp, svixSignature string,
	body []byte,
	now time.Time,
) error {

	if svixID == "" || svixTimestamp == "" || svixSignature == "" {
		return ErrWebhookMissingHeaders
	}

	seconds, err := strconv.ParseInt(svixTimestamp, 10, 64)
	if err != nil {
		return ErrWebhookBadTimestamp
	}

	sentAt := time.Unix(seconds, 0)
	if now.Sub(sentAt) > webhookTimestampSkew ||
		sentAt.Sub(now) > webhookTimestampSkew {
		return ErrWebhookBadTimestamp
	}

	key, err := base64.StdEncoding.DecodeString(
		strings.TrimPrefix(secret, "whsec_"),
	)
	if err != nil || len(key) == 0 {
		return ErrWebhookBadSecret
	}

	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(svixID + "." + svixTimestamp + "."))
	mac.Write(body)
	expected := mac.Sum(nil)

	// The header can hold several "v1,<base64>" entries (e.g. right after
	// a secret rotation). One valid entry is enough.
	for _, part := range strings.Fields(svixSignature) {
		version, encoded, ok := strings.Cut(part, ",")
		if !ok || version != "v1" {
			continue
		}

		received, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			continue
		}

		if hmac.Equal(received, expected) {
			return nil
		}
	}

	return ErrWebhookBadSignature
}

type sumopodWebhookEvent struct {
	EventType string          `json:"event_type"`
	Data      json.RawMessage `json:"data"`
}

// sumopodWebhookData is decoded leniently on purpose: Sumopod only documents
// the payment.completed body, so numbers may arrive quoted and timestamps
// may be empty or missing on other events.
type sumopodWebhookData struct {
	PaymentID     string      `json:"payment_id"`
	OrderID       string      `json:"order_id"`
	Amount        json.Number `json:"amount"`
	Fee           json.Number `json:"fee"`
	NetAmount     json.Number `json:"net_amount"`
	Status        string      `json:"status"`
	PaymentMethod string      `json:"payment_method"`
	PaidAt        string      `json:"paid_at"`
	SettledAt     string      `json:"settled_at"`
}

// webhookOutcome is what the handler reports back; tests check it too.
type webhookOutcome struct {
	Status  int
	Result  string
	OrderID string
}

func paymentWebhookHandler(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		secret := strings.TrimSpace(os.Getenv("SUMOPOD_WEBHOOK_SECRET"))
		if secret == "" {
			http.Error(w, "Webhook not configured", http.StatusServiceUnavailable)
			return
		}

		// Read the raw bytes first. The signature is over these exact bytes,
		// so we must not decode JSON before verifying.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, webhookMaxBodySize))
		if err != nil {
			http.Error(w, "Invalid body", http.StatusBadRequest)
			return
		}

		err = verifySvixSignature(
			secret,
			r.Header.Get("svix-id"),
			r.Header.Get("svix-timestamp"),
			r.Header.Get("svix-signature"),
			body,
			time.Now(),
		)
		if err != nil {
			log.Printf("payment webhook rejected: %v", err)
			http.Error(w, "Invalid signature", http.StatusUnauthorized)
			return
		}

		// Only event_type is read here; data is decoded per event type.
		var event sumopodWebhookEvent
		if err := json.Unmarshal(body, &event); err != nil {
			http.Error(w, "Invalid payload", http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()

		outcome, err := processPaymentWebhook(ctx, db, r.Header.Get("svix-id"), event)
		if err != nil {
			log.Printf("payment webhook failed: event=%s order=%s: %v",
				event.EventType, outcome.OrderID, err)
			http.Error(w, "Webhook processing failed", http.StatusInternalServerError)
			return
		}

		log.Printf("payment webhook: event=%s order=%s result=%s",
			event.EventType, outcome.OrderID, outcome.Result)

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(outcome.Status)
		json.NewEncoder(w).Encode(map[string]string{"result": outcome.Result})
	}
}

// processPaymentWebhook applies one verified event. Everything happens in a
// single database transaction: recording the svix-id, checking the order,
// crediting the wallet and marking the order. Either all of it commits or
// none of it does, so Sumopod can safely resend a failed delivery.
func processPaymentWebhook(
	ctx context.Context,
	db *pgxpool.Pool,
	svixID string,
	event sumopodWebhookEvent,
) (webhookOutcome, error) {

	isPaymentEvent := event.EventType == "payment.completed" ||
		event.EventType == "payment.failed" ||
		event.EventType == "payment.expired"

	// payment.test and unknown events: acknowledge without reading data.
	var data sumopodWebhookData
	if isPaymentEvent {
		if err := json.Unmarshal(event.Data, &data); err != nil {
			return webhookOutcome{Status: http.StatusBadRequest, Result: "invalid_data"}, nil
		}
	}

	orderID := strings.TrimSpace(data.OrderID)

	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return webhookOutcome{OrderID: orderID}, err
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanupCtx)
	}()

	var orderRef any
	if orderID != "" {
		orderRef = orderID
	}

	tag, err := tx.Exec(ctx,
		`INSERT INTO payment_webhook_events (svix_id, event_type, order_id)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (svix_id) DO NOTHING`,
		svixID, event.EventType, orderRef,
	)
	if err != nil {
		return webhookOutcome{OrderID: orderID}, err
	}
	if tag.RowsAffected() == 0 {
		// Same delivery seen before: nothing to do.
		return webhookOutcome{Status: http.StatusOK, Result: "duplicate_delivery", OrderID: orderID}, nil
	}

	if !isPaymentEvent {
		result := "event_ignored"
		if event.EventType == "payment.test" {
			result = "test_ignored"
		}
		return commitOutcome(ctx, tx, http.StatusOK, result, orderID)
	}

	if orderID == "" {
		return webhookOutcome{Status: http.StatusBadRequest, Result: "missing_order_id"}, nil
	}

	var (
		userID       string
		orderPayment *string
		amountIDR    int64
		creditAmount int64
		status       string
	)

	err = tx.QueryRow(ctx,
		`SELECT user_id, payment_id::text, amount_idr, credit_amount, status
		 FROM payment_orders
		 WHERE order_id = $1
		 FOR UPDATE`,
		orderID,
	).Scan(&userID, &orderPayment, &amountIDR, &creditAmount, &status)

	if errors.Is(err, pgx.ErrNoRows) {
		// Not one of ours. Answer 404 (rolls back the svix-id row) so it
		// shows up as failed in the Sumopod Webhooks tab.
		return webhookOutcome{Status: http.StatusNotFound, Result: "unknown_order", OrderID: orderID}, nil
	}
	if err != nil {
		return webhookOutcome{OrderID: orderID}, err
	}

	mismatch := webhookOutcome{Status: http.StatusConflict, Result: "payment_mismatch", OrderID: orderID}

	// A payment_id, when we know one, must always match.
	if data.PaymentID != "" && orderPayment != nil &&
		!strings.EqualFold(*orderPayment, data.PaymentID) {
		return mismatch, nil
	}

	if event.EventType != "payment.completed" {
		// payment.failed / payment.expired: no money moves, so matching on
		// order_id (plus payment_id when present) is enough.
		newStatus := strings.TrimPrefix(event.EventType, "payment.")

		if status == "completed" {
			// Never undo a credited payment because of a late event.
			return commitOutcome(ctx, tx, http.StatusOK, "ignored_after_completed", orderID)
		}

		_, err = tx.Exec(ctx,
			`UPDATE payment_orders
			 SET status = $2, updated_at = NOW()
			 WHERE order_id = $1`,
			orderID, newStatus,
		)
		if err != nil {
			return webhookOutcome{OrderID: orderID}, err
		}

		return commitOutcome(ctx, tx, http.StatusOK, "marked_"+newStatus, orderID)
	}

	// payment.completed moves money, so everything must match exactly.
	amount, amountErr := data.Amount.Int64()
	if amountErr != nil || amount != amountIDR ||
		!looksLikeUUID(data.PaymentID) ||
		data.Status != "completed" {
		return mismatch, nil
	}

	if status == "completed" {
		return commitOutcome(ctx, tx, http.StatusOK, "already_credited", orderID)
	}

	// Credit and mark completed in the same transaction.
	_, err = applyTransactionTx(
		ctx, tx, userID, creditAmount, "topup", "payment:"+orderID,
	)
	if err != nil {
		return webhookOutcome{OrderID: orderID}, err
	}

	_, err = tx.Exec(ctx,
		`UPDATE payment_orders
		 SET status = 'completed',
		     payment_id = $2::uuid,
		     fee_idr = $3,
		     net_amount_idr = $4,
		     paid_at = COALESCE($5, NOW()),
		     settled_at = $6,
		     credited_at = NOW(),
		     updated_at = NOW()
		 WHERE order_id = $1`,
		orderID, data.PaymentID,
		optionalInt64(data.Fee), optionalInt64(data.NetAmount),
		optionalTime(data.PaidAt), optionalTime(data.SettledAt),
	)
	if err != nil {
		return webhookOutcome{OrderID: orderID}, err
	}

	return commitOutcome(ctx, tx, http.StatusOK, "credited", orderID)
}

func commitOutcome(
	ctx context.Context,
	tx pgx.Tx,
	status int,
	result string,
	orderID string,
) (webhookOutcome, error) {
	if err := tx.Commit(ctx); err != nil {
		return webhookOutcome{OrderID: orderID}, err
	}
	return webhookOutcome{Status: status, Result: result, OrderID: orderID}, nil
}

// optionalInt64 turns "" or an invalid/negative number into NULL.
func optionalInt64(n json.Number) *int64 {
	value, err := n.Int64()
	if err != nil || value < 0 {
		return nil
	}
	return &value
}

// optionalTime turns "" or an unparseable timestamp into NULL.
func optionalTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return nil
	}
	return &parsed
}
