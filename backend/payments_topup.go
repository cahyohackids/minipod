package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Top-up policy for the sandbox demo. These are MiniPod's own limits,
// not Sumopod's: sandbox money is not real, but the credits it buys
// spend real CPU and AI quota, so keep them small.
const (
	topupMinIDR        int64 = 10000
	topupMaxIDR        int64 = 100000
	topupMaxOpen             = 3 // creating + pending orders per user
	topupExpiresHours        = 1
	microcreditsPerIDR int64 = 1000000 // 1 rupiah = 1 credit
)

type topupRequest struct {
	AmountIDR int64 `json:"amount_idr"`
}

type paymentOrderView struct {
	OrderID        string     `json:"order_id"`
	AmountIDR      int64      `json:"amount_idr"`
	CreditAmount   int64      `json:"credit_amount"`
	Status         string     `json:"status"`
	PaymentLinkURL *string    `json:"payment_link_url,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	CreditedAt     *time.Time `json:"credited_at,omitempty"`
}

// topupHandler creates a payment order and returns Sumopod's checkout link.
// It never touches the wallet: only a verified webhook can add credits.
func topupHandler(db *pgxpool.Pool, client *sumopodClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := r.Context().Value(userIDKey).(string)
		if !ok || userID == "" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if client == nil {
			http.Error(w, "Top-up is not available", http.StatusServiceUnavailable)
			return
		}

		// A JSON body cannot be sent cross-site by a plain HTML form,
		// which adds a layer on top of the SameSite=Lax cookie.
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/json" {
			http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
			return
		}

		var req topupRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}

		if req.AmountIDR < topupMinIDR || req.AmountIDR > topupMaxIDR {
			http.Error(w, "Amount must be between Rp 10.000 and Rp 100.000", http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()

		// Step 1: record the order before calling Sumopod, so every
		// payment we ever create has a row we can match webhooks against.
		orderID, err := createPaymentOrder(ctx, db, userID, req.AmountIDR)
		if errors.Is(err, errTooManyOpenOrders) {
			http.Error(w, "Too many unfinished top-ups. Pay or wait for them to expire.", http.StatusTooManyRequests)
			return
		}
		if err != nil {
			log.Printf("topup: create order failed: %v", err)
			http.Error(w, "Database unavailable", http.StatusServiceUnavailable)
			return
		}

		// Step 2: ask Sumopod for the QRIS payment.
		payment, err := client.CreatePayment(ctx, sumopodCreatePaymentRequest{
			OrderID:               orderID,
			Amount:                req.AmountIDR,
			Currency:              "IDR",
			ExpiresInHours:        topupExpiresHours,
			SuccessReturnURL:      returnURL("success", orderID),
			CancelReturnURL:       returnURL("cancel", orderID),
			PaymentMethodTypeCode: "QRIS",
		})
		if err != nil {
			log.Printf("topup: sumopod create payment failed: order=%s: %v", orderID, err)
			markOrderFailed(db, orderID)
			http.Error(w, "Payment provider unavailable, please try again", http.StatusBadGateway)
			return
		}

		// Step 3: store what Sumopod gave us and hand the link to the user.
		view, err := markOrderPending(ctx, db, orderID, payment)
		if err != nil {
			log.Printf("topup: save payment failed: order=%s: %v", orderID, err)
			http.Error(w, "Database unavailable", http.StatusServiceUnavailable)
			return
		}

		writeJSON(w, http.StatusCreated, view)
	}
}

var errTooManyOpenOrders = errors.New("too many open payment orders")

func createPaymentOrder(
	ctx context.Context,
	db *pgxpool.Pool,
	userID string,
	amountIDR int64,
) (string, error) {

	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(context.Background())

	// Lock the wallet row so two parallel requests cannot both pass the
	// open-order limit below.
	var lockedUser string
	err = tx.QueryRow(ctx,
		`SELECT user_id FROM wallets WHERE user_id = $1 FOR UPDATE`,
		userID,
	).Scan(&lockedUser)
	if err != nil {
		return "", err
	}

	var open int
	err = tx.QueryRow(ctx,
		`SELECT COUNT(*) FROM payment_orders
		 WHERE user_id = $1
		   AND (status = 'creating'
		        OR (status = 'pending' AND (expires_at IS NULL OR expires_at > NOW())))`,
		userID,
	).Scan(&open)
	if err != nil {
		return "", err
	}
	if open >= topupMaxOpen {
		return "", errTooManyOpenOrders
	}

	var orderID string
	err = tx.QueryRow(ctx,
		`INSERT INTO payment_orders (user_id, order_id, amount_idr, credit_amount, status)
		 VALUES ($1, 'MP-' || replace(gen_random_uuid()::text, '-', ''), $2, $3, 'creating')
		 RETURNING order_id`,
		userID, amountIDR, amountIDR*microcreditsPerIDR,
	).Scan(&orderID)
	if err != nil {
		return "", err
	}

	return orderID, tx.Commit(ctx)
}

func markOrderPending(
	ctx context.Context,
	db *pgxpool.Pool,
	orderID string,
	payment sumopodPayment,
) (paymentOrderView, error) {

	var view paymentOrderView
	err := db.QueryRow(ctx,
		`UPDATE payment_orders
		 SET payment_id = $2::uuid,
		     payment_link_url = $3,
		     fee_idr = $4,
		     net_amount_idr = $5,
		     expires_at = $6,
		     status = 'pending',
		     updated_at = NOW()
		 WHERE order_id = $1 AND status = 'creating'
		 RETURNING order_id, amount_idr, credit_amount, status,
		           payment_link_url, expires_at, created_at, credited_at`,
		orderID, payment.PaymentID, payment.PaymentLinkURL,
		payment.Fee, payment.NetAmount, payment.ExpiresAt,
	).Scan(&view.OrderID, &view.AmountIDR, &view.CreditAmount, &view.Status,
		&view.PaymentLinkURL, &view.ExpiresAt, &view.CreatedAt, &view.CreditedAt)

	return view, err
}

// markOrderFailed uses its own short context: the request context may
// already be cancelled when Sumopod timed out.
func markOrderFailed(db *pgxpool.Pool, orderID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	_, err := db.Exec(ctx,
		`UPDATE payment_orders SET status = 'failed', updated_at = NOW()
		 WHERE order_id = $1 AND status = 'creating'`,
		orderID,
	)
	if err != nil {
		log.Printf("topup: could not mark order %s failed: %v", orderID, err)
	}
}

// returnURL builds where Sumopod sends the browser after checkout. It is
// only for display: the page must ask the API for the real status.
func returnURL(result, orderID string) string {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("MINIPOD_PUBLIC_URL")), "/")
	if base == "" {
		return "" // Sumopod falls back to the dashboard defaults
	}
	return base + "/app?topup=" + result + "&order=" + url.QueryEscape(orderID)
}

// paymentHistoryHandler lists the caller's own orders, newest first.
func paymentHistoryHandler(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := r.Context().Value(userIDKey).(string)
		if !ok || userID == "" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()

		rows, err := db.Query(ctx,
			`SELECT order_id, amount_idr, credit_amount, status,
			        payment_link_url, expires_at, created_at, credited_at
			 FROM payment_orders
			 WHERE user_id = $1
			 ORDER BY created_at DESC
			 LIMIT 20`,
			userID,
		)
		if err != nil {
			http.Error(w, "Database unavailable", http.StatusServiceUnavailable)
			return
		}
		defer rows.Close()

		orders := []paymentOrderView{}
		for rows.Next() {
			var view paymentOrderView
			if err := rows.Scan(&view.OrderID, &view.AmountIDR, &view.CreditAmount,
				&view.Status, &view.PaymentLinkURL, &view.ExpiresAt,
				&view.CreatedAt, &view.CreditedAt); err != nil {
				http.Error(w, "Database unavailable", http.StatusServiceUnavailable)
				return
			}
			orders = append(orders, hideStaleLink(view))
		}
		if rows.Err() != nil {
			http.Error(w, "Database unavailable", http.StatusServiceUnavailable)
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{"orders": orders})
	}
}

// paymentStatusHandler returns one order. Filtering by user_id in the query
// means another user's order_id simply returns 404 (no IDOR).
func paymentStatusHandler(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := r.Context().Value(userIDKey).(string)
		if !ok || userID == "" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		orderID := r.PathValue("order_id")
		if orderID == "" || len(orderID) > 100 {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()

		var view paymentOrderView
		err := db.QueryRow(ctx,
			`SELECT order_id, amount_idr, credit_amount, status,
			        payment_link_url, expires_at, created_at, credited_at
			 FROM payment_orders
			 WHERE user_id = $1 AND order_id = $2`,
			userID, orderID,
		).Scan(&view.OrderID, &view.AmountIDR, &view.CreditAmount, &view.Status,
			&view.PaymentLinkURL, &view.ExpiresAt, &view.CreatedAt, &view.CreditedAt)

		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if err != nil {
			http.Error(w, "Database unavailable", http.StatusServiceUnavailable)
			return
		}

		writeJSON(w, http.StatusOK, hideStaleLink(view))
	}
}

// hideStaleLink only exposes the checkout link while it can still be paid.
func hideStaleLink(view paymentOrderView) paymentOrderView {
	stillPayable := view.Status == "pending" &&
		(view.ExpiresAt == nil || view.ExpiresAt.After(time.Now()))
	if !stillPayable {
		view.PaymentLinkURL = nil
	}
	return view
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}
