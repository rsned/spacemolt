package market

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/rsned/spacemolt/pkg/dashboard"
	"gopkg.in/yaml.v3"
)

func TestMarket_RelativeURLs(t *testing.T) {
	bad := regexp.MustCompile("[\"'`]/(api/|style\\.css|app\\.js)")
	for _, f := range []string{"web/index.html", "web/app.js"} {
		raw, err := webFS.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := bad.Find(raw); m != nil {
			t.Errorf("%s has an absolute URL literal %q", f, m)
		}
	}
	raw, _ := webFS.ReadFile("web/index.html")
	if !regexp.MustCompile(`<script src="/_shell/nav\.js"></script>`).Match(raw) {
		t.Error("index.html lacks the nav.js tag")
	}
}

func TestMarket_MountServesAndCloses(t *testing.T) {
	dir := t.TempDir()
	var n yaml.Node
	if err := n.Encode(map[string]any{
		"market_db": filepath.Join(dir, "market.db"),
		"kb":        filepath.Join(dir, "kb.db"),
	}); err != nil {
		t.Fatal(err)
	}
	m := New().(*Module)
	mux := http.NewServeMux()
	if err := m.Mount(context.Background(), mux, dashboard.ModuleConfig{Base: "/market/", Settings: n}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/stats", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("/api/stats = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("/ = %d", rec.Code)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestMarket_DefaultsDisabled(t *testing.T) {
	if got := New().(dashboard.DefaultSettingser).DefaultSettings()["enabled"]; got != false {
		t.Errorf("enabled default = %v, want false", got)
	}
}
