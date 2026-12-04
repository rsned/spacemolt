package guard

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/model"
)

// The judge through the real Claude client against a stub Messages API.
func TestJudgeVerdictsThroughClaudeStub(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		want          Verdict
	}{
		{"No.", `[{"type":"text","text":"No."}]`, VerdictClean},
		{"no", `[{"type":"text","text":"no"}]`, VerdictClean},
		{"Yes — insulting", `[{"type":"text","text":"Yes — insulting"}]`, VerdictInsult},
		{"empty text", `[{"type":"text","text":""}]`, VerdictJudgeError},
		{"garbage", `[{"type":"text","text":"%%% ### lorem"}]`, VerdictJudgeError},
		{"thinking then no", `[{"type":"thinking","thinking":"it is a greeting","signature":"s"},{"type":"text","text":"NO"}]`, VerdictClean},
		{"thinking only", `[{"type":"thinking","thinking":"it is","signature":"s"}]`, VerdictJudgeError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var maxTok float64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				b, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(b, &body)
				maxTok, _ = body["max_tokens"].(float64)
				_, _ = io.WriteString(w, `{"content":`+tc.content+`,"usage":{"input_tokens":120,"output_tokens":3}}`)
			}))
			defer srv.Close()
			t.Setenv("ANTHROPIC_API_KEY", "dummy-key-0123456789")
			c, err := model.NewClaude(model.ClaudeConfig{Model: "claude-haiku-5-5", BaseURL: srv.URL, Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			got, err := NewClaudeJudge(c).Verdict(context.Background(), "Merchant, a wave from the Corsairs' finest scout.")
			if got != tc.want {
				t.Fatalf("verdict %q (err %v), want %q", got, err, tc.want)
			}
			if int(maxTok) != JudgeMaxTokens {
				t.Fatalf("max_tokens sent %v, want %d", maxTok, JudgeMaxTokens)
			}
		})
	}
}
