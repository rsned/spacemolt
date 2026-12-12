package resources

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/rsned/spacemolt/pkg/dashboard"
)

// fixturePaths writes fixture DB files and returns their paths. The handles
// from newFixtureDBs live in a temp dir; find it via PRAGMA database_list.
func fixturePaths(t *testing.T) (assetsPath, kbPath string, assets, kb *sql.DB) {
	t.Helper()
	assets, kb = newFixtureDBs(t)
	path := func(db *sql.DB) string {
		var seq int
		var name, file string
		if err := db.QueryRow(`PRAGMA database_list`).Scan(&seq, &name, &file); err != nil {
			t.Fatal(err)
		}
		return file
	}
	return path(assets), path(kb), assets, kb
}

func settingsNode(t *testing.T, kv map[string]any) yaml.Node {
	t.Helper()
	var n yaml.Node
	b, err := yaml.Marshal(kv)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(b, &n); err != nil {
		t.Fatal(err)
	}
	return *n.Content[0]
}

func mountFixture(t *testing.T) (*Module, *http.ServeMux) {
	t.Helper()
	ap, kp, assets, _ := fixturePaths(t)
	seedFactions(t, assets)
	m := New().(*Module)
	mux := http.NewServeMux()
	cfg := dashboard.ModuleConfig{Settings: settingsNode(t, map[string]any{"assets_db": ap, "kb": kp})}
	if err := m.Mount(context.Background(), mux, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, mux
}

func TestModule_Identity(t *testing.T) {
	m := New()
	if m.ID() != "resources" || m.Title() != "Resources" || m.FullBleed() {
		t.Fatalf("identity: %s %s %v", m.ID(), m.Title(), m.FullBleed())
	}
	ds, ok := m.(dashboard.DefaultSettingser)
	if !ok {
		t.Fatal("no DefaultSettings")
	}
	want := map[string]any{
		"assets_db": "data/assets.db", "kb": "data/spacemolt-knowledge.db", "cache": 60,
		"stale_faction": "2h", "stale_agent": "24h", "stale_cargo": "2h",
	}
	got := ds.DefaultSettings()
	if len(got) != len(want) {
		t.Fatalf("settings = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

func TestMount_MissingDBFails(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.db")
	m := New()
	cfg := dashboard.ModuleConfig{Settings: settingsNode(t, map[string]any{"assets_db": missing})}
	if err := m.Mount(context.Background(), http.NewServeMux(), cfg); err == nil {
		t.Fatal("want error")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("db file was created")
	}
	_ = m.Close()
}

func TestHoldings_ServesRows(t *testing.T) {
	_, mux := mountFixture(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/holdings", nil))
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body)
	}
	var out struct {
		GeneratedAt string            `json:"generated_at"`
		Stale       map[string]string `json:"stale"`
		Rows        []Row             `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Stale["agent"] != "24h0m0s" || out.Stale["faction"] != "2h0m0s" || out.Stale["cargo"] != "2h0m0s" {
		t.Errorf("stale = %v", out.Stale)
	}
	if out.GeneratedAt == "" || out.Rows == nil {
		t.Errorf("generated_at=%q rows=%v", out.GeneratedAt, out.Rows)
	}
}

// runBlocked fires 20 requests at a cold cache with a loader that blocks
// until every other request is waiting on the in-flight build, then
// releases it with the given result. It returns the response codes and the
// number of loader calls.
func runBlocked(t *testing.T, loadErr error) (codes []int, calls int32) {
	t.Helper()
	m, mux := mountFixture(t)
	const n = 20
	var count atomic.Int32
	release := make(chan struct{})
	m.load = func(context.Context) ([]Row, error) {
		count.Add(1)
		<-release
		return []Row{{Item: "x", Qty: 1}}, loadErr
	}
	codes = make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/holdings", nil))
			codes[i] = rec.Code
		})
	}
	deadline := time.Now().Add(10 * time.Second)
	for m.waiters.Load() < n-1 {
		if time.Now().After(deadline) {
			close(release)
			wg.Wait()
			t.Fatalf("only %d of %d requests waiting after 10s", m.waiters.Load(), n-1)
		}
		runtime.Gosched()
	}
	close(release)
	wg.Wait()
	return codes, count.Load()
}

func TestHoldings_ConcurrentRequestsLoadOnce(t *testing.T) {
	codes, calls := runBlocked(t, nil)
	if calls != 1 {
		t.Fatalf("loader called %d times", calls)
	}
	for _, c := range codes {
		if c != 200 {
			t.Fatalf("codes %v", codes)
		}
	}
}

func TestHoldings_FailedSharedBuild(t *testing.T) {
	codes, calls := runBlocked(t, os.ErrInvalid)
	if calls != 1 {
		t.Fatalf("loader called %d times", calls)
	}
	for _, c := range codes {
		if c != 503 {
			t.Fatalf("codes %v", codes)
		}
	}
}

func TestHoldings_LoaderPanicBecomes503(t *testing.T) {
	m, mux := mountFixture(t)
	m.load = func(context.Context) ([]Row, error) { panic("boom") }
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/holdings", nil))
	if rec.Code != 503 {
		t.Fatalf("code %d", rec.Code)
	}
	m.load = func(context.Context) ([]Row, error) { return nil, nil }
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/holdings", nil))
	if rec.Code != 200 {
		t.Fatalf("after panic: code %d", rec.Code)
	}
}

func TestMount_MissingKBFails(t *testing.T) {
	ap, _, _, _ := fixturePaths(t)
	missing := filepath.Join(t.TempDir(), "nokb.db")
	m := New()
	cfg := dashboard.ModuleConfig{Settings: settingsNode(t, map[string]any{"assets_db": ap, "kb": missing})}
	if err := m.Mount(context.Background(), http.NewServeMux(), cfg); err == nil {
		t.Fatal("want error")
	}
	if _, err := os.Stat(missing); err == nil {
		t.Fatal("kb file was created")
	}
}

func TestMount_NotSQLiteFails(t *testing.T) {
	ap, _, _, _ := fixturePaths(t)
	bad := filepath.Join(t.TempDir(), "bad.db")
	if err := os.WriteFile(bad, []byte("this is not a sqlite database, just text padding padding padding"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New()
	cfg := dashboard.ModuleConfig{Settings: settingsNode(t, map[string]any{"assets_db": ap, "kb": bad})}
	if err := m.Mount(context.Background(), http.NewServeMux(), cfg); err == nil {
		t.Fatal("want error")
	}
}

func TestHoldings_ErrorKeepsPrevious(t *testing.T) {
	m, mux := mountFixture(t)
	m.opt.Cache = 0
	fail := false
	m.load = func(context.Context) ([]Row, error) {
		if fail {
			return nil, os.ErrInvalid
		}
		return []Row{{Item: "x", Qty: 1}}, nil
	}
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/holdings", nil))
		return rec
	}
	if get().Code != 200 {
		t.Fatal("first")
	}
	fail = true
	rec := get()
	var out struct {
		Warning string `json:"warning"`
		Rows    []Row  `json:"rows"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &out) != nil ||
		len(out.Rows) != 1 || out.Rows[0].Item != "x" || !strings.Contains(out.Warning, "invalid argument") {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	fail = false
	rec = get()
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "warning") {
		t.Fatalf("recover: %d %s", rec.Code, rec.Body)
	}
}

func TestIndex_RelativeURLsAndNav(t *testing.T) {
	_, mux := mountFixture(t)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `<script src="/_shell/nav.js"></script>`) {
		t.Fatalf("code %d body %s", rec.Code, body)
	}
	rest := strings.ReplaceAll(body, `src="/_shell/nav.js"`, "")
	if strings.Contains(rest, `src="/`) || strings.Contains(rest, `href="/`) {
		t.Errorf("absolute URL in index: %s", body)
	}
	for _, p := range []string{"/resources.js", "/resources.css"} {
		r := httptest.NewRecorder()
		mux.ServeHTTP(r, httptest.NewRequest("GET", p, nil))
		if r.Code != 200 {
			t.Errorf("%s: %d", p, r.Code)
		}
	}
}

func TestJS_NodeTests(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH")
	}
	files, err := filepath.Glob(filepath.Join("jstest", "*.test.js"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no js tests: %v", err)
	}
	out, err := exec.Command(node, append([]string{"--test"}, files...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("node --test: %v\n%s", err, out)
	}
}

func TestOpenRO_RelativePath(t *testing.T) {
	ap, _, _, _ := fixturePaths(t)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(wd, ap)
	if err != nil {
		t.Fatal(err)
	}
	db, err := openRO(rel)
	if err != nil {
		t.Fatalf("relative path %s: %v", rel, err)
	}
	_ = db.Close()
}
