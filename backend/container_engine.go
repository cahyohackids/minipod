package main

import (
	"context"
	"net/netip"
	"os"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

func provisionContainer(
	ctx context.Context,
	cli *client.Client,
	deploymentID string,
	templateID string,
) (string, error) {

	template, err := getTemplate(templateID)
	if err != nil {
		return "", err
	}

	pidsLimit := int64(64)
	memory := template.MemoryMB * 1024 * 1024

	networkMode := container.NetworkMode("none")
	var portBindings network.PortMap
	var exposedPorts network.PortSet

	if os.Getenv("MINIPOD_PREVIEW_ENABLED") == "1" {
		networkMode = "bridge"

		port := network.MustParsePort("80/tcp")

		exposedPorts = network.PortSet{
			port: {},
		}

		portBindings = network.PortMap{
			port: {
				{
					HostIP:   netip.MustParseAddr("127.0.0.1"),
					HostPort: "",
				},
			},
		}
	}

	created, err := cli.ContainerCreate(
		ctx,
		client.ContainerCreateOptions{
			Name: "minipod-" + deploymentID,

			Config: &container.Config{
				Image:        template.Image,
				ExposedPorts: exposedPorts,

				Labels: map[string]string{
					"minipod.managed":       "true",
					"minipod.deployment_id": deploymentID,
					"minipod.template":      template.ID,
				},
			},

			HostConfig: &container.HostConfig{
				Privileged: false,

				NetworkMode:  networkMode,
				PortBindings: portBindings,

				SecurityOpt: []string{
					"no-new-privileges:true",
				},

				Resources: container.Resources{
					NanoCPUs:   template.CPUMillicores * 1000000,
					Memory:     memory,
					MemorySwap: memory,
					PidsLimit:  &pidsLimit,
				},

				LogConfig: container.LogConfig{
					Type: "json-file",
					Config: map[string]string{
						"max-size": "5m",
						"max-file": "2",
					},
				},
			},
		},
	)

	if err != nil {
		return "", err
	}

	_, err = cli.ContainerStart(
		ctx,
		created.ID,
		client.ContainerStartOptions{},
	)

	if err != nil {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(), 10*time.Second,
		)
		defer cancel()

		_, _ = cli.ContainerRemove(
			cleanupCtx,
			created.ID,
			client.ContainerRemoveOptions{
				Force: true,
			},
		)

		return "", err
	}

	return created.ID, nil
}
