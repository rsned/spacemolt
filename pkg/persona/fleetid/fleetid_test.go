package fleetid

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

func TestLoadSkipsEmptyAndNoPlayerID(t *testing.T) {
	root := t.TempDir()
	writeAgent(t, root, "craftsman-2", `{"username":"Bentley Burke","player_id":"f733"}`)
	writeAgent(t, root, "stub", ``)
	writeAgent(t, root, "nopid", `{"username":"x"}`)
	writeAgent(t, root, "garbage", `{not json`)
	if err := os.MkdirAll(filepath.Join(root, "nocreds"), 0o755); err != nil {
		t.Fatal(err)
	}
	id, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !id.IsOwn("f733") {
		t.Error("f733 should be own")
	}
	if a, ok := id.AgentFor("f733"); !ok || a != "craftsman-2" {
		t.Errorf("AgentFor = %q, %v", a, ok)
	}
	if p, ok := id.PlayerFor("craftsman-2"); !ok || p != "f733" {
		t.Errorf("PlayerFor = %q, %v", p, ok)
	}
	if id.NameFor("craftsman-2") != "Bentley Burke" {
		t.Errorf("NameFor = %q", id.NameFor("craftsman-2"))
	}
	for _, a := range []string{"stub", "nopid", "garbage", "nocreds"} {
		if _, ok := id.PlayerFor(a); ok {
			t.Errorf("%s should be skipped", a)
		}
	}
}

func TestIsOwnByPlayerIDNotUsername(t *testing.T) {
	root := t.TempDir()
	writeAgent(t, root, "craftsman-4", `{"username":"Bentley Burke","player_id":"p-burke"}`)
	id, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	// A foreign sender using the pilot's old username has an unknown player_id.
	if id.IsOwn("p-impostor") {
		t.Error("unknown player_id must not be own")
	}
	if id.IsOwn("Bentley Burke") {
		t.Error("username must not match as a player_id")
	}
	if id.IsOwn("") {
		t.Error("empty id must not be own")
	}
	if !id.IsOwn("p-burke") {
		t.Error("p-burke should be own")
	}
}

func TestLoadNeverRetainsPassword(t *testing.T) {
	root := t.TempDir()
	writeAgent(t, root, "a-1", `{"username":"U","player_id":"p1","password":"hunter2-secret"}`)
	id, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if !id.IsOwn("p1") {
		t.Fatal("agent with password should load")
	}
	if s := fmt.Sprintf("%+v %#v", id, id); strings.Contains(s, "hunter2-secret") {
		t.Errorf("identity leaks password: %s", s)
	}
}

func TestLoadMissingDir(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("want error for missing dir")
	}
}
