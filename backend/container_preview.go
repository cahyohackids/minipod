package main

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

var previewHTTPClient = &http.Client{
	Timeout: 5 * time.Second,

	Transport: &http.Transport{
		Proxy:             nil,
		DisableKeepAlives: true,
	},

	CheckRedirect: func(
		req *http.Request,
		via []*http.Request,
	) error {
		return http.ErrUseLastResponse
	},
}

func containerPreviewHandler(
	db *pgxpool.Pool,
) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {

		w.Header().Set("Cache-Control", "no-store")

		if os.Getenv("MINIPOD_PREVIEW_ENABLED") != "1" ||
			os.Getenv("MINIPOD_CONTAINER_ENABLED") != "1" ||
			os.Getenv("MINIPOD_CONTAINER_BILLING_ENABLED") != "1" {

			http.Error(w, "Preview disabled", 503)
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
			r.Context(), 10*time.Second,
		)
		defer cancel()

		var containerID, status, templateID string
		var paid bool

		err := db.QueryRow(ctx,
			`SELECT COALESCE(container_id, ''),
			        status, template_id,
			        COALESCE(paid_until > NOW(), false)
			 FROM deployments
			 WHERE id::text = $1
			 AND user_id = $2
			 AND status <> 'deleted'`,
			deploymentID, userID,
		).Scan(
			&containerID,
			&status,
			&templateID,
			&paid,
		)

		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Deployment not found", 404)
			return
		}

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}

		if status != "running" || containerID == "" {
			http.Error(w, "Container not running", 409)
			return
		}

		if templateID != "nginx" {
			http.Error(w, "Preview unsupported", 400)
			return
		}

		if !paid {
			http.Error(w, "Paid runtime required", 402)
			return
		}

		cli, err := newDockerClient()
		if err != nil {
			http.Error(w, "Docker unavailable", 503)
			return
		}
		defer cli.Close()

		info, err := cli.ContainerInspect(
			ctx, containerID,
			client.ContainerInspectOptions{},
		)

		if err != nil ||
			info.Container.Config == nil ||
			info.Container.State == nil ||
			info.Container.NetworkSettings == nil {

			http.Error(w, "Container unavailable", 503)
			return
		}

		labels := info.Container.Config.Labels

		if labels["minipod.managed"] != "true" ||
			labels["minipod.deployment_id"] != deploymentID ||
			labels["minipod.template"] != "nginx" {

			http.Error(w, "Container ownership mismatch", 409)
			return
		}

		if !info.Container.State.Running {
			http.Error(w, "Container stopped", 409)
			return
		}

		port := network.MustParsePort("80/tcp")

		bindings := info.Container.NetworkSettings.Ports[port]

		hostPort := ""

		for _, binding := range bindings {
			if binding.HostIP.String() != "127.0.0.1" {
				continue
			}

			value, err := strconv.Atoi(binding.HostPort)

			if err == nil && value > 0 && value <= 65535 {
				hostPort = strconv.Itoa(value)
				break
			}
		}

		if hostPort == "" {
			http.Error(w, "Preview port unavailable", 409)
			return
		}

		target := "http://127.0.0.1:" + hostPort + "/"

		// Do not forward session cookies or authorization.
		req, err := http.NewRequestWithContext(
			ctx, http.MethodGet, target, nil,
		)

		if err != nil {
			http.Error(w, "Preview request failed", 500)
			return
		}

		resp, err := previewHTTPClient.Do(req)

		if err != nil {
			http.Error(w, "Application unavailable", 502)
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			http.Error(w, "Application error", 502)
			return
		}

		contentType, _, err := mime.ParseMediaType(
			resp.Header.Get("Content-Type"),
		)

		if err != nil || contentType != "text/html" {
			http.Error(w, "Unsupported preview content", 502)
			return
		}

		const maxBytes = 1024 * 1024

		body, err := io.ReadAll(
			io.LimitReader(resp.Body, maxBytes+1),
		)

		if err != nil || len(body) > maxBytes {
			http.Error(w, "Preview response too large", 502)
			return
		}

		w.Header().Set(
			"Content-Type", "text/html; charset=utf-8",
		)

		w.Header().Set(
			"Content-Security-Policy",
			"sandbox; default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'",
		)

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")

		w.WriteHeader(200)
		w.Write(body)
	}
}
