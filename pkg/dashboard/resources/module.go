package resources

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite" // database/sql driver

	"github.com/rsned/spacemolt/pkg/dashboard"
)

const buildTimeout = 60 * time.Second

//go:embed web
var webFS embed.FS

// options are the module's settings.
type options struct {
	AssetsDB     string `yaml:"assets_db"`
	KB           string `yaml:"kb"`
	Cache        int    `yaml:"cache"` // seconds rows are reused
	StaleFaction string `yaml:"stale_faction"`
	StaleAgent   string `yaml:"stale_agent"`
	StaleCargo   string `yaml:"stale_cargo"`
}

func defaultOptions() options {
	return options{
		AssetsDB: "data/assets.db", KB: "data/spacemolt-knowledge.db", Cache: 60,
		StaleFaction: "2h", StaleAgent: "24h", StaleCargo: "2h",
	}
}

// flight is one in-progress holdings build that concurrent requests share.
type flight struct {
	done chan struct{}
	rows []Row
	err  error
}

// Module is the resources page as a launcher module.
type Module struct {
	opt    options
	stale  map[string]string
	assets *sql.DB
	kb     *sql.DB
	load   func(ctx context.Context) ([]Row, error)
	once   sync.Once

	mu       sync.Mutex
	rows     []Row
	built    time.Time
	have     bool
	inflight *flight
	waiters  atomic.Int32 // requests currently waiting on an in-flight build
}

// New returns the resources module.
func New() dashboard.Module { return &Module{opt: defaultOptions()} }

// ID implements dashboard.Module.
func (*Module) ID() string { return "resources" }

// Title implements dashboard.Module.
func (*Module) Title() string { return "Resources" }

// FullBleed implements dashboard.Module.
func (*Module) FullBleed() bool { return false }

// DefaultSettings implements dashboard.DefaultSettingser.
func (*Module) DefaultSettings() map[string]any {
	d := defaultOptions()
	return map[string]any{
		"assets_db": d.AssetsDB, "kb": d.KB, "cache": d.Cache,
		"stale_faction": d.StaleFaction, "stale_agent": d.StaleAgent, "stale_cargo": d.StaleCargo,
	}
}

// Mount opens both databases read-only and registers the routes.
func (m *Module) Mount(_ context.Context, mux *http.ServeMux, cfg dashboard.ModuleConfig) error {
	opt := m.opt
	if cfg.Settings.Kind != 0 {
		if err := cfg.Settings.Decode(&opt); err != nil {
			return fmt.Errorf("resources: settings: %w", err)
		}
	}
	stale := make(map[string]string, 3)
	for k, v := range map[string]string{"faction": opt.StaleFaction, "agent": opt.StaleAgent, "cargo": opt.StaleCargo} {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("resources: stale_%s: %w", k, err)
		}
		stale[k] = d.String()
	}
	web, err := fs.Sub(webFS, "web")
	if err != nil {
		return fmt.Errorf("resources: embed: %w", err)
	}
	assets, err := openRO(opt.AssetsDB)
	if err != nil {
		return fmt.Errorf("resources: assets db: %w", err)
	}
	kb, err := openRO(opt.KB)
	if err != nil {
		_ = assets.Close()
		return fmt.Errorf("resources: kb db: %w", err)
	}
	m.opt, m.stale, m.assets, m.kb = opt, stale, assets, kb
	m.load = func(ctx context.Context) ([]Row, error) { return LoadRows(ctx, assets, kb) }

	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, web, "index.html")
	})
	mux.HandleFunc("GET /resources.js", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, web, "resources.js")
	})
	mux.HandleFunc("GET /resources.css", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, web, "resources.css")
	})
	mux.HandleFunc("GET /api/holdings", m.handleHoldings)
	return nil
}

// openRO opens an existing sqlite file read-only; it never creates one.
func openRO(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	// A relative path would become an opaque file: URL that sqlite rejects.
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// Close closes both databases; it is idempotent.
func (m *Module) Close() error {
	var err error
	m.once.Do(func() {
		if m.assets != nil {
			err = errors.Join(err, m.assets.Close())
		}
		if m.kb != nil {
			err = errors.Join(err, m.kb.Close())
		}
	})
	return err
}

// holdings returns cached rows, rebuilding once after expiry; concurrent
// callers share one build. On a build error the previous rows are kept.
func (m *Module) holdings(ctx context.Context) ([]Row, time.Time, error) {
	m.mu.Lock()
	if m.have && time.Since(m.built) < time.Duration(m.opt.Cache)*time.Second {
		rows, built := m.rows, m.built
		m.mu.Unlock()
		return rows, built, nil
	}
	if f := m.inflight; f != nil {
		m.mu.Unlock()
		m.waiters.Add(1)
		defer m.waiters.Add(-1)
		select {
		case <-f.done:
		case <-ctx.Done():
			return nil, time.Time{}, ctx.Err()
		}
		m.mu.Lock()
		rows, built := m.rows, m.built
		m.mu.Unlock()
		return rows, built, f.err
	}
	f := &flight{done: make(chan struct{})}
	m.inflight = f
	m.mu.Unlock()

	m.build(ctx, f)
	m.mu.Lock()
	rows, built := m.rows, m.built
	m.mu.Unlock()
	return rows, built, f.err
}

// build runs the load for f and always publishes the result: inflight is
// cleared and done closed even if the loader panics (reported as an error).
func (m *Module) build(ctx context.Context, f *flight) {
	defer func() {
		if p := recover(); p != nil {
			f.err = fmt.Errorf("resources: load panicked: %v", p)
		}
		m.mu.Lock()
		if f.err == nil {
			m.rows, m.built, m.have = f.rows, time.Now(), true
		}
		m.inflight = nil
		m.mu.Unlock()
		close(f.done)
	}()
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), buildTimeout)
	defer cancel()
	f.rows, f.err = m.load(bctx)
}

func (m *Module) handleHoldings(w http.ResponseWriter, r *http.Request) {
	rows, built, err := m.holdings(r.Context())
	warning := ""
	if err != nil {
		// Serve the last good rows with a warning; 503 only when there are none.
		m.mu.Lock()
		prev, prevBuilt, have := m.rows, m.built, m.have
		m.mu.Unlock()
		if !have {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		warning = err.Error()
		m.writeHoldings(w, prev, prevBuilt, warning)
		return
	}
	m.writeHoldings(w, rows, built, warning)
}

func (m *Module) writeHoldings(w http.ResponseWriter, rows []Row, built time.Time, warning string) {
	if rows == nil {
		rows = []Row{}
	}
	out := map[string]any{
		"generated_at": built.UTC().Format(time.RFC3339),
		"stale":        m.stale,
		"rows":         rows,
	}
	if warning != "" {
		out["warning"] = warning
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
