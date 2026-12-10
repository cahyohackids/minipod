package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moby/moby/client"
)

type DeploymentResponse struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	TemplateID    string    `json:"template_id"`
	Status        string    `json:"status"`
	CPUMillicores int       `json:"cpu_millicores"`
	MemoryMB      int       `json:"memory_mb"`
	CreatedAt     time.Time `json:"created_at"`
}

type CreateDeploymentRequest struct {
	Name       string `json:"name"`
	TemplateID string `json:"template_id"`
}

const deploymentColumns = `
	id, name, template_id, status,
	cpu_millicores, memory_mb, created_at
`

func scanDeployment(
	row interface{ Scan(...any) error },
) (DeploymentResponse, error) {

	var item DeploymentResponse

	err := row.Scan(
		&item.ID,
		&item.Name,
		&item.TemplateID,
		&item.Status,
		&item.CPUMillicores,
		&item.MemoryMB,
		&item.CreatedAt,
	)

	return item, err
}

func writeDeploymentJSON(
	w http.ResponseWriter,
	status int,
	data any,
) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func listTemplatesHandler(
	w http.ResponseWriter,
	r *http.Request,
) {
	template, err := getTemplate("nginx")

	if err != nil {
		http.Error(w, "Template unavailable", 503)
		return
	}

	writeDeploymentJSON(w, 200, map[string]any{
		"templates": []AppTemplate{template},
	})
}

