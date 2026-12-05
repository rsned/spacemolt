package model

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func claudeStub(t *testing.T, body string) *Claude {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return newClaude(t, srv.URL)
}

func TestClaudeSkipsThinkingBlock(t *testing.T) {
	c := claudeStub(t, `{"content":[{"type":"thinking","thinking":"hmm","signature":"x"},{"type":"text","text":"Arr."}],"usage":{"input_tokens":9,"output_tokens":20}}`)
	resp, err := c.Complete(context.Background(), Request{MaxTokens: 10})
	if err != nil || resp.Text != "Arr." {
		t.Fatalf("text %q err %v", resp.Text, err)
	}
}

func TestClaudeJoinsTextBlocks(t *testing.T) {
	c := claudeStub(t, `{"content":[{"type":"text","text":"Curtain "},{"type":"redacted_thinking","data":"zz"},{"type":"text","text":"up."},{"type":"future_kind","text":"NOT ME"}],"usage":{"input_tokens":9,"output_tokens":5}}`)
	resp, err := c.Complete(context.Background(), Request{MaxTokens: 10})
	if err != nil || resp.Text != "Curtain up." {
		t.Fatalf("text %q err %v", resp.Text, err)
	}
}

func TestClaudeNoTextBlockIsErrorWithUsage(t *testing.T) {
	c := claudeStub(t, `{"content":[{"type":"thinking","thinking":"long thought","signature":"x"}],"stop_reason":"max_tokens","usage":{"input_tokens":40,"output_tokens":150}}`)
	resp, err := c.Complete(context.Background(), Request{MaxTokens: 150})
	if err == nil {
		t.Fatalf("no text block accepted: %+v", resp)
	}
	if resp.InputTokens != 40 || resp.OutputTokens != 150 {
		t.Fatalf("usage lost: %+v", resp)
	}
}

func TestModelClientsRefuseRedirects(t *testing.T) {
	leaked := make(chan string, 1)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked <- r.Header.Get("x-api-key")
		_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"hi"}],"usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer other.Close()
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/messages", http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	if _, err := newClaude(t, redir.URL).Complete(context.Background(), Request{MaxTokens: 5}); err == nil {
		t.Fatal("redirect followed")
	}
	select {
	case k := <-leaked:
		t.Fatalf("request reached the redirect target (key %q)", k)
	default:
	}
}

// A client-side timeout must stay recognisable through the error chain, so
// the budget can settle it at the estimate.
func TestClaudeTimeoutIsDetectable(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	t.Setenv("ANTHROPIC_API_KEY", dummyKey)
	c, err := NewClaude(ClaudeConfig{Model: "m", BaseURL: srv.URL, Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Complete(context.Background(), Request{MaxTokens: 5})
	if err == nil {
		t.Fatal("expected a timeout")
	}
	if !IsTimeout(err) {
		t.Fatalf("timeout not detectable: %v", err)
	}
	if IsTimeout(errors.New("http 500: boom")) {
		t.Fatal("a server error is not a timeout")
	}
	var ne net.Error
	if !errors.As(err, &ne) && !strings.Contains(err.Error(), "deadline") {
		t.Fatalf("error chain lost: %v", err)
	}
}
