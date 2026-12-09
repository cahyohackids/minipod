package main

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestBilling(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is required")
	}

	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var databaseName string
	err = db.QueryRow(ctx,
		"SELECT current_database()",
	).Scan(&databaseName)

	if err != nil || databaseName != "minipod_test" {
		t.Fatal("Testing requires minipod_test database")
	}

	var userID string

	err = db.QueryRow(ctx,
		`INSERT INTO users (email, password_hash)
		 VALUES (
		     gen_random_uuid()::text || '@example.com',
		     'test-only'
		 )
		 RETURNING id`,
	).Scan(&userID)

	if err != nil {
		t.Fatal(err)
	}

	_, err = db.Exec(ctx,
		"INSERT INTO wallets (user_id) VALUES ($1)",
		userID,
	)

	if err != nil {
		t.Fatal(err)
	}

	const credit int64 = 1000000

	// Test 1: Top-up 100 credits.
	result, err := applyTransaction(
		ctx, db, userID,
		100*credit, "topup", "test-topup",
	)

	if err != nil || result.Balance != 100*credit {
		t.Fatalf("Top-up failed: %v", err)
	}
	t.Log("PASS: Top-up")

	// Test 2: Duplicate transaction.
	result, err = applyTransaction(
		ctx, db, userID,
		100*credit, "topup", "test-topup",
	)

	if err != nil || !result.AlreadyApplied ||
		result.Balance != 100*credit {
		t.Fatal("Idempotency failed")
	}
	t.Log("PASS: Duplicate transaction")

	// Test 3: Reference conflict.
	_, err = applyTransaction(
		ctx, db, userID,
		200*credit, "topup", "test-topup",
	)

	if !errors.Is(err, ErrReferenceConflict) {
		t.Fatal("Reference conflict not detected")
	}
	t.Log("PASS: Reference conflict")

	// Test 4: Insufficient balance.
	_, err = applyTransaction(
		ctx, db, userID,
		-150*credit, "ai_usage", "test-overdraft",
	)

	if !errors.Is(err, ErrInsufficientBalance) {
		t.Fatal("Insufficient balance not detected")
	}
	t.Log("PASS: Insufficient balance")

	// Test 5: Concurrent debits.
	results := make(chan error, 2)

	for _, ref := range []string{"debit-a", "debit-b"} {
		go func(reference string) {
			_, err := applyTransaction(
				ctx, db, userID,
				-80*credit, "ai_usage", reference,
			)
			results <- err
		}(ref)
	}

	success := 0
	rejected := 0

	for i := 0; i < 2; i++ {
		err := <-results

		if err == nil {
			success++
		} else if errors.Is(err, ErrInsufficientBalance) {
			rejected++
		} else {
			t.Fatalf("Unexpected error: %v", err)
		}
	}

	if success != 1 || rejected != 1 {
		t.Fatal("Concurrent debit test failed")
	}

	var balance int64
	err = db.QueryRow(ctx,
		"SELECT balance FROM wallets WHERE user_id = $1",
		userID,
	).Scan(&balance)

	if err != nil || balance != 20*credit {
		t.Fatal("Incorrect final balance")
	}
	t.Log("PASS: Concurrent debit")

	// Test 6: Ledger consistency.
	var total int64
	var count int64

	err = db.QueryRow(ctx,
		`SELECT COALESCE(SUM(amount), 0), COUNT(*)
		 FROM transactions WHERE user_id = $1`,
		userID,
	).Scan(&total, &count)

	if err != nil || total != balance || count != 2 {
		t.Fatal("Ledger consistency failed")
	}

	t.Log("PASS: Ledger consistency")
	t.Log("Final balance: 20 credits")
}
