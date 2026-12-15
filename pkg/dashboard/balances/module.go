package balances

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
	"strconv"
	"sync"
	"time"

	_ "modernc.org/sqlite" // database/sql driver

	"github.com/rsned/spacemolt/pkg/dashboard"
)

//go:embed web
var webFS embed.FS

const (
	defaultDays = 28
	minDays     = 7
	maxDays     = 90
)

type options struct {
	AssetsDB string `yaml:"assets_db"`
	FleetDir string `yaml:"fleet_dir"`
	Cache    int    `yaml:"cache"` // seconds a report is reused
}

func defaultOptions() options {
	return options{AssetsDB: "data/assets.db", FleetDir: "data/overmind", Cache: 300}
}

type cached struct {
	rep   Report
	built time.Time
}

// Module is the balances page as a launcher module.
type Module struct {
	opt  options
	db   *sql.DB
	once sync.Once
	now  func() time.Time

	mu    sync.Mutex
	cache map[int]cached // by window length
}

// New returns the balances module.
func New() dashboard.Module { return &Module{opt: defaultOptions(), now: time.Now} }

// ID implements dashboard.Module.
func (*Module) ID() string { return "balances" }

// Title implements dashboard.Module.
func (*Module) Title() string { return "Balances" }

// FullBleed implements dashboard.Module.
func (*Module) FullBleed() bool { return false }

// DefaultSettings implements dashboard.DefaultSettingser.
func (*Module) DefaultSettings() map[string]any {
	d := defaultOptions()
	return map[string]any{"assets_db": d.AssetsDB, "fleet_dir": d.FleetDir, "cache": d.Cache}
}

// Mount opens the assets database read-only and registers the routes.
func (m *Module) Mount(_ context.Context, mux *http.ServeMux, cfg dashboard.ModuleConfig) error {
	opt := m.opt
	if cfg.Settings.Kind != 0 {
		if err := cfg.Settings.Decode(&opt); err != nil {
			return fmt.Errorf("balances: settings: %w", err)
		}
	}
	web, err := fs.Sub(webFS, "web")
	if err != nil {
		return fmt.Errorf("balances: embed: %w", err)
	}
	db, err := openRO(opt.AssetsDB)
	if err != nil {
		return fmt.Errorf("balances: assets db: %w", err)
	}
	m.opt, m.db, m.cache = opt, db, map[int]cached{}

	for _, f := range []string{"balances.js", "balances.css"} {
		mux.HandleFunc("GET /"+f, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, web, f) })
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, web, "index.html") })
	mux.HandleFunc("GET /api/balances", m.handleBalances)
	return nil
}

func (m *Module) handleBalances(w http.ResponseWriter, r *http.Request) {
	days := defaultDays
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			http.Error(w, "days must be a number", http.StatusBadRequest)
			return
		}
		days = min(max(n, minDays), maxDays)
	}
	rep, err := m.report(r.Context(), days)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rep) //nolint:errcheck
}

func (m *Module) report(ctx context.Context, days int) (Report, error) {
	now := m.now()
	m.mu.Lock()
	c, ok := m.cache[days]
	m.mu.Unlock()
	if ok && now.Sub(c.built) < time.Duration(m.opt.Cache)*time.Second {
		return c.rep, nil
	}
	rep, err := Load(ctx, m.db, now, days, FleetsFromDir(m.opt.FleetDir))
	if err != nil {
		return Report{}, err
	}
	m.mu.Lock()
	m.cache[days] = cached{rep: rep, built: now}
	m.mu.Unlock()
	return rep, nil
}

// openRO opens an existing sqlite file read-only; it never creates one.
func openRO(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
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

// Close closes the database; it is idempotent.
func (m *Module) Close() error {
	var err error
	m.once.Do(func() {
		if m.db != nil {
			err = errors.Join(err, m.db.Close())
		}
	})
	return err
}
