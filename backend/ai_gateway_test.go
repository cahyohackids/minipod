package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAIUpstream(t *testing.T) {
	server := httptest.NewServer(
		http.HandlerFunc(func(
			w http.ResponseWriter,
			r *http.Request,
		) {
			if r.Method != http.MethodPost ||
				r.URL.Path != "/chat/completions" {
				w.WriteHeader(400)
				return
			}

			if r.Header.Get("Authorization") !=
				"Bearer test-secret" {
				w.WriteHeader(401)
				return
			}

			var req ChatRequest

			if err := json.NewDecoder(r.Body).
				Decode(&req); err != nil {
				w.WriteHeader(400)
				return
			}

			if req.Model != "test-model" {
				w.WriteHeader(400)
				return
			}

			w.Header().Set(
				"Content-Type", "application/json",
			)

			w.Write([]byte(`{
				"id": "chat-test",
				"object": "chat.completion",
				"choices": [{
					"index": 0,
					"message": {
						"role": "assistant",
						"content": "Hello MiniPod!"
					},
					"finish_reason": "stop"
				}],
				"usage": {
					"prompt_tokens": 10,
					"completion_tokens": 5,
					"total_tokens": 15
				}
			}`))
		}),
	)

	defer server.Close()

	t.Setenv("AI_UPSTREAM_BASE_URL", server.URL)
	t.Setenv("AI_UPSTREAM_API_KEY", "test-secret")
	t.Setenv("AI_MODEL_ID", "test-model")

	result, err := callUpstream(
		context.Background(),
		ChatRequest{
			Model: "test-model",
			Messages: []ChatMessage{
				{
					Role:    "user",
					Content: "Hello!",
				},
			},
			MaxTokens: 100,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Usage.PromptTokens != 10 ||
		result.Usage.CompletionTokens != 5 ||
		result.Usage.TotalTokens != 15 {
		t.Fatal("Invalid token usage")
	}

	t.Log("PASS: Upstream request")
	t.Log("PASS: API key forwarding")
	t.Log("PASS: Token usage extraction")
}
