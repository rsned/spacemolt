package home

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
)

const testFaction = "fac1"

var testNow = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func ts(ago time.Duration) string { return testNow.Add(-ago).Format(time.RFC3339) }

type env struct {
	src   Sources
	store *assets.Store
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	cfg := assets.DefaultConfig()
	cfg.DBPath = filepath.Join(dir, "assets.db")
	store, err := assets.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	for _, d := range []string{"agents", "overmind"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return &env{store: store, src: Sources{
		AssetsDB: cfg.DBPath, AgentsDir: filepath.Join(dir, "agents"), OvermindDir: filepath.Join(dir, "overmind"),
		Catalog: filepath.Join(dir, "none.json"), FactionID: testFaction,
		Procs: func() ([]string, error) { return nil, nil },
		Now:   func() time.Time { return testNow },
	}}
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.store.DB().ExecContext(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// ownBase marks id as ours by giving it a facility row at the given age.
func (e *env) facility(t *testing.T, id string, ago time.Duration, damaged int, burn string) {
	t.Helper()
	e.exec(t, `INSERT INTO facility_snapshots (base_id, captured_at, facility_id, name, damaged, upkeep_burn, maintenance_satisfied)
		VALUES (?,?,?,?,?,?,1)`, id, ts(ago), "f1", "Fac", damaged, burn)
}

func (e *env) base(t *testing.T, id string, ago time.Duration, cols string, args ...any) {
	t.Helper()
	e.exec(t, `INSERT INTO base_snapshots (base_id, captured_at, `+cols+`) VALUES (?,?,`+placeholders(len(args))+`)`,
		append([]any{id, ts(ago)}, args...)...)
}

func placeholders(n int) string {
	s := ""
	for i := range n {
		if i > 0 {
			s += ","
		}
		s += "?"
	}
	return s
}

func run(t *testing.T, e *env, p Provider) []Alert {
	t.Helper()
	a, err := p(context.Background(), e.src, e.store)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func hasAlert(as []Alert, sev int, substr string) bool {
	for _, a := range as {
		if a.Severity == sev && contains2(a.Subject+" "+a.Problem, substr) {
			return true
		}
	}
	return false
}

func contains2(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
