package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}

	db, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		log.Fatal("Failed to initialize database pool")
	}
	defer db.Close()
	rdb, err := connectRedis()

	if err != nil {
		log.Fatal("Redis connection failed:", err)
	}

	defer rdb.Close()

	log.Println("Redis connected successfully")

	http.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"service": "minipod",
			"status":  "ok",
		})
	})

	http.HandleFunc("GET /health/ready", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()

		w.Header().Set("Content-Type", "application/json")

		if err := db.Ping(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]string{
				"status":   "not_ready",
				"database": "disconnected",
			})
			return
		}

		json.NewEncoder(w).Encode(map[string]string{
			"status":   "ready",
			"database": "connected",
		})
	})
	// Called by Sumopod, not by users: authenticated by the Svix signature.
	http.HandleFunc("POST /api/payments/webhook", paymentWebhookHandler(db))

	// Sumopod client is optional: without SUMOPOD_PAY_API_KEY the top-up
	// endpoint answers 503 and the rest of MiniPod keeps working.
	payClient, err := newSumopodClientFromEnv()
	if err != nil {
		log.Println("Top-up disabled:", err)
		payClient = nil
	}

	http.HandleFunc("POST /api/payments/topup",
		requireAuth(rdb, topupHandler(db, payClient)),
	)
	http.HandleFunc("GET /api/payments",
		requireAuth(rdb, paymentHistoryHandler(db)),
	)
	http.HandleFunc("GET /api/payments/{order_id}",
		requireAuth(rdb, paymentStatusHandler(db)),
	)

	http.HandleFunc("POST /api/auth/register", registerHandler(db))
	http.HandleFunc("POST /api/auth/login", loginHandler(db, rdb))
	http.HandleFunc("POST /api/auth/logout", logoutHandler(rdb))
	http.HandleFunc("GET /api/auth/me",
		requireAuth(rdb, meHandler(db)),
	)
	http.HandleFunc("GET /api/wallet/balance",
		requireAuth(rdb, walletBalanceHandler(db)),
	)
	http.HandleFunc("GET /api/wallet/transactions",
		requireAuth(rdb, transactionHistoryHandler(db)),
	)
	http.HandleFunc("POST /api/keys",
		requireAuth(rdb, createAPIKeyHandler(db)),
	)
	http.HandleFunc("GET /v1/models",
		requireAPIKey(db, listModelsHandler),
	)
	http.HandleFunc("POST /v1/chat/completions",
		requireAPIKey(db,
			rateLimit(rdb,
				chatCompletionsHandler(db, rdb),
			),
		),
	)
	http.HandleFunc("GET /api/keys",
		requireAuth(rdb, listAPIKeysHandler(db)),
	)

	http.HandleFunc("DELETE /api/keys/{id}",
		requireAuth(rdb, revokeAPIKeyHandler(db)),
	)

	http.HandleFunc("GET /api/ai/usage",
		requireAuth(rdb, usageHistoryHandler(db)),
	)
	http.HandleFunc("GET /api/templates",
		requireAuth(rdb, listTemplatesHandler),
	)

	http.HandleFunc("POST /api/deployments",
		requireAuth(rdb, createDeploymentHandler(db)),
	)

	http.HandleFunc("GET /api/deployments",
		requireAuth(rdb, listDeploymentsHandler(db)),
	)

	http.HandleFunc("GET /api/deployments/{id}",
		requireAuth(rdb, getDeploymentHandler(db)),
	)
	http.HandleFunc("POST /api/deployments/{id}/start",
		requireAuth(rdb, deploymentActionHandler(db, "start")),
	)

	http.HandleFunc("POST /api/deployments/{id}/stop",
		requireAuth(rdb, deploymentActionHandler(db, "stop")),
	)

	http.HandleFunc("POST /api/deployments/{id}/restart",
		requireAuth(rdb, deploymentActionHandler(db, "restart")),
	)

	http.HandleFunc("DELETE /api/deployments/{id}",
		requireAuth(rdb, deploymentActionHandler(db, "delete")),
	)
	http.HandleFunc("GET /api/deployments/{id}/logs",
		requireAuth(rdb,
			containerMonitoringHandler(db, "logs"),
		),
	)

	http.HandleFunc("GET /api/deployments/{id}/stats",
		requireAuth(rdb,
			containerMonitoringHandler(db, "stats"),
		),
	)
	http.HandleFunc("GET /api/deployments/{id}/preview",
		requireAuth(rdb, containerPreviewHandler(db)),
	)
	go runContainerBillingWorker(db)
	addr := listenAddr()
	log.Println("Server running on", addr)

	log.Fatal(http.ListenAndServe(addr, nil))

}
