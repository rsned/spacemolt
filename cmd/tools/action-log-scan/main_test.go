package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeStore(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "action_log.jsonl")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func readStore(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const (
	line1 = `{"id":1,"event_type":"a","created_at":"2026-12-01T00:00:00Z"}`
	line2 = `{"id":2,"event_type":"b","created_at":"2026-12-01T00:00:01Z"}`
)

func TestRepairStoreTailDropsTornLine(t *testing.T) {
	p := writeStore(t, line1+"\n"+line2+"\n"+`{"id":3,"event_ty`)
	dropped, err := repairStoreTail(p)
	if err != nil {
		t.Fatal(err)
	}
	if dropped != len(`{"id":3,"event_ty`) {
		t.Errorf("dropped = %d, want %d", dropped, len(`{"id":3,"event_ty`))
	}
	if got, want := readStore(t, p), line1+"\n"+line2+"\n"; got != want {
		t.Errorf("store = %q, want %q", got, want)
	}
	byID, maxID, err := loadStore(p)
	if err != nil {
		t.Fatalf("loadStore after repair: %v", err)
	}
	if len(byID) != 2 || maxID != 2 {
		t.Errorf("loaded %d entries, max id %d; want 2, 2", len(byID), maxID)
	}
}

func TestRepairStoreTailKeepsCompleteLineMissingNewline(t *testing.T) {
	p := writeStore(t, line1+"\n"+line2)
	dropped, err := repairStoreTail(p)
	if err != nil {
		t.Fatal(err)
	}
	if dropped != 0 {
		t.Errorf("dropped = %d, want 0", dropped)
	}
	if got, want := readStore(t, p), line1+"\n"+line2+"\n"; got != want {
		t.Errorf("store = %q, want %q", got, want)
	}
}

func TestRepairStoreTailTornOnlyLine(t *testing.T) {
	p := writeStore(t, `{"id":1,"ev`)
	if _, err := repairStoreTail(p); err != nil {
		t.Fatal(err)
	}
	if got := readStore(t, p); got != "" {
		t.Errorf("store = %q, want empty", got)
	}
}

func TestRepairStoreTailNoOp(t *testing.T) {
	for name, content := range map[string]string{
		"clean": line1 + "\n" + line2 + "\n",
		"empty": "",
	} {
		t.Run(name, func(t *testing.T) {
			p := writeStore(t, content)
			dropped, err := repairStoreTail(p)
			if err != nil || dropped != 0 {
				t.Fatalf("dropped=%d err=%v, want 0, nil", dropped, err)
			}
			if got := readStore(t, p); got != content {
				t.Errorf("store changed: %q", got)
			}
		})
	}
	dropped, err := repairStoreTail(filepath.Join(t.TempDir(), "missing.jsonl"))
	if err != nil || dropped != 0 {
		t.Fatalf("missing file: dropped=%d err=%v, want 0, nil", dropped, err)
	}
}
