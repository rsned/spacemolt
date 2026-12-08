package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func memRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for id, crew := range map[string]string{"pirate-2": "blackbeard", "pirate-4": "blackbeard", "trader-1": "compact", "craftsman-1": "compact"} {
		dir := filepath.Join(root, "agents", id)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		body := "id: " + id + "\ncrew: " + crew + "\nprompt:\n  name: Name of " + id + "\n"
		if err := os.WriteFile(filepath.Join(dir, "persona.yaml"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func remember(root string, args ...string) int {
	var o, e bytes.Buffer
	return runRememberTo(&o, &e, append([]string{"--root", root}, args...))
}

func memCmd(t *testing.T, root string, args ...string) (int, string) {
	t.Helper()
	var o, e bytes.Buffer
	code := runMemoryTo(&o, &e, append([]string{"--root", root}, args...))
	return code, o.String() + e.String()
}

func TestRememberAndList(t *testing.T) {
	root := memRoot(t)
	if c := remember(root, "--kind", "toll_paid", "--actor", "pirate-2", "--target", "trader-1", "--system", "treasure_cache", "--amount", "1000"); c != 0 {
		t.Fatalf("exit %d", c)
	}
	code, out := memCmd(t, root, "--list")
	if code != 0 || !strings.Contains(out, "toll_paid pirate-2 trader-1 treasure_cache 1000") {
		t.Fatalf("code %d out %q", code, out)
	}
}

func TestRememberRejects(t *testing.T) {
	root := memRoot(t)
	base := func(extra ...string) []string {
		return extra
	}
	cases := map[string][]string{
		"unknown kind":  base("--kind", "bogus", "--actor", "pirate-2", "--target", "trader-1", "--system", "s"),
		"unknown pilot": base("--kind", "toll_paid", "--actor", "nobody-1", "--target", "trader-1", "--system", "s"),
		"denylisted":    base("--kind", "toll_paid", "--actor", "pirate-2", "--target", "craftsman-1", "--system", "s"),
		"same":          base("--kind", "toll_paid", "--actor", "pirate-2", "--target", "pirate-2", "--system", "s"),
		"no system":     base("--kind", "toll_paid", "--actor", "pirate-2", "--target", "trader-1"),
		"future":        base("--kind", "toll_paid", "--actor", "pirate-2", "--target", "trader-1", "--system", "s", "--at", time.Now().Add(24*time.Hour).Format(time.RFC3339)),
	}
	for name, args := range cases {
		if c := remember(root, args...); c != 2 {
			t.Errorf("%s: exit %d, want 2", name, c)
		}
	}
	_, out := memCmd(t, root, "--list")
	if strings.TrimSpace(out) != "" {
		t.Fatalf("list not empty: %q", out)
	}
}

func TestRememberGroup(t *testing.T) {
	root := memRoot(t)
	if c := remember(root, "--kind", "fired_on", "--actor", "pirate-2,pirate-4", "--target", "trader-1", "--system", "s"); c != 0 {
		t.Fatalf("exit %d", c)
	}
	_, out := memCmd(t, root, "--list")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 rows, got %q", out)
	}
	if c := remember(root, "--kind", "fired_on", "--actor", "pirate-2,trader-1", "--target", "trader-1", "--system", "s"); c != 2 {
		t.Fatalf("overlap exit %d, want 2", c)
	}
}

func TestRememberOutside(t *testing.T) {
	root := memRoot(t)
	if c := remember(root, "--kind", "fired_on", "--actor", "player:abc123", "--actor-name", "Vexx", "--target", "trader-1", "--system", "treasure_cache"); c != 0 {
		t.Fatalf("exit %d", c)
	}
	if _, out := memCmd(t, root, "--pilot", "trader-1"); !strings.Contains(out, "Vexx shot you up") {
		t.Fatalf("out %q", out)
	}
	bad := [][]string{
		{"--actor", "player:abc123", "--actor-name", "Vexx", "--target", "trader-1", "--staged"},
		{"--actor", "player:abc123", "--target", "trader-1"},
		{"--actor", "pirate-2", "--target", "player:zzz", "--target-name", "Zed", "--staged"},
		{"--actor", "pirate-2", "--target", "player:zzz"},
	}
	for _, b := range bad {
		if c := remember(root, append([]string{"--kind", "fired_on", "--system", "s"}, b...)...); c != 2 {
			t.Errorf("%v: exit %d, want 2", b, c)
		}
	}
}

func TestRememberThing(t *testing.T) {
	root := memRoot(t)
	if c := remember(root, "--kind", "ship_lost", "--actor", "hazard:radiation", "--actor-name", "radiation", "--target", "trader-1", "--system", "treasure_cache"); c != 0 {
		t.Fatalf("exit %d", c)
	}
	if _, out := memCmd(t, root, "--pilot", "trader-1"); !strings.Contains(out, "You lost your ship to radiation") {
		t.Fatalf("out %q", out)
	}
	if c := remember(root, "--kind", "ship_lost", "--actor", "pirate-2", "--target", "creature:molt_leviathan", "--target-name", "leviathan", "--system", "s"); c != 2 {
		t.Fatalf("exit %d, want 2", c)
	}
}

func TestMemoryShowsLinesAndStanding(t *testing.T) {
	root := memRoot(t)
	at := time.Now().Add(-30 * time.Hour).Format(time.RFC3339)
	if c := remember(root, "--kind", "toll_paid", "--actor", "pirate-2", "--target", "trader-1", "--system", "treasure_cache", "--amount", "1000", "--at", at); c != 0 {
		t.Fatalf("exit %d", c)
	}
	_, out := memCmd(t, root, "--pilot", "trader-1")
	if !strings.Contains(out, "took a toll of 1,000 cr off you yesterday") {
		t.Fatalf("no line: %q", out)
	}
	if !strings.Contains(out, "standing pirate-2") || !strings.Contains(out, "received paid=1") {
		t.Fatalf("no standing: %q", out)
	}
	if !strings.Contains(out, "standing crew blackbeard") {
		t.Fatalf("no crew row: %q", out)
	}
	if c := remember(root, "--kind", "fired_on", "--actor", "pirate-4", "--target", "trader-1", "--system", "s", "--staged"); c != 0 {
		t.Fatalf("exit %d", c)
	}
	_, shown := memCmd(t, root, "--pilot", "trader-1")
	_, hidden := memCmd(t, root, "--pilot", "trader-1", "--staged=false")
	if !strings.Contains(shown, "pirate-4") || strings.Contains(hidden, "standing pirate-4") {
		t.Fatalf("staged handling wrong:\nshown %q\nhidden %q", shown, hidden)
	}
}
