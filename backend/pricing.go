package main

import (
	"errors"
	"math"
)

type ModelPricing struct {
	InputPrice  int64
	OutputPrice int64
}

func calculateAICost(
	usage AIUsage,
	pricing ModelPricing,
) (int64, error) {

	if usage.PromptTokens < 0 ||
		usage.CompletionTokens < 0 {
		return 0, errors.New("invalid token usage")
	}

	if pricing.InputPrice <= 0 ||
		pricing.OutputPrice <= 0 {
		return 0, errors.New("invalid model pricing")
	}

	if usage.PromptTokens > math.MaxInt64/pricing.InputPrice ||
		usage.CompletionTokens > math.MaxInt64/pricing.OutputPrice {
		return 0, errors.New("cost overflow")
	}

	inputCost := usage.PromptTokens * pricing.InputPrice
	outputCost := usage.CompletionTokens * pricing.OutputPrice

	if inputCost > math.MaxInt64-outputCost {
		return 0, errors.New("cost overflow")
	}

	return inputCost + outputCost, nil
}
