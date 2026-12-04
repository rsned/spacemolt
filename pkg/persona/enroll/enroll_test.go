package enroll

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingIsEmpty(t *testing.T) {
	e, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(e.Pilots) != 0 || e.Has("pirate-2") {
		t.Fatalf("expected empty enrollment, got %+v", e)
	}
}

func TestHasDeniesDenylist(t *testing.T) {
	p := filepath.Join(t.TempDir(), "enrolled.yaml")
	if err := os.WriteFile(p, []byte("pilots:\n  - craftsman-1\n  - pirate-2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if e.Has("craftsman-1") {
		t.Error("craftsman-1 must be denied")
	}
	if !e.Has("pirate-2") {
		t.Error("pirate-2 should be enrolled")
	}
	if e.Has("nobody") {
		t.Error("unlisted agent must not be enrolled")
	}
}

func TestLoadBadYAML(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.yaml")
	if err := os.WriteFile(p, []byte("pilots: [unclosed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatal("expected error for malformed yaml")
	}
}

func TestLoadShippedEmptyList(t *testing.T) {
	p := filepath.Join(t.TempDir(), "enrolled.yaml")
	if err := os.WriteFile(p, []byte("# comment\npilots: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(e.Pilots) != 0 || e.Has("prophet-1") {
		t.Fatalf("expected empty enrollment, got %+v", e)
	}
}

func TestShippedEnrolledFileIsEmpty(t *testing.T) {
	e, err := Load(filepath.Join("..", "..", "..", DefaultPath))
	if err != nil {
		t.Fatalf("Load shipped file: %v", err)
	}
	if len(e.Pilots) != 0 {
		t.Fatalf("shipped enrolled.yaml must list no pilots until the operator enrols them, got %v", e.Pilots)
	}
}
