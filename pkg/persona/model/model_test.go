package model

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/render"
)

const dummyKey = "dummy-key-0123456789"

func readBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode body %q: %v", raw, err)
	}
	return m
}

func newClaude(t *testing.T, url string) *Claude {
	t.Helper()
	t.Setenv("ANTHROPIC_API_KEY", dummyKey)
	c, err := NewClaude(ClaudeConfig{Model: "claude-haiku-5-5", BaseURL: url, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newGemini(t *testing.T, url string) *Gemini {
	t.Helper()
	t.Setenv("GEMINI_API_KEY", dummyKey)
	g, err := NewGemini(GeminiConfig{Model: "gemini-test", BaseURL: url, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestClaudeRequestShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("x-api-key") != dummyKey {
			t.Error("x-api-key header missing")
		}
		if r.Header.Get("anthropic-version") != "2023-06-01" {
			t.Errorf("anthropic-version = %q", r.Header.Get("anthropic-version"))
		}
		if r.Header.Get("content-type") != "application/json" {
			t.Errorf("content-type = %q", r.Header.Get("content-type"))
		}
		b := readBody(t, r)
		if b["model"] != "claude-haiku-5-5" {
			t.Errorf("model = %v", b["model"])
		}
		if th, _ := b["thinking"].(map[string]any); th["type"] != "disabled" {
			t.Errorf("thinking = %v, want disabled", b["thinking"])
		}
		if b["max_tokens"] != float64(77) {
			t.Errorf("max_tokens = %v", b["max_tokens"])
		}
		if b["system"] != "SYS" {
			t.Errorf("system = %v", b["system"])
		}
		msgs, _ := b["messages"].([]any)
		if len(msgs) != 1 {
			t.Fatalf("messages = %v", b["messages"])
		}
		m := msgs[0].(map[string]any)
		if m["role"] != "user" || m["content"] != "USR" {
			t.Errorf("message = %v", m)
		}
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":1,"output_tokens":2}}`)
	}))
	defer srv.Close()
	c := newClaude(t, srv.URL)
	if c.Tier() != "claude" || c.Name() == "" {
		t.Errorf("tier=%q name=%q", c.Tier(), c.Name())
	}
	resp, err := c.Complete(context.Background(), Request{System: "SYS", User: "USR", MaxTokens: 77})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "hi" {
		t.Errorf("text = %q", resp.Text)
	}
}

func TestClaudeParsesUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"yo"}],"usage":{"input_tokens":123,"output_tokens":45}}`)
	}))
	defer srv.Close()
	resp, err := newClaude(t, srv.URL).Complete(context.Background(), Request{MaxTokens: 10})
	if err != nil {
		t.Fatal(err)
	}
	if resp.InputTokens != 123 || resp.OutputTokens != 45 || resp.Model != "claude-haiku-5-5" || resp.Latency <= 0 {
		t.Errorf("resp = %+v", resp)
	}
}

func TestClaudeMissingKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	if _, err := NewClaude(ClaudeConfig{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestClaudeNon200IsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":"slow down"}`+strings.Repeat("x", 2000))
	}))
	defer srv.Close()
	_, err := newClaude(t, srv.URL).Complete(context.Background(), Request{MaxTokens: 10})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "429") || !strings.Contains(msg, "slow down") {
		t.Errorf("error lacks status/body: %v", err)
	}
	if strings.Contains(msg, dummyKey) {
		t.Error("error leaks key")
	}
	if len(msg) > 800 {
		t.Errorf("error not bounded: %d bytes", len(msg))
	}
}

func TestGeminiRequestShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !strings.Contains(r.URL.Path, "gemini-test") ||
			!strings.HasSuffix(r.URL.Path, ":generateContent") || !strings.HasPrefix(r.URL.Path, "/v1beta/models/") {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("x-goog-api-key") != dummyKey {
			t.Error("x-goog-api-key header missing")
		}
		if strings.Contains(r.URL.String(), dummyKey) || r.URL.RawQuery != "" {
			t.Errorf("key or query in URL: %s", r.URL)
		}
		b := readBody(t, r)
		si := b["systemInstruction"].(map[string]any)["parts"].([]any)[0].(map[string]any)["text"]
		if si != "SYS" {
			t.Errorf("systemInstruction = %v", si)
		}
		c := b["contents"].([]any)[0].(map[string]any)
		if c["role"] != "user" || c["parts"].([]any)[0].(map[string]any)["text"] != "USR" {
			t.Errorf("contents = %v", b["contents"])
		}
		if b["generationConfig"].(map[string]any)["maxOutputTokens"] != float64(55) {
			t.Errorf("generationConfig = %v", b["generationConfig"])
		}
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]}}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1}}`)
	}))
	defer srv.Close()
	g := newGemini(t, srv.URL)
	if g.Tier() != "gemini" {
		t.Errorf("tier = %q", g.Tier())
	}
	resp, err := g.Complete(context.Background(), Request{System: "SYS", User: "USR", MaxTokens: 55})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "ok" {
		t.Errorf("text = %q", resp.Text)
	}
}

func TestGeminiParsesUsageIncludingThoughts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"ok"}]}}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"thoughtsTokenCount":300}}`)
	}))
	defer srv.Close()
	resp, err := newGemini(t, srv.URL).Complete(context.Background(), Request{MaxTokens: 10})
	if err != nil {
		t.Fatal(err)
	}
	if resp.InputTokens != 100 || resp.OutputTokens != 320 || resp.Model != "gemini-test" {
		t.Errorf("resp = %+v", resp)
	}
}

func TestGeminiMissingKey(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	if _, err := NewGemini(GeminiConfig{}); err == nil {
		t.Fatal("expected error")
	}
}

func TestGeminiEmptyCandidatesIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"candidates":[],"promptFeedback":{"blockReason":"SAFETY"}}`)
	}))
	defer srv.Close()
	if _, err := newGemini(t, srv.URL).Complete(context.Background(), Request{MaxTokens: 10}); err == nil {
		t.Fatal("expected error")
	}
}

func ollamaServer(t *testing.T, got *map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			t.Errorf("path = %s", r.URL.Path)
		}
		*got = readBody(t, r)
		_, _ = io.WriteString(w, `{"message":{"role":"assistant","content":"{\"choice\":\"a\"}"},"prompt_eval_count":7,"eval_count":3}`)
	}))
}

func TestOllamaSendsNumCtxKeepAlive(t *testing.T) {
	var got map[string]any
	srv := ollamaServer(t, &got)
	defer srv.Close()
	o := NewOllama(OllamaConfig{BaseURL: srv.URL, Model: "qwen-test", KeepAlive: "30m", NumCtx: 4096, Timeout: 5 * time.Second})
	if o.Tier() != "local" {
		t.Errorf("tier = %q", o.Tier())
	}
	resp, err := o.Complete(context.Background(), Request{System: "SYS", User: "USR", MaxTokens: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got["model"] != "qwen-test" || got["stream"] != false || got["think"] != false || got["keep_alive"] != "30m" {
		t.Errorf("body = %v", got)
	}
	if got["options"].(map[string]any)["num_ctx"] != float64(4096) {
		t.Errorf("options = %v", got["options"])
	}
	msgs := got["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || msgs[1].(map[string]any)["content"] != "USR" {
		t.Errorf("messages = %v", msgs)
	}
	if resp.InputTokens != 7 || resp.OutputTokens != 3 || resp.Text == "" {
		t.Errorf("resp = %+v", resp)
	}
}

func TestOllamaFormatOnlyWhenProfileAndChoice(t *testing.T) {
	cases := []struct {
		name     string
		useFmt   bool
		contract render.Contract
		want     bool
	}{
		{"profile+choice", true, render.ContractChoice, true},
		{"profile+reply", true, render.ContractReply, false},
		{"noprofile+choice", false, render.ContractChoice, false},
		{"noprofile+reply", false, render.ContractReply, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got map[string]any
			srv := ollamaServer(t, &got)
			defer srv.Close()
			o := NewOllama(OllamaConfig{BaseURL: srv.URL, Model: "m", Profile: Profile{UseFormat: tc.useFmt}, Timeout: 5 * time.Second})
			if _, err := o.Complete(context.Background(), Request{User: "u", Contract: tc.contract}); err != nil {
				t.Fatal(err)
			}
			f, has := got["format"]
			if has != tc.want {
				t.Fatalf("format present = %v, want %v", has, tc.want)
			}
			if has {
				if f.(map[string]any)["type"] != "object" {
					t.Errorf("format = %v", f)
				}
			}
		})
	}
}

func TestOllamaTimeoutReturnsError(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // lets the server notice a client disconnect
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release) // runs before srv.Close so it can never hang
	o := NewOllama(OllamaConfig{BaseURL: srv.URL, Model: "m", Timeout: 5 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := o.Complete(ctx, Request{User: "u"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestOllamaProbe(t *testing.T) {
	var got map[string]any
	srv := ollamaServer(t, &got)
	defer srv.Close()
	o := NewOllama(OllamaConfig{BaseURL: srv.URL, Model: "m", Timeout: 5 * time.Second})
	if err := o.Probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"message":{"content":"not json"}}`)
	}))
	defer bad.Close()
	o = NewOllama(OllamaConfig{BaseURL: bad.URL, Model: "m", Timeout: 5 * time.Second})
	if err := o.Probe(context.Background()); err == nil {
		t.Fatal("expected probe error on unparsable output")
	}
}

func TestGeminiEmptyCandidatesStillReportsUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"candidates":[],"usageMetadata":{"promptTokenCount":88}}`)
	}))
	defer srv.Close()
	resp, err := newGemini(t, srv.URL).Complete(context.Background(), Request{MaxTokens: 10})
	if err == nil {
		t.Fatal("expected error")
	}
	if resp.InputTokens != 88 || resp.Model != "gemini-test" {
		t.Errorf("resp = %+v", resp)
	}
}

func TestGeminiEmptyPartsStillReportsThoughts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[]}}],"usageMetadata":{"promptTokenCount":10,"thoughtsTokenCount":250}}`)
	}))
	defer srv.Close()
	resp, err := newGemini(t, srv.URL).Complete(context.Background(), Request{MaxTokens: 10})
	if err == nil {
		t.Fatal("expected error")
	}
	if resp.InputTokens != 10 || resp.OutputTokens != 250 {
		t.Errorf("resp = %+v", resp)
	}
}

func TestClaudeEmptyContentStillReportsUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"content":[],"usage":{"input_tokens":30,"output_tokens":4}}`)
	}))
	defer srv.Close()
	resp, err := newClaude(t, srv.URL).Complete(context.Background(), Request{MaxTokens: 10})
	if err == nil {
		t.Fatal("expected error")
	}
	if resp.InputTokens != 30 || resp.OutputTokens != 4 {
		t.Errorf("resp = %+v", resp)
	}
}

func TestOllamaDefaultsNumCtxKeepAlive(t *testing.T) {
	var got map[string]any
	srv := ollamaServer(t, &got)
	defer srv.Close()
	o := NewOllama(OllamaConfig{BaseURL: srv.URL, Model: "m"})
	if _, err := o.Complete(context.Background(), Request{User: "u"}); err != nil {
		t.Fatal(err)
	}
	if got["keep_alive"] != "30m" || got["options"].(map[string]any)["num_ctx"] != float64(4096) {
		t.Errorf("body = %v", got)
	}
}
