// Package stations is the dashboard module serving the station hologram
// console for our stations (consoleStations): status JSON from the shared
// assets DB, plus the 3D model files. The page switches stations with
// ?station=<base id>.
package stations

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
	"github.com/rsned/spacemolt/pkg/dashboard"
)

// options are the module's settings; the defaults are the old station-console
// flag defaults.
type options struct {
	DB      string `yaml:"db"`      // assets database
	Models  string `yaml:"models"`  // directory of station model folders
	Base    string `yaml:"base"`    // default station base id (one of consoleStations)
	Catalog string `yaml:"catalog"` // facility catalog, for upkeep the server does not report
}

func defaultOptions() options {
	return options{
		DB:      "data/assets.db",
		Models:  "~/spacemolt/kb/data/mesh_bakeoff/out-stations",
		Base:    "c976fa7df53c87f9616165d7d411b41a",
		Catalog: "data/game-api/latest/catalog_facilities.json",
	}
}

// Module is the stations console as a launcher module.
type Module struct {
	opt   options
	store *assets.Store
	once  sync.Once
}

// New returns the stations module.
func New() dashboard.Module { return &Module{opt: defaultOptions()} }

// ID implements dashboard.Module.
func (*Module) ID() string { return "stations" }

// Title implements dashboard.Module.
func (*Module) Title() string { return "Stations" }

// FullBleed implements dashboard.Module.
func (*Module) FullBleed() bool { return true }

// DefaultSettings implements dashboard.DefaultSettingser.
func (*Module) DefaultSettings() map[string]any {
	d := defaultOptions()
	return map[string]any{"db": d.DB, "models": d.Models, "base": d.Base, "catalog": d.Catalog}
}

// Mount opens the assets store and registers the routes. It errors when the
// base is not a console station or the store cannot be opened.
func (m *Module) Mount(_ context.Context, mux *http.ServeMux, cfg dashboard.ModuleConfig) error {
	opt := m.opt
	if cfg.Settings.Kind != 0 {
		if err := cfg.Settings.Decode(&opt); err != nil {
			return fmt.Errorf("stations: settings: %w", err)
		}
	}
	if _, ok := findStation(opt.Base); !ok {
		return fmt.Errorf("stations: base %s is not a console station", opt.Base)
	}
	// assets.Open creates a missing database; report a wrong path instead.
	if _, serr := os.Stat(opt.DB); serr != nil {
		return fmt.Errorf("stations: assets db: %w", serr)
	}
	acfg := assets.DefaultConfig()
	acfg.DBPath = opt.DB
	store, err := assets.Open(acfg)
	if err != nil {
		return fmt.Errorf("stations: open assets db %s: %w", opt.DB, err)
	}
	m.store = store

	s := &server{store: store, baseID: opt.Base, modelsDir: expandHome(opt.Models), now: time.Now}
	if cat, cerr := assets.LoadUpkeepCatalog(opt.Catalog); cerr != nil {
		log.Printf("stations: upkeep catalog unavailable, using server burns only: %v", cerr)
	} else {
		s.upkeepCat = cat
	}
	mux.Handle("/", s.routes())
	return nil
}

// Close releases the assets store; it is idempotent.
func (m *Module) Close() error {
	var err error
	m.once.Do(func() {
		if m.store != nil {
			err = m.store.Close()
		}
	})
	return err
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}
