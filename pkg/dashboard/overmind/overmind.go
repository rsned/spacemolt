// Package overmind is the dashboard module serving the unified fleet ops
// dashboard: live galaxy map, per-agent cards, and fleet accounting, backed by
// the overmind status files, the knowledge DB, and market.db. The data access
// is read-only; the fleet-admin POSTs only write override sidecars.
package overmind

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/ovdash"
)

const (
	snapshotEvery    = 2 * time.Second
	accountEvery     = 30 * time.Second
	keyframeEvery    = 60 * time.Second
	staleAfter       = 60 * time.Second
	earningsWindow   = 24 * time.Hour
	assetsStaleAfter = 24 * time.Hour
)

type serverConfig struct {
	KBPath, MarketPath, StatusDir, DistDir, AssetsPath string
}

type server struct {
	cfg    serverConfig
	galaxy *ovdash.Galaxy
	hub    *ovdash.Hub

	mu   sync.RWMutex
	snap *ovdash.Snapshot
	acct ovdash.Accounting
	// assetCoverage is the last-good asset-ledger freshness read, merged
	// into each new snapshot under mu (see refresh) so a concurrent HTTP
	// read of s.snap never races the periodic refresh that updates it.
	assetCoverage []assets.CoverageRow
	// lastAcct is only ever written by refresh(), which is called
	// exclusively from the single run() goroutine (plus once synchronously
	// at startup before that goroutine is launched) — so it needs no lock.
	lastAcct time.Time
}

func newServer(ctx context.Context, cfg serverConfig) (*server, error) {
	g, err := ovdash.LoadGalaxy(ctx, cfg.KBPath)
	if err != nil {
		return nil, err
	}
	return &server{cfg: cfg, galaxy: g, hub: ovdash.NewHub()}, nil
}

// loop runs the initial refresh in the background (so Mount never blocks on
// it), then the ticker loop until ctx is cancelled.
func (s *server) loop(ctx context.Context) {
	s.refresh(ctx, time.Now())
	s.run(ctx)
}

// refresh performs one loop turn: read snapshot, diff, broadcast, and (when
// due) refresh accounting. Split out from run() so tests drive it directly.
func (s *server) refresh(ctx context.Context, now time.Time) {
	snap, err := ovdash.ReadSnapshot(s.cfg.StatusDir, s.galaxy, now, staleAfter)
	if err != nil {
		log.Printf("snapshot: %v", err)
	}
	if snap == nil {
		return
	}
	// Value of goods in flight. Read every turn (it changes on the haul
	// fleet's ~17-minute cycle) but never fatal: a market DB that is missing
	// or briefly locked leaves the figures zero rather than dropping the
	// snapshot.
	if cargo, cerr := ovdash.LoadClaimedCargo(ctx, s.cfg.MarketPath); cerr != nil {
		log.Printf("claimed cargo: %v", cerr)
	} else {
		snap.AttachClaimedCargo(cargo)
	}
	s.mu.Lock()
	prev := s.snap
	// AssetCoverage is refreshed on its own accountEvery cadence below;
	// merge the last-good read in here, under the same lock that publishes
	// s.snap, so a concurrent HTTP reader of s.snap never races the write.
	snap.AssetCoverage = s.assetCoverage
	s.snap = snap
	s.mu.Unlock()

	d := ovdash.Diff(prev, snap)
	// Keyframe must be updated before delta broadcast: a client connecting
	// between the two calls is never left with neither (it either gets the
	// fresh keyframe, or was registered for the delta).
	s.hub.SetKeyframe("snapshot", snap)
	if !d.Empty() || prev == nil {
		s.hub.Broadcast("delta", d)
	}

	if now.Sub(s.lastAcct) >= accountEvery {
		haul, freight, missions, err := ovdash.LoadEarnings(ctx, s.cfg.MarketPath, now, earningsWindow)
		if err != nil {
			log.Printf("earnings: %v", err) // keep last-good acct
		} else {
			acct := ovdash.BuildAccounting(snap, haul, freight, missions, earningsWindow)
			s.mu.Lock()
			s.acct = acct
			s.mu.Unlock()
			s.hub.Broadcast("accounting", acct)
		}
		// Only s.assetCoverage is updated here, never s.snap's fields in
		// place: once published, a *Snapshot is read by HTTP handlers
		// without holding mu for the marshal, so it must never be mutated
		// after publish. The fresh reading is picked up on the next
		// refresh's publish, a few seconds later at most.
		if coverage, err := ovdash.LoadAssetCoverage(ctx, s.cfg.AssetsPath, now, assetsStaleAfter); err != nil {
			log.Printf("asset coverage: %v", err) // keep last-good
		} else {
			s.mu.Lock()
			s.assetCoverage = coverage
			s.mu.Unlock()
		}
		s.lastAcct = now
	}
}

