package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeAliases(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "aliases.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadAliases(t *testing.T) {
	t.Run("missing file is no aliases", func(t *testing.T) {
		got, err := loadAliases(filepath.Join(t.TempDir(), "none.yaml"))
		if err != nil || len(got) != 0 {
			t.Fatalf("got %v, %v; want empty, nil", got, err)
		}
	})
	t.Run("handles are lower-cased", func(t *testing.T) {
		got, err := loadAliases(writeAliases(t, "Runner-4: engineer-4\n"))
		if err != nil || got["runner-4"] != "engineer-4" {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	for name, body := range map[string]string{
		"duplicate handle":       "a: x-1\na: x-2\n",
		"handles differ by case": "a: x-1\nA: x-2\n",
		"empty target":           "a: \"\"\n",
		"not a flat string map":  "a: [x-1]\n",
	} {
		t.Run(name+" is refused", func(t *testing.T) {
			if _, err := loadAliases(writeAliases(t, body)); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestResolveAgentArg(t *testing.T) {
	agents := map[string]bool{"engineer-4": true, "random-3": true, "miner-1": true}
	isAgent := func(id string) bool { return agents[id] }
	aliases := map[string]string{"runner-4": "engineer-4", "digger-3": "random-3"}

	tests := []struct {
		name, arg, wantID, wantAlias string
	}{
		{"a real agent id passes through", "random-3", "random-3", ""},
		{"a handle resolves to its agent", "runner-4", "engineer-4", "runner-4"},
		{"handles match case-insensitively", "Digger-3", "random-3", "digger-3"},
		{"an unknown name is handed on untouched", "nobody-9", "nobody-9", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id, alias, err := resolveAgentArg(tc.arg, aliases, isAgent)
			if err != nil || id != tc.wantID || alias != tc.wantAlias {
				t.Fatalf("got (%q, %q, %v), want (%q, %q)", id, alias, err, tc.wantID, tc.wantAlias)
			}
		})
	}

	t.Run("a handle that is also an agent id is refused, whatever was typed", func(t *testing.T) {
		bad := map[string]string{"miner-1": "random-3"}
		for _, arg := range []string{"miner-1", "engineer-4"} {
			if _, _, err := resolveAgentArg(arg, bad, isAgent); err == nil || !strings.Contains(err.Error(), "miner-1") {
				t.Fatalf("arg %q: err %v, want the shadowing handle named", arg, err)
			}
		}
	})
	t.Run("a handle pointing at no agent is refused", func(t *testing.T) {
		if _, _, err := resolveAgentArg("ghost", map[string]string{"ghost": "gone-1"}, isAgent); err == nil {
			t.Fatal("want an error")
		}
	})
}
