package declog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func readLines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func sampleDecision(now time.Time) Decision {
	return Decision{
		Type: "decision", ID: NewID(now), At: now, Pilot: "miner-1",
		Trigger: TriggerRec{
			Kind: "chat", System: "sol", POI: "earth",
			OutsideIDs: []string{"abc"}, OutsideText: []string{"hello there"},
		},
		Tier: "t1", Model: "m", Shadow: true, Contract: "c1",
		PromptTokens: 10, InputTokens: 8, OutputTokens: 2, CostUSD: 0.01, LatencyMS: 120,
		Output: "hi", Choice: "reply", Violations: []string{"v"}, WouldSend: true, DropReason: "",
	}
}

func TestAppendDatedFile(t *testing.T) {
	dir := t.TempDir()
	l := NewLog(dir)
	t1 := time.Date(2026, 12, 1, 23, 59, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 2, 0, 1, 0, 0, time.UTC)
	if err := l.Append(t1, sampleDecision(t1)); err != nil {
		t.Fatal(err)
	}
	lb := Label{Type: "label", ID: "x", At: t2, Label: "good"}
	if err := l.Append(t2, lb); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ file, typ string }{
		{"2026-12-01.jsonl", "decision"}, {"2026-12-02.jsonl", "label"},
	} {
		lines := readLines(t, filepath.Join(dir, DecisionsDir, c.file))
		if len(lines) != 1 {
			t.Fatalf("%s: %d lines", c.file, len(lines))
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(lines[0]), &m); err != nil || m["type"] != c.typ {
			t.Fatalf("%s: bad line %q (%v)", c.file, lines[0], err)
		}
	}
}

func TestAppendConcurrentWholeLines(t *testing.T) {
	dir := t.TempDir()
	l := NewLog(dir)
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := l.Append(now, sampleDecision(now)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	lines := readLines(t, filepath.Join(dir, DecisionsDir, "2026-12-01.jsonl"))
	if len(lines) != 20 {
		t.Fatalf("want 20 lines, got %d", len(lines))
	}
	for _, ln := range lines {
		if !json.Valid([]byte(ln)) {
			t.Fatalf("torn line %q", ln)
		}
	}
}

func TestNilLogAppendIsNoOp(t *testing.T) {
	if err := (*Log)(nil).Append(time.Now(), Decision{}); err != nil {
		t.Fatal(err)
	}
}

func TestNewIDSortableAndUnique(t *testing.T) {
	a := NewID(time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC))
	b := NewID(time.Date(2026, 12, 1, 1, 0, 1, 0, time.UTC))
	if a >= b || a == NewID(time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)) {
		t.Fatalf("ids %q %q", a, b)
	}
	if !strings.HasPrefix(a, "20261201T010000.000000000-") || len(a) != len("20261201T010000.000000000-")+6 {
		t.Fatalf("format %q", a)
	}
}

func TestHasherStableAndSalted(t *testing.T) {
	d := t.TempDir()
	h1, err := NewHasher(filepath.Join(d, "a", "salt"))
	if err != nil {
		t.Fatal(err)
	}
	h1b, err := NewHasher(filepath.Join(d, "a", "salt"))
	if err != nil {
		t.Fatal(err)
	}
	h2, err := NewHasher(filepath.Join(d, "b", "salt"))
	if err != nil {
		t.Fatal(err)
	}
	const id = "player-12345"
	got := h1.ID(id)
	if got != h1b.ID(id) {
		t.Error("same salt, different hash")
	}
	if got == h2.ID(id) {
		t.Error("different salt, same hash")
	}
	if len(got) != 32 || strings.Contains(got, id) {
		t.Errorf("bad hash %q", got)
	}
	if got == h1.ID("player-12346") {
		t.Error("different ids collided")
	}
}

func TestSaltFileMode0600(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "salt")
	if _, err := NewHasher(p); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 || fi.Size() != 32 {
		t.Fatalf("mode %v size %d", fi.Mode().Perm(), fi.Size())
	}
}

func TestSaltNeverOverwrittenAndWrongLengthIsError(t *testing.T) {
	p := filepath.Join(t.TempDir(), "salt")
	if _, err := NewHasher(p); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(p)
	if _, err := NewHasher(p); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Fatal("salt overwritten")
	}
	if err := os.WriteFile(p, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHasher(p); err == nil {
		t.Fatal("want error for wrong-length salt")
	}
	got, _ := os.ReadFile(p)
	if string(got) != "short" {
		t.Fatal("bad salt was replaced")
	}
}

