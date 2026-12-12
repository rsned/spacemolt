package craft

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/dashboard"
	"gopkg.in/yaml.v3"
)

func mountTest(t *testing.T) *http.ServeMux {
	t.Helper()
	var n yaml.Node
	if err := n.Encode(map[string]any{"plans_dir": t.TempDir(), "refresh": 0}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := New().Mount(context.Background(), mux, dashboard.ModuleConfig{Base: "/craft/", Settings: n}); err != nil {
		t.Fatal(err)
	}
	return mux
}

func TestCraft_RelativeURLs(t *testing.T) {
	mux := mountTest(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/ = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, `"/assets/`) {
		t.Error("page has an absolute /assets/ URL")
	}
	for _, want := range []string{`src="assets/mermaid.min.js"`, `<script src="/_shell/nav.js"></script>`} {
		if !strings.Contains(body, want) {
			t.Errorf("page missing %q", want)
		}
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/assets/mermaid.min.js", nil))
	if rec.Code != http.StatusOK {
		t.Errorf("mermaid asset = %d", rec.Code)
	}
}

func TestCraft_DefaultsDisabled(t *testing.T) {
	if got := New().(dashboard.DefaultSettingser).DefaultSettings()["enabled"]; got != false {
		t.Errorf("enabled default = %v, want false", got)
	}
}
