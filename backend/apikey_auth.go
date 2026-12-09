package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const apiKeyIDKey contextKey = "api_key_id"

func writeAIError(
	w http.ResponseWriter,
	status int,
	message string,
	errorType string,
) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)

	json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{
			"message": message,
			"type":    errorType,
		},
	})
}

func requireAPIKey(
	db *pgxpool.Pool,
	next http.HandlerFunc,
) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		parts := strings.Fields(
			r.Header.Get("Authorization"),
		)

		if len(parts) != 2 ||
			!strings.EqualFold(parts[0], "Bearer") {
			writeAIError(w, 401,
				"Missing API key",
				"invalid_request_error")
			return
		}

		apiKey := parts[1]

		if !strings.HasPrefix(apiKey, "mp_") ||
			len(apiKey) != 46 {
			writeAIError(w, 401,
				"Invalid API key",
				"invalid_request_error")
			return
		}

		raw, err := base64.RawURLEncoding.DecodeString(
			apiKey[3:],
		)

		if err != nil || len(raw) != 32 {
			writeAIError(w, 401,
				"Invalid API key",
				"invalid_request_error")
			return
		}

		keyHash := hashAPIKey(apiKey)

		ctx, cancel := context.WithTimeout(
			r.Context(), 3*time.Second,
		)
		defer cancel()

		var userID string
		var keyID string

		err = db.QueryRow(ctx,
			`SELECT id, user_id
			 FROM api_keys
			 WHERE key_hash = $1
			 AND revoked_at IS NULL`,
			keyHash,
		).Scan(&keyID, &userID)

		if errors.Is(err, pgx.ErrNoRows) {
			writeAIError(w, 401,
				"Invalid API key",
				"invalid_request_error")
			return
		}

		if err != nil {
			writeAIError(w, 503,
				"Authentication service unavailable",
				"server_error")
			return
		}

		authCtx := context.WithValue(
			r.Context(), userIDKey, userID,
		)

		authCtx = context.WithValue(
			authCtx, apiKeyIDKey, keyID,
		)

		next.ServeHTTP(w, r.WithContext(authCtx))
	}
}
