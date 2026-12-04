package model

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const geminiDefaultBase = "https://generativelanguage.googleapis.com"

// GeminiConfig configures the Gemini generateContent client.
type GeminiConfig struct {
	Model   string
	BaseURL string
	Timeout time.Duration
}

// Gemini is a Model backed by the Gemini API.
type Gemini struct {
	cfg GeminiConfig
	key string
	hc  *http.Client
}

// NewGemini builds a client; the key comes only from GEMINI_API_KEY.
func NewGemini(cfg GeminiConfig) (*Gemini, error) {
	key := os.Getenv("GEMINI_API_KEY")
	if key == "" {
		return nil, errors.New("model: GEMINI_API_KEY is not set")
	}
	cfg.BaseURL = strings.TrimRight(orDefault(cfg.BaseURL, geminiDefaultBase), "/")
	return &Gemini{cfg: cfg, key: key, hc: newHTTPClient(cfg.Timeout)}, nil
}

// Name returns the model id.
func (g *Gemini) Name() string { return g.cfg.Model }

// Tier returns "gemini".
func (g *Gemini) Tier() string { return TierGemini }

type geminiPart struct {
	Text string `json:"text"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiRequest struct {
	SystemInstruction *geminiContent  `json:"systemInstruction,omitempty"`
	Contents          []geminiContent `json:"contents"`
	GenerationConfig  struct {
		MaxOutputTokens int `json:"maxOutputTokens"`
	} `json:"generationConfig"`
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		ThoughtsTokenCount   int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

// Complete sends one user turn and returns the first text part. Thinking
// tokens are billed, so they count toward OutputTokens.
func (g *Gemini) Complete(ctx context.Context, r Request) (Response, error) {
	start := time.Now()
	body := geminiRequest{Contents: []geminiContent{{Role: "user", Parts: []geminiPart{{Text: r.User}}}}}
	if r.System != "" {
		body.SystemInstruction = &geminiContent{Parts: []geminiPart{{Text: r.System}}}
	}
	body.GenerationConfig.MaxOutputTokens = r.MaxTokens
	endpoint := g.cfg.BaseURL + "/v1beta/models/" + url.PathEscape(g.cfg.Model) + ":generateContent"
	var out geminiResponse
	if err := postJSON(ctx, g.hc, endpoint, map[string]string{"x-goog-api-key": g.key}, body, &out); err != nil {
		return Response{}, errors.New("gemini: " + err.Error())
	}
	if len(out.Candidates) == 0 {
		return Response{}, errors.New("gemini: no candidates (blocked or empty)")
	}
	parts := out.Candidates[0].Content.Parts
	if len(parts) == 0 {
		return Response{}, errors.New("gemini: candidate has no parts")
	}
	u := out.UsageMetadata
	return Response{
		Text:         parts[0].Text,
		InputTokens:  u.PromptTokenCount,
		OutputTokens: u.CandidatesTokenCount + u.ThoughtsTokenCount,
		Latency:      time.Since(start),
		Model:        g.cfg.Model,
	}, nil
}
