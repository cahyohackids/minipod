package main

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
)

type AIModel struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

func getModels() []AIModel {
	modelID := strings.TrimSpace(os.Getenv("AI_MODEL_ID"))

	if modelID == "" {
		return []AIModel{}
	}

	return []AIModel{
		{
			ID:      modelID,
			Object:  "model",
			Created: 0,
			OwnedBy: "minipod",
		},
	}
}

func isModelAllowed(modelID string) bool {
	for _, model := range getModels() {
		if model.ID == modelID {
			return true
		}
	}

	return false
}

func listModelsHandler(
	w http.ResponseWriter,
	r *http.Request,
) {
	w.Header().Set("Content-Type", "application/json")

	json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   getModels(),
	})
}
