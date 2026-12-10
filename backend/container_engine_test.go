package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/client"
)

func TestContainerProvision(t *testing.T) {

	if os.Getenv("MINIPOD_DOCKER_TEST") != "1" {
		t.Skip("Docker integration test disabled")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	cli, err := newDockerClient()
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()

	deploymentID := fmt.Sprintf(
		"test-%d", time.Now().UnixNano(),
	)

	id, err := provisionContainer(
		ctx, cli, deploymentID, "nginx",
	)

	if err != nil {
		t.Fatal(err)
	}

	t.Log("PASS: Container created and started")
	t.Logf("Container ID: %s", id)

	defer func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(), 10*time.Second,
		)
		defer cancel()

		_, err := cli.ContainerRemove(
			cleanupCtx, id,
			client.ContainerRemoveOptions{
				Force: true,
			},
		)

		if err != nil {
			t.Errorf("Cleanup failed: %v", err)
			return
		}

		t.Log("PASS: Test container removed")
	}()

	time.Sleep(2 * time.Second)

	result, err := cli.ContainerInspect(
		ctx, id,
		client.ContainerInspectOptions{},
	)

	if err != nil {
		t.Fatal(err)
	}

	info := result.Container

	if info.State == nil || !info.State.Running {
		t.Fatal("Container is not running")
	}

	t.Log("PASS: Container is running")

	if info.HostConfig == nil {
		t.Fatal("Missing host configuration")
	}

	if info.HostConfig.Memory != 128*1024*1024 {
		t.Fatal("Invalid memory limit")
	}

	t.Log("PASS: Memory limit")

	if info.HostConfig.NanoCPUs != 250000000 {
		t.Fatal("Invalid CPU limit")
	}

	t.Log("PASS: CPU limit")

	if info.HostConfig.PidsLimit == nil ||
		*info.HostConfig.PidsLimit != 64 {
		t.Fatal("Invalid process limit")
	}

	t.Log("PASS: Process limit")

	if info.HostConfig.Privileged {
		t.Fatal("Privileged container detected")
	}

	t.Log("PASS: Privileged mode disabled")

	if string(info.HostConfig.NetworkMode) != "none" {
		t.Fatal("Unexpected network mode")
	}

	t.Log("PASS: Network disabled")
}
