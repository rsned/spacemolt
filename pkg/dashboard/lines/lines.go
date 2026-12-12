// Package lines is the dashboard module serving a read-only SCADA-style view
// of every CRFT production, upkeep and sales line, derived on each rebuild
// from the agents' schedules, the fleet yamls, the knowledge DB and our asks:
// a board grouped by station and category, a per-line node/edge diagram, and
// a JSON API. data/overmind/line-overrides.yaml holds thresholds and per-line
// renames; it never adds structure.
//
// It opens the knowledge DB, assets.db and market.db read-only, reads the
// fleet yamls, status files and per-agent outcome/queue files, and never
// writes anything. Each request reuses a cached evaluation no older than half
// the refresh interval.
package lines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/linedash"
	"github.com/rsned/spacemolt/pkg/outcomes"
)

type options struct {
	overrides, overmindDir, agentsDir, assetsDB, marketDB string
	kbDB, facilityCatalog, faction, deferFleets           string
	refresh                                               int
}

// server holds the long-lived DB handles and the cached evaluation.
type server struct {
	opt    options
	logger *log.Logger

	buildMu   sync.Mutex // serialises builds and guards the handles below
	tanks     *linedash.Tanks
	events    *linedash.Events
	market    *linedash.Market
	lastLines []linedash.Line // last good derivation, kept when reference data fails to load

	mu       sync.RWMutex
	reports  []linedash.LineReport
	warnings []string // board-level: overrides, capture cadence, derivation problems
	spikes   []linedash.SpikeView
	builtAt  time.Time

	buildFn   func(context.Context) ([]linedash.LineReport, []string) // test seam; defaults to build
	firstDone chan struct{}                                           // closed when the module's first build returns
}

// defaultOptions are the live data paths, relative to the directory the
// dashboard runs from.
func defaultOptions() options {
	return options{
		overrides:       "data/overmind/line-overrides.yaml",
		kbDB:            "data/spacemolt-knowledge.db",
		facilityCatalog: "data/game-api/latest/catalog_facilities.json",
		faction:         "CRFT",
		deferFleets:     "mb,haul",
		overmindDir:     "data/overmind",
		agentsDir:       "data/agents",
		assetsDB:        "data/assets.db",
		marketDB:        "data/market.db",
		refresh:         60,
	}
}

// settings is the yaml form of options; keys mirror the old line-dashboard
// flags (hyphens become underscores).
type settings struct {
	Overrides       string `yaml:"overrides"`
	KBDB            string `yaml:"kb_db"`
	FacilityCatalog string `yaml:"facility_catalog"`
	Faction         string `yaml:"faction"`
	DeferFleets     string `yaml:"defer_fleets"`
	OvermindDir     string `yaml:"overmind_dir"`
	AgentsDir       string `yaml:"agents_dir"`
	AssetsDB        string `yaml:"assets_db"`
	MarketDB        string `yaml:"market_db"`
	Refresh         int    `yaml:"refresh"`
}

func (o options) settings() settings {
	return settings{
		Overrides: o.overrides, KBDB: o.kbDB, FacilityCatalog: o.facilityCatalog,
		Faction: o.faction, DeferFleets: o.deferFleets, OvermindDir: o.overmindDir,
		AgentsDir: o.agentsDir, AssetsDB: o.assetsDB, MarketDB: o.marketDB, Refresh: o.refresh,
	}
}

func (st settings) options() options {
	return options{
		overrides: st.Overrides, kbDB: st.KBDB, facilityCatalog: st.FacilityCatalog,
		faction: st.Faction, deferFleets: st.DeferFleets, overmindDir: st.OvermindDir,
		agentsDir: st.AgentsDir, assetsDB: st.AssetsDB, marketDB: st.MarketDB, refresh: st.Refresh,
	}
}

