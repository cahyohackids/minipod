package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestContainerBilling(t *testing.T) {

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

	var dbName string

	err = db.QueryRow(ctx,
		"SELECT current_database()",
	).Scan(&dbName)

	if err != nil || dbName != "minipod_test" {
		t.Fatal("Test database required")
	}

	var userID, deploymentID string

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

	_, err = applyTransaction(
		ctx, db, userID,
		containerMinutePrice,
		"topup", "container-billing-test",
	)
	if err != nil {
		t.Fatal(err)
	}

	err = db.QueryRow(ctx,
		`INSERT INTO deployments
		 (user_id, name, template_id, image, status)
		 VALUES ($1, 'Test', 'nginx', 'test-only', 'running')
		 RETURNING id`,
		userID,
	).Scan(&deploymentID)

	if err != nil {
		t.Fatal(err)
	}

	charge := func() bool {
		t.Helper()

		tx, err := db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer rollbackReservationTx(tx)

		paid, err := chargeContainerMinute(
			ctx, tx, deploymentID, userID,
		)
		if err != nil {
			t.Fatal(err)
		}

		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}

		return paid
	}

	if !charge() {
		t.Fatal("First charge failed")
	}
	t.Log("PASS: Container billing")

	if !charge() {
		t.Fatal("Existing lease rejected")
	}
	t.Log("PASS: Existing paid lease")

	var count int

	err = db.QueryRow(ctx,
		`SELECT COUNT(*) FROM transactions
		 WHERE user_id = $1 AND type = 'container_usage'`,
		userID,
	).Scan(&count)

	if err != nil || count != 1 {
		t.Fatal("Duplicate charge detected")
	}
	t.Log("PASS: Duplicate billing protection")

	_, err = db.Exec(ctx,
		`UPDATE deployments
		 SET paid_until = NOW() - INTERVAL '1 second'
		 WHERE id = $1`,
		deploymentID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if charge() {
		t.Fatal("Billing accepted without balance")
	}
	t.Log("PASS: Insufficient balance rejected")

	var balance int64

	err = db.QueryRow(ctx,
		"SELECT balance FROM wallets WHERE user_id = $1",
		userID,
	).Scan(&balance)

	if err != nil || balance != 0 {
		t.Fatal("Incorrect final balance")
	}
	t.Log("PASS: Final wallet balance")
}
