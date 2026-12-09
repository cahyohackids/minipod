package main

import (
	"context"
	"os"
	"testing"
)

func TestDockerConnection(t *testing.T) {

	if os.Getenv("MINIPOD_DOCKER_TEST") != "1" {
		t.Skip("Docker integration test disabled")
	}

	cli, err := newDockerClient()

	if err != nil {
		t.Fatal(err)
	}

	defer cli.Close()

	err = checkDockerConnection(
		context.Background(),
		cli,
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Log("PASS: Docker SDK initialized")
	t.Log("PASS: Docker Engine reachable")
	t.Log("PASS: Docker API connection")
}
