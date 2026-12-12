package home

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func get(t *testing.T, h http.Handler, path string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != 200 {
		t.Fatalf("%s: status %d", path, rec.Code)
	}
	return rec.Body.String()
}

func TestHome_Render(t *testing.T) {
	e := newEnv(t)
	_ = os.Mkdir(filepath.Join(e.src.AgentsDir, "a1"), 0o755)
	_ = os.WriteFile(filepath.Join(e.src.AgentsDir, "a1", "credentials.json"), []byte(`{"player_id":"p1"}`), 0o600)
	_ = os.WriteFile(filepath.Join(e.src.OvermindDir, "x-fleet.yaml"), nil, 0o644)
	e.exec(t, `INSERT INTO agent_profile (player_id, credits, captured_at) VALUES ('p1',1234567,?)`, ts(5*time.Minute))
	e.exec(t, `INSERT INTO faction_profile (faction_id, treasury, owned_bases, captured_at) VALUES (?,9000,1,?)`, testFaction, ts(5*time.Minute))
	e.facility(t, "b1", time.Minute, 0, "")
	e.base(t, "b1", time.Minute, "condition", "wrecked")
	h, al, _, err := New(e.src)
	if err != nil {
		t.Fatal(err)
	}
	body := get(t, h, "/")
	for _, want := range []string{"0 / 1", "1,234,567", "9,000", "Top alerts", "as of 5m ago", `src="/_shell/nav.js"`, "station damaged"} {
		if !strings.Contains(body, want) {
			t.Errorf("home missing %q", want)
		}
	}
	if full := get(t, al, "/alerts"); !strings.Contains(full, "station damaged") || !strings.Contains(full, `src="/_shell/nav.js"`) {
		t.Error("alerts page incomplete")
	}
}

func TestHome_EmptyDB(t *testing.T) {
	e := newEnv(t)
	e.src.AgentsDir = filepath.Join(t.TempDir(), "missing")
	h, al, _, err := New(e.src)
	if err != nil {
		t.Fatal(err)
	}
	body := get(t, h, "/")
	if !strings.Contains(body, "—") || !strings.Contains(body, "Top alerts") || !strings.Contains(body, "stale data") {
		t.Errorf("empty home: %s", body)
	}
	get(t, al, "/alerts")
}

func TestHome_StaleDB(t *testing.T) {
	e := newEnv(t)
	e.exec(t, `INSERT INTO faction_profile (faction_id, treasury, owned_bases, captured_at) VALUES (?,9000,1,?)`, testFaction, ts(72*time.Hour))
	e.facility(t, "b1", 72*time.Hour, 0, "")
	e.base(t, "b1", 72*time.Hour, "condition", "operational")
	h, _, _, err := New(e.src)
	if err != nil {
		t.Fatal(err)
	}
	body := get(t, h, "/")
	if !strings.Contains(body, "as of 3d ago") || !strings.Contains(body, "stale data") {
		t.Errorf("stale home: %s", body)
	}
}

func TestNew_BadDB(t *testing.T) {
	e := newEnv(t)
	e.src.AssetsDB = "/proc/nope/assets.db"
	if _, _, _, err := New(e.src); err == nil {
		t.Error("expected error")
	}
}

func TestNew_MissingDBCreatesNothing(t *testing.T) {
	e := newEnv(t)
	e.src.AssetsDB = filepath.Join(t.TempDir(), "sub", "assets.db")
	if _, _, _, err := New(e.src); err == nil {
		t.Fatal("expected error")
	}
	if _, err := os.Stat(e.src.AssetsDB); err == nil {
		t.Error("db file was created")
	}
	if _, err := os.Stat(filepath.Dir(e.src.AssetsDB)); err == nil {
		t.Error("db dir was created")
	}
}
