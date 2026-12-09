package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type WalletResponse struct {
	Balance  int64  `json:"balance"`
	Unit     string `json:"unit"`
	Currency string `json:"currency"`
}

func walletBalanceHandler(db *pgxpool.Pool) http.HandlerFunc {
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

		var balance int64

		err := db.QueryRow(ctx,
			`SELECT balance FROM wallets
			 WHERE user_id = $1`,
			userID,
		).Scan(&balance)

		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Wallet not found", 404)
			return
		}

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")

		json.NewEncoder(w).Encode(WalletResponse{
			Balance:  balance,
			Unit:     "microcredit",
			Currency: "CREDIT",
		})
	}
}
