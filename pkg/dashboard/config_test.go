package dashboard

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gopkg.in/yaml.v3"
)

func testDefaults() Config {
	var s yaml.Node
	_ = s.Encode(map[string]any{"db": "x.db"})
	return Config{Addr: ":8090", Modules: map[string]ModuleEntry{
		"a": {Enabled: true, Shown: true, Settings: s},
		"b": {Enabled: true, Shown: true},
	}}
}

func TestLoadConfig_MissingWritesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "dashboard.yaml")
	cfg, wrote, err := LoadConfig(path, testDefaults)
	if err != nil || !wrote {
		t.Fatalf("wrote=%v err=%v", wrote, err)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal(statErr)
	}
	cfg2, wrote2, err := LoadConfig(path, testDefaults)
	if err != nil || wrote2 {
		t.Fatalf("reload wrote=%v err=%v", wrote2, err)
	}
	if cfg2.Addr != cfg.Addr || len(cfg2.Modules) != 2 {
		t.Fatalf("reload mismatch: %+v", cfg2)
	}
	var got map[string]string
	sa := cfg2.Modules["a"].Settings
	if err := sa.Decode(&got); err != nil || got["db"] != "x.db" {
		t.Fatalf("settings: %v %v", got, err)
	}
	if !cfg2.Modules["a"].Enabled || !cfg2.Modules["a"].Shown {
		t.Fatal("flags lost")
	}
}

func TestLoadConfig_CorruptKeepsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.yaml")
	bad := []byte("modules: [\n")
	if err := os.WriteFile(path, bad, 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, wrote, err := LoadConfig(path, testDefaults)
	if err == nil || wrote {
		t.Fatalf("want error, got wrote=%v err=%v", wrote, err)
	}
	if len(cfg.Modules) != 2 {
		t.Fatal("defaults not returned")
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(bad) {
		t.Fatalf("file changed: %q", got)
	}
}

func TestLoadConfig_FillsMissingModules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.yaml")
	if err := os.WriteFile(path, []byte("addr: \":1\"\nmodules:\n  a: {enabled: false, shown: true}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadConfig(path, testDefaults)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":1" || cfg.Modules["a"].Enabled || !cfg.Modules["b"].Enabled {
		t.Fatalf("%+v", cfg)
	}
}

func TestSetShown_Concurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.yaml")
	cfg, _, err := LoadConfig(path, testDefaults)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := []string{"a", "b"}[i%2]
			if setErr := cfg.SetShown(path, id, i%4 < 2); setErr != nil {
				t.Error(setErr)
			}
		}()
	}
	wg.Wait()
	got, _, err := LoadConfig(path, testDefaults)
	if err != nil {
		t.Fatal(err)
	}
	// The file must match the final in-memory state (a lost write would diverge).
	for _, id := range []string{"a", "b"} {
		if got.Modules[id].Shown != cfg.Modules[id].Shown {
			t.Fatalf("%s: file=%v memory=%v", id, got.Modules[id].Shown, cfg.Modules[id].Shown)
		}
	}
	// A final known write is observed on disk.
	if e := cfg.SetShown(path, "a", true); e != nil {
		t.Fatal(e)
	}
	if e := cfg.SetShown(path, "b", false); e != nil {
		t.Fatal(e)
	}
	got, _, err = LoadConfig(path, testDefaults)
	if err != nil || !got.Modules["a"].Shown || got.Modules["b"].Shown {
		t.Fatalf("final state wrong: %+v %v", got.Modules, err)
	}
	entries, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".dashboard-*"))
	if len(entries) != 0 {
		t.Fatalf("temp files left: %v", entries)
	}
}

func TestSetShown_UnknownID(t *testing.T) {
	cfg := testDefaults()
	if err := cfg.SetShown(filepath.Join(t.TempDir(), "d.yaml"), "zzz", true); err == nil {
		t.Fatal("want error")
	}
}

type defMod struct{ fakeModule }

func (*defMod) DefaultSettings() map[string]any {
	return map[string]any{"enabled": false, "db": "m.db"}
}

func TestDefaultConfig_HonorsEnabled(t *testing.T) {
	cfg := DefaultConfig(":9", []Module{&defMod{fakeModule{id: "m"}}, &fakeModule{id: "n"}})
	m, n := cfg.Modules["m"], cfg.Modules["n"]
	if m.Enabled || !m.Shown || !n.Enabled || !n.Shown {
		t.Fatalf("m=%+v n=%+v", m, n)
	}
	var got map[string]any
	ms := m.Settings
	if err := ms.Decode(&got); err != nil || got["db"] != "m.db" || len(got) != 1 {
		t.Fatalf("settings %v %v", got, err)
	}
	if cfg.Addr != ":9" {
		t.Fatal(cfg.Addr)
	}
}

func TestLoadConfig_MissingEnabledTakesModuleDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.yaml")
	if err := os.WriteFile(path, []byte("modules:\n  m: {db: x.db}\n  n: {db: y.db}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	defaults := func() Config {
		return DefaultConfig(":9", []Module{&defMod{fakeModule{id: "m"}}, &fakeModule{id: "n"}})
	}
	cfg, _, err := LoadConfig(path, defaults)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Modules["m"].Enabled {
		t.Error("module defaulting to disabled became enabled by a section without `enabled`")
	}
	if !cfg.Modules["n"].Enabled || !cfg.Modules["n"].Shown {
		t.Error("module defaulting to enabled lost its default")
	}
	var set map[string]any
	ms := cfg.Modules["m"].Settings
	if err := ms.Decode(&set); err != nil || set["db"] != "x.db" {
		t.Errorf("settings lost: %v %v", set, err)
	}
}

func TestLoadConfig_UnknownModuleLoggedOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.yaml")
	if err := os.WriteFile(path, []byte("modules:\n  ghost: {enabled: true}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	if _, _, err := LoadConfig(path, testDefaults); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(buf.String(), `"ghost"`); n != 1 {
		t.Fatalf("want one log line naming ghost, got %d: %q", n, buf.String())
	}
}

func TestSetShown_WriteFailureRollsBack(t *testing.T) {
	cfg := testDefaults()
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// The config's parent "directory" is a regular file, so the write fails.
	err := cfg.SetShown(filepath.Join(blocker, "d.yaml"), "a", false)
	if err == nil {
		t.Fatal("want write error")
	}
	if !cfg.Modules["a"].Shown {
		t.Fatal("in-memory shown flag changed although the write failed")
	}
}
