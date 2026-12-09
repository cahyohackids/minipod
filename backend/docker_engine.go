package main

import (
	"context"
	"time"

	"github.com/moby/moby/client"
)

func newDockerClient() (*client.Client, error) {
	return client.New(client.FromEnv)
}

func checkDockerConnection(
	ctx context.Context,
	cli *client.Client,
) error {

	ctx, cancel := context.WithTimeout(
		ctx, 5*time.Second,
	)
	defer cancel()

	_, err := cli.Ping(
		ctx,
		client.PingOptions{},
	)

	return err
}
