package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Official Svix test vector (docs.svix.com), proves our HMAC matches theirs.
func TestVerifySvixSignatureOfficialVector(t *testing.T) {
	secret := "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"
	body := []byte(`{"test": 2432232314}`)
	now := time.Unix(1614265330, 0)

	err := verifySvixSignature(secret, "msg_p5jXN8AQM9LWM0D4loKWxJek", "1614265330",
		"v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=", body, now)
	if err != nil {
		t.Fatalf("official vector should verify, got %v", err)
	}
}

func TestVerifySvixSignatureRejects(t *testing.T) {
	secret := testWebhookSecret()
	body := []byte(`{"event_type":"payment.test"}`)
	now := time.Now()
	ts := strconv.FormatInt(now.Unix(), 10)
	good := signSvix(secret, "msg_1", ts, body)

	cases := []struct {
		name      string
		id, ts    string
		signature string
		body      []byte
		want      error
	}{
		{"missing headers", "", ts, good, body, ErrWebhookMissingHeaders},
		{"tampered body", "msg_1", ts, good, []byte(`{"event_type":"payment.completed"}`), ErrWebhookBadSignature},
		{"other svix id", "msg_2", ts, good, body, ErrWebhookBadSignature},
		{"wrong secret", "msg_1", ts, signSvix("whsec_"+base64.StdEncoding.EncodeToString([]byte("another-secret")), "msg_1", ts, body), body, ErrWebhookBadSignature},
		{"too old", "msg_1", strconv.FormatInt(now.Add(-10*time.Minute).Unix(), 10), good, body, ErrWebhookBadTimestamp},
		{"from the future", "msg_1", strconv.FormatInt(now.Add(10*time.Minute).Unix(), 10), good, body, ErrWebhookBadTimestamp},
		{"not a number", "msg_1", "yesterday", good, body, ErrWebhookBadTimestamp},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifySvixSignature(secret, tc.id, tc.ts, tc.signature, tc.body, now)
			if !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
		})
	}

	// After a secret rotation the header carries two signatures; one valid is enough.
	rotated := "v1,AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA= " + good
	if err := verifySvixSignature(secret, "msg_1", ts, rotated, body, now); err != nil {
		t.Fatalf("rotation header should verify, got %v", err)
	}
}

