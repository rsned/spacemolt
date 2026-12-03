package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRenamePayload(t *testing.T) {
	cases := []struct {
		parts   []string
		want    map[string]any
		wantErr bool
	}{
		{[]string{"rename", "player", "Billy", "Blackbeard"}, map[string]any{"target": "player", "name": "Billy Blackbeard"}, false},
		{[]string{"rename", "station", "Conjunction", "Junction"}, map[string]any{"target": "station", "name": "Conjunction Junction"}, false},
		{[]string{"rename", "ship"}, map[string]any{"target": "ship", "name": ""}, false}, // clears the ship name
		{[]string{"rename", "player"}, nil, true}, // a player needs a name
		{[]string{"rename", "station"}, nil, true},
		{[]string{"rename", "drone", "x"}, nil, true},
		{[]string{"rename"}, nil, true},
	}
	for _, c := range cases {
		got, err := renamePayload(c.parts)
		if (err != nil) != c.wantErr {
			t.Errorf("%v: err = %v, wantErr %v", c.parts, err, c.wantErr)
			continue
		}
		if c.wantErr {
			continue
		}
		if got["target"] != c.want["target"] || got["name"] != c.want["name"] {
			t.Errorf("%v: payload = %v, want %v", c.parts, got, c.want)
		}
	}
}

func TestUpdateCredentialsUsername(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(p, []byte(`{"username":"⚔️ '","password":"pw","empire":"outerrim","player_id":"40b8"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := updateCredentialsUsername(dir, "Billy Blackbeard")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v, want true, nil", changed, err)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err = json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["username"] != "Billy Blackbeard" || m["password"] != "pw" || m["player_id"] != "40b8" || m["empire"] != "outerrim" {
		t.Errorf("credentials = %v", m)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	if changed, err := updateCredentialsUsername(dir, "Billy Blackbeard"); err != nil || changed {
		t.Errorf("second update: changed=%v err=%v, want false, nil", changed, err)
	}
}