type fleetRole struct{ fleet, role string }

// fleetByAgent maps agent id -> live fleet membership from the current
// snapshot, so the ledger-backed roster can say which agents are running now.
func (s *server) fleetByAgent() map[string]fleetRole {
	s.mu.RLock()
	snap := s.snap
	s.mu.RUnlock()
	out := map[string]fleetRole{}
	if snap == nil {
		return out
	}
	for _, a := range snap.Agents {
		out[a.AgentID] = fleetRole{fleet: a.Fleet, role: a.Role}
	}
	for _, a := range snap.OffMap {
		out[a.AgentID] = fleetRole{fleet: a.Fleet, role: a.Role}
	}

	return out
}

func (s *server) mux() *http.ServeMux {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/overmind/systems", func(w http.ResponseWriter, _ *http.Request) {
		writeJSONResp(w, s.galaxy.Systems)
	})
	m.HandleFunc("GET /api/overmind/system/{id}/pois", func(w http.ResponseWriter, r *http.Request) {
		pois, ok := s.galaxy.SystemPOIs(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		writeJSONResp(w, pois)
	})
	m.HandleFunc("GET /api/overmind/agents", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.RLock()
		snap := s.snap
		s.mu.RUnlock()
		writeJSONResp(w, snap)
	})
	m.HandleFunc("GET /api/overmind/roster", func(w http.ResponseWriter, r *http.Request) {
		rows, err := ovdash.LoadRoster(r.Context(), s.cfg.AssetsPath, s.cfg.KBPath, time.Now(), assetsStaleAfter)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		fleets := s.fleetByAgent()
		for i := range rows {
			if f, ok := fleets[rows[i].AgentID]; ok {
				rows[i].Fleet, rows[i].Role = f.fleet, f.role
			}
		}
		writeJSONResp(w, rows)
	})
	m.HandleFunc("GET /api/overmind/agents/{id}/sheet", func(w http.ResponseWriter, r *http.Request) {
		sheet, err := ovdash.LoadSheet(r.Context(), s.cfg.AssetsPath, s.cfg.KBPath, r.PathValue("id"), time.Now(), assetsStaleAfter)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if sheet == nil {
			http.NotFound(w, r)
			return
		}
		if f, ok := s.fleetByAgent()[sheet.AgentID]; ok {
			sheet.Fleet, sheet.Role = f.fleet, f.role
		}
		writeJSONResp(w, sheet)
	})
	m.HandleFunc("GET /api/overmind/accounting", func(w http.ResponseWriter, _ *http.Request) {
		s.mu.RLock()
		acct := s.acct
		s.mu.RUnlock()
		writeJSONResp(w, acct)
	})
	// Backs the agent card's opportunity drawer. The card can only show the
	// scanner's prose clause; the figures that decide whether a run is worth
	// flying -- margin, depth vs destination absorption, and above all the jump
	// count -- live here. Jumps are derived, because the stored travel_ticks
	// and fuel_cost columns are always 0.
	m.HandleFunc("GET /api/overmind/opportunity/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			http.Error(w, "opportunity id must be numeric", http.StatusBadRequest)
			return
		}
		opp, err := ovdash.LoadOpportunity(r.Context(), s.cfg.MarketPath, s.cfg.KBPath, id)
		if errors.Is(err, ovdash.ErrOpportunityNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSONResp(w, opp)
	})
	m.HandleFunc("POST /api/overmind/fleets/{fleet}/agents/{id}/remove", func(w http.ResponseWriter, r *http.Request) {
		res, err := ovdash.AdminRemove(s.cfg.StatusDir, r.PathValue("fleet"), r.PathValue("id"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSONResp(w, res)
	})
	m.HandleFunc("POST /api/overmind/fleets/{fleet}/agents/{id}/readd", func(w http.ResponseWriter, r *http.Request) {
		res, err := ovdash.AdminReadd(s.cfg.StatusDir, r.PathValue("fleet"), r.PathValue("id"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSONResp(w, res)
	})
	m.Handle("GET /api/overmind/stream", s.hub)
	m.Handle("/", http.FileServer(http.Dir(s.cfg.DistDir)))
	return m
}

func writeJSONResp(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("encode response: %v", err)
	}
}

func (s *server) run(ctx context.Context) {
	snapTick := time.NewTicker(snapshotEvery)
	kfTick := time.NewTicker(keyframeEvery)
	defer snapTick.Stop()
	defer kfTick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.hub.CloseAll()
			return
		case now := <-snapTick.C:
			s.refresh(ctx, now)
		case <-kfTick.C:
			s.mu.RLock()
			snap := s.snap
			s.mu.RUnlock()
			if snap != nil {
				s.hub.Broadcast("snapshot", snap)
			}
		}
	}
}

