package main

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestReservation(t *testing.T) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	db, err := pgxpool.New(
		ctx, os.Getenv("TEST_DATABASE_URL"),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var databaseName string

	err = db.QueryRow(ctx,
		"SELECT current_database()",
	).Scan(&databaseName)

	if err != nil || databaseName != "minipod_test" {
		t.Fatal("Testing requires minipod_test")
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

	_, err = applyTransaction(
		ctx, db, userID,
		100*credit, "topup", "reservation-test",
	)
	if err != nil {
		t.Fatal(err)
	}

	id, err := reserveBalance(
		ctx, db, userID, 30*credit,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("PASS: Reserve balance")

	_, err = reserveBalance(
		ctx, db, userID, 80*credit,
	)
	if !errors.Is(err, ErrInsufficientBalance) {
		t.Fatal("Over-reservation accepted")
	}
	t.Log("PASS: Available balance protection")

	_, err = applyTransaction(
		ctx, db, userID,
		-80*credit, "container_usage", "container-test",
	)
	if !errors.Is(err, ErrInsufficientBalance) {
		t.Fatal("Reserved balance was spent")
	}
	t.Log("PASS: Reserved balance protection")

	err = settleReservation(
		ctx, db, userID, id, 40*credit,
	)
	if !errors.Is(err, ErrCostExceedsReserve) {
		t.Fatal("Excess settlement accepted")
	}
	t.Log("PASS: Settlement limit")

	err = settleReservation(
		ctx, db, userID, id, 12*credit,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("PASS: Settlement")

	err = settleReservation(
		ctx, db, userID, id, 12*credit,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("PASS: Idempotent settlement")

	secondID, err := reserveBalance(
		ctx, db, userID, 20*credit,
	)
	if err != nil {
		t.Fatal(err)
	}

	err = releaseReservation(
		ctx, db, userID, secondID,
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Log("PASS: Release reservation")

	var balance, reserved int64

	err = db.QueryRow(ctx,
		`SELECT balance, reserved_balance
		 FROM wallets WHERE user_id = $1`,
		userID,
	).Scan(&balance, &reserved)

	if err != nil ||
		balance != 88*credit ||
		reserved != 0 {
		t.Fatal("Incorrect wallet balance")
	}

	var total, count int64

	err = db.QueryRow(ctx,
		`SELECT COALESCE(SUM(amount), 0), COUNT(*)
		 FROM transactions WHERE user_id = $1`,
		userID,
	).Scan(&total, &count)

	if err != nil || total != balance || count != 2 {
		t.Fatal("Ledger consistency failed")
	}

	t.Log("PASS: Final balance and ledger consistency")
}
