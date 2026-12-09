package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ChatRequest struct {
	Model     string        `json:"model"`
	Messages  []ChatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens"`
	Stream    bool          `json:"stream"`
}

type AIUsage struct {
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	TotalTokens      int64 `json:"total_tokens"`
}

type ChatResult struct {
	Body  []byte
	Usage AIUsage
}

var upstreamClient = &http.Client{
	Timeout: 60 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func callUpstream(ctx context.Context, req ChatRequest) (ChatResult, error) {
	var result ChatResult

	baseURL := strings.TrimRight(os.Getenv("AI_UPSTREAM_BASE_URL"), "/")
	apiKey := os.Getenv("AI_UPSTREAM_API_KEY")

	if baseURL == "" || apiKey == "" {
		return result, errors.New("upstream configuration missing")
	}

	if !isModelAllowed(req.Model) {
		return result, errors.New("model not allowed")
	}

	if req.Stream {
		return result, errors.New("streaming not supported")
	}

	if len(req.Messages) == 0 || req.MaxTokens < 1 || req.MaxTokens > 1024 {
		return result, errors.New("invalid chat request")
	}

	body, err := json.Marshal(req)
	if err != nil {
		return result, err
	}

	upstreamReq, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		baseURL+"/chat/completions",
		bytes.NewReader(body),
	)

	if err != nil {
		return result, err
	}

	upstreamReq.Header.Set("Authorization", "Bearer "+apiKey)
	upstreamReq.Header.Set("Content-Type", "application/json")

	response, err := upstreamClient.Do(upstreamReq)
	if err != nil {
		return result, errors.New("upstream request failed")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return result, fmt.Errorf("upstream returned HTTP %d", response.StatusCode)
	}

	const maxResponseSize = 2 * 1024 * 1024

	responseBody, err := io.ReadAll(
		io.LimitReader(response.Body, maxResponseSize+1),
	)

	if err != nil {
		return result, err
	}

	if len(responseBody) > maxResponseSize {
		return result, errors.New("response too large")
	}

	var parsed struct {
		Usage *AIUsage `json:"usage"`
	}

	if err := json.Unmarshal(responseBody, &parsed); err != nil {
		return result, errors.New("invalid upstream response")
	}

	if parsed.Usage == nil {
		return result, errors.New("missing token usage")
	}

	usage := *parsed.Usage

	if usage.PromptTokens < 0 ||
		usage.CompletionTokens < 0 ||
		usage.TotalTokens < 0 {
		return result, errors.New("invalid token usage")
	}

	if usage.PromptTokens > usage.TotalTokens ||
		usage.CompletionTokens != usage.TotalTokens-usage.PromptTokens {
		return result, errors.New("inconsistent token usage")
	}

	return ChatResult{
		Body:  responseBody,
		Usage: usage,
	}, nil
}
