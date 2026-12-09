package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type UsageResponse struct {
	ID             string     `json:"id"`
	ReservedAmount string     `json:"reserved_amount"`
	ActualAmount   *string    `json:"actual_amount"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	FinalizedAt    *time.Time `json:"finalized_at"`
}

func usageHistoryHandler(db *pgxpool.Pool) http.HandlerFunc {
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
			`SELECT id, reserved_amount::text,
			        actual_amount::text, status,
			        created_at, finalized_at
			 FROM ai_reservations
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

		history := make([]UsageResponse, 0)

		for rows.Next() {
			var item UsageResponse

			err := rows.Scan(
				&item.ID,
				&item.ReservedAmount,
				&item.ActualAmount,
				&item.Status,
				&item.CreatedAt,
				&item.FinalizedAt,
			)

			if err != nil {
				http.Error(w, "Failed to read usage", 500)
				return
			}

			history = append(history, item)
		}

		if rows.Err() != nil {
			http.Error(w, "Failed to read usage", 500)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")

		json.NewEncoder(w).Encode(map[string]any{
			"usage": history,
			"unit":  "microcredit",
		})
	}
}
