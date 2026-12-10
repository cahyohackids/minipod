package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type RegisterRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func registerHandler(db *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req RegisterRequest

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

		address, err := mail.ParseAddress(req.Email)

		if err != nil || address.Address != req.Email ||
			len(req.Email) > 255 {
			http.Error(w, "Invalid email", 400)
			return
		}

		if !registrationAllowed(req.Email) {
			http.Error(w, "Registration is invite-only", 403)
			return
		}

		if len(req.Password) < 12 || len(req.Password) > 72 {
			http.Error(w, "Password must be 12-72 bytes", 400)
			return
		}

		hash, err := bcrypt.GenerateFromPassword(
			[]byte(req.Password),
			bcrypt.DefaultCost,
		)

		if err != nil {
			http.Error(w, "Internal server error", 500)
			return
		}

		ctx, cancel := context.WithTimeout(
			r.Context(), 5*time.Second,
		)
		defer cancel()

		tx, err := db.Begin(ctx)
		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}
		defer tx.Rollback(ctx)

		var userID string

		err = tx.QueryRow(ctx,
			`INSERT INTO users (email, password_hash)
			 VALUES ($1, $2)
			 RETURNING id`,
			req.Email, string(hash),
		).Scan(&userID)

		if err != nil {
			var pgErr *pgconn.PgError

			if errors.As(err, &pgErr) &&
				pgErr.Code == "23505" &&
				pgErr.ConstraintName == "users_email_key" {
				http.Error(w, "Email already registered", 409)
				return
			}

			log.Println("User creation failed")
			http.Error(w, "Registration failed", 500)
			return
		}

		_, err = tx.Exec(ctx,
			`INSERT INTO wallets (user_id, balance)
			 VALUES ($1, 0)`,
			userID,
		)

		if err != nil {
			http.Error(w, "Wallet creation failed", 500)
			return
		}

		if err := tx.Commit(ctx); err != nil {
			http.Error(w, "Registration failed", 500)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)

		json.NewEncoder(w).Encode(map[string]string{
			"message": "Registration successful",
			"user_id": userID,
			"email":   req.Email,
		})
	}
}
