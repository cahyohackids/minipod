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
	"github.com/redis/go-redis/v9"
)

func chatCompletionsHandler(
	db *pgxpool.Pool,
	rdb *redis.Client,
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

		// Some upstream models ignore max_tokens (reasoning models count
		// thinking tokens too), so we reserve for a configured ceiling,
		// never less than what the client asked for.
		maxCompletionTokens, err := positiveEnv(
			"AI_MAX_COMPLETION_TOKENS", defaultAIMaxCompletionTokens,
		)
		if err != nil {
			writeAIError(w, 503,
				"Pricing unavailable", "server_error")
			return
		}
		completionCeiling := max(maxCompletionTokens, int64(req.MaxTokens))

		pricing := ModelPricing{
			InputPrice:  inputPrice,
			OutputPrice: outputPrice,
		}

		maxCost, err := calculateAICost(
			AIUsage{
				PromptTokens:     maxPromptTokens,
				CompletionTokens: completionCeiling,
			},
			pricing,
		)

		if err != nil {
			writeAIError(w, 503,
				"Pricing calculation failed", "server_error")
			return
		}

		limits, err := aiBudgetFromEnv()

		// A limit smaller than one maximum request would reject every
		// call with a misleading "try again tomorrow". Fail loudly.
		if err == nil &&
			(limits.User < maxPromptTokens+max(maxCompletionTokens, 1024) ||
				limits.Global < limits.User) {
			err = ErrAIBudgetConfig
		}

		if err != nil {
			log.Printf("AI budget configuration invalid: %v", err)
			writeAIError(w, 503,
				"AI budget unavailable", "server_error")
			return
		}

		// Take the worst-case token count from today's budget first.
		// Wallet credits can come from the free sandbox, so the daily
		// token budget is what protects the real upstream bill.
		ctx, cancel := context.WithTimeout(
			r.Context(), 5*time.Second,
		)

		hold, err := reserveAIBudget(
			ctx, rdb, userID,
			maxPromptTokens+completionCeiling,
			limits, time.Now(),
		)

		if errors.Is(err, ErrAIBudgetExceeded) {
			cancel()
			writeAIError(w, 429,
				"Daily AI token budget exceeded, try again tomorrow",
				"insufficient_quota")
			return
		}

		if err != nil {
			cancel()
			writeAIError(w, 503,
				"AI budget unavailable", "server_error")
			return
		}

		// Reserve balance before contacting upstream.
		reservationID, err := reserveBalance(
			ctx, db, userID, maxCost,
		)
		cancel()

		if err != nil {
			hold.adjust(rdb, 0)

			if errors.Is(err, ErrInsufficientBalance) {
				writeAIError(w, 402,
					"Insufficient balance", "insufficient_quota")
				return
			}

			writeAIError(w, 503,
				"Billing unavailable", "server_error")
			return
		}

		// Execute AI request.
		result, err := callUpstream(r.Context(), req)

		if err != nil {
			// The user gets the reserved credits back. The token hold is
			// kept: upstream may still have used tokens, so it stays
			// counted against the daily budget.
			releaseCtx, releaseCancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)
			releaseErr := releaseReservation(
				releaseCtx, db, userID, reservationID,
			)
			releaseCancel()

			if releaseErr != nil {
				log.Printf(
					"AI reservation %s requires reconciliation: %v",
					reservationID, releaseErr,
				)
			}

			writeAIError(w, 502,
				"Upstream request failed", "server_error")
			return
		}

		// Ensure usage stays within reservation policy.
		if result.Usage.PromptTokens > maxPromptTokens ||
			result.Usage.CompletionTokens > completionCeiling ||
			result.Usage.PromptTokens <= 0 {

			// Count what upstream really used, then charge the reserved
			// maximum so the reservation does not stay open forever.
			hold.adjust(rdb,
				result.Usage.PromptTokens+result.Usage.CompletionTokens)

			settleCtx, settleCancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)
			settleErr := settleReservation(
				settleCtx, db, userID, reservationID, maxCost,
			)
			settleCancel()

			log.Printf(
				"Unexpected usage for reservation %s: prompt=%d (max %d) completion=%d (max %d), settled at max: %v",
				reservationID,
				result.Usage.PromptTokens, maxPromptTokens,
				result.Usage.CompletionTokens, completionCeiling,
				settleErr,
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

		hold.adjust(rdb,
			result.Usage.PromptTokens+result.Usage.CompletionTokens)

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
