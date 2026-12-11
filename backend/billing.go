package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInsufficientBalance = errors.New("insufficient balance")
	ErrInvalidTransaction  = errors.New("invalid transaction")
	ErrWalletNotFound      = errors.New("wallet not found")
	ErrReferenceConflict   = errors.New("transaction reference conflict")
	ErrBalanceOverflow     = errors.New("balance overflow")
)

type BillingResult struct {
	Balance        int64
	AlreadyApplied bool
}

// applyTransactionTx runs the wallet update and ledger insert inside a
// transaction owned by the caller. The caller must Commit (or Rollback).
// Use it when the wallet change has to be atomic with other writes,
// such as marking a payment order as credited.
func applyTransactionTx(
	ctx context.Context,
	tx pgx.Tx,
	userID string,
	amount int64,
	kind string,
	reference string,
) (BillingResult, error) {

	var result BillingResult

	if userID == "" ||
		strings.TrimSpace(reference) == "" ||
		len(reference) > 255 {
		return result, ErrInvalidTransaction
	}

	switch kind {
	case "topup":
		if amount <= 0 {
			return result, ErrInvalidTransaction
		}

	case "ai_usage", "container_usage":
		if amount >= 0 {
			return result, ErrInvalidTransaction
		}

	default:
		return result, ErrInvalidTransaction
	}

	// Lock wallet agar transaksi tidak bertabrakan.
	var balance int64
	var reservedBalance int64

	err := tx.QueryRow(ctx,
		`SELECT balance, reserved_balance
     FROM wallets
     WHERE user_id = $1
     FOR UPDATE`,
		userID,
	).Scan(&balance, &reservedBalance)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrWalletNotFound
	}

	if err != nil {
		return result, err
	}

	// Periksa apakah transaksi sudah pernah diproses.
	var existingAmount int64
	var existingKind string

	err = tx.QueryRow(ctx,
		`SELECT amount, type
		 FROM transactions
		 WHERE user_id = $1 AND reference = $2`,
		userID, reference,
	).Scan(&existingAmount, &existingKind)

	if err == nil {
		if existingAmount != amount ||
			existingKind != kind {
			return result, ErrReferenceConflict
		}

		return BillingResult{
			Balance:        balance,
			AlreadyApplied: true,
		}, nil
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return result, err
	}

	availableBalance := balance - reservedBalance

	if amount < -availableBalance {
		return result, ErrInsufficientBalance
	}
	// Cegah integer overflow.
	const maxBalance int64 = 1<<63 - 1

	if amount > 0 && balance > maxBalance-amount {
		return result, ErrBalanceOverflow
	}

	newBalance := balance + amount

	// Update saldo.
	_, err = tx.Exec(ctx,
		`UPDATE wallets
		 SET balance = $1, updated_at = NOW()
		 WHERE user_id = $2`,
		newBalance, userID,
	)

	if err != nil {
		return result, err
	}

	// Catat perubahan pada transaction ledger.
	_, err = tx.Exec(ctx,
		`INSERT INTO transactions
		 (user_id, amount, type, reference)
		 VALUES ($1, $2, $3, $4)`,
		userID, amount, kind, reference,
	)

	if err != nil {
		return result, err
	}

	return BillingResult{
		Balance:        newBalance,
		AlreadyApplied: false,
	}, nil
}

// applyTransaction is the standalone version: it opens its own
// transaction, applies the change and commits.
func applyTransaction(
	ctx context.Context,
	db *pgxpool.Pool,
	userID string,
	amount int64,
	kind string,
	reference string,
) (BillingResult, error) {

	tx, err := db.BeginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.ReadCommitted,
	})

	if err != nil {
		return BillingResult{}, err
	}

	defer func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(), 3*time.Second,
		)
		defer cancel()
		_ = tx.Rollback(cleanupCtx)
	}()

	result, err := applyTransactionTx(
		ctx, tx, userID, amount, kind, reference,
	)

	if err != nil {
		return BillingResult{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return BillingResult{}, err
	}

	return result, nil
}
