package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	evalTestdata = "../../pkg/persona/eval/testdata"
	shippedCfg   = "../../data/personas/config.yaml"
)

func TestEvalExitsNonZeroOnSetupError(t *testing.T) {
	dir := t.TempDir()
	body := "cases:\n  - name: ghost\n    pilot: nobody-1\n    kind: addressed\n    messages:\n      - {sender: A, sender_id: x, channel: system, content: hello}\n"
	if err := os.WriteFile(filepath.Join(dir, "c.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := run([]string{"eval", "--models", "fake", "--corpus", dir, "--personas", evalTestdata, "--config", shippedCfg}); got != 1 {
		t.Fatalf("exit = %d, want 1", got)
	}
}

func TestEvalFakeOnShippedCorpusExitsZero(t *testing.T) {
	if got := run([]string{"eval", "--models", "fake", "--corpus", evalTestdata + "/corpus", "--personas", evalTestdata, "--config", shippedCfg}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
}

func TestEvalReportsActiveGuardParts(t *testing.T) {
	var out bytes.Buffer
	code := runEvalTo(&out, []string{"--models", "fake", "--judge", "fake", "--corpus", evalTestdata + "/corpus", "--personas", evalTestdata, "--config", shippedCfg})
	if code != 0 {
		t.Fatalf("exit = %d", code)
	}
	if !strings.Contains(out.String(), "GUARD ran: reply rules, lexicon (") || !strings.Contains(out.String(), "judge fake-judge") {
		t.Fatalf("output lacks the guard parts:\n%s", out.String())
	}
}

func TestEvalRefusesPaidJudge(t *testing.T) {
	var out bytes.Buffer
	if code := runEvalTo(&out, []string{"--models", "fake", "--judge", "claude", "--corpus", evalTestdata + "/corpus", "--personas", evalTestdata, "--config", shippedCfg}); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}

func TestEvalNeedsConfig(t *testing.T) {
	var out bytes.Buffer
	if code := runEvalTo(&out, []string{"--models", "fake", "--corpus", evalTestdata + "/corpus", "--personas", evalTestdata, "--config", filepath.Join(t.TempDir(), "missing.yaml")}); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
}
