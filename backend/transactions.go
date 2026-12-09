package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type TransactionResponse struct {
	ID        string    `json:"id"`
	Amount    int64     `json:"amount"`
	Type      string    `json:"type"`
	Reference string    `json:"reference"`
	CreatedAt time.Time `json:"created_at"`
}

func transactionHistoryHandler(db *pgxpool.Pool) http.HandlerFunc {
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
			`SELECT id, amount, type, reference, created_at
			 FROM transactions
			 WHERE user_id = $1
			 ORDER BY created_at DESC, id DESC
			 LIMIT 50`,
			userID,
		)

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}
		defer rows.Close()

		transactions := make([]TransactionResponse, 0)

		for rows.Next() {
			var transaction TransactionResponse

			err := rows.Scan(
				&transaction.ID,
				&transaction.Amount,
				&transaction.Type,
				&transaction.Reference,
				&transaction.CreatedAt,
			)

			if err != nil {
				http.Error(w, "Failed to read transaction", 500)
				return
			}

			transactions = append(transactions, transaction)
		}

		if err := rows.Err(); err != nil {
			http.Error(w, "Failed to read transactions", 500)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")

		json.NewEncoder(w).Encode(map[string]any{
			"transactions": transactions,
			"unit":         "microcredit",
		})
	}
}
