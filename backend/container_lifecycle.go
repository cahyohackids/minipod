package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/containerd/errdefs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moby/moby/client"
)

func deploymentActionHandler(
	db *pgxpool.Pool,
	action string,
) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {

		if os.Getenv("MINIPOD_CONTAINER_ENABLED") != "1" {
			http.Error(w, "Deployment disabled", 503)
			return
		}

		userID, ok := r.Context().Value(userIDKey).(string)

		if !ok || userID == "" {
			http.Error(w, "Unauthorized", 401)
			return
		}

		deploymentID := r.PathValue("id")

		if len(deploymentID) != 36 {
			http.Error(w, "Invalid deployment ID", 400)
			return
		}

		ctx, cancel := context.WithTimeout(
			context.Background(), 30*time.Second,
		)
		defer cancel()

		tx, err := db.Begin(ctx)
		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}

		defer func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(
				context.Background(), 3*time.Second,
			)
			defer cleanupCancel()
			_ = tx.Rollback(cleanupCtx)
		}()

		var containerID string
		var status string

		err = tx.QueryRow(ctx,
			`SELECT COALESCE(container_id, ''), status
			 FROM deployments
			 WHERE id::text = $1 AND user_id = $2
			 FOR UPDATE`,
			deploymentID, userID,
		).Scan(&containerID, &status)

		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Deployment not found", 404)
			return
		}

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}

		if status == "deleted" {
			if action == "delete" {
				writeDeploymentJSON(w, 200, map[string]string{
					"id":     deploymentID,
					"status": "deleted",
				})
				return
			}

			http.Error(w, "Deployment not found", 404)
			return
		}

		if status == "creating" || status == "deleting" {
			http.Error(w, "Deployment is busy", 409)
			return
		}

		cli, err := newDockerClient()
		if err != nil {
			http.Error(w, "Docker unavailable", 503)
			return
		}
		defer cli.Close()

		// Recover container by deterministic name if necessary.
		target := containerID
		if target == "" {
			target = "minipod-" + deploymentID
		}

		info, err := cli.ContainerInspect(
			ctx, target,
			client.ContainerInspectOptions{},
		)

		missing := errdefs.IsNotFound(err)

		if err != nil && !(missing && action == "delete") {
			http.Error(w, "Container unavailable", 503)
			return
		}

		newStatus := status
		timeout := 5

		if !missing {

			// Verify that the Docker container belongs to MiniPod.
			if info.Container.Config == nil ||
				info.Container.Config.Labels["minipod.managed"] != "true" ||
				info.Container.Config.Labels["minipod.deployment_id"] != deploymentID {

				http.Error(w, "Container ownership mismatch", 409)
				return
			}

			if info.Container.State == nil {
				http.Error(w, "Container state unavailable", 503)
				return
			}

			target = info.Container.ID

			switch action {

			case "start":
				if !info.Container.State.Running {
					_, err = cli.ContainerStart(
						ctx, target,
						client.ContainerStartOptions{},
					)
				}

			case "stop":
				if info.Container.State.Running {
					_, err = cli.ContainerStop(
						ctx, target,
						client.ContainerStopOptions{
							Timeout: &timeout,
						},
					)
				}

			case "restart":
				_, err = cli.ContainerRestart(
					ctx, target,
					client.ContainerRestartOptions{
						Timeout: &timeout,
					},
				)

			case "delete":
				_, err = cli.ContainerRemove(
					ctx, target,
					client.ContainerRemoveOptions{
						Force: true,
					},
				)

				if errdefs.IsNotFound(err) {
					err = nil
				}

			default:
				http.Error(w, "Invalid action", 400)
				return
			}

			if err != nil {
				log.Printf(
					"Deployment %s action %s failed: %v",
					deploymentID, action, err,
				)

				http.Error(w, "Container action failed", 502)
				return
			}
		}

		if action == "delete" {
			newStatus = "deleted"
		} else {

			verified, err := cli.ContainerInspect(
				ctx, target,
				client.ContainerInspectOptions{},
			)

			if err != nil || verified.Container.State == nil {
				http.Error(w, "Container state unavailable", 503)
				return
			}

			if verified.Container.State.Running {
				newStatus = "running"
			} else {
				newStatus = "stopped"
			}
		}

		_, err = tx.Exec(ctx,
			`UPDATE deployments
			 SET status = $1::text,
			     updated_at = NOW(),

			     started_at = CASE
			         WHEN $1::text = 'running'
			         AND (status <> 'running' OR $4::text = 'restart')
			         THEN NOW()
			         ELSE started_at
			     END,

			     stopped_at = CASE
			         WHEN $1::text = 'stopped' AND status <> 'stopped'
			         THEN NOW()
			         WHEN $1::text = 'running'
			         THEN NULL
			         ELSE stopped_at
			     END,

			     deleted_at = CASE
			         WHEN $1::text = 'deleted'
			         THEN NOW()
			         ELSE deleted_at
			     END,

			     container_id = CASE
			         WHEN $1::text = 'deleted'
			         THEN NULL
			         ELSE $5::text
			     END

			 WHERE id::text = $2 AND user_id = $3`,
			newStatus, deploymentID, userID, action, target,
		)

		if err != nil {
			log.Printf(
				"Deployment %s requires reconciliation: %v",
				deploymentID, err,
			)

			http.Error(w, "State update failed", 503)
			return
		}

		if err := tx.Commit(ctx); err != nil {
			log.Printf(
				"Deployment %s commit requires reconciliation: %v",
				deploymentID, err,
			)

			http.Error(w, "State update failed", 503)
			return
		}

		writeDeploymentJSON(w, 200, map[string]string{
			"id":     deploymentID,
			"status": newStatus,
		})
	}
}
