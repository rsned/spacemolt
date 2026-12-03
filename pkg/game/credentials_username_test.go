package game

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateCredentialsUsername(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(p, []byte(`{"username":"⚔️ '","password":"pw","empire":"outerrim","player_id":"40b8"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	changed, err := UpdateCredentialsUsername(dir, "Billy Blackbeard")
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
	if changed, err := UpdateCredentialsUsername(dir, "Billy Blackbeard"); err != nil || changed {
		t.Errorf("second update: changed=%v err=%v, want false, nil", changed, err)
	}
}
