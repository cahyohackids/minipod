package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
)

type LoginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func loginHandler(db *pgxpool.Pool, rdb *redis.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req LoginRequest

		w.Header().Set("Cache-Control", "no-store")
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

		req.Email = strings.ToLower(
			strings.TrimSpace(req.Email),
		)

		if req.Email == "" || len(req.Email) > 255 ||
			len(req.Password) < 12 ||
			len(req.Password) > 72 {
			http.Error(w, "Invalid credentials", 401)
			return
		}

		ctx, cancel := context.WithTimeout(
			r.Context(), 5*time.Second,
		)
		defer cancel()

		var userID string
		var passwordHash string

		err := db.QueryRow(ctx,
			`SELECT id, password_hash
			 FROM users
			 WHERE email = $1`,
			req.Email,
		).Scan(&userID, &passwordHash)

		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Invalid credentials", 401)
			return
		}

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}

		err = bcrypt.CompareHashAndPassword(
			[]byte(passwordHash),
			[]byte(req.Password),
		)

		if err != nil {
			http.Error(w, "Invalid credentials", 401)
			return
		}

		token, err := createSession(ctx, rdb, userID)

		if err != nil {
			http.Error(w, "Session creation failed", 503)
			return
		}

		http.SetCookie(w, &http.Cookie{
			Name:     "minipod_session",
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			Secure:   cookieSecure(),
			SameSite: http.SameSiteLaxMode,
			MaxAge:   int(sessionTTL.Seconds()),
		})

		w.Header().Set("Content-Type", "application/json")

		json.NewEncoder(w).Encode(map[string]string{
			"message": "Login successful",
			"user_id": userID,
		})
	}
}