func TestPurgeEmptiesOutsideTextOnlyBeforeCutoff(t *testing.T) {
	dir := t.TempDir()
	l := NewLog(dir)
	old := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	cutoff := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	recent := cutoff // dated on the cutoff date: untouched

	dOld := sampleDecision(old)
	if err := l.Append(old, dOld); err != nil {
		t.Fatal(err)
	}
	lb := Label{Type: "label", ID: dOld.ID, At: old, Label: "bad", Note: "n"}
	if err := l.Append(old, lb); err != nil {
		t.Fatal(err)
	}
	dir2 := filepath.Join(dir, DecisionsDir)
	oldFile := filepath.Join(dir2, "2026-08-01.jsonl")
	f, _ := os.OpenFile(oldFile, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = f.WriteString("not json at all\n")
	_ = f.Close()
	if err := l.Append(recent, sampleDecision(recent)); err != nil {
		t.Fatal(err)
	}
	newFile := filepath.Join(dir2, "2026-09-01.jsonl")
	newBefore, _ := os.ReadFile(newFile)
	oldBefore := readLines(t, oldFile)

	n, err := Purge(dir, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("changed = %d, want 1", n)
	}
	newAfter, _ := os.ReadFile(newFile)
	if string(newBefore) != string(newAfter) {
		t.Error("file on cutoff date was modified")
	}
	oldAfter := readLines(t, oldFile)
	if len(oldAfter) != 3 || oldAfter[1] != oldBefore[1] || oldAfter[2] != "not json at all" {
		t.Fatalf("labels/unparseable not preserved: %q", oldAfter)
	}
	var got, want Decision
	if err := json.Unmarshal([]byte(oldAfter[0]), &got); err != nil {
		t.Fatal(err)
	}
	want = dOld
	want.Trigger.OutsideText = []string{}
	if len(got.Trigger.OutsideText) != 0 {
		t.Errorf("outside text kept: %v", got.Trigger.OutsideText)
	}
	got.Trigger.OutsideText = []string{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("other fields changed:\n got %+v\nwant %+v", got, want)
	}
	if entries, _ := os.ReadDir(dir2); len(entries) != 2 {
		t.Errorf("leftover temp files: %d entries", len(entries))
	}
	// Idempotent.
	if n, err := Purge(dir, cutoff); err != nil || n != 0 {
		t.Errorf("second purge = %d, %v", n, err)
	}
	// Missing dir is not an error.
	if n, err := Purge(t.TempDir(), cutoff); err != nil || n != 0 {
		t.Errorf("empty purge = %d, %v", n, err)
	}
}

func jsonTags(t reflect.Type) []string {
	var tags []string
	for f := range t.Fields() {
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag != "" && tag != "-" {
			tags = append(tags, tag)
		}
	}
	return tags
}

func TestRecordMatchesSchema(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(recordSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if schema["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Errorf("$schema = %v", schema["$schema"])
	}
	defs, _ := schema["$defs"].(map[string]any)
	props := func(name string) map[string]any {
		m, _ := defs[name].(map[string]any)
		p, _ := m["properties"].(map[string]any)
		return p
	}
	required := func(name string) []any {
		m, _ := defs[name].(map[string]any)
		r, _ := m["required"].([]any)
		return r
	}
	for name, typ := range map[string]reflect.Type{
		"decision": reflect.TypeOf(Decision{}),
		"trigger":  reflect.TypeOf(TriggerRec{}),
		"label":    reflect.TypeOf(Label{}),
	} {
		p := props(name)
		for _, tag := range jsonTags(typ) {
			if _, ok := p[tag]; !ok {
				t.Errorf("%s: schema lacks %q", name, tag)
			}
		}
		if len(p) != len(jsonTags(typ)) {
			t.Errorf("%s: schema has %d props, struct %d", name, len(p), len(jsonTags(typ)))
		}
	}
	// Every marshalled key must be declared, and every required key present.
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	b, _ := json.Marshal(sampleDecision(now))
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for k := range m {
		if _, ok := props("decision")[k]; !ok {
			t.Errorf("decision key %q not in schema", k)
		}
	}
	for _, r := range required("decision") {
		if _, ok := m[r.(string)]; !ok {
			t.Errorf("required key %q missing from record", r)
		}
	}
	if m["type"] != "decision" {
		t.Errorf("type = %v", m["type"])
	}
}

func TestAppendStampsTypeAndRejectsUnsupported(t *testing.T) {
	dir := t.TempDir()
	l := NewLog(dir)
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	d := sampleDecision(now)
	d.Type = ""
	lb := &Label{ID: "x", At: now, Label: "good"}
	for _, rec := range []any{d, &d, lb} {
		if err := l.Append(now, rec); err != nil {
			t.Fatal(err)
		}
	}
	lines := readLines(t, filepath.Join(dir, DecisionsDir, "2026-12-01.jsonl"))
	if len(lines) != 3 {
		t.Fatalf("want 3 lines, got %d", len(lines))
	}
	for i, want := range []string{"decision", "decision", "label"} {
		var m map[string]any
		if err := json.Unmarshal([]byte(lines[i]), &m); err != nil || m["type"] != want {
			t.Errorf("line %d type = %v, want %s", i, m["type"], want)
		}
	}
	for _, bad := range []any{map[string]any{"type": "x"}, "s", (*Decision)(nil), (*Label)(nil)} {
		if err := l.Append(now, bad); err == nil {
			t.Errorf("Append(%T) = nil, want error", bad)
		}
	}
	if got := readLines(t, filepath.Join(dir, DecisionsDir, "2026-12-01.jsonl")); len(got) != 3 {
		t.Errorf("rejected records were written: %d lines", len(got))
	}
}

func TestPurgeIgnoresMissingType(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, DecisionsDir)
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(d, "2026-08-01.jsonl")
	if err := os.WriteFile(f, []byte(`{"id":"a","trigger":{"kind":"chat","outside_text":["secret"]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := Purge(dir, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || n != 1 {
		t.Fatalf("purge = %d, %v", n, err)
	}
	b, _ := os.ReadFile(f)
	if strings.Contains(string(b), "secret") || !strings.Contains(string(b), `"id":"a"`) {
		t.Errorf("got %s", b)
	}
}

func TestLogModesPrivate(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 8, 1, 1, 0, 0, 0, time.UTC)
	if err := NewLog(dir).Append(now, sampleDecision(now)); err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(dir, DecisionsDir)
	f := filepath.Join(d, "2026-08-01.jsonl")
	for path, want := range map[string]os.FileMode{d: 0o700, f: 0o600} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode = %v, want %v", path, fi.Mode().Perm(), want)
		}
	}
	if _, err := Purge(dir, time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(f)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("after purge mode = %v", fi.Mode().Perm())
	}
}

func TestAppendTightensExistingModes(t *testing.T) {
	dir := t.TempDir()
	d := filepath.Join(dir, DecisionsDir)
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(d, "2026-08-01.jsonl")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0o755); err != nil { // defeat umask
		t.Fatal(err)
	}
	if err := os.Chmod(f, 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 1, 1, 0, 0, 0, time.UTC)
	if err := NewLog(dir).Append(now, sampleDecision(now)); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{d: 0o700, f: 0o600} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s mode = %v, want %v", path, fi.Mode().Perm(), want)
		}
	}
}

func TestDecisionMemoryRoundTripsAndMatchesSchema(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	d := sampleDecision(now)
	d.Memory = []string{"Redbeard took a toll of 1,000 cr off you yesterday.", "h:abc shot you up last week."}
	if err := NewLog(dir).Append(now, d); err != nil {
		t.Fatal(err)
	}
	lines := readLines(t, filepath.Join(dir, DecisionsDir, "2026-12-01.jsonl"))
	if len(lines) != 1 {
		t.Fatalf("%d lines", len(lines))
	}
	var got Decision
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Memory, d.Memory) {
		t.Fatalf("memory %q, want %q", got.Memory, d.Memory)
	}
	var schema map[string]any
	if err := json.Unmarshal(recordSchema, &schema); err != nil {
		t.Fatal(err)
	}
	defs, _ := schema["$defs"].(map[string]any)
	dec, _ := defs["decision"].(map[string]any)
	props, _ := dec["properties"].(map[string]any)
	mem, _ := props["memory"].(map[string]any)
	items, _ := mem["items"].(map[string]any)
	if mem["type"] != "array" || items["type"] != "string" {
		t.Fatalf("schema memory = %v", mem)
	}
	if req, _ := dec["required"].([]any); slices.Contains(req, any("memory")) {
		t.Fatal("memory must be optional")
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &m)
	for k := range m {
		if _, ok := props[k]; !ok {
			t.Errorf("decision key %q not in schema", k)
		}
	}
	// Omitted when empty.
	if b, _ := json.Marshal(sampleDecision(now)); strings.Contains(string(b), `"memory"`) {
		t.Fatalf("empty memory marshalled: %s", b)
	}
}
