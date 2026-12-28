// Package pnl is the read-only P&L dashboard module: it serves the weekly
// profit-and-loss statement of the pnl ledger as JSON and draws the page.
package pnl

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	_ "modernc.org/sqlite" // database/sql driver

	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/pnl"
)

//go:embed web
var webFS embed.FS

const (
	dayLayout      = "2006-01-02"
	weeklyPoints   = 26
	dailyPoints    = 60
	staleAfter     = 36 * time.Hour
	noLedgerMsg    = "no ledger yet: run bin/pnl-roll --once"
	noteBackfilled = "backfilled: no treasury history, today's fleet and faction assignments"
	factionNone    = "none"
)

// statementFile is the name of a frozen statement file.
var statementFile = regexp.MustCompile(`^\d{4}-W\d{2}(-[A-Za-z0-9]+)?\.(html|json)$`)

type options struct {
	PnlDB         string            `yaml:"pnl_db"`
	AssetsDB      string            `yaml:"assets_db"`
	MarketDB      string            `yaml:"market_db"`
	KBDB          string            `yaml:"kb_db"`
	Statements    string            `yaml:"statements"`
	Cache         int               `yaml:"cache"` // seconds a response is reused
	TradingFleets []string          `yaml:"trading_fleets"`
	CostCenters   []string          `yaml:"cost_centers"`
	FleetNames    map[string]string `yaml:"fleet_names"`
}

func defaultOptions() options {
	return options{
		PnlDB: "data/pnl.db", AssetsDB: "data/assets.db", MarketDB: "data/market.db",
		KBDB: "data/spacemolt-knowledge.db", Statements: "data/pnl/statements", Cache: 300,
		TradingFleets: []string{"haul", "mb"}, CostCenters: []string{"mining", "crft-mining", "craft", "route"},
		FleetNames: map[string]string{},
	}
}

type cached struct {
	body  []byte
	built time.Time
}

// Module is the P&L page as a launcher module.
type Module struct {
	opt    options
	assets *sql.DB
	market *sql.DB // nil when the file is missing: the memo shows units only
	kb     *sql.DB // likewise
	now    func() time.Time
	once   sync.Once

	stMu sync.Mutex
	st   *pnl.Store // opened on the first request that finds the file

	mu    sync.Mutex
	cache map[string]cached // by route and query
}

// New returns the P&L module.
func New() dashboard.Module { return &Module{opt: defaultOptions(), now: time.Now} }

// ID implements dashboard.Module.
func (*Module) ID() string { return "pnl" }

// Title implements dashboard.Module.
func (*Module) Title() string { return "P&L" }

// FullBleed implements dashboard.Module.
func (*Module) FullBleed() bool { return false }

// DefaultSettings implements dashboard.DefaultSettingser.
func (*Module) DefaultSettings() map[string]any {
	d := defaultOptions()
	return map[string]any{
		"pnl_db": d.PnlDB, "assets_db": d.AssetsDB, "market_db": d.MarketDB, "kb_db": d.KBDB,
		"statements": d.Statements, "cache": d.Cache, "trading_fleets": d.TradingFleets,
		"cost_centers": d.CostCenters, "fleet_names": d.FleetNames,
	}
}

// Mount opens the databases read-only and registers the routes. A missing
// ledger is not an error: every API answers 503 until the file appears.
func (m *Module) Mount(_ context.Context, mux *http.ServeMux, cfg dashboard.ModuleConfig) error {
	opt := m.opt
	if cfg.Settings.Kind != 0 {
		if err := cfg.Settings.Decode(&opt); err != nil {
			return fmt.Errorf("pnl: settings: %w", err)
		}
	}
	web, err := fs.Sub(webFS, "web")
	if err != nil {
		return fmt.Errorf("pnl: embed: %w", err)
	}
	assets, err := openRO(opt.AssetsDB)
	if err != nil {
		return fmt.Errorf("pnl: assets db: %w", err)
	}
	market, err := openOptional(opt.MarketDB)
	if err != nil {
		_ = assets.Close()
		return fmt.Errorf("pnl: market db: %w", err)
	}
	kb, err := openOptional(opt.KBDB)
	if err != nil {
		_ = assets.Close()
		if market != nil {
			_ = market.Close()
		}
		return fmt.Errorf("pnl: kb db: %w", err)
	}
	m.opt, m.assets, m.market, m.kb, m.cache = opt, assets, market, kb, map[string]cached{}

	for _, f := range []string{"pnl.js", "pnl.css", "charts.js"} {
		mux.HandleFunc("GET /"+f, func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, web, f) })
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, web, "index.html") })
	mux.HandleFunc("GET /api/meta", m.api(m.meta))
	mux.HandleFunc("GET /api/statement", m.api(m.statement))
	mux.HandleFunc("GET /api/runrate", m.api(m.runrate))
	mux.HandleFunc("GET /api/trend", m.api(m.trend))
	mux.HandleFunc("GET /statements/{file}", m.handleStatementFile)
	return nil
}