// DefaultSettings implements dashboard.DefaultSettingser with the old
// line-dashboard flag defaults.
func (*Module) DefaultSettings() map[string]any {
	d := defaultOptions().settings()
	return map[string]any{
		"overrides": d.Overrides, "kb_db": d.KBDB, "facility_catalog": d.FacilityCatalog,
		"faction": d.Faction, "defer_fleets": d.DeferFleets, "overmind_dir": d.OvermindDir,
		"agents_dir": d.AgentsDir, "assets_db": d.AssetsDB, "market_db": d.MarketDB,
		"refresh": d.Refresh,
	}
}

func newServer(opt options) *server {
	return &server{opt: opt, logger: log.New(log.Writer(), "[lines] ", log.LstdFlags), firstDone: make(chan struct{})}
}

// Module is the lines dashboard as a launcher module.
type Module struct {
	s      *server
	cancel context.CancelFunc
	wg     sync.WaitGroup
	once   sync.Once
}

// New returns the lines module.
func New() dashboard.Module { return &Module{s: newServer(defaultOptions())} }

// ID implements dashboard.Module.
func (*Module) ID() string { return "lines" }

// Title implements dashboard.Module.
func (*Module) Title() string { return "Lines" }

// FullBleed implements dashboard.Module.
func (*Module) FullBleed() bool { return false }

// Mount registers the routes and starts the first build in the background;
// handlers answer "warming up" until it lands.
func (m *Module) Mount(ctx context.Context, mux *http.ServeMux, cfg dashboard.ModuleConfig) error {
	s := m.s
	if cfg.Settings.Kind != 0 {
		st := s.opt.settings()
		if err := cfg.Settings.Decode(&st); err != nil {
			return fmt.Errorf("lines: settings: %w", err)
		}
		s.opt = st.options()
	}
	mux.HandleFunc("GET /{$}", s.handleBoard)
	mux.HandleFunc("GET /line/{id}", s.handleLine)
	mux.HandleFunc("GET /api/lines.json", s.handleLinesJSON)
	mux.HandleFunc("GET /api/line/{file}", s.handleLineJSON)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})

	wctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(s.firstDone)
		n := len(s.build1(wctx, true))
		s.logger.Printf("serving %d lines", n)
	}()

	return nil
}

// Close stops the background build and releases the database handles.
func (m *Module) Close() error {
	m.once.Do(func() {
		if m.cancel != nil {
			m.cancel()
		}
		m.wg.Wait()
		m.s.closeHandles()
	})

	return nil
}

// warmed reports whether the first build has landed.
func (s *server) warmed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return !s.builtAt.IsZero()
}

// warming answers a request made before the first build lands. It reports
// whether it did.
func (s *server) warming(w http.ResponseWriter, api bool) bool {
	if s.warmed() {
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(warmRetrySeconds))
	w.Header().Set("Cache-Control", "no-store")
	if api {
		http.Error(w, "warming up", http.StatusServiceUnavailable)

		return true
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="` + strconv.Itoa(warmRetrySeconds) +
		`"><title>Lines</title><script src="/_shell/nav.js"></script>` +
		`<body style="font:14px system-ui;background:#12151b;color:#d8dee9;padding:48px 16px"><p>Lines are warming up; this page reloads itself.</p>`))

	return true
}

// warmRetrySeconds is the Retry-After and meta-refresh delay while warming.
const warmRetrySeconds = 3

// current returns the cached reports, rebuilding them when they are older
// than refresh/2 seconds. force rebuilds regardless of age (the page's
// Refresh link and a ?refresh=1 query); a forced rebuild still serialises
// on buildMu, so two operators clicking at once build once.
func (s *server) current(ctx context.Context, force bool) []linedash.LineReport {
	return s.build1(context.WithoutCancel(ctx), force)
}

