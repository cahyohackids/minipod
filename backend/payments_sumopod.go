package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Sumopod Managed Payment client (sandbox first).
// Contract verified on 2026-12-10 with a real sandbox call:
//   POST {base}/api/v1/payments, header X-Api-Key
//   201 -> payment_id (UUID), payment_link_url, status "pending", fee, ...
//   409 -> {"code":"ALREADY_EXISTS"} when order_id was used before.

const (
	defaultSumopodPayBaseURL   = "https://api-pay-sandbox.sumopod.com"
	defaultSumopodPayLinkHosts = "sumo.sandbox.pymnt.global"
	sumopodMaxResponseSize     = 64 * 1024
)

var (
	ErrSumopodNotConfigured = errors.New("sumopod payment not configured")
	ErrSumopodOrderExists   = errors.New("sumopod order_id already exists")
	ErrSumopodUnauthorized  = errors.New("sumopod rejected the api key")
	ErrSumopodBadResponse   = errors.New("sumopod returned an unexpected response")
)

type sumopodClient struct {
	baseURL   string
	apiKey    string
	linkHosts map[string]bool
	http      *http.Client
}

type sumopodCreatePaymentRequest struct {
	OrderID               string `json:"order_id"`
	Amount                int64  `json:"amount"`
	Currency              string `json:"currency"`
	ExpiresInHours        int    `json:"expires_in_hours,omitempty"`
	SuccessReturnURL      string `json:"success_return_url,omitempty"`
	CancelReturnURL       string `json:"cancel_return_url,omitempty"`
	PaymentMethodTypeCode string `json:"payment_method_type_code"`
}

type sumopodPayment struct {
	PaymentID      string     `json:"payment_id"`
	OrderID        string     `json:"order_id"`
	Amount         int64      `json:"amount"`
	Fee            int64      `json:"fee"`
	NetAmount      int64      `json:"net_amount"`
	Currency       string     `json:"currency"`
	PaymentLinkURL string     `json:"payment_link_url"`
	Status         string     `json:"status"`
	ExpiresAt      *time.Time `json:"expires_at"`
	CreatedAt      *time.Time `json:"created_at"`
}

// newSumopodClientFromEnv reads:
//
//	SUMOPOD_PAY_API_KEY     (required)
//	SUMOPOD_PAY_BASE_URL    (default: sandbox)
//	SUMOPOD_PAY_LINK_HOSTS  (comma-separated hosts allowed in payment_link_url)
func newSumopodClientFromEnv() (*sumopodClient, error) {
	apiKey := strings.TrimSpace(os.Getenv("SUMOPOD_PAY_API_KEY"))
	if apiKey == "" {
		return nil, ErrSumopodNotConfigured
	}

	baseURL := strings.TrimRight(
		strings.TrimSpace(os.Getenv("SUMOPOD_PAY_BASE_URL")), "/",
	)
	if baseURL == "" {
		baseURL = defaultSumopodPayBaseURL
	}

	hosts := os.Getenv("SUMOPOD_PAY_LINK_HOSTS")
	if strings.TrimSpace(hosts) == "" {
		hosts = defaultSumopodPayLinkHosts
	}

	return newSumopodClient(baseURL, apiKey, hosts), nil
}

func newSumopodClient(baseURL, apiKey, linkHosts string) *sumopodClient {
	allowed := map[string]bool{}
	for _, host := range strings.Split(linkHosts, ",") {
		host = strings.ToLower(strings.TrimSpace(host))
		if host != "" {
			allowed[host] = true
		}
	}

	return &sumopodClient{
		baseURL:   strings.TrimRight(baseURL, "/"),
		apiKey:    apiKey,
		linkHosts: allowed,
		http: &http.Client{
			// Sumopod must answer quickly; the user is waiting on the page.
			Timeout: 15 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// CreatePayment asks Sumopod for a QRIS payment link and checks that the
// answer really belongs to the order we sent before anyone trusts it.
func (c *sumopodClient) CreatePayment(
	ctx context.Context,
	req sumopodCreatePaymentRequest,
) (sumopodPayment, error) {

	var payment sumopodPayment

	body, err := json.Marshal(req)
	if err != nil {
		return payment, err
	}

	httpReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.baseURL+"/api/v1/payments",
		bytes.NewReader(body),
	)
	if err != nil {
		return payment, err
	}

	httpReq.Header.Set("X-Api-Key", c.apiKey)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	response, err := c.http.Do(httpReq)
	if err != nil {
		// Return a fixed message instead of err so request details never end up in logs.
		return payment, errors.New("sumopod request failed")
	}
	defer response.Body.Close()

	responseBody, err := io.ReadAll(
		io.LimitReader(response.Body, sumopodMaxResponseSize+1),
	)
	if err != nil {
		return payment, err
	}
	if len(responseBody) > sumopodMaxResponseSize {
		return payment, ErrSumopodBadResponse
	}

	switch response.StatusCode {
	case http.StatusCreated, http.StatusOK:
		// handled below
	case http.StatusConflict:
		return payment, ErrSumopodOrderExists
	case http.StatusUnauthorized, http.StatusForbidden:
		return payment, ErrSumopodUnauthorized
	default:
		return payment, fmt.Errorf("sumopod returned HTTP %d", response.StatusCode)
	}

	if err := json.Unmarshal(responseBody, &payment); err != nil {
		return sumopodPayment{}, ErrSumopodBadResponse
	}

	if err := c.validatePayment(req, payment); err != nil {
		return sumopodPayment{}, err
	}

	return payment, nil
}

func (c *sumopodClient) validatePayment(
	req sumopodCreatePaymentRequest,
	payment sumopodPayment,
) error {

	if payment.OrderID != req.OrderID ||
		payment.Amount != req.Amount ||
		!strings.EqualFold(payment.Currency, req.Currency) ||
		!looksLikeUUID(payment.PaymentID) ||
		payment.Status != "pending" {
		return ErrSumopodBadResponse
	}

	if !c.isAllowedPaymentLink(payment.PaymentLinkURL) {
		return ErrSumopodBadResponse
	}

	return nil
}

// isAllowedPaymentLink stops us from redirecting users to an unexpected
// site if the response were ever tampered with or misconfigured.
func (c *sumopodClient) isAllowedPaymentLink(raw string) bool {
	link, err := url.Parse(raw)
	if err != nil {
		return false
	}

	return link.Scheme == "https" &&
		link.User == nil &&
		c.linkHosts[strings.ToLower(link.Hostname())] &&
		link.Port() == ""
}

func looksLikeUUID(value string) bool {
	if len(value) != 36 {
		return false
	}

	for i, r := range value {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			isHex := (r >= '0' && r <= '9') ||
				(r >= 'a' && r <= 'f') ||
				(r >= 'A' && r <= 'F')
			if !isHex {
				return false
			}
		}
	}

	return true
}
