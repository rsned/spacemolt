package dashboard

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type fakeModule struct {
	id        string
	fullBleed bool
	mountErr  error
	mounted   atomic.Bool
	closed    atomic.Bool
}

func (f *fakeModule) ID() string      { return f.id }
func (f *fakeModule) Title() string   { return strings.ToUpper(f.id) }
func (f *fakeModule) FullBleed() bool { return f.fullBleed }
func (f *fakeModule) Close() error    { f.closed.Store(true); return nil }
func (f *fakeModule) Mount(_ context.Context, mux *http.ServeMux, _ ModuleConfig) error {
	f.mounted.Store(true)
	if f.mountErr != nil {
		return f.mountErr
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("fake")) })
	mux.HandleFunc("GET /api/x", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("x")) })
	return nil
}

func stub(s string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(s)) })
}

func cfgFor(ids ...string) Config {
	c := Config{Addr: ":0", Modules: map[string]ModuleEntry{}}
	for _, id := range ids {
		c.Modules[id] = ModuleEntry{Enabled: true, Shown: true}
	}
	return c
}

func get(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestLauncher_MountsEnabledOnly(t *testing.T) {
	a, b := &fakeModule{id: "a"}, &fakeModule{id: "b"}
	cfg := cfgFor("a", "b")
	cfg.Modules["b"] = ModuleEntry{Enabled: false, Shown: true}
	l := NewLauncher(cfg, "", []Module{a, b}, stub("home"), stub("alerts"))
	h := l.Handler(context.Background())
	if r := get(h, "GET", "/a/api/x"); r.Code != 200 || r.Body.String() != "x" {
		t.Fatalf("a: %d %q", r.Code, r.Body.String())
	}
	if r := get(h, "GET", "/b/api/x"); r.Code != 404 {
		t.Fatalf("b: %d", r.Code)
	}
	if b.mounted.Load() {
		t.Fatal("disabled module was mounted")
	}
	if r := get(h, "GET", "/"); r.Body.String() != "home" {
		t.Fatal("home")
	}
	if r := get(h, "GET", "/alerts"); r.Body.String() != "alerts" {
		t.Fatal("alerts")
	}
}

func TestLauncher_MountErrorIsolated(t *testing.T) {
	a := &fakeModule{id: "a", mountErr: errors.New("boom")}
	b := &fakeModule{id: "b"}
	l := NewLauncher(cfgFor("a", "b"), "", []Module{a, b}, stub("home"), stub("alerts"))
	h := l.Handler(context.Background())
	if r := get(h, "GET", "/b/"); r.Code != 200 || r.Body.String() != "fake" {
		t.Fatalf("b: %d", r.Code)
	}
	st := l.Statuses()
	if st[0].Mounted || st[0].Err != "boom" || !st[1].Mounted {
		t.Fatalf("%+v", st)
	}
	if r := get(h, "GET", "/modules"); !strings.Contains(r.Body.String(), "boom") {
		t.Fatal("error not on modules page")
	}
}

func TestLauncher_TrailingSlashRedirect(t *testing.T) {
	l := NewLauncher(cfgFor("a"), "", []Module{&fakeModule{id: "a"}}, stub("home"), stub("alerts"))
	r := get(l.Handler(context.Background()), "GET", "/a")
	if r.Code != http.StatusMovedPermanently || r.Header().Get("Location") != "/a/" {
		t.Fatalf("%d %q", r.Code, r.Header().Get("Location"))
	}
	r = get(l.Handler(context.Background()), "GET", "/a?x=1")
	if r.Header().Get("Location") != "/a/?x=1" {
		t.Fatalf("query lost: %q", r.Header().Get("Location"))
	}
}

func TestLauncher_ReservedIDRejected(t *testing.T) {
	for _, id := range []string{"modules", "alerts", "_shell", "healthz"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", id)
				}
			}()
			NewLauncher(cfgFor(id), "", []Module{&fakeModule{id: id}}, stub("h"), stub("a"))
		}()
	}
	defer func() {
		if recover() == nil {
			t.Error("duplicate: no panic")
		}
	}()
	NewLauncher(cfgFor("a"), "", []Module{&fakeModule{id: "a"}, &fakeModule{id: "a"}}, stub("h"), stub("a"))
}