func TestPaymentWebhookFlow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db := openTestDB(t, ctx)
	defer db.Close()

	secret := testWebhookSecret()
	t.Setenv("SUMOPOD_WEBHOOK_SECRET", secret)
	handler := paymentWebhookHandler(db)

	userID := createTestUserWithWallet(t, ctx, db)
	orderID := "MP-TEST-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	// A pending order for Rp 10.000 (= 10.000 credits in microcredits),
	// with a fresh payment_id so the test can run many times.
	var paymentID string
	err := db.QueryRow(ctx,
		`INSERT INTO payment_orders
		 (user_id, order_id, payment_id, amount_idr, credit_amount, status)
		 VALUES ($1, $2, gen_random_uuid(), 10000, 10000::bigint * 1000000, 'pending')
		 RETURNING payment_id::text`,
		userID, orderID,
	).Scan(&paymentID)
	if err != nil {
		t.Fatal(err)
	}

	completed := func(amount int64, pid string) []byte {
		return []byte(fmt.Sprintf(`{"event_type":"payment.completed","data":{"payment_id":%q,"order_id":%q,"amount":%d,"fee":370,"net_amount":%d,"status":"completed","payment_method":"qris","paid_at":"2026-12-11T06:00:00Z","settled_at":"2026-12-13T06:00:00Z","completed_at":"2026-12-13T06:00:00Z"}}`,
			pid, orderID, amount, amount-370))
	}

	send := func(svixID string, body []byte, sign bool) (*httptest.ResponseRecorder, string) {
		ts := strconv.FormatInt(time.Now().Unix(), 10)
		req := httptest.NewRequest(http.MethodPost, "/api/payments/webhook", strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("svix-id", svixID)
		req.Header.Set("svix-timestamp", ts)
		if sign {
			req.Header.Set("svix-signature", signSvix(secret, svixID, ts, body))
		} else {
			req.Header.Set("svix-signature", "v1,"+base64.StdEncoding.EncodeToString([]byte("forged")))
		}
		rec := httptest.NewRecorder()
		handler(rec, req)

		var out map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec, out["result"]
	}

	balance := func() int64 {
		var b int64
		if err := db.QueryRow(ctx, `SELECT balance FROM wallets WHERE user_id = $1`, userID).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}

	const credit = int64(10000) * 1000000
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)

	// 1. Forged signature: rejected, nothing credited.
	if rec, _ := send("msg_forged_"+suffix, completed(10000, paymentID), false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("forged: want 401, got %d", rec.Code)
	}

	// 2. Wrong amount (signed!): refused, nothing credited.
	if rec, res := send("msg_amount_"+suffix, completed(999999, paymentID), true); rec.Code != http.StatusConflict || res != "payment_mismatch" {
		t.Fatalf("wrong amount: want 409 payment_mismatch, got %d %s", rec.Code, res)
	}

	// 3. Wrong payment_id: refused.
	if rec, res := send("msg_pid_"+suffix, completed(10000, "00000000-0000-0000-0000-000000000000"), true); rec.Code != http.StatusConflict || res != "payment_mismatch" {
		t.Fatalf("wrong payment id: want 409, got %d %s", rec.Code, res)
	}

	if got := balance(); got != 0 {
		t.Fatalf("nothing should be credited yet, balance %d", got)
	}

	// 4. Valid completed webhook: credited once.
	if rec, res := send("msg_ok_"+suffix, completed(10000, paymentID), true); rec.Code != http.StatusOK || res != "credited" {
		t.Fatalf("valid: want 200 credited, got %d %s", rec.Code, res)
	}
	if got := balance(); got != credit {
		t.Fatalf("balance want %d, got %d", credit, got)
	}

	// 5. Same delivery replayed (same svix-id): no double credit.
	if rec, res := send("msg_ok_"+suffix, completed(10000, paymentID), true); rec.Code != http.StatusOK || res != "duplicate_delivery" {
		t.Fatalf("replay: want 200 duplicate_delivery, got %d %s", rec.Code, res)
	}

	// 6. Resent with a new svix-id: order already completed, no double credit.
	if rec, res := send("msg_resend_"+suffix, completed(10000, paymentID), true); rec.Code != http.StatusOK || res != "already_credited" {
		t.Fatalf("resend: want 200 already_credited, got %d %s", rec.Code, res)
	}

	// 7. A late "expired" must not undo the completed order.
	expired := []byte(fmt.Sprintf(`{"event_type":"payment.expired","data":{"payment_id":%q,"order_id":%q,"amount":10000,"status":"expired"}}`, paymentID, orderID))
	if rec, res := send("msg_exp_"+suffix, expired, true); rec.Code != http.StatusOK || res != "ignored_after_completed" {
		t.Fatalf("late expired: want ignored_after_completed, got %d %s", rec.Code, res)
	}

	if got := balance(); got != credit {
		t.Fatalf("balance must stay %d, got %d", credit, got)
	}

	var status string
	var ledgerRows int
	_ = db.QueryRow(ctx, `SELECT status FROM payment_orders WHERE order_id = $1`, orderID).Scan(&status)
	_ = db.QueryRow(ctx, `SELECT COUNT(*) FROM transactions WHERE user_id = $1 AND reference = $2`, userID, "payment:"+orderID).Scan(&ledgerRows)
	if status != "completed" || ledgerRows != 1 {
		t.Fatalf("want completed + 1 ledger row, got %s + %d", status, ledgerRows)
	}

	// 8. payment.test is acknowledged and changes nothing.
	// Its data is never parsed, so odd values there cannot break it.
	if rec, res := send("msg_test_"+suffix, []byte(`{"event_type":"payment.test","data":{"amount":"abc","paid_at":""}}`), true); rec.Code != http.StatusOK || res != "test_ignored" {
		t.Fatalf("payment.test: want test_ignored, got %d %s", rec.Code, res)
	}

	// 9. A failed payment on another order: marked failed, no credit.
	otherOrder := orderID + "-B"
	_, err = db.Exec(ctx,
		`INSERT INTO payment_orders (user_id, order_id, amount_idr, credit_amount, status)
		 VALUES ($1, $2, 20000, 20000::bigint * 1000000, 'pending')`, userID, otherOrder)
	if err != nil {
		t.Fatal(err)
	}
	// Undocumented shape: no payment_id, no amount. Still marked by order_id.
	failed := []byte(fmt.Sprintf(`{"event_type":"payment.failed","data":{"order_id":%q,"status":"failed","paid_at":""}}`, otherOrder))
	if rec, res := send("msg_fail_"+suffix, failed, true); rec.Code != http.StatusOK || res != "marked_failed" {
		t.Fatalf("failed: want marked_failed, got %d %s", rec.Code, res)
	}
	if got := balance(); got != credit {
		t.Fatalf("failed payment must not credit, balance %d", got)
	}

	// 10. Completed with a quoted amount and empty timestamps still credits.
	thirdOrder := orderID + "-C"
	var thirdPayment string
	err = db.QueryRow(ctx,
		`INSERT INTO payment_orders (user_id, order_id, payment_id, amount_idr, credit_amount, status)
		 VALUES ($1, $2, gen_random_uuid(), 5000, 5000::bigint * 1000000, 'pending')
		 RETURNING payment_id::text`, userID, thirdOrder).Scan(&thirdPayment)
	if err != nil {
		t.Fatal(err)
	}
	lenient := []byte(fmt.Sprintf(`{"event_type":"payment.completed","data":{"payment_id":%q,"order_id":%q,"amount":"5000","status":"completed","paid_at":"","settled_at":null}}`, thirdPayment, thirdOrder))
	if rec, res := send("msg_lenient_"+suffix, lenient, true); rec.Code != http.StatusOK || res != "credited" {
		t.Fatalf("lenient completed: want credited, got %d %s", rec.Code, res)
	}
	if got := balance(); got != credit+5000*1000000 {
		t.Fatalf("balance want %d, got %d", credit+5000*1000000, got)
	}
}

func testWebhookSecret() string {
	return "whsec_" + base64.StdEncoding.EncodeToString([]byte("minipod-test-webhook-secret-32b!"))
}

func signSvix(secret, id, ts string, body []byte) string {
	key, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func openTestDB(t *testing.T, ctx context.Context) *pgxpool.Pool {
	t.Helper()

	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}

	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}

	var name string
	if err := db.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil || name != "minipod_test" {
		db.Close()
		t.Fatal("Testing requires minipod_test database")
	}

	return db
}

func createTestUserWithWallet(t *testing.T, ctx context.Context, db *pgxpool.Pool) string {
	t.Helper()

	var userID string
	err := db.QueryRow(ctx,
		`INSERT INTO users (email, password_hash)
		 VALUES (gen_random_uuid()::text || '@example.com', 'test-only')
		 RETURNING id`).Scan(&userID)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.Exec(ctx, "INSERT INTO wallets (user_id) VALUES ($1)", userID); err != nil {
		t.Fatal(err)
	}

	return userID
}
