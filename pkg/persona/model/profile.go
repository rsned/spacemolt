package model

import (
	"errors"
	"net/http"
	"time"
)

// Profile captures per-model Ollama behaviour discovered by probing.
type Profile struct {
	Think     bool // send think:true
	UseFormat bool // constrain choice answers with a JSON schema
}

// errRedirect refuses every redirect: Go would replay the request, API key
// headers included, to whatever host the redirect names.
var errRedirect = errors.New("model: redirect refused")

func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeoutOrDefault(timeout),
		CheckRedirect: func(*http.Request, []*http.Request) error { return errRedirect },
	}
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
