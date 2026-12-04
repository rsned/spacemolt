package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/render"
)

const (
	ollamaDefaultBase      = "http://localhost:11434"
	ollamaDefaultNumCtx    = 4096
	ollamaDefaultKeepAlive = "30m"
)

// OllamaConfig configures the local Ollama client.
type OllamaConfig struct {
	BaseURL, Model, KeepAlive string
	NumCtx                    int
	Timeout                   time.Duration
	Profile                   Profile
}

// Ollama is a Model backed by a local Ollama server.
type Ollama struct {
	cfg OllamaConfig
	hc  *http.Client
}

// NewOllama builds a client. No key is involved.
func NewOllama(cfg OllamaConfig) *Ollama {
	cfg.BaseURL = strings.TrimRight(orDefault(cfg.BaseURL, ollamaDefaultBase), "/")
	if cfg.NumCtx <= 0 {
		cfg.NumCtx = ollamaDefaultNumCtx
	}
	cfg.KeepAlive = orDefault(cfg.KeepAlive, ollamaDefaultKeepAlive)
	return &Ollama{cfg: cfg, hc: newHTTPClient(cfg.Timeout)}
}

// Name returns the model id.
func (o *Ollama) Name() string { return o.cfg.Model }

// Tier returns "local".
func (o *Ollama) Tier() string { return TierLocal }

type ollamaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ollamaRequest struct {
	Model     string          `json:"model"`
	Messages  []ollamaMessage `json:"messages"`
	Stream    bool            `json:"stream"`
	Think     bool            `json:"think"`
	KeepAlive string          `json:"keep_alive,omitempty"`
	Format    any             `json:"format,omitempty"`
	Options   map[string]any  `json:"options,omitempty"`
}

type ollamaResponse struct {
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	PromptEvalCount int `json:"prompt_eval_count"`
	EvalCount       int `json:"eval_count"`
}

// Complete runs one non-streaming chat call.
func (o *Ollama) Complete(ctx context.Context, r Request) (Response, error) {
	start := time.Now()
	body := ollamaRequest{
		Model:     o.cfg.Model,
		Stream:    false,
		Think:     o.cfg.Profile.Think,
		KeepAlive: o.cfg.KeepAlive,
		Options:   map[string]any{},
	}
	if r.System != "" {
		body.Messages = append(body.Messages, ollamaMessage{Role: "system", Content: r.System})
	}
	body.Messages = append(body.Messages, ollamaMessage{Role: "user", Content: r.User})
	body.Options["num_ctx"] = o.cfg.NumCtx
	if r.MaxTokens > 0 {
		body.Options["num_predict"] = r.MaxTokens
	}
	if o.cfg.Profile.UseFormat && r.Contract == render.ContractChoice {
		body.Format = choiceSchema()
	}
	var out ollamaResponse
	if err := postJSON(ctx, o.hc, o.cfg.BaseURL+"/api/chat", nil, body, &out); err != nil {
		return Response{}, errors.New("ollama: " + err.Error())
	}
	return Response{
		Text:         out.Message.Content,
		InputTokens:  out.PromptEvalCount,
		OutputTokens: out.EvalCount,
		Latency:      time.Since(start),
		Model:        o.cfg.Model,
	}, nil
}

// Probe runs one choice-contract call and verifies the output parses as a
// {"choice": "..."} object, so a misconfigured model is caught at startup.
func (o *Ollama) Probe(ctx context.Context) error {
	resp, err := o.Complete(ctx, Request{
		System:    "You pick one option and answer with JSON only.",
		User:      "Pick exactly one option, copied verbatim:\nalpha\nbeta\nAnswer with JSON only: {\"choice\": \"<one option exactly as listed>\"}",
		MaxTokens: 64,
		Contract:  render.ContractChoice,
	})
	if err != nil {
		return err
	}
	var got struct {
		Choice string `json:"choice"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(resp.Text)), &got); err != nil || got.Choice == "" {
		return fmt.Errorf("ollama: probe output is not a choice object: %q", resp.Text)
	}
	return nil
}