// build1 is current with ctx used as given: the warm-up build passes the
// module ctx so shutdown interrupts it.
func (s *server) build1(ctx context.Context, force bool) []linedash.LineReport {
	maxAge := time.Duration(s.opt.refresh) * time.Second / 2
	s.mu.RLock()
	reports, builtAt := s.reports, s.builtAt
	s.mu.RUnlock()
	if !force && !builtAt.IsZero() && time.Since(builtAt) < maxAge {
		return reports
	}

	s.buildMu.Lock()
	defer s.buildMu.Unlock()
	s.mu.RLock()
	reports, builtAt = s.reports, s.builtAt
	s.mu.RUnlock()
	if !force && !builtAt.IsZero() && time.Since(builtAt) < maxAge {
		return reports // another request rebuilt while we waited
	}
	// current detaches request builds from the client: the result is cached
	// for every viewer, so a disconnect must not fail its queries.
	bctx, cancel := context.WithTimeout(ctx, game.SleepLong)
	defer cancel()
	buildFn := s.build
	if s.buildFn != nil {
		buildFn = s.buildFn
	}
	reports, warnings := buildFn(bctx)
	spikes, spikeWarn := s.readSpikes(bctx)
	if spikeWarn != "" {
		warnings = append(warnings, spikeWarn)
	}
	s.mu.Lock()
	s.reports, s.warnings, s.spikes, s.builtAt = reports, warnings, spikes, time.Now()
	s.mu.Unlock()

	return reports
}

// readSpikes reads the active market spikes. Callers hold buildMu. A read
// error becomes a board warning; the board still renders without the section.
func (s *server) readSpikes(ctx context.Context) ([]linedash.SpikeView, string) {
	if s.market == nil {
		return nil, ""
	}
	spikes, err := s.market.Spikes(ctx)
	if err != nil {
		msg := "market.db spikes: " + oneLine(err)
		s.logger.Printf("%s", msg)

		return nil, msg
	}

	return spikes, ""
}

