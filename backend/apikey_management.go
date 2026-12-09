package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type APIKeyResponse struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

func listAPIKeysHandler(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := r.Context().Value(userIDKey).(string)
		if !ok || userID == "" {
			http.Error(w, "Unauthorized", 401)
			return
		}

		ctx, cancel := context.WithTimeout(
			r.Context(), 5*time.Second,
		)
		defer cancel()

		rows, err := db.Query(ctx,
			`SELECT id, name, key_prefix,
			        created_at, last_used_at, revoked_at
			 FROM api_keys
			 WHERE user_id = $1
			 ORDER BY created_at DESC, id DESC
			 LIMIT 100`,
			userID,
		)
		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}
		defer rows.Close()

		keys := make([]APIKeyResponse, 0)

		for rows.Next() {
			var key APIKeyResponse

			err := rows.Scan(
				&key.ID,
				&key.Name,
				&key.Prefix,
				&key.CreatedAt,
				&key.LastUsedAt,
				&key.RevokedAt,
			)
			if err != nil {
				http.Error(w, "Failed to read keys", 500)
				return
			}

			keys = append(keys, key)
		}

		if rows.Err() != nil {
			http.Error(w, "Failed to read keys", 500)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")

		json.NewEncoder(w).Encode(map[string]any{
			"keys": keys,
		})
	}
}

func revokeAPIKeyHandler(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := r.Context().Value(userIDKey).(string)
		if !ok || userID == "" {
			http.Error(w, "Unauthorized", 401)
			return
		}

		keyID := r.PathValue("id")

		if len(keyID) != 36 {
			http.Error(w, "Invalid key ID", 400)
			return
		}

		ctx, cancel := context.WithTimeout(
			r.Context(), 5*time.Second,
		)
		defer cancel()

		tag, err := db.Exec(ctx,
			`UPDATE api_keys
			 SET revoked_at = COALESCE(revoked_at, NOW())
			 WHERE id::text = $1 AND user_id = $2`,
			keyID, userID,
		)

		if err != nil {
			http.Error(w, "Revocation failed", 503)
			return
		}

		if tag.RowsAffected() == 0 {
			http.Error(w, "API key not found", 404)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")

		json.NewEncoder(w).Encode(map[string]string{
			"message": "API key revoked",
		})
	}
}
