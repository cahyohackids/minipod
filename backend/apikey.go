package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type CreateAPIKeyRequest struct {
	Name string `json:"name"`
}

func generateAPIKey() (string, error) {
	raw := make([]byte, 32)

	if _, err := rand.Read(raw); err != nil {
		return "", err
	}

	return "mp_" +
		base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashAPIKey(key string) string {
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:])
}

func createAPIKeyHandler(
	db *pgxpool.Pool,
) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		userID, ok := r.Context().
			Value(userIDKey).(string)

		if !ok || userID == "" {
			http.Error(w, "Unauthorized", 401)
			return
		}

		var req CreateAPIKeyRequest

		r.Body = http.MaxBytesReader(w, r.Body, 4096)

		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()

		if err := decoder.Decode(&req); err != nil {
			http.Error(w, "Invalid request", 400)
			return
		}

		if decoder.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Invalid request", 400)
			return
		}

		req.Name = strings.TrimSpace(req.Name)

		if req.Name == "" || len(req.Name) > 100 {
			http.Error(w, "Invalid key name", 400)
			return
		}

		apiKey, err := generateAPIKey()

		if err != nil {
			http.Error(w, "Key generation failed", 500)
			return
		}

		keyHash := hashAPIKey(apiKey)
		keyPrefix := apiKey[:12]

		ctx, cancel := context.WithTimeout(
			r.Context(), 5*time.Second,
		)
		defer cancel()

		var id string

		err = db.QueryRow(ctx,
			`INSERT INTO api_keys
			 (user_id, name, key_prefix, key_hash)
			 VALUES ($1, $2, $3, $4)
			 RETURNING id`,
			userID,
			req.Name,
			keyPrefix,
			keyHash,
		).Scan(&id)

		if err != nil {
			http.Error(w, "API key creation failed", 500)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)

		json.NewEncoder(w).Encode(map[string]string{
			"id":      id,
			"name":    req.Name,
			"api_key": apiKey,
			"prefix":  keyPrefix,
		})
	}
}