// options are the module's settings; the defaults are the old
// overmind-dashboard flag defaults.
type options struct {
	KB        string `yaml:"kb"`         // knowledge DB (read-only)
	MarketDB  string `yaml:"market_db"`  // market DB (read-only)
	StatusDir string `yaml:"status_dir"` // overmind status-file directory
	Dist      string `yaml:"dist"`       // built frontend directory
	AssetsDB  string `yaml:"assets_db"`  // asset ledger (read-only; missing file is fine)
}

func defaultOptions() options {
	return options{
		KB:        "data/spacemolt-knowledge.db",
		MarketDB:  "data/market.db",
		StatusDir: "data/overmind",
		Dist:      "frontend/dist",
		AssetsDB:  "data/assets.db",
	}
}

// Module is the overmind dashboard as a launcher module.
type Module struct {
	cancel context.CancelFunc
	wg     sync.WaitGroup
	once   sync.Once
}

// New returns the overmind module.
func New() dashboard.Module { return &Module{} }

// ID implements dashboard.Module.
func (*Module) ID() string { return "overmind" }

// Title implements dashboard.Module.
func (*Module) Title() string { return "Overmind" }

// FullBleed implements dashboard.Module.
func (*Module) FullBleed() bool { return false }

// DefaultSettings implements dashboard.DefaultSettingser.
func (*Module) DefaultSettings() map[string]any {
	d := defaultOptions()
	return map[string]any{
		"kb": d.KB, "market_db": d.MarketDB, "status_dir": d.StatusDir,
		"dist": d.Dist, "assets_db": d.AssetsDB,
	}
}

// checkDistBase refuses a built frontend whose asset URLs were not built for
// base (vite --base). A missing index.html is tolerated: the module then just
// serves what it finds.
func checkDistBase(dist, base string) error {
	b, err := os.ReadFile(filepath.Join(dist, "index.html"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			log.Printf("overmind: %s/index.html missing; the page will 404 until the frontend is built", dist)
			return nil
		}
		return fmt.Errorf("overmind: read %s/index.html: %w", dist, err)
	}
	if !strings.Contains(string(b), base+"assets/") {
		return fmt.Errorf("overmind: frontend/dist built for a different base (index.html lacks %sassets/); run cd frontend && npm run build", base)
	}
	return nil
}

// Mount loads the galaxy, registers the routes and starts the refresh loop in
// the background; the loop (and every SSE client) stops when ctx is cancelled
// or the module is closed.
func (m *Module) Mount(ctx context.Context, mux *http.ServeMux, cfg dashboard.ModuleConfig) error {
	opt := defaultOptions()
	if cfg.Settings.Kind != 0 {
		if err := cfg.Settings.Decode(&opt); err != nil {
			return fmt.Errorf("overmind: settings: %w", err)
		}
	}
	if err := checkDistBase(opt.Dist, cfg.Base); err != nil {
		return err
	}
	srv, err := newServer(ctx, serverConfig{
		KBPath: opt.KB, MarketPath: opt.MarketDB, StatusDir: opt.StatusDir,
		DistDir: opt.Dist, AssetsPath: opt.AssetsDB,
	})
	if err != nil {
		return fmt.Errorf("overmind: %w", err)
	}
	mux.Handle("/", srv.mux())

	wctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		srv.loop(wctx)
	}()
	log.Printf("overmind: %d systems loaded", len(srv.galaxy.Systems))
	return nil
}

// Close stops the refresh loop and waits for it; it is idempotent.
func (m *Module) Close() error {
	m.once.Do(func() {
		if m.cancel != nil {
			m.cancel()
		}
		m.wg.Wait()
	})
	return nil
}
