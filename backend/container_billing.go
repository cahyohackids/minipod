package main

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moby/moby/client"
)

const containerMinutePrice int64 = 1000000

func chargeContainerMinute(
	ctx context.Context,
	tx pgx.Tx,
	deploymentID string,
	userID string,
) (bool, error) {

	var alreadyPaid bool

	err := tx.QueryRow(ctx,
		`SELECT COALESCE(paid_until > NOW(), false)
		 FROM deployments
		 WHERE id = $1 AND user_id = $2
		 AND status = 'running'
		 FOR UPDATE`,
		deploymentID, userID,
	).Scan(&alreadyPaid)

	if err != nil {
		return false, err
	}

	if alreadyPaid {
		return true, nil
	}

	tag, err := tx.Exec(ctx,
		`UPDATE wallets
		 SET balance = balance - $1,
		     updated_at = NOW()
		 WHERE user_id = $2
		 AND balance - reserved_balance >= $1`,
		containerMinutePrice, userID,
	)

	if err != nil {
		return false, err
	}

	if tag.RowsAffected() == 0 {
		return false, nil
	}

	_, err = tx.Exec(ctx,
		`INSERT INTO transactions
		 (user_id, amount, type, reference)
		 VALUES (
		     $1, $2, 'container_usage',
		     'container:' || $3::text || ':' ||
		     gen_random_uuid()::text
		 )`,
		userID, -containerMinutePrice, deploymentID,
	)

	if err != nil {
		return false, err
	}

	_, err = tx.Exec(ctx,
		`UPDATE deployments
		 SET paid_until = clock_timestamp() + INTERVAL '1 minute',
		     updated_at = NOW()
		 WHERE id = $1`,
		deploymentID,
	)

	if err != nil {
		return false, err
	}

	return true, nil
}

func processContainerBilling(
	db *pgxpool.Pool,
	deploymentID string,
) error {

	ctx, cancel := context.WithTimeout(
		context.Background(), 20*time.Second,
	)
	defer cancel()

	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackReservationTx(tx)

	var userID, containerID string

	err = tx.QueryRow(ctx,
		`SELECT user_id, COALESCE(container_id, '')
		 FROM deployments
		 WHERE id = $1
		 AND status = 'running'
		 AND (paid_until IS NULL OR paid_until <= NOW())
		 FOR UPDATE`,
		deploymentID,
	).Scan(&userID, &containerID)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	if containerID == "" {
		return errors.New("missing container ID")
	}

	cli, err := newDockerClient()
	if err != nil {
		return err
	}
	defer cli.Close()

	info, err := cli.ContainerInspect(
		ctx, containerID,
		client.ContainerInspectOptions{},
	)

	if err != nil {
		return err
	}

	if info.Container.Config == nil ||
		info.Container.State == nil {
		return errors.New("invalid container state")
	}

	labels := info.Container.Config.Labels

	if labels["minipod.managed"] != "true" ||
		labels["minipod.deployment_id"] != deploymentID {
		return errors.New("container ownership mismatch")
	}

	if info.Container.State.Running {

		paid, err := chargeContainerMinute(
			ctx, tx, deploymentID, userID,
		)

		if err != nil {
			return err
		}

		if paid {
			return tx.Commit(ctx)
		}

		// Insufficient available balance.
		timeout := 5

		_, err = cli.ContainerStop(
			ctx, containerID,
			client.ContainerStopOptions{
				Timeout: &timeout,
			},
		)

		if err != nil {
			return err
		}

		verified, err := cli.ContainerInspect(
			ctx, containerID,
			client.ContainerInspectOptions{},
		)

		if err != nil {
			return err
		}

		if verified.Container.State == nil ||
			verified.Container.State.Running {
			return errors.New("container stop not verified")
		}
	}

	_, err = tx.Exec(ctx,
		`UPDATE deployments
		 SET status = 'stopped',
		     stopped_at = NOW(),
		     updated_at = NOW()
		 WHERE id = $1`,
		deploymentID,
	)

	if err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}

	log.Printf("Container %s stopped by billing worker", deploymentID)

	return nil
}

func runContainerBillingWorker(db *pgxpool.Pool) {

	if os.Getenv("MINIPOD_CONTAINER_BILLING_ENABLED") != "1" ||
		os.Getenv("MINIPOD_CONTAINER_ENABLED") != "1" {
		return
	}

	log.Println("Container billing worker started")

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	for range ticker.C {

		ctx, cancel := context.WithTimeout(
			context.Background(), 5*time.Second,
		)

		rows, err := db.Query(ctx,
			`SELECT id FROM deployments
			 WHERE status = 'running'
			 AND (paid_until IS NULL OR paid_until <= NOW())
			 ORDER BY paid_until NULLS FIRST
			 LIMIT 20`,
		)

		if err != nil {
			cancel()
			log.Printf("Container billing query failed: %v", err)
			continue
		}

		ids := make([]string, 0)

		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				log.Printf("Container billing scan failed: %v", err)
				continue
			}
			ids = append(ids, id)
		}

		rows.Close()

		queryErr := rows.Err()
		cancel()

		if queryErr != nil {
			log.Printf("Container billing read failed: %v", queryErr)
			continue
		}

		for _, id := range ids {
			if err := processContainerBilling(db, id); err != nil {
				log.Printf(
					"Container billing failed for %s: %v",
					id, err,
				)
			}
		}
	}
}
