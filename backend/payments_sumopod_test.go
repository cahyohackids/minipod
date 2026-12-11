package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// fakeSumopod answers like the real sandbox did on 2026-12-10.
func fakeSumopod(t *testing.T, handler func(w http.ResponseWriter, body sumopodCreatePaymentRequest)) *httptest.Server {
	t.Helper()

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/payments" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if r.Header.Get("X-Api-Key") != "test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"message":"Unauthorized"}`))
			return
		}

		var body sumopodCreatePaymentRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}

		handler(w, body)
	}))
}

func okPayment(body sumopodCreatePaymentRequest) map[string]any {
	return map[string]any{
		"payment_id":       "fae2f4ea-1fb0-47c2-915e-cad4f61d38fc",
		"order_id":         body.OrderID,
		"amount":           body.Amount,
		"fee":              370,
		"net_amount":       body.Amount - 370,
		"currency":         "IDR",
		"payment_link_url": "https://sumo.sandbox.pymnt.global/payment-links/ab9043fe-afe3-41d5-bb63-ec2587e05b40",
		"status":           "pending",
		"expires_at":       "2026-12-10T15:24:28.850377794Z",
		"created_at":       nil,
	}
}

func testPaymentRequest() sumopodCreatePaymentRequest {
	return sumopodCreatePaymentRequest{
		OrderID:               "MP-TEST-1",
		Amount:                10000,
		Currency:              "IDR",
		ExpiresInHours:        1,
		PaymentMethodTypeCode: "QRIS",
	}
}

func TestSumopodCreatePaymentSuccess(t *testing.T) {
	server := fakeSumopod(t, func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(okPayment(body))
	})
	defer server.Close()

	client := newSumopodClient(server.URL, "test-key", "sumo.sandbox.pymnt.global")

	payment, err := client.CreatePayment(context.Background(), testPaymentRequest())
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if payment.PaymentID != "fae2f4ea-1fb0-47c2-915e-cad4f61d38fc" ||
		payment.Fee != 370 || payment.ExpiresAt == nil || payment.CreatedAt != nil {
		t.Fatalf("unexpected payment: %+v", payment)
	}
}

func TestSumopodCreatePaymentErrors(t *testing.T) {
	cases := []struct {
		name    string
		apiKey  string
		respond func(w http.ResponseWriter, body sumopodCreatePaymentRequest)
		want    error
	}{
		{
			name:   "wrong api key",
			apiKey: "wrong-key",
			want:   ErrSumopodUnauthorized,
		},
		{
			name:   "duplicate order id",
			apiKey: "test-key",
			respond: func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
				w.WriteHeader(http.StatusConflict)
				w.Write([]byte(`{"error":"order_id already exists","code":"ALREADY_EXISTS"}`))
			},
			want: ErrSumopodOrderExists,
		},
		{
			name:   "amount changed in response",
			apiKey: "test-key",
			respond: func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
				p := okPayment(body)
				p["amount"] = 1
				w.WriteHeader(http.StatusCreated)
				json.NewEncoder(w).Encode(p)
			},
			want: ErrSumopodBadResponse,
		},
		{
			name:   "payment link on unknown host",
			apiKey: "test-key",
			respond: func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
				p := okPayment(body)
				p["payment_link_url"] = "https://evil.example.com/pay"
				w.WriteHeader(http.StatusCreated)
				json.NewEncoder(w).Encode(p)
			},
			want: ErrSumopodBadResponse,
		},
		{
			name:   "payment link over plain http",
			apiKey: "test-key",
			respond: func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
				p := okPayment(body)
				p["payment_link_url"] = "http://sumo.sandbox.pymnt.global/payment-links/x"
				w.WriteHeader(http.StatusCreated)
				json.NewEncoder(w).Encode(p)
			},
			want: ErrSumopodBadResponse,
		},
		{
			name:   "payment id is not a uuid",
			apiKey: "test-key",
			respond: func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
				p := okPayment(body)
				p["payment_id"] = "not-a-uuid"
				w.WriteHeader(http.StatusCreated)
				json.NewEncoder(w).Encode(p)
			},
			want: ErrSumopodBadResponse,
		},
		{
			name:   "not json",
			apiKey: "test-key",
			respond: func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
				w.WriteHeader(http.StatusCreated)
				w.Write([]byte(`<html>oops</html>`))
			},
			want: ErrSumopodBadResponse,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := fakeSumopod(t, func(w http.ResponseWriter, body sumopodCreatePaymentRequest) {
				tc.respond(w, body)
			})
			defer server.Close()

			client := newSumopodClient(server.URL, tc.apiKey, "sumo.sandbox.pymnt.global")

			_, err := client.CreatePayment(context.Background(), testPaymentRequest())
			if !errors.Is(err, tc.want) {
				t.Fatalf("want %v, got %v", tc.want, err)
			}
		})
	}
}

func TestSumopodClientFromEnvRequiresKey(t *testing.T) {
	t.Setenv("SUMOPOD_PAY_API_KEY", "")
	if _, err := newSumopodClientFromEnv(); !errors.Is(err, ErrSumopodNotConfigured) {
		t.Fatalf("want ErrSumopodNotConfigured, got %v", err)
	}
}