// badRequest is a client error whose text is the plain-text 400 body.
type badRequest string

func (b badRequest) Error() string { return string(b) }

var errNoLedger = errors.New(noLedgerMsg)

// api wraps a JSON handler with the ledger check, the cache and error codes.
func (m *Module) api(h func(context.Context, *pnl.Store, url.Values) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Path + "?" + r.URL.Query().Encode()
		now := m.now()
		m.mu.Lock()
		c, ok := m.cache[key]
		m.mu.Unlock()
		if !ok || now.Sub(c.built) >= time.Duration(m.opt.Cache)*time.Second {
			body, err := m.build(r.Context(), h, r.URL.Query())
			var bad badRequest
			switch {
			case errors.As(err, &bad):
				http.Error(w, bad.Error(), http.StatusBadRequest)
				return
			case errors.Is(err, errNoLedger):
				http.Error(w, noLedgerMsg, http.StatusServiceUnavailable)
				return
			case err != nil:
				log.Printf("pnl: %s: %v", key, err)
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			c = cached{body: body, built: now}
			m.mu.Lock()
			m.cache[key] = c
			m.mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(c.body)
	}
}

func (m *Module) build(ctx context.Context, h func(context.Context, *pnl.Store, url.Values) (any, error), q url.Values) ([]byte, error) {
	st, err := m.store()
	if err != nil {
		return nil, err
	}
	v, err := h(ctx, st, q)
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// store returns the ledger, opening it on the first call that finds the file.
func (m *Module) store() (*pnl.Store, error) {
	m.stMu.Lock()
	defer m.stMu.Unlock()
	if m.st != nil {
		return m.st, nil
	}
	st, err := pnl.OpenReadOnly(m.opt.PnlDB)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNoLedger
	}
	if err != nil {
		return nil, fmt.Errorf("open ledger: %w", err)
	}
	m.st = st
	return st, nil
}

type weekInfo struct {
	ID          string `json:"id"`
	From        string `json:"from"`
	To          string `json:"to"` // exclusive
	Frozen      bool   `json:"frozen"`
	Provisional bool   `json:"provisional"`
}

type factionInfo struct {
	ID   string `json:"id"` // "" = all factions, "none" = No faction
	Tag  string `json:"tag"`
	Name string `json:"name,omitempty"`
}

type metaResponse struct {
	Weeks        []weekInfo    `json:"weeks"`
	Factions     []factionInfo `json:"factions"`
	LastDay      string        `json:"last_day"`
	Stale        bool          `json:"stale"`
	Unclassified int           `json:"unclassified"`
	RulesVersion int           `json:"rules_version"`
}

func (m *Module) meta(ctx context.Context, st *pnl.Store, _ url.Values) (any, error) {
	state, err := st.State(ctx)
	if err != nil {
		return nil, err
	}
	now := m.now()
	resp := metaResponse{LastDay: state.LastDay, RulesVersion: state.RulesVersion}
	if last, perr := time.Parse(dayLayout, state.LastDay); perr != nil || now.Sub(last.AddDate(0, 0, 1)) > staleAfter {
		resp.Stale = true // last_day is the last complete day: measure from its end
	}
	first, err := firstWeek(ctx, st, now)
	if err != nil {
		return nil, err
	}
	for w := pnl.WeekStart(now); !w.Before(first); w = w.AddDate(0, 0, -7) {
		id := pnl.WeekID(w)
		_, serr := os.Stat(filepath.Join(m.opt.Statements, id+".json"))
		frozen := serr == nil
		resp.Weeks = append(resp.Weeks, weekInfo{ID: id, From: w.Format(dayLayout),
			To: w.AddDate(0, 0, 7).Format(dayLayout), Frozen: frozen, Provisional: !frozen})
	}

	factions, err := pnl.Factions(ctx, st)
	if err != nil {
		return nil, err
	}
	tags, names, err := m.factionNames(ctx)
	if err != nil {
		return nil, err
	}
	resp.Factions = append(resp.Factions, factionInfo{ID: "", Tag: "All"})
	for _, f := range factions {
		if f == "" {
			continue
		}
		fi := factionInfo{ID: f, Tag: tags[f], Name: names[f]}
		if fi.Tag == "" {
			fi.Tag = f
		}
		resp.Factions = append(resp.Factions, fi)
	}
	resp.Factions = append(resp.Factions, factionInfo{ID: factionNone, Tag: "No faction"})

	err = st.DB().QueryRowContext(ctx, "SELECT COALESCE(SUM(events), 0) FROM ledger WHERE bucket = ?",
		pnl.BucketUnclassified).Scan(&resp.Unclassified)
	return resp, err
}

// firstWeek is the Monday of the first ledger day; the current week when the
// ledger is empty.
func firstWeek(ctx context.Context, st *pnl.Store, now time.Time) (time.Time, error) {
	var first sql.NullString
	if err := st.DB().QueryRowContext(ctx, "SELECT MIN(day) FROM ledger").Scan(&first); err != nil {
		return time.Time{}, err
	}
	if !first.Valid {
		return pnl.WeekStart(now), nil
	}
	d, err := time.Parse(dayLayout, first.String)
	if err != nil {
		return time.Time{}, fmt.Errorf("first ledger day %q: %w", first.String, err)
	}
	return pnl.WeekStart(d), nil
}

// factionNames returns faction id -> tag (pnl.FactionTags) and id -> name.
func (m *Module) factionNames(ctx context.Context) (tags, names map[string]string, err error) {
	tags, err = pnl.FactionTags(ctx, m.assets)
	if err != nil {
		return nil, nil, err
	}
	names = map[string]string{}
	rows, err := m.assets.QueryContext(ctx, "SELECT faction_id, name FROM faction_profile")
	if err != nil {
		return nil, nil, fmt.Errorf("read faction names: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name); err != nil {
			return nil, nil, err
		}
		names[id] = name
	}
	return tags, names, rows.Err()
}

// scope parses the faction parameter: "" is all factions, "none" the No
// faction group, anything else must be a faction in the ledger.
func scope(ctx context.Context, st *pnl.Store, v string) (pnl.Scope, error) {
	switch v {
	case "":
		return pnl.Scope{All: true}, nil
	case factionNone:
		return pnl.Scope{FactionID: ""}, nil
	}
	factions, err := pnl.Factions(ctx, st)
	if err != nil {
		return pnl.Scope{}, err
	}
	i := sort.SearchStrings(factions, v)
	if i == len(factions) || factions[i] != v {
		return pnl.Scope{}, badRequest(fmt.Sprintf("unknown faction %q", v))
	}
	return pnl.Scope{FactionID: v}, nil
}

// week parses the week parameter: a week id from the first ledger week to the
// current week.
func (m *Module) week(ctx context.Context, st *pnl.Store, id string) (time.Time, error) {
	mon, err := pnl.ParseWeekID(id)
	if err != nil {
		return time.Time{}, badRequest(fmt.Sprintf("unknown week %q: want YYYY-Www", id))
	}
	now := m.now()
	first, err := firstWeek(ctx, st, now)
	if err != nil {
		return time.Time{}, err
	}
	if mon.Before(first) || mon.After(pnl.WeekStart(now)) {
		return time.Time{}, badRequest(fmt.Sprintf("unknown week %q: the ledger runs from %s to %s",
			id, pnl.WeekID(first), pnl.WeekID(now)))
	}
	return mon, nil
}

func (m *Module) config(ctx context.Context) (pnl.Config, error) {
	tags, err := pnl.FactionTags(ctx, m.assets)
	if err != nil {
		return pnl.Config{}, err
	}
	return pnl.Config{TradingFleets: m.opt.TradingFleets, CostCenters: m.opt.CostCenters,
		FleetNames: m.opt.FleetNames, FactionTags: tags}, nil
}

func (m *Module) statement(ctx context.Context, st *pnl.Store, q url.Values) (any, error) {
	sc, err := scope(ctx, st, q.Get("faction"))
	if err != nil {
		return nil, err
	}
	mon, err := m.week(ctx, st, q.Get("week"))
	if err != nil {
		return nil, err
	}
	cfg, err := m.config(ctx)
	if err != nil {
		return nil, err
	}
	state, err := st.State(ctx)
	if err != nil {
		return nil, err
	}
	cur, err := m.weekStatement(ctx, st, cfg, state, sc, mon, true)
	if err != nil {
		return nil, err
	}
	prev, err := m.weekStatement(ctx, st, cfg, state, sc, mon.AddDate(0, 0, -7), false)
	if err != nil {
		return nil, err
	}
	return map[string]pnl.Statement{"statement": cur, "previous": prev}, nil
}

// weekStatement serves a frozen week from its file and builds any other week
// from the ledger, marked provisional. withMemo adds the purchases-avoided memo
// to a built week (the previous week feeds only the tile deltas).
func (m *Module) weekStatement(ctx context.Context, st *pnl.Store, cfg pnl.Config, state pnl.State,
	sc pnl.Scope, mon time.Time, withMemo bool) (pnl.Statement, error) {
	fz, ok, err := pnl.LoadFrozen(m.opt.Statements, pnl.WeekID(mon))
	if err != nil {
		return pnl.Statement{}, err
	}
	if ok {
		s, found := fz.Global, true
		if !sc.All {
			s, found = fz.Factions[sc.FactionID]
		}
		if found {
			s.Provisional = false
			return s, nil
		}
	}
	from, to := mon, mon.AddDate(0, 0, 7)
	s, err := pnl.Build(ctx, st, cfg, sc, from, to)
	if err != nil {
		return s, err
	}
	s.Provisional = true
	if state.FirstRun.IsZero() || from.Before(state.FirstRun) {
		s.Notes = append(s.Notes, noteBackfilled)
	}
	if withMemo {
		if s.Memo, err = pnl.Memo(ctx, st, m.market, m.kb, sc, from, to); err != nil {
			return s, err
		}
		if s.Trading, err = pnl.Trades(ctx, st, sc, from, to); err != nil {
			return s, err
		}
	}
	return s, nil
}

// lastDay is the last complete ledger day, or yesterday before the first roll.
func (m *Module) lastDay(ctx context.Context, st *pnl.Store) (time.Time, error) {
	state, err := st.State(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if d, perr := time.Parse(dayLayout, state.LastDay); perr == nil {
		return d, nil
	}
	return m.now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -1), nil
}

func (m *Module) runrate(ctx context.Context, st *pnl.Store, q url.Values) (any, error) {
	sc, err := scope(ctx, st, q.Get("faction"))
	if err != nil {
		return nil, err
	}
	last, err := m.lastDay(ctx, st)
	if err != nil {
		return nil, err
	}
	day, avg7, err := pnl.RunRates(ctx, st, sc, last)
	if err != nil {
		return nil, err
	}
	return struct {
		Day  pnl.RunRate `json:"day"`
		Avg7 pnl.RunRate `json:"avg7"`
		Date string      `json:"date"`
	}{day, avg7, last.Format(dayLayout)}, nil
}

func (m *Module) trend(ctx context.Context, st *pnl.Store, q url.Values) (any, error) {
	weekly := true
	points := weeklyPoints
	switch mode := q.Get("mode"); mode {
	case "", "weekly":
	case "daily":
		weekly, points = false, dailyPoints
	default:
		return nil, badRequest(fmt.Sprintf("unknown mode %q: want weekly or daily", mode))
	}
	sc, err := scope(ctx, st, q.Get("faction"))
	if err != nil {
		return nil, err
	}
	last, err := m.lastDay(ctx, st)
	if err != nil {
		return nil, err
	}
	return trendParallel(ctx, st, sc, weekly, points, last)
}

// trendChunks is how many pnl.Trend calls a trend is split into. Each point
// is a full statement build, so 60 daily points take many seconds in series.
const trendChunks = 6

// trendParallel returns pnl.Trend(ctx, st, sc, weekly, points, last), built
// as trendChunks consecutive runs at once. Moving the last day back by
// step*n days moves a run's end back by exactly n points, weekly or daily.
func trendParallel(ctx context.Context, st *pnl.Store, sc pnl.Scope, weekly bool, points int, last time.Time) ([]pnl.TrendPoint, error) {
	step := 1
	if weekly {
		step = 7
	}
	size := (points + trendChunks - 1) / trendChunks
	runs := make([][]pnl.TrendPoint, trendChunks)
	errs := make([]error, trendChunks)
	var wg sync.WaitGroup
	for j := range trendChunks { // run 0 ends on the last day
		n := min(size, points-size*j)
		if n <= 0 {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			runs[j], errs[j] = pnl.Trend(ctx, st, sc, weekly, n, last.AddDate(0, 0, -step*size*j))
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	out := make([]pnl.TrendPoint, 0, points)
	for j := trendChunks - 1; j >= 0; j-- {
		out = append(out, runs[j]...)
	}
	return out, nil
}

// handleStatementFile serves a frozen .html or .json by its exact file name.
func (m *Module) handleStatementFile(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if !statementFile.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(m.opt.Statements, name)
	if _, err := os.Stat(path); err != nil {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, path)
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
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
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

// openOptional is openRO, except that a missing file is nil, not an error.
func openOptional(path string) (*sql.DB, error) {
	db, err := openRO(path)
	if errors.Is(err, os.ErrNotExist) {
		log.Printf("pnl: %s not found: the purchases-avoided memo shows units only", path)
		return nil, nil
	}
	return db, err
}

// Close closes the databases; it is idempotent.
func (m *Module) Close() error {
	var err error
	m.once.Do(func() {
		for _, db := range []*sql.DB{m.assets, m.market, m.kb} {
			if db != nil {
				err = errors.Join(err, db.Close())
			}
		}
		m.stMu.Lock()
		defer m.stMu.Unlock()
		if m.st != nil {
			err = errors.Join(err, m.st.Close())
		}
	})
	return err
}
