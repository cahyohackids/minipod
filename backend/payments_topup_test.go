package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTopupFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db := openTestDB(t, ctx)
	defer db.Close()

	t.Setenv("MINIPOD_PUBLIC_URL", "https://minipod.my.id")

	// Fake Sumopod: fails when amount is 99000, otherwise behaves like the sandbox.
	var lastReturnURL string
	server := fakeSumopod(t, func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
		if body.Amount == 99000 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		lastReturnURL = body.SuccessReturnURL
		p := okPayment(body)
		p["payment_id"] = "0000" + strings.TrimPrefix(body.OrderID, "MP-")[4:8] + "-1fb0-47c2-915e-cad4f61d38fc"
		p["expires_at"] = time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano)
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(p)
	})
	defer server.Close()

	client := newSumopodClient(server.URL, "test-key", "sumo.sandbox.pymnt.global")
	topup := topupHandler(db, client)
	history := paymentHistoryHandler(db)
	status := paymentStatusHandler(db)

	alice := createTestUserWithWallet(t, ctx, db)
	bob := createTestUserWithWallet(t, ctx, db)

	as := func(userID string, r *http.Request) *http.Request {
		return r.WithContext(context.WithValue(r.Context(), userIDKey, userID))
	}
	post := func(userID, contentType, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/payments/topup", strings.NewReader(body))
		req.Header.Set("Content-Type", contentType)
		rec := httptest.NewRecorder()
		topup(rec, as(userID, req))
		return rec
	}

	// 1. Valid top-up: 201, pending order with a checkout link, wallet untouched.
	rec := post(alice, "application/json", `{"amount_idr":10000}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("valid topup: want 201, got %d %s", rec.Code, rec.Body.String())
	}
	var created paymentOrderView
	json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Status != "pending" || created.PaymentLinkURL == nil ||
		created.CreditAmount != 10000*microcreditsPerIDR || !strings.HasPrefix(created.OrderID, "MP-") {
		t.Fatalf("unexpected order: %+v", created)
	}
	if !strings.Contains(lastReturnURL, "/app?topup=success&order="+created.OrderID) {
		t.Fatalf("unexpected return url %q", lastReturnURL)
	}

	var balance int64
	db.QueryRow(ctx, `SELECT balance FROM wallets WHERE user_id = $1`, alice).Scan(&balance)
	if balance != 0 {
		t.Fatalf("creating an order must not add credits, balance %d", balance)
	}

	// 2. Bad inputs are rejected before anything is stored.
	bad := []struct {
		name, contentType, body string
		want                    int
	}{
		{"below minimum", "application/json", `{"amount_idr":5000}`, http.StatusBadRequest},
		{"above maximum", "application/json", `{"amount_idr":200000}`, http.StatusBadRequest},
		{"negative", "application/json", `{"amount_idr":-10000}`, http.StatusBadRequest},
		{"string amount", "application/json", `{"amount_idr":"10000"}`, http.StatusBadRequest},
		{"extra field", "application/json", `{"amount_idr":10000,"credit_amount":999}`, http.StatusBadRequest},
		{"form post", "application/x-www-form-urlencoded", `amount_idr=10000`, http.StatusUnsupportedMediaType},
	}
	for _, tc := range bad {
		if rec := post(alice, tc.contentType, tc.body); rec.Code != tc.want {
			t.Fatalf("%s: want %d, got %d", tc.name, tc.want, rec.Code)
		}
	}

	// 3. Sumopod failure: 502 and the order is marked failed (not left "creating").
	if rec := post(alice, "application/json", `{"amount_idr":99000}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("provider failure: want 502, got %d", rec.Code)
	}
	var failedCount int
	db.QueryRow(ctx, `SELECT COUNT(*) FROM payment_orders WHERE user_id = $1 AND status = 'failed'`, alice).Scan(&failedCount)
	if failedCount != 1 {
		t.Fatalf("want 1 failed order, got %d", failedCount)
	}

	// 4. Open-order limit: 1 pending already, 2 more allowed, the next is 429.
	for i := 0; i < 2; i++ {
		if rec := post(alice, "application/json", `{"amount_idr":20000}`); rec.Code != http.StatusCreated {
			t.Fatalf("order %d: want 201, got %d", i+2, rec.Code)
		}
	}
	if rec := post(alice, "application/json", `{"amount_idr":20000}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("limit: want 429, got %d", rec.Code)
	}

	// 5. Status: owner sees it, another user gets 404 (no IDOR).
	statusFor := func(userID, orderID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/payments/"+orderID, nil)
		req.SetPathValue("order_id", orderID)
		rec := httptest.NewRecorder()
		status(rec, as(userID, req))
		return rec
	}
	if rec := statusFor(alice, created.OrderID); rec.Code != http.StatusOK {
		t.Fatalf("owner status: want 200, got %d", rec.Code)
	}
	if rec := statusFor(bob, created.OrderID); rec.Code != http.StatusNotFound {
		t.Fatalf("other user status: want 404, got %d", rec.Code)
	}

	// 6. History: Alice sees her 4 orders, Bob sees none.
	historyFor := func(userID string) []paymentOrderView {
		req := httptest.NewRequest(http.MethodGet, "/api/payments", nil)
		rec := httptest.NewRecorder()
		history(rec, as(userID, req))
		var out struct {
			Orders []paymentOrderView `json:"orders"`
		}
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Orders
	}
	if got := len(historyFor(alice)); got != 4 {
		t.Fatalf("alice history: want 4, got %d", got)
	}
	if got := len(historyFor(bob)); got != 0 {
		t.Fatalf("bob history: want 0, got %d", got)
	}

	// 7. Without a configured client the endpoint is closed.
	req := httptest.NewRequest(http.MethodPost, "/api/payments/topup", strings.NewReader(`{"amount_idr":10000}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	topupHandler(db, nil)(rec, as(bob, req))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no client: want 503, got %d", rec.Code)
	}
}
