package main

import (
	"math"
	"testing"
)

func TestAIPricing(t *testing.T) {

	pricing := ModelPricing{
		InputPrice:  5000,
		OutputPrice: 15000,
	}

	usage := AIUsage{
		PromptTokens:     1000,
		CompletionTokens: 500,
		TotalTokens:      1500,
	}

	cost, err := calculateAICost(usage, pricing)

	if err != nil || cost != 12500000 {
		t.Fatalf("Incorrect cost: %d, error: %v", cost, err)
	}

	t.Log("PASS: Token pricing calculation")

	usage.PromptTokens = -1

	_, err = calculateAICost(usage, pricing)
	if err == nil {
		t.Fatal("Negative tokens accepted")
	}

	t.Log("PASS: Negative token validation")

	usage.PromptTokens = math.MaxInt64

	_, err = calculateAICost(usage, pricing)
	if err == nil {
		t.Fatal("Integer overflow not detected")
	}

	t.Log("PASS: Integer overflow protection")

	_, err = calculateAICost(AIUsage{}, ModelPricing{})
	if err == nil {
		t.Fatal("Invalid pricing accepted")
	}

	t.Log("PASS: Pricing validation")
}
