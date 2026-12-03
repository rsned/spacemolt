package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rsned/spacemolt/pkg/game/clerk"
)

const basicCreds = `{"username":"a","password":"p","empire":"e"}`

func writeCreds(t *testing.T, root, dir, body string, mode os.FileMode) string {
	t.Helper()
	d := filepath.Join(root, dir)
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "credentials.json")
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func readMap(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSync_WritesPlayerIDForMatch(t *testing.T) {
	root := t.TempDir()
	p := writeCreds(t, root, "dir", basicCreds, 0o600)
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "a"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Written, []string{"dir"}) {
		t.Errorf("Written = %v", res.Written)
	}
	if got := readMap(t, p)["player_id"]; got != "1" {
		t.Errorf("player_id = %v", got)
	}
}

func TestSync_PreservesUnknownFieldsAndMode(t *testing.T) {
	root := t.TempDir()
	p := writeCreds(t, root, "dir", `{"username":"a","password":"p","empire":"e","note":"keep"}`, 0o600)
	if _, err := Sync(root, []clerk.Player{{ID: "1", Username: "a"}}, false); err != nil {
		t.Fatal(err)
	}
	if got := readMap(t, p)["note"]; got != "keep" {
		t.Errorf("note = %v", got)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
}

func TestSync_UnchangedWhenIDMatches(t *testing.T) {
	root := t.TempDir()
	writeCreds(t, root, "dir", `{"username":"a","password":"p","empire":"e","player_id":"1"}`, 0o600)
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "a"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Unchanged, []string{"dir"}) || len(res.Written) != 0 {
		t.Errorf("res = %+v", res)
	}
}

func TestSync_ReportsUnmatchedAndOrphans(t *testing.T) {
	root := t.TempDir()
	writeCreds(t, root, "dir", basicCreds, 0o600)
	writeCreds(t, root, "stray", `{"username":"zzz","password":"p","empire":"e"}`, 0o600)
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "a"}, {ID: "2", Username: "nodir"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Unmatched, []string{"stray"}) {
		t.Errorf("Unmatched = %v", res.Unmatched)
	}
	if !slices.Equal(res.Orphans, []string{"nodir"}) {
		t.Errorf("Orphans = %v", res.Orphans)
	}
}

func TestSync_RefusesAmbiguousMatch(t *testing.T) {
	root := t.TempDir()
	p := writeCreds(t, root, "dir", basicCreds, 0o600)
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "a"}, {ID: "2", Username: "a"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Ambiguous, []string{"dir"}) {
		t.Errorf("Ambiguous = %v", res.Ambiguous)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != basicCreds {
		t.Errorf("file modified: %s", b)
	}
}

func TestSync_DryRunWritesNothing(t *testing.T) {
	root := t.TempDir()
	p := writeCreds(t, root, "dir", basicCreds, 0o600)
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "a"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Written, []string{"dir"}) {
		t.Errorf("Written = %v", res.Written)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != basicCreds {
		t.Errorf("file modified: %s", b)
	}
}

func TestSync_SkipsEmptyAndInvalidCredentials(t *testing.T) {
	root := t.TempDir()
	writeCreds(t, root, "empty", "", 0o600)
	writeCreds(t, root, "garbled", `{"username":`, 0o600)
	writeCreds(t, root, "good", basicCreds, 0o600)
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "a"}}, true)
	if err != nil {
		t.Fatalf("Sync must not abort on a bad credentials file: %v", err)
	}
	if !slices.Equal(res.Skipped, []string{"empty", "garbled"}) {
		t.Errorf("Skipped = %v, want [empty garbled]", res.Skipped)
	}
	if !slices.Equal(res.Written, []string{"good"}) {
		t.Errorf("Written = %v, want [good]", res.Written)
	}
}

func TestSync_ReportsNotOwnedPlayerID(t *testing.T) {
	// An agent carrying a player_id the account does not own tries Clerk, gets
	// a 403 and falls back to its password (random-8, 12-03).
	root := t.TempDir()
	writeCreds(t, root, "stray", `{"username":"zz","password":"p","player_id":"99"}`, 0o600)
	writeCreds(t, root, "plain", `{"username":"yy","password":"p"}`, 0o600)
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "a"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.NotOwned, []string{"stray"}) {
		t.Errorf("NotOwned = %v, want [stray]", res.NotOwned)
	}
	if !slices.Equal(res.Unmatched, []string{"plain"}) {
		t.Errorf("Unmatched = %v, want [plain]", res.Unmatched)
	}
}

func TestSync_OwnedPlayerIDSurvivesServerRename(t *testing.T) {
	// The server renamed the player (v0.741 name sweep); the stored player_id
	// is still owned, so the agent is fine and the rename is reported.
	root := t.TempDir()
	writeCreds(t, root, "dir", `{"username":"old name","password":"p","player_id":"1"}`, 0o600)
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "8d09df"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Unchanged, []string{"dir"}) {
		t.Errorf("Unchanged = %v, want [dir]", res.Unchanged)
	}
	if !slices.Equal(res.Renamed, []string{`dir: "old name" -> "8d09df"`}) {
		t.Errorf("Renamed = %v", res.Renamed)
	}
	if len(res.Orphans) != 0 || len(res.Unmatched) != 0 {
		t.Errorf("Orphans = %v, Unmatched = %v; want none", res.Orphans, res.Unmatched)
	}
}

func TestSync_OrphansMarkHidden(t *testing.T) {
	root := t.TempDir()
	res, err := Sync(root, []clerk.Player{{ID: "1", Username: "shown"}, {ID: "2", Username: "gone", Hidden: true}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Orphans, []string{"gone (hidden)", "shown"}) {
		t.Errorf("Orphans = %v", res.Orphans)
	}
}
