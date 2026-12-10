package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

type ContainerCPUStats struct {
	CPUUsage struct {
		TotalUsage  uint64   `json:"total_usage"`
		PercpuUsage []uint64 `json:"percpu_usage"`
	} `json:"cpu_usage"`

	SystemUsage uint64 `json:"system_cpu_usage"`
	OnlineCPUs  uint32 `json:"online_cpus"`
}

type ContainerStatsPayload struct {
	CPUStats    ContainerCPUStats `json:"cpu_stats"`
	PreCPUStats ContainerCPUStats `json:"precpu_stats"`

	MemoryStats struct {
		Usage uint64 `json:"usage"`
		Limit uint64 `json:"limit"`
	} `json:"memory_stats"`

	PidsStats struct {
		Current uint64 `json:"current"`
	} `json:"pids_stats"`
}

func calculateCPUPercent(
	stats ContainerStatsPayload,
) float64 {

	current := stats.CPUStats
	previous := stats.PreCPUStats

	if current.CPUUsage.TotalUsage <= previous.CPUUsage.TotalUsage ||
		current.SystemUsage <= previous.SystemUsage ||
		previous.SystemUsage == 0 {
		return 0
	}

	cpuDelta := current.CPUUsage.TotalUsage -
		previous.CPUUsage.TotalUsage

	systemDelta := current.SystemUsage -
		previous.SystemUsage

	cpus := current.OnlineCPUs

	if cpus == 0 {
		cpus = uint32(len(current.CPUUsage.PercpuUsage))
	}

	if cpus == 0 {
		return 0
	}

	return float64(cpuDelta) /
		float64(systemDelta) *
		float64(cpus) * 100
}

func containerMonitoringHandler(
	db *pgxpool.Pool,
	mode string,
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
			r.Context(), 10*time.Second,
		)
		defer cancel()

		var containerID string

		err := db.QueryRow(ctx,
			`SELECT COALESCE(container_id, '')
			 FROM deployments
			 WHERE id::text = $1
			 AND user_id = $2
			 AND status <> 'deleted'`,
			deploymentID, userID,
		).Scan(&containerID)

		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Deployment not found", 404)
			return
		}

		if err != nil {
			http.Error(w, "Database unavailable", 503)
			return
		}

		if containerID == "" {
			http.Error(w, "Container unavailable", 409)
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
			info.Container.State == nil ||
			info.Container.Config == nil {
			http.Error(w, "Container unavailable", 503)
			return
		}

		labels := info.Container.Config.Labels

		if labels["minipod.managed"] != "true" ||
			labels["minipod.deployment_id"] != deploymentID {
			http.Error(w, "Container ownership mismatch", 409)
			return
		}

		switch mode {

		case "logs":

			result, err := cli.ContainerLogs(
				ctx, containerID,
				client.ContainerLogsOptions{
					ShowStdout: true,
					ShowStderr: true,
					Timestamps: true,
					Follow:     false,
					Tail:       "100",
				},
			)

			if err != nil {
				http.Error(w, "Logs unavailable", 502)
				return
			}
			defer result.Close()

			const maxLogBytes = 256 * 1024

			raw, err := io.ReadAll(
				io.LimitReader(result, maxLogBytes+1),
			)

			if err != nil {
				http.Error(w, "Failed to read logs", 502)
				return
			}

			if len(raw) > maxLogBytes {
				http.Error(w, "Log response too large", 413)
				return
			}

			var output bytes.Buffer

			if info.Container.Config.Tty {
				output.Write(raw)
			} else {
				_, err = stdcopy.StdCopy(
					&output,
					&output,
					bytes.NewReader(raw),
				)

				if err != nil {
					http.Error(w, "Failed to decode logs", 502)
					return
				}
			}

			writeDeploymentJSON(w, 200, map[string]any{
				"id":   deploymentID,
				"logs": output.String(),
				"tail": 100,
			})

		case "stats":

			if !info.Container.State.Running {
				writeDeploymentJSON(w, 200, map[string]any{
					"id":     deploymentID,
					"status": info.Container.State.Status,
					"stats":  nil,
				})
				return
			}

			result, err := cli.ContainerStats(
				ctx, containerID,
				client.ContainerStatsOptions{
					Stream:                false,
					IncludePreviousSample: true,
				},
			)

			if err != nil {
				http.Error(w, "Stats unavailable", 502)
				return
			}
			defer result.Body.Close()

			var stats ContainerStatsPayload

			err = json.NewDecoder(
				io.LimitReader(result.Body, 1024*1024),
			).Decode(&stats)

			if err != nil {
				http.Error(w, "Failed to read stats", 502)
				return
			}

			var memoryPercent float64

			if stats.MemoryStats.Limit > 0 {
				memoryPercent =
					float64(stats.MemoryStats.Usage) /
						float64(stats.MemoryStats.Limit) * 100
			}

			writeDeploymentJSON(w, 200, map[string]any{
				"id":     deploymentID,
				"status": info.Container.State.Status,
				"stats": map[string]any{
					"cpu_percent":    calculateCPUPercent(stats),
					"memory_bytes":   stats.MemoryStats.Usage,
					"memory_limit":   stats.MemoryStats.Limit,
					"memory_percent": memoryPercent,
					"pids":           stats.PidsStats.Current,
				},
				"timestamp": time.Now().UTC(),
			})

		default:
			http.Error(w, "Invalid monitoring mode", 400)
		}
	}
}