// build derives every line and evaluates it. Callers hold buildMu; build
// always returns something to render. Source problems that affect
// every line are appended to each report's StaleSources (so a line never looks
// healthy on a missing source); overrides, cadence and derivation problems are
// returned as board warnings.
func (s *server) build(ctx context.Context) ([]linedash.LineReport, []string) {
	now := time.Now().UTC()
	var global, warnings []string
	warn := func(source string, err error) {
		msg := source + ": " + oneLine(err)
		s.logger.Printf("%s", msg)
		if !slices.Contains(global, msg) {
			global = append(global, msg)
		}
	}
	placeholder := func(name string) []linedash.LineReport {
		return []linedash.LineReport{{
			ID: "lines", Name: name, State: linedash.StateUnknown,
			StaleSources: global, GeneratedAt: now,
		}}
	}

	ov, err := linedash.LoadOverrides(s.opt.overrides)
	if err != nil {
		warn("line overrides (using defaults)", err)
	}
	s.openHandles(ctx, warn)
	roster, err := linedash.LoadRoster(s.opt.overmindDir)
	if err != nil {
		warn("fleet yamls", err)
	}
	if len(roster) == 0 {
		warn("overmind-dir", errors.New("no fleet yamls found"))
	}
	live, err := linedash.LoadLive(s.opt.overmindDir)
	if err != nil {
		warn("status files", err)
	}
	if len(live) == 0 {
		warn("overmind-dir", errors.New("no status files found"))
	}
	sched, err := linedash.LoadSchedules(s.opt.agentsDir)
	if err != nil {
		warnings = append(warnings, "schedules: "+oneLine(err))
	}

	var ref linedash.RefData
	lines := s.lastLines
	factionID, ferr := linedash.LookupFactionID(ctx, s.opt.assetsDB, s.opt.faction)
	if ferr != nil {
		warn("faction id", ferr)
	} else if ref, err = linedash.LoadRefData(ctx, s.opt.kbDB, s.opt.facilityCatalog, factionID); err != nil {
		warn("reference data (showing last good lines)", err)
	} else {
		var listings []linedash.Listing
		if s.market != nil {
			if listings, err = s.market.OurListings(ctx, now.Add(-time.Hour)); err != nil {
				warn("market.db listings", err)
			}
		}
		var poster func(station, item string) string
		if s.events != nil {
			if posters, perr := s.events.OrderPosters(ctx, now.Add(-orderPosterWindow)); perr != nil {
				warn("assets.db order posters", perr)
			} else {
				same := func(a, b string) bool {
					sa, okA := ref.Station(a)
					sb, okB := ref.Station(b)
					return okA && okB && sa.BaseID == sb.BaseID
				}
				poster = func(station, item string) string { return posters.PosterOf(station, item, same) }
			}
		}
		deferred := strings.Split(s.opt.deferFleets, ",")
		lines = linedash.Derive(linedash.DeriveInputs{
			Roster: roster, Schedules: sched, Ref: ref, Listings: attributeListingsBy(listings, roster, ref, deferred, poster),
			FactionTag: s.opt.faction, DeferFleets: deferred,
		})
		s.lastLines = lines
	}
	if lines == nil {
		return placeholder("no lines derived"), warnings
	}
	lines, ow := linedash.ApplyOverrides(lines, ov)
	warnings = append(warnings, ow...)
	warnings = append(warnings, linedash.CadenceWarnings(lines, sched)...)

	same := func(a, b string) bool {
		sa, okA := ref.Station(a)
		sb, okB := ref.Station(b)
		if okA && okB {
			return sa.BaseID == sb.BaseID
		}
		return a == b
	}
	reports := make([]linedash.LineReport, 0, len(lines))
	for _, line := range lines {
		in := linedash.Inputs{
			Now: now, Cfg: ov.Thresholds, Roster: roster, Live: live,
			Tanks:       map[string][]linedash.TankLevel{},
			Demand:      map[string]linedash.Demand{},
			Asks:        map[string]*linedash.OurAsk{},
			Outcomes:    map[string]map[string]outcomes.Outcome{},
			Queues:      map[string]linedash.CraftQueue{},
			SameStation: same,
		}
		var local []string
		lwarn := func(source string, err error) {
			msg := source + ": " + oneLine(err)
			s.logger.Printf("line %s: %s", line.ID, msg)
			if !slices.Contains(local, msg) {
				local = append(local, msg)
			}
		}
		s.loadLineInputs(ctx, line, &in, sched, lwarn)
		r := linedash.Evaluate(line, in)
		r.StaleSources = append(r.StaleSources, global...)
		r.StaleSources = append(r.StaleSources, local...)
		linedash.Layout(&r)
		reports = append(reports, r)
	}
	if len(reports) == 0 {
		return placeholder("no lines derived"), warnings
	}

	return reports, warnings
}

// orderPosterWindow is how far back the action log is read to find who posted
// each of our asks; long-lived leftover asks run for weeks.
const orderPosterWindow = 30 * 24 * time.Hour

// attributeListings gives each of our asks the first non-deferred agent
// pinned to its station, so the sell node reads that agent's shop state. A
// station whose only pinned agents are in a deferred fleet (the marketbots'
// shops) is dropped with its asks; one with no pinned agent of ours is a
// faction sell order and keeps an empty agent.
func attributeListings(ls []linedash.Listing, roster map[string]linedash.RosterEntry, ref linedash.RefData, deferFleets []string) []linedash.Listing {
	return attributeListingsBy(ls, roster, ref, deferFleets, nil)
}

