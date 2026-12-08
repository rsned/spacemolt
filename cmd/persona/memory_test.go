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
	for id, crew := range map[string]string{
		"pirate-2": "blackbeard", "pirate-3": "blackbeard", "pirate-4": "blackbeard",
		"trader-1": "compact", "trader-5": "compact", "craftsman-1": "compact",
	} {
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
	if _, err := os.Stat(memoryDBPath(root)); !os.IsNotExist(err) {
		t.Fatalf("a refused remember created memory.db: %v", err)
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

func TestMemoryGroupEncounter(t *testing.T) {
	root := memRoot(t)
	at := time.Now().Add(-30 * time.Hour).Format(time.RFC3339)
	if c := remember(root, "--kind", "fired_on", "--actor", "pirate-2,pirate-3,pirate-4", "--target", "trader-1,trader-5",
		"--system", "treasure_cache", "--at", at); c != 0 {
		t.Fatalf("exit %d", c)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--pilot", "trader-1", "--present", "pirate-3,pirate-4"},
			"Name of pirate-3 and two others shot you up at treasure_cache yesterday."},
		{[]string{"--pilot", "pirate-3", "--present", "trader-5"},
			"You and two others shot up Name of trader-5 and one other at treasure_cache yesterday."},
		{[]string{"--pilot", "pirate-4"},
			"You and two others shot up Name of trader-1 and one other at treasure_cache yesterday."},
	} {
		code, out := memCmd(t, root, c.args...)
		if code != 0 || !strings.Contains(out, c.want+"\n") {
			t.Errorf("%v: exit %d, want line %q in\n%s", c.args, code, c.want, out)
		}
	}
	if _, out := memCmd(t, root, "--pilot", "trader-1", "--present", "trader-5"); strings.Contains(out, "shot") {
		t.Errorf("no pirate present, but recalled:\n%s", out)
	}
	// Standing counts the encounter once for the pilot.
	if _, out := memCmd(t, root, "--pilot", "trader-1"); !strings.Contains(out, "standing crew blackbeard: done paid=0 refused=0 core=0 | received paid=0 refused=0 core=1") {
		t.Errorf("crew standing:\n%s", out)
	}
}

func TestMemoryCrewVsCrew(t *testing.T) {
	root := memRoot(t)
	at := time.Now().Add(-30 * time.Hour).Format(time.RFC3339)
	for _, args := range [][]string{
		{"--kind", "toll_paid", "--actor", "pirate-2", "--target", "trader-1", "--amount", "1000"},
		{"--kind", "toll_refused", "--actor", "pirate-4", "--target", "trader-5"},
		{"--kind", "fired_on", "--actor", "pirate-2,pirate-3", "--target", "trader-1,trader-5"},
		{"--kind", "stood_ground", "--actor", "trader-1", "--target", "pirate-3"},
	} {
		if c := remember(root, append(args, "--system", "s", "--at", at)...); c != 0 {
			t.Fatalf("%v: exit %d", args, c)
		}
	}
	code, out := memCmd(t, root, "--crew", "compact", "--vs", "blackbeard")
	const want = "standing crew compact vs crew blackbeard: done paid=0 refused=0 core=1 | received paid=1 refused=1 core=1\n"
	if code != 0 || out != want {
		t.Fatalf("exit %d\ngot  %q\nwant %q", code, out, want)
	}
	code, out = memCmd(t, root, "--crew", "blackbeard", "--vs", "compact")
	const back = "standing crew blackbeard vs crew compact: done paid=1 refused=1 core=1 | received paid=0 refused=0 core=1\n"
	if code != 0 || out != back {
		t.Fatalf("exit %d\ngot  %q\nwant %q", code, out, back)
	}
	for _, bad := range [][]string{
		{"--crew", "compact"}, {"--vs", "compact"}, {"--crew", "compact", "--vs", "compact"}, {"--crew", "compact", "--vs", "nobody"},
	} {
		if code, _ := memCmd(t, root, bad...); code != 2 {
			t.Errorf("%v: exit %d, want 2", bad, code)
		}
	}
}

func TestMemoryReadOnly(t *testing.T) {
	root := t.TempDir()
	for _, args := range [][]string{{"--list"}, {"--pilot", "trader-1"}, {"--crew", "a", "--vs", "b"}} {
		if code, out := memCmd(t, root, args...); code != 2 || strings.Count(strings.TrimSpace(out), "\n") != 0 {
			t.Errorf("%v: exit %d out %q, want exit 2 and one line", args, code, out)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "personas")); !os.IsNotExist(err) {
		t.Fatalf("read-only command created personas/: %v", err)
	}
	root = memRoot(t)
	code, out := memCmd(t, root, "--list")
	if code != 2 || !strings.Contains(out, "memory.db") {
		t.Fatalf("missing db: exit %d %q", code, out)
	}
	if _, err := os.Stat(memoryDBPath(root)); !os.IsNotExist(err) {
		t.Fatalf("--list created memory.db: %v", err)
	}
	if c := remember(root, "--kind", "warned", "--actor", "pirate-2", "--target", "trader-1", "--system", "s"); c != 0 {
		t.Fatalf("exit %d", c)
	}
	for _, args := range [][]string{{"--pilot", "nobody-9"}, {"--list", "--pilot", "nobody-9"}} {
		if code, _ := memCmd(t, root, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
}

func TestRememberRejectsMore(t *testing.T) {
	root := memRoot(t)
	for name, args := range map[string][]string{
		"two outside actors":  {"--kind", "fired_on", "--actor", "player:a,player:b", "--actor-name", "Vexx", "--target", "trader-1"},
		"two outside targets": {"--kind", "fired_on", "--actor", "pirate-2", "--target", "player:a,player:b", "--target-name", "Zed"},
		"negative amount":     {"--kind", "toll_paid", "--actor", "pirate-2", "--target", "trader-1", "--amount", "-10"},
	} {
		if c := remember(root, append(args, "--system", "s")...); c != 2 {
			t.Errorf("%s: exit %d, want 2", name, c)
		}
	}
	if _, err := os.Stat(memoryDBPath(root)); !os.IsNotExist(err) {
		t.Fatalf("a refused remember created memory.db: %v", err)
	}
}

func TestMemoryDefaultConfig(t *testing.T) {
	root := memRoot(t)
	at := time.Now().Add(-30 * time.Hour)
	if c := remember(root, "--kind", "fired_on", "--actor", "pirate-2", "--target", "trader-1", "--system", "s",
		"--at", at.Format(time.RFC3339)); c != 0 {
		t.Fatalf("exit %d", c)
	}
	if _, out := memCmd(t, root, "--pilot", "trader-1"); !strings.Contains(out, "shot you up") {
		t.Fatalf("no config: %q", out)
	}
	cfg := "memory:\n  since: " + at.Add(time.Hour).UTC().Format(time.RFC3339) + "\n"
	if err := os.WriteFile(filepath.Join(root, "personas", "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out := memCmd(t, root, "--pilot", "trader-1")
	if code != 0 || strings.Contains(out, "shot you up") || strings.Contains(out, "standing pirate-2") {
		t.Fatalf("personas/config.yaml memory.since not honoured: exit %d\n%s", code, out)
	}
}