func TestLauncher_ShellRoutes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.yaml")
	cfg, _, err := LoadConfig(path, func() Config { return cfgFor("a") })
	if err != nil {
		t.Fatal(err)
	}
	l := NewLauncher(cfg, path, []Module{&fakeModule{id: "a"}}, stub("home"), stub("alerts"))
	h := l.Handler(context.Background())

	if r := get(h, "GET", "/healthz"); r.Code != 200 || r.Body.String() != "ok" {
		t.Fatalf("healthz %d", r.Code)
	}
	r := get(h, "GET", "/_shell/nav.js")
	if r.Code != 200 || !strings.Contains(r.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("nav.js %d %q", r.Code, r.Header().Get("Content-Type"))
	}
	if css := get(h, "GET", "/_shell/nav.css"); css.Code != 200 {
		t.Fatalf("nav.css %d", css.Code)
	}
	r = get(h, "GET", "/modules")
	if r.Code != 200 || !strings.Contains(r.Header().Get("Content-Type"), "html") || !strings.Contains(r.Body.String(), "(a)") {
		t.Fatalf("modules %d", r.Code)
	}

	req := httptest.NewRequest("POST", "/_shell/modules/a/shown", strings.NewReader(url.Values{"shown": {"false"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Fatalf("post %d %s", rec.Code, rec.Body.String())
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "shown: false") {
		t.Fatalf("config: %s", data)
	}
	req = httptest.NewRequest("POST", "/_shell/modules/zzz/shown", strings.NewReader("shown=true"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("unknown %d", rec.Code)
	}
}

func TestLauncher_ConcurrentShownPosts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.yaml")
	cfg, _, err := LoadConfig(path, func() Config { return cfgFor("a", "b") })
	if err != nil {
		t.Fatal(err)
	}
	l := NewLauncher(cfg, path, []Module{&fakeModule{id: "a"}, &fakeModule{id: "b"}}, stub("h"), stub("a"))
	h := l.Handler(context.Background())
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := []string{"a", "b", "zzz"}[i%3]
			req := httptest.NewRequest("POST", "/_shell/modules/"+id+"/shown",
				strings.NewReader(url.Values{"shown": {strconv.FormatBool(i%2 == 0)}}.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			want := 204
			if id == "zzz" {
				want = 404
			}
			if rec.Code != want {
				t.Errorf("%s: %d", id, rec.Code)
			}
		}()
	}
	wg.Wait()
	if _, _, err := LoadConfig(path, func() Config { return cfgFor("a", "b") }); err != nil {
		t.Fatal(err)
	}
}

func TestLauncher_NavJSON(t *testing.T) {
	a := &fakeModule{id: "a", fullBleed: true}
	b := &fakeModule{id: "b"}
	c := &fakeModule{id: "c", mountErr: errors.New("x")}
	cfg := cfgFor("a", "b", "c")
	cfg.Modules["b"] = ModuleEntry{Enabled: true, Shown: false}
	l := NewLauncher(cfg, "", []Module{a, b, c}, stub("h"), stub("a"))
	h := l.Handler(context.Background())
	got := strings.TrimSpace(get(h, "GET", "/_shell/nav.json").Body.String())
	want := `[{"id":"home","title":"Home","base":"/","full_bleed":false},{"id":"a","title":"A","base":"/a/","full_bleed":true}]`
	if got != want {
		t.Fatalf("got %s", got)
	}
}

func TestLauncher_CloseCallsModules(t *testing.T) {
	a := &fakeModule{id: "a"}
	b := &fakeModule{id: "b", mountErr: errors.New("x")}
	l := NewLauncher(cfgFor("a", "b"), "", []Module{a, b}, stub("h"), stub("a"))
	l.Handler(context.Background())
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if !a.closed.Load() || b.closed.Load() {
		t.Fatalf("a=%v b=%v", a.closed.Load(), b.closed.Load())
	}
}