// attributeListingsBy credits each ask to the agent that posted it (poster,
// from the action log) when that is known: a poster in a deferred fleet --
// hauler leftovers, marketbot shops -- takes the ask off the board. Asks with
// no known poster fall back to the station rule of attributeListings.
func attributeListingsBy(ls []linedash.Listing, roster map[string]linedash.RosterEntry, ref linedash.RefData,
	deferFleets []string, poster func(station, item string) string) []linedash.Listing {
	var unposted []linedash.Listing
	out := make([]linedash.Listing, 0, len(ls))
	for _, l := range ls {
		p := ""
		if poster != nil {
			p = poster(l.StationID, l.Item)
		}
		if p == "" {
			unposted = append(unposted, l)
			continue
		}
		if slices.Contains(deferFleets, roster[p].Fleet) {
			continue
		}
		l.Agent = p
		out = append(out, l)
	}
	return append(out, attributeByStation(unposted, roster, ref, deferFleets)...)
}

// attributeByStation gives each ask the first non-deferred agent pinned to its
// station (see attributeListings).
func attributeByStation(ls []linedash.Listing, roster map[string]linedash.RosterEntry, ref linedash.RefData, deferFleets []string) []linedash.Listing {
	agents := make([]string, 0, len(roster))
	for a := range roster {
		agents = append(agents, a)
	}
	slices.Sort(agents)
	out := make([]linedash.Listing, 0, len(ls))
	for _, l := range ls {
		st, ok := ref.Station(l.StationID)
		if !ok {
			continue
		}
		deferredOnly := false
		for _, a := range agents {
			e := roster[a]
			pin, pinned := ref.Station(e.Station)
			if e.Removed || e.Station == "" || !pinned || pin.BaseID != st.BaseID {
				continue
			}
			if slices.Contains(deferFleets, e.Fleet) {
				deferredOnly = l.Agent == ""
				continue
			}
			l.Agent, deferredOnly = a, false
			break
		}
		if !deferredOnly {
			out = append(out, l)
		}
	}
	return out
}

func (s *server) loadLineInputs(ctx context.Context, line linedash.Line, in *linedash.Inputs, sched map[string][]linedash.Task, warn func(string, error)) {
	agents := linedash.AgentsOf(line)
	if s.tanks != nil {
		for _, n := range line.Nodes {
			if len(n.Holders) == 0 {
				continue
			}
			levels, err := s.tanks.Levels(ctx, n)
			if err != nil {
				warn("assets.db", err)

				continue
			}
			in.Tanks[n.ID] = levels
		}
	}
	if s.events != nil {
		evs, err := s.events.Window(ctx, agents, in.Now.Add(-eventWindow(in.Cfg)))
		if err != nil {
			warn("assets.db action log", err)
		}
		in.Events = evs
		cursors, err := s.events.CursorAges(ctx, agents)
		if err != nil {
			warn("assets.db cursors", err)
		}
		in.Cursors = cursors
	}
	for _, a := range agents {
		dir := filepath.Join(s.opt.agentsDir, a)
		if o, err := outcomes.Load(dir); err != nil {
			warn("task outcomes", err)
		} else if len(o) > 0 {
			in.Outcomes[a] = linedash.CurrentOutcomes(o, sched[a]) // a reused task id must not inherit the old task's failure
		}
		if q, err := linedash.LoadCraftQueue(dir); err != nil {
			warn("craft queue", err)
		} else if !q.CapturedAt.IsZero() {
			in.Queues[a] = q
		}
	}
	if s.market != nil {
		for _, n := range line.Nodes {
			if n.Type != linedash.NodeSell {
				continue
			}
			item := linedash.SellItem(n, line.OutputItem)
			d, err := s.market.Demand(ctx, n.Station, item)
			if err != nil {
				warn("market.db", err)
			} else {
				in.Demand[n.ID] = d
			}
			askers := n.Agents
			if len(askers) == 0 {
				askers = []string{""} // a faction sell order: the exchange row alone
			}
			for _, a := range askers {
				ask, ok, err := s.market.OurAsk(ctx, a, n.Station, item)
				if err != nil {
					warn("market.db", err)

					continue
				}
				if ok {
					in.Asks[n.ID] = &ask

					break
				}
			}
		}
	}
}

