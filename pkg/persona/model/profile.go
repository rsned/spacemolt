package model

import (
	"net/http"
	"time"
)

// Profile captures per-model Ollama behaviour discovered by probing.
type Profile struct {
	Think     bool // send think:true
	UseFormat bool // constrain choice answers with a JSON schema
}

func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeoutOrDefault(timeout)}
}

// choiceSchema is the JSON schema for a choice-contract answer.
func choiceSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"choice": map[string]any{"type": "string"}},
		"required":             []string{"choice"},
		"additionalProperties": false,
	}
}
