// Package market is the dashboard module serving the read-only market
// dashboard over data/market.db: price matrix, order books, price history,
// capture health, arbitrage opportunities and the Ships tab.
package market

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sync"

	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/market"

	_ "modernc.org/sqlite"
)

//go:embed all:web
var webFS embed.FS

// options are the module's settings; the defaults are the old
// market-dashboard flag defaults.
type options struct {
	MarketDB string `yaml:"market_db"` // market collector database
	KB       string `yaml:"kb"`        // knowledge database (ship listings), opened read-only
}

func defaultOptions() options {
	return options{MarketDB: "data/market.db", KB: "data/spacemolt-knowledge.db"}
}

// Module is the market dashboard as a launcher module.
type Module struct {
	opt  options
	col  *market.Collector
	kb   *sql.DB
	once sync.Once
}

// New returns the market module.
func New() dashboard.Module { return &Module{opt: defaultOptions()} }

// ID implements dashboard.Module.
func (*Module) ID() string { return "market" }

// Title implements dashboard.Module.
func (*Module) Title() string { return "Market" }

// FullBleed implements dashboard.Module.
func (*Module) FullBleed() bool { return false }

// DefaultSettings implements dashboard.DefaultSettingser. The module is off
// until the operator enables it.
func (*Module) DefaultSettings() map[string]any {
	d := defaultOptions()
	return map[string]any{"enabled": false, "market_db": d.MarketDB, "kb": d.KB}
}

// Mount opens both databases and registers the routes.
func (m *Module) Mount(_ context.Context, mux *http.ServeMux, cfg dashboard.ModuleConfig) error {
	opt := m.opt
	if cfg.Settings.Kind != 0 {
		if err := cfg.Settings.Decode(&opt); err != nil {
			return fmt.Errorf("market: settings: %w", err)
		}
	}
	col, err := market.Open(market.Config{DBPath: opt.MarketDB})
	if err != nil {
		return fmt.Errorf("market: open %s: %w", opt.MarketDB, err)
	}
	// Read-only handle: the dashboard must never write to (or migrate) the
	// fleet's live knowledge base, so bypass knowledge.NewSQLiteKB.
	kb, err := sql.Open("sqlite", "file:"+opt.KB+"?mode=ro")
	if err != nil {
		_ = col.Close()
		return fmt.Errorf("market: open %s: %w", opt.KB, err)
	}
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		_ = col.Close()
		_ = kb.Close()
		return fmt.Errorf("market: embed sub: %w", err)
	}
	m.col, m.kb = col, kb
	srv := &server{col: col, kb: kb}
	mux.HandleFunc("GET /api/stats", srv.statsHandler)
	mux.HandleFunc("GET /api/matrix", srv.matrixHandler)
	mux.HandleFunc("GET /api/station/{id}/orders", srv.stationOrdersHandler)
	mux.HandleFunc("GET /api/item/{id}/history", srv.itemHistoryHandler)
	mux.HandleFunc("GET /api/captures", srv.capturesHandler)
	mux.HandleFunc("GET /api/opportunities", srv.opportunitiesHandler)
	mux.HandleFunc("GET /api/ships", srv.shipsHandler)
	mux.HandleFunc("GET /api/ships/{id}", srv.shipClassHandler)
	mux.Handle("GET /", http.FileServer(http.FS(sub)))
	return nil
}

// Close releases both database handles; it is idempotent.
func (m *Module) Close() error {
	var err error
	m.once.Do(func() {
		if m.kb != nil {
			err = m.kb.Close()
		}
		if m.col != nil {
			if cerr := m.col.Close(); err == nil {
				err = cerr
			}
		}
	})
	return err
}

// server holds shared dependencies for HTTP handlers.
type server struct {
	col *market.Collector
	kb  *sql.DB // read-only knowledge.db handle (ship listings)
}

// writeJSON encodes v as JSON with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
