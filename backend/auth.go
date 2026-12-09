package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type contextKey string

const userIDKey contextKey = "user_id"

func requireAuth(
	rdb *redis.Client,
	next http.HandlerFunc,
) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")

		cookie, err := r.Cookie("minipod_session")

		if err != nil || cookie.Value == "" {
			http.Error(w, "Unauthorized", 401)
			return
		}

		raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)

		if err != nil || len(raw) != 32 {
			http.Error(w, "Invalid session", 401)
			return
		}

		key := "session:" + hashSessionToken(cookie.Value)

		ctx, cancel := context.WithTimeout(
			r.Context(), 3*time.Second,
		)

		userID, err := rdb.Get(ctx, key).Result()
		cancel()

		if errors.Is(err, redis.Nil) {
			http.Error(w, "Invalid or expired session", 401)
			return
		}

		if err != nil {
			http.Error(w, "Session service unavailable", 503)
			return
		}

		authCtx := context.WithValue(
			r.Context(), userIDKey, userID,
		)

		next.ServeHTTP(w, r.WithContext(authCtx))
	}
}

func meHandler(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {

		userID, ok := r.Context().Value(userIDKey).(string)

		if !ok || userID == "" {
			http.Error(w, "Unauthorized", 401)
			return
		}

		ctx, cancel := context.WithTimeout(
			r.Context(), 3*time.Second,
		)
		defer cancel()

		var email string

		err := db.QueryRow(ctx,
			"SELECT email FROM users WHERE id = $1",
			userID,
		).Scan(&email)

		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Unauthorized", 401)
			return
		}

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"user_id": userID,
			"email":   email,
		})
	}
}
