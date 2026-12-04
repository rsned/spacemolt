package model

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	claudeDefaultBase = "https://api.anthropic.com"
	claudeAPIVersion  = "2023-06-01"
)

// ClaudeConfig configures the Anthropic Messages API client.
type ClaudeConfig struct {
	Model   string
	BaseURL string
	Timeout time.Duration
}

// Claude is a Model backed by the Anthropic Messages API.
type Claude struct {
	cfg ClaudeConfig
	key string
	hc  *http.Client
}

// NewClaude builds a client; the key comes only from ANTHROPIC_API_KEY.
func NewClaude(cfg ClaudeConfig) (*Claude, error) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		return nil, errors.New("model: ANTHROPIC_API_KEY is not set")
	}
	cfg.BaseURL = strings.TrimRight(orDefault(cfg.BaseURL, claudeDefaultBase), "/")
	return &Claude{cfg: cfg, key: key, hc: newHTTPClient(cfg.Timeout)}, nil
}

// Name returns the model id.
func (c *Claude) Name() string { return c.cfg.Model }

// Tier returns "claude".
func (c *Claude) Tier() string { return TierClaude }

type claudeMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type claudeRequest struct {
	Model     string          `json:"model"`
	MaxTokens int             `json:"max_tokens"`
	System    string          `json:"system,omitempty"`
	Messages  []claudeMessage `json:"messages"`
}

type claudeResponse struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// Complete sends one user message and returns the concatenation of every
// "text" content block; other block types (thinking, redacted thinking and
// anything unknown) are ignored. An answer with no text block is an error,
// returned with the usage so the caller can settle what was billed.
func (c *Claude) Complete(ctx context.Context, r Request) (Response, error) {
	start := time.Now()
	body := claudeRequest{
		Model:     c.cfg.Model,
		MaxTokens: r.MaxTokens,
		System:    r.System,
		Messages:  []claudeMessage{{Role: "user", Content: r.User}},
	}
	var out claudeResponse
	err := postJSON(ctx, c.hc, c.cfg.BaseURL+"/v1/messages", map[string]string{
		"x-api-key":         c.key,
		"anthropic-version": claudeAPIVersion,
	}, body, &out)
	if err != nil {
		return Response{}, fmt.Errorf("claude: %w", err)
	}
	resp := Response{
		InputTokens:  out.Usage.InputTokens,
		OutputTokens: out.Usage.OutputTokens,
		Latency:      time.Since(start),
		Model:        c.cfg.Model,
	}
	var text strings.Builder
	found := false
	for _, b := range out.Content {
		if b.Type == "text" {
			found = true
			text.WriteString(b.Text)
		}
	}
	if !found {
		return resp, errors.New("claude: response has no text block")
	}
	resp.Text = text.String()
	return resp, nil
}
