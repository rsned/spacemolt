// Package model holds the LLM clients the persona layer talks to: Claude,
// Gemini, and a local Ollama model, behind one small interface.
//
// Clients never retry and never log credentials; retry and budget decisions
// belong to the caller.
package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/render"
)

// Tier names.
const (
	TierClaude = "claude"
	TierGemini = "gemini"
	TierLocal  = "local"
)

const (
	defaultTimeout = 60 * time.Second
	errBodyCap     = 512
	respBodyCap    = 4 << 20
)

// Request is one completion call.
type Request struct {
	System, User string
	MaxTokens    int
	Contract     render.Contract
}

// Response is a completed call.
type Response struct {
	Text                      string
	InputTokens, OutputTokens int
	Latency                   time.Duration
	Model                     string
}

// Model is a text-completion backend.
type Model interface {
	Name() string
	Tier() string // "claude" | "gemini" | "local"
	// Complete runs one call. When the API billed the call but the answer
	// is unusable (blocked prompt, empty content), the returned Response
	// still carries the usage and latency alongside a non-nil error;
	// callers must settle spend from it before handling the error.
	Complete(ctx context.Context, r Request) (Response, error)
}

// postJSON POSTs body as JSON and decodes a 200 response into out. A non-200
// status becomes an error carrying the status and a bounded body snippet;
// request headers are never included.
func postJSON(ctx context.Context, hc *http.Client, url string, headers map[string]string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("send request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		snip, _ := io.ReadAll(io.LimitReader(resp.Body, errBodyCap))
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(snip)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, respBodyCap))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func timeoutOrDefault(d time.Duration) time.Duration {
	if d <= 0 {
		return defaultTimeout
	}
	return d
}

// IsTimeout reports whether err is a client-side timeout: a context deadline
// or a network timeout. The provider may still have billed such a call.
func IsTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
