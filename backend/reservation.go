package main

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrReservationNotFound = errors.New("reservation not found")
	ErrReservationConflict = errors.New("reservation conflict")
	ErrCostExceedsReserve  = errors.New("cost exceeds reservation")
)

func rollbackReservationTx(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(
		context.Background(), 3*time.Second,
	)
	defer cancel()
	_ = tx.Rollback(ctx)
}

func reserveBalance(
	ctx context.Context,
	db *pgxpool.Pool,
	userID string,
	amount int64,
) (string, error) {

	if userID == "" || amount <= 0 {
		return "", ErrInvalidTransaction
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer rollbackReservationTx(tx)

	tag, err := tx.Exec(ctx,
		`UPDATE wallets
		 SET reserved_balance = reserved_balance + $1,
		     updated_at = NOW()
		 WHERE user_id = $2
		 AND balance - reserved_balance >= $1`,
		amount, userID,
	)

	if err != nil {
		return "", err
	}

	if tag.RowsAffected() != 1 {
		return "", ErrInsufficientBalance
	}

	var reservationID string

	err = tx.QueryRow(ctx,
		`INSERT INTO ai_reservations
		 (user_id, reserved_amount)
		 VALUES ($1, $2)
		 RETURNING id`,
		userID, amount,
	).Scan(&reservationID)

	if err != nil {
		return "", err
	}

	if err := tx.Commit(ctx); err != nil {
		return "", err
	}

	return reservationID, nil
}

func settleReservation(
	ctx context.Context,
	db *pgxpool.Pool,
	userID string,
	reservationID string,
	actualCost int64,
) error {

	return finalizeReservation(
		ctx, db, userID,
		reservationID, actualCost, "settled",
	)
}

func releaseReservation(
	ctx context.Context,
	db *pgxpool.Pool,
	userID string,
	reservationID string,
) error {

	return finalizeReservation(
		ctx, db, userID,
		reservationID, 0, "released",
	)
}

func finalizeReservation(
	ctx context.Context,
	db *pgxpool.Pool,
	userID string,
	reservationID string,
	actualCost int64,
	finalStatus string,
) error {

	if userID == "" || reservationID == "" ||
		actualCost < 0 {
		return ErrInvalidTransaction
	}

	if finalStatus != "settled" &&
		finalStatus != "released" {
		return ErrInvalidTransaction
	}

	if finalStatus == "released" && actualCost != 0 {
		return ErrInvalidTransaction
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackReservationTx(tx)

	// Lock wallet first.
	var balance int64

	err = tx.QueryRow(ctx,
		`SELECT balance FROM wallets
		 WHERE user_id = $1
		 FOR UPDATE`,
		userID,
	).Scan(&balance)

	if err != nil {
		return err
	}

	var reservedAmount int64
	var previousCost int64
	var status string

	err = tx.QueryRow(ctx,
		`SELECT reserved_amount,
		        COALESCE(actual_amount, -1),
		        status
		 FROM ai_reservations
		 WHERE id = $1 AND user_id = $2
		 FOR UPDATE`,
		reservationID, userID,
	).Scan(
		&reservedAmount,
		&previousCost,
		&status,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return ErrReservationNotFound
	}

	if err != nil {
		return err
	}

	// Idempotency: prevent duplicate settlement.
	if status != "pending" {
		if status == finalStatus &&
			previousCost == actualCost {
			return nil
		}

		return ErrReservationConflict
	}

	if actualCost > reservedAmount {
		return ErrCostExceedsReserve
	}

	// Deduct actual cost and release the hold.
	tag, err := tx.Exec(ctx,
		`UPDATE wallets
		 SET balance = balance - $1,
		     reserved_balance = reserved_balance - $2,
		     updated_at = NOW()
		 WHERE user_id = $3
		 AND reserved_balance >= $2
		 AND balance >= $1`,
		actualCost, reservedAmount, userID,
	)

	if err != nil {
		return err
	}

	if tag.RowsAffected() != 1 {
		return ErrReservationConflict
	}

	// Record actual AI usage in the ledger.
	if actualCost > 0 {
		_, err = tx.Exec(ctx,
			`INSERT INTO transactions
			 (user_id, amount, type, reference)
			 VALUES ($1, $2, 'ai_usage', $3)`,
			userID,
			-actualCost,
			"ai-reservation:"+reservationID,
		)

		if err != nil {
			return err
		}
	}

	_, err = tx.Exec(ctx,
		`UPDATE ai_reservations
		 SET status = $1,
		     actual_amount = $2,
		     finalized_at = NOW()
		 WHERE id = $3`,
		finalStatus, actualCost, reservationID,
	)

	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}