// eventWindow is the longest look-back any rule needs.
func eventWindow(t linedash.Thresholds) time.Duration {
	return max(t.RateWindow, t.HaulWindow, t.MineWindow, t.CraftWindow, t.SellWindow, t.SellStale)
}

// openHandles opens any DB handle not yet open; a failure is reported and
// retried on the next build.
func (s *server) openHandles(ctx context.Context, warn func(string, error)) {
	var err error
	if s.tanks == nil {
		if s.tanks, err = linedash.OpenTanks(ctx, s.opt.assetsDB); err != nil {
			s.tanks = nil
			warn("assets.db", err)
		}
	}
	if s.events == nil {
		if s.events, err = linedash.OpenEvents(ctx, s.opt.assetsDB); err != nil {
			s.events = nil
			warn("assets.db action log", err)
		}
	}
	if s.market == nil {
		if s.market, err = linedash.OpenMarket(ctx, s.opt.marketDB, s.opt.agentsDir); err != nil {
			s.market = nil
			warn("market.db", err)
		}
	}
}

func (s *server) closeHandles() {
	s.buildMu.Lock()
	defer s.buildMu.Unlock()
	closeOne := func(name string, closeFn func() error) {
		if err := closeFn(); err != nil {
			s.logger.Printf("close %s: %v", name, err)
		}
	}
	if s.tanks != nil {
		closeOne("assets.db", s.tanks.Close)
	}
	if s.events != nil {
		closeOne("assets.db action log", s.events.Close)
	}
	if s.market != nil {
		closeOne("market.db", s.market.Close)
	}
}

func oneLine(err error) string {
	return strings.ReplaceAll(err.Error(), "\n", "; ")
}

// forced reports whether the request asks for a rebuild (?refresh=1).
func forced(r *http.Request) bool { return r.URL.Query().Has("refresh") }

func (s *server) find(ctx context.Context, id string, force bool) (linedash.LineReport, bool) {
	for _, r := range s.current(ctx, force) {
		if r.ID == id {
			return r, true
		}
	}

	return linedash.LineReport{}, false
}

func (s *server) handleBoard(w http.ResponseWriter, r *http.Request) {
	if s.warming(w, false) {
		return
	}
	reports := s.current(r.Context(), forced(r))
	s.mu.RLock()
	warnings, spikes := s.warnings, s.spikes
	s.mu.RUnlock()
	page, err := linedash.RenderBoard(reports, warnings, spikes, s.opt.refresh)
	s.writeHTML(w, page, err)
}

func (s *server) handleLine(w http.ResponseWriter, r *http.Request) {
	if s.warming(w, false) {
		return
	}
	rep, ok := s.find(r.Context(), r.PathValue("id"), forced(r))
	if !ok {
		http.NotFound(w, r)

		return
	}
	page, err := linedash.RenderLine(rep, s.opt.refresh)
	s.writeHTML(w, page, err)
}

func (s *server) handleLinesJSON(w http.ResponseWriter, r *http.Request) {
	if s.warming(w, true) {
		return
	}
	s.writeJSON(w, s.current(r.Context(), forced(r)))
}

func (s *server) handleLineJSON(w http.ResponseWriter, r *http.Request) {
	if s.warming(w, true) {
		return
	}
	id, ok := strings.CutSuffix(r.PathValue("file"), ".json")
	if !ok {
		http.NotFound(w, r)

		return
	}
	rep, found := s.find(r.Context(), id, forced(r))
	if !found {
		http.NotFound(w, r)

		return
	}
	s.writeJSON(w, rep)
}

func (s *server) writeHTML(w http.ResponseWriter, page []byte, err error) {
	if err != nil {
		s.logger.Printf("render: %v", err)
		http.Error(w, "render failed", http.StatusInternalServerError)

		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write(page); err != nil {
		s.logger.Printf("write response: %v", err)
	}
}

func (s *server) writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		s.logger.Printf("write json: %v", err)
	}
}
