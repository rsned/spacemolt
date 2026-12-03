package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleFile = `           server_id             │         old_username     │ new_username
a50924913cef881c5e4d14257589d9ba │ Arthur 'Artificer' Artis │ Arthur Whitlock
f733ca2298b16cb2e6b25683c673d1f4 │ Bentley 'Blueprint' Burk │ Bentley Burke

40b84774923612ced73fe958f78db8e7 │ ⚔️ '                      │ Billy Blackbeard
8ea82ed211107a3bbb82a38a3b525671 │ Josephus Miller          │ Josephus Miller
9b7c3bcacbe3d162e878662e389f90e1 │ Petra Kast               │ The Dude
`

func TestParseRenameFile(t *testing.T) {
	rows, err := ParseRenameFile(strings.NewReader(sampleFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("rows = %d, want 5: %+v", len(rows), rows)
	}
	want := Row{PlayerID: "f733ca2298b16cb2e6b25683c673d1f4", OldName: "Bentley 'Blueprint' Burk", NewName: "Bentley Burke"}
	if rows[1] != want {
		t.Errorf("rows[1] = %+v, want %+v", rows[1], want)
	}
	if rows[2].OldName != "⚔️ '" || rows[2].NewName != "Billy Blackbeard" {
		t.Errorf("emoji row = %+v", rows[2])
	}
}

func TestParseRenameFileRejectsBadLine(t *testing.T) {
	_, err := ParseRenameFile(strings.NewReader("abc │ x\n"))
	if err == nil {
		t.Fatal("want an error for a line without three columns")
	}
	_, err = ParseRenameFile(strings.NewReader("nothex │ a │ b\n"))
	if err == nil {
		t.Fatal("want an error for a non-hex server id")
	}
}

func writeAgent(t *testing.T, root, dir, body string) {
	t.Helper()
	d := filepath.Join(root, dir)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "credentials.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadAgentsSkipsEmptyCredentials(t *testing.T) {
	root := t.TempDir()
	writeAgent(t, root, "craftsman-2", `{"username":"Bentley 'Blueprint' Burke","player_id":"f733"}`)
	writeAgent(t, root, "stub", ``)
	writeAgent(t, root, "nopid", `{"username":"x"}`)
	agents, err := LoadAgents(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 1 || agents["f733"].ID != "craftsman-2" {
		t.Errorf("agents = %+v", agents)
	}
}

func TestPlan(t *testing.T) {
	rows := []Row{
		{"p-own", "Arthur 'Artificer' Artis", "Arthur Whitlock"},
		{"p-burke", "Bentley 'Blueprint' Burk", "Bentley Burke"},
		{"p-done", "⚔️ '", "Billy Blackbeard"},
		{"p-same", "Josephus Miller", "Josephus Miller"},
		{"p-none", "Petra Kast", "The Dude"},
		{"p-busy", "Silas 'Strike' Stone", "Silas Stone"},
		{"p-wrong", "Oliver 'Ore' Opals", "Oliver Opals"},
		{"p-dupe", "Barrel 'Bin' Baxter", "Bentley Burke"},
		{"p-swept", "Emerson 'Erect' Edwards", "Emerson Vance"},
	}
	agents := map[string]Agent{
		"p-own":   {ID: "craftsman-1", Username: "Arthur 'Artificer' Artis"},
		"p-burke": {ID: "craftsman-4", Username: "Bentley 'Blueprint' Burke"},
		"p-done":  {ID: "pirate-1", Username: "Billy Blackbeard"},
		"p-same":  {ID: "johnny_ca", Username: "Josephus Miller"},
		"p-busy":  {ID: "miner-10", Username: "Silas 'Strike' Stone"},
		"p-wrong": {ID: "miner-9", Username: "Somebody Else"},
		"p-dupe":  {ID: "salvager-6", Username: "Barrel 'Bin' Baxter"},
		// The v0.741 name sweep replaced this pilot's name with an id.
		"p-swept": {ID: "craftsman-7", Username: "8d09df228da85904ba65e4e0"},
	}
	busy := func(id string) string {
		if id == "miner-10" {
			return "worker running"
		}
		return ""
	}
	steps := Plan(rows, agents, map[string]bool{"craftsman-1": true}, busy)
	got := map[string]Status{}
	for _, s := range steps {
		got[s.Row.PlayerID] = s.Status
	}
	want := map[string]Status{
		"p-own":   StatusExcluded,
		"p-burke": StatusRename,
		"p-done":  StatusDone,
		"p-same":  StatusDone,
		"p-none":  StatusNoAgent,
		"p-busy":  StatusBusy,
		"p-wrong": StatusOldMismatch,
		"p-dupe":  StatusDuplicate,
		"p-swept": StatusRename,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: status = %q, want %q", id, got[id], w)
		}
	}
}
