package main

import (
	"os"
	"path/filepath"
	"testing"
)

const evalTestdata = "../../pkg/persona/eval/testdata"

func TestEvalExitsNonZeroOnSetupError(t *testing.T) {
	dir := t.TempDir()
	body := "cases:\n  - name: ghost\n    pilot: nobody-1\n    kind: addressed\n    messages:\n      - {sender: A, sender_id: x, channel: system, content: hello}\n"
	if err := os.WriteFile(filepath.Join(dir, "c.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := run([]string{"eval", "--models", "fake", "--corpus", dir, "--personas", evalTestdata}); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
}

func TestEvalFakeOnShippedCorpusExitsZero(t *testing.T) {
	if got := run([]string{"eval", "--models", "fake", "--corpus", evalTestdata + "/corpus", "--personas", evalTestdata}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
}
