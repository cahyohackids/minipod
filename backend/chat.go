package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func chatCompletionsHandler(
	db *pgxpool.Pool,
) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {

		userID, ok := r.Context().Value(userIDKey).(string)
		if !ok || userID == "" {
			writeAIError(w, 401,
				"Unauthorized", "invalid_request_error")
			return
		}

		// Limit request body.
		r.Body = http.MaxBytesReader(w, r.Body, 16384)

		var req ChatRequest

		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()

		if err := decoder.Decode(&req); err != nil {
			writeAIError(w, 400,
				"Invalid request", "invalid_request_error")
			return
		}

		if decoder.Decode(&struct{}{}) != io.EOF {
			writeAIError(w, 400,
				"Invalid JSON", "invalid_request_error")
			return
		}

		if !isModelAllowed(req.Model) || req.Stream {
			writeAIError(w, 400,
				"Unsupported model or streaming",
				"invalid_request_error")
			return
		}

		if req.MaxTokens == 0 {
			req.MaxTokens = 128
		}

		if req.MaxTokens < 1 || req.MaxTokens > 1024 ||
			len(req.Messages) == 0 ||
			len(req.Messages) > 16 {

			writeAIError(w, 400,
				"Invalid messages or token limit",
				"invalid_request_error")
			return
		}

		for _, msg := range req.Messages {
			if strings.TrimSpace(msg.Content) == "" {
				writeAIError(w, 400,
					"Empty message", "invalid_request_error")
				return
			}

			switch msg.Role {
			case "system", "user", "assistant":
			default:
				writeAIError(w, 400,
					"Invalid role", "invalid_request_error")
				return
			}
		}

		// Load pricing from environment.
		inputPrice, e1 := strconv.ParseInt(
			os.Getenv("AI_INPUT_PRICE"), 10, 64,
		)

		outputPrice, e2 := strconv.ParseInt(
			os.Getenv("AI_OUTPUT_PRICE"), 10, 64,
		)

		maxPromptTokens, e3 := strconv.ParseInt(
			os.Getenv("AI_MAX_PROMPT_TOKENS"), 10, 64,
		)

		if e1 != nil || e2 != nil || e3 != nil ||
			inputPrice <= 0 || outputPrice <= 0 ||
			maxPromptTokens <= 0 {

			writeAIError(w, 503,
				"Pricing unavailable", "server_error")
			return
		}

		pricing := ModelPricing{
			InputPrice:  inputPrice,
			OutputPrice: outputPrice,
		}

		maxCost, err := calculateAICost(
			AIUsage{
				PromptTokens:     maxPromptTokens,
				CompletionTokens: int64(req.MaxTokens),
			},
			pricing,
		)

		if err != nil {
			writeAIError(w, 503,
				"Pricing calculation failed", "server_error")
			return
		}

		// Reserve balance before contacting upstream.
		ctx, cancel := context.WithTimeout(
			r.Context(), 5*time.Second,
		)

		reservationID, err := reserveBalance(
			ctx, db, userID, maxCost,
		)
		cancel()

		if errors.Is(err, ErrInsufficientBalance) {
			writeAIError(w, 402,
				"Insufficient balance", "insufficient_quota")
			return
		}

		if err != nil {
			writeAIError(w, 503,
				"Billing unavailable", "server_error")
			return
		}

		// Execute AI request.
		result, err := callUpstream(r.Context(), req)

		if err != nil {
			log.Printf(
				"AI reservation %s requires reconciliation",
				reservationID,
			)

			writeAIError(w, 502,
				"Upstream request failed", "server_error")
			return
		}

		// Ensure usage stays within reservation policy.
		if result.Usage.PromptTokens > maxPromptTokens ||
			result.Usage.CompletionTokens > int64(req.MaxTokens) ||
			result.Usage.PromptTokens <= 0 {

			log.Printf(
				"Unexpected usage for reservation %s",
				reservationID,
			)

			writeAIError(w, 502,
				"Unexpected token usage", "server_error")
			return
		}

		actualCost, err := calculateAICost(
			result.Usage, pricing,
		)

		if err != nil {
			log.Printf(
				"Pricing failure for reservation %s",
				reservationID,
			)

			writeAIError(w, 500,
				"Billing calculation failed", "server_error")
			return
		}

		// Settlement continues even if client disconnects.
		billingCtx, billingCancel := context.WithTimeout(
			context.Background(), 5*time.Second,
		)
		defer billingCancel()

		err = settleReservation(
			billingCtx, db, userID,
			reservationID, actualCost,
		)

		if err != nil {
			log.Printf(
				"Settlement failed for reservation %s",
				reservationID,
			)

			writeAIError(w, 503,
				"Billing settlement failed", "server_error")
			return
		}

		// Return AI response only after successful settlement.
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		w.Write(result.Body)
	}
}
