package main

import "testing"

func TestCPUPercent(t *testing.T) {
	var stats ContainerStatsPayload

	stats.CPUStats.CPUUsage.TotalUsage = 200
	stats.PreCPUStats.CPUUsage.TotalUsage = 100

	stats.CPUStats.SystemUsage = 1400
	stats.PreCPUStats.SystemUsage = 1000

	stats.CPUStats.OnlineCPUs = 2

	result := calculateCPUPercent(stats)

	if result != 50 {
		t.Fatalf("Expected 50, got %f", result)
	}

	t.Log("PASS: CPU percentage calculation")

	stats.CPUStats.SystemUsage = 1000

	if calculateCPUPercent(stats) != 0 {
		t.Fatal("Invalid system delta accepted")
	}

	t.Log("PASS: Division by zero protection")

	stats.CPUStats.SystemUsage = 900

	if calculateCPUPercent(stats) != 0 {
		t.Fatal("Negative delta accepted")
	}

	t.Log("PASS: Counter reset protection")
}
