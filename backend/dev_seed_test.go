package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDevSeedWallet(t *testing.T) {
	if os.Getenv("MINIPOD_DEV_SEED") != "1" {
		t.Skip("Development seed disabled")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 10*time.Second,
	)
	defer cancel()

	url := os.Getenv("DEV_DATABASE_URL")
	if url == "" {
		t.Fatal("DEV_DATABASE_URL is required")
	}

	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}

	if config.ConnConfig.Host != "127.0.0.1" ||
		config.ConnConfig.Database != "minipod" {
		t.Fatal("Only local development database allowed")
	}

	db, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var userID string

	err = db.QueryRow(ctx,
		"SELECT id FROM users WHERE email = $1",
		"test@example.com",
	).Scan(&userID)

	if err != nil {
		t.Fatal(err)
	}

	result, err := applyTransaction(
		ctx, db, userID,
		1000*1000000,
		"topup",
		"dev-seed-001",
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Logf("Balance: %d microcredits", result.Balance)
	t.Logf("Already applied: %v", result.AlreadyApplied)
}