func createDeploymentHandler(
	db *pgxpool.Pool,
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

		r.Body = http.MaxBytesReader(w, r.Body, 4096)

		var req CreateDeploymentRequest
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()

		if err := decoder.Decode(&req); err != nil {
			http.Error(w, "Invalid request", 400)
			return
		}

		if decoder.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Invalid JSON", 400)
			return
		}

		req.Name = strings.TrimSpace(req.Name)

		if len(req.Name) == 0 || len(req.Name) > 100 {
			http.Error(w, "Invalid deployment name", 400)
			return
		}

		template, err := getTemplate(req.TemplateID)
		if err != nil {
			http.Error(w, "Invalid template", 400)
			return
		}

		cli, err := newDockerClient()
		if err != nil {
			http.Error(w, "Docker unavailable", 503)
			return
		}
		defer cli.Close()

		if err := checkDockerConnection(r.Context(), cli); err != nil {
			http.Error(w, "Docker unavailable", 503)
			return
		}

		ctx, cancel := context.WithTimeout(
			r.Context(), 5*time.Second,
		)
		defer cancel()

		tx, err := db.BeginTx(ctx, pgx.TxOptions{
			IsoLevel: pgx.ReadCommitted,
		})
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

		// Serialize quota checks to prevent concurrent bypass.
		_, err = tx.Exec(ctx,
			"SELECT pg_advisory_xact_lock(764201)",
		)

		if err != nil {
			http.Error(w, "Deployment unavailable", 503)
			return
		}

		var userCount, totalCount int

		err = tx.QueryRow(ctx,
			`SELECT
			 COUNT(*) FILTER (WHERE user_id = $1),
			 COUNT(*)
			 FROM deployments
			 WHERE status <> 'deleted'`,
			userID,
		).Scan(&userCount, &totalCount)

		if err != nil {
			http.Error(w, "Quota check failed", 503)
			return
		}

		// Development quotas.
		if userCount >= 1 || totalCount >= 5 {
			http.Error(w, "Deployment limit reached", 409)
			return
		}

		var deploymentID string

		err = tx.QueryRow(ctx,
			`INSERT INTO deployments
			 (user_id, name, template_id, image,
			  status, cpu_millicores, memory_mb)
			 VALUES ($1, $2, $3, $4, 'creating', $5, $6)
			 RETURNING id`,
			userID,
			req.Name,
			template.ID,
			template.Image,
			template.CPUMillicores,
			template.MemoryMB,
		).Scan(&deploymentID)

		if err != nil {
			http.Error(w, "Deployment creation failed", 500)
			return
		}

		if err := tx.Commit(ctx); err != nil {
			http.Error(w, "Deployment creation failed", 503)
			return
		}

		// Provision outside the database transaction.
		dockerCtx, dockerCancel := context.WithTimeout(
			context.Background(), 30*time.Second,
		)

		containerID, err := provisionContainer(
			dockerCtx,
			cli,
			deploymentID,
			template.ID,
		)
		dockerCancel()

		saveCtx, saveCancel := context.WithTimeout(
			context.Background(), 5*time.Second,
		)
		defer saveCancel()

		if err != nil {
			log.Printf(
				"Deployment %s provisioning failed: %v",
				deploymentID, err,
			)

			_, updateErr := db.Exec(saveCtx,
				`UPDATE deployments
				 SET status = 'failed', updated_at = NOW()
				 WHERE id = $1`,
				deploymentID,
			)

			if updateErr != nil {
				log.Printf(
					"Deployment %s requires reconciliation",
					deploymentID,
				)
			}

			writeDeploymentJSON(w, 502, map[string]string{
				"id":    deploymentID,
				"error": "Container provisioning failed",
			})
			return
		}

		// Verify actual Docker state before marking running.
		info, err := cli.ContainerInspect(
			saveCtx, containerID,
			client.ContainerInspectOptions{},
		)

		if err != nil || info.Container.State == nil ||
			!info.Container.State.Running {

			log.Printf(
				"Deployment %s requires reconciliation",
				deploymentID,
			)

			_, _ = db.Exec(saveCtx,
				`UPDATE deployments
				 SET container_id = $1,
				     status = 'failed',
				     updated_at = NOW()
				 WHERE id = $2`,
				containerID, deploymentID,
			)

			writeDeploymentJSON(w, 502, map[string]string{
				"id":    deploymentID,
				"error": "Container state not verified",
			})
			return
		}

		item, err := scanDeployment(db.QueryRow(saveCtx,
			`UPDATE deployments
			 SET container_id = $1,
			     status = 'running',
			     started_at = NOW(),
			     updated_at = NOW()
			 WHERE id = $2
			 RETURNING `+deploymentColumns,
			containerID, deploymentID,
		))

		if err != nil {
			log.Printf(
				"Deployment %s requires reconciliation",
				deploymentID,
			)

			writeDeploymentJSON(w, 503, map[string]string{
				"id":    deploymentID,
				"error": "Deployment state unavailable",
			})
			return
		}

		writeDeploymentJSON(w, 201, item)
	}
}

func listDeploymentsHandler(
	db *pgxpool.Pool,
) http.HandlerFunc {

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
			`SELECT `+deploymentColumns+`
			 FROM deployments
			 WHERE user_id = $1
			 AND status <> 'deleted'
			 ORDER BY created_at DESC
			 LIMIT 100`,
			userID,
		)

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}
		defer rows.Close()

		items := make([]DeploymentResponse, 0)

		for rows.Next() {
			item, err := scanDeployment(rows)

			if err != nil {
				http.Error(w, "Failed to read deployments", 500)
				return
			}

			items = append(items, item)
		}

		if rows.Err() != nil {
			http.Error(w, "Failed to read deployments", 500)
			return
		}

		writeDeploymentJSON(w, 200, map[string]any{
			"deployments": items,
		})
	}
}

func getDeploymentHandler(
	db *pgxpool.Pool,
) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {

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
			r.Context(), 5*time.Second,
		)
		defer cancel()

		item, err := scanDeployment(db.QueryRow(ctx,
			`SELECT `+deploymentColumns+`
			 FROM deployments
			 WHERE id::text = $1
			 AND user_id = $2
			 AND status <> 'deleted'`,
			deploymentID, userID,
		))

		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Deployment not found", 404)
			return
		}

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}

		writeDeploymentJSON(w, 200, item)
	}
}
