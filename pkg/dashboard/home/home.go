package home

import (
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
)

//go:embed home.html
var pageHTML string

var tmpl = template.Must(template.New("home").Parse(pageHTML))

// topAlerts is how many alerts Home shows before linking to /alerts.
const topAlerts = 5

type handler struct {
	s     Sources
	store *assets.Store
}

// New opens the assets store and returns the Home ("/") and full-alert
// ("/alerts") handlers plus a Closer for the store.
func New(s Sources) (home, alerts http.Handler, closer io.Closer, err error) {
	if s.Now == nil {
		s.Now = time.Now
	}
	// assets.Open creates a missing database; Home must report the wrong
	// path instead of silently showing an empty one.
	if _, serr := os.Stat(s.AssetsDB); serr != nil {
		return nil, nil, nil, fmt.Errorf("home: assets db: %w", serr)
	}
	cfg := assets.DefaultConfig()
	cfg.DBPath = s.AssetsDB
	store, err := assets.Open(cfg)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("home: open assets db %s: %w", s.AssetsDB, err)
	}
	h := &handler{s: s, store: store}
	return http.HandlerFunc(h.serveHome), http.HandlerFunc(h.serveAlerts), store, nil
}

type tile struct{ Label, Value, Sub, AsOf string }

type alertView struct {
	Class, Subject, Problem, Link, Age string
}

type pageData struct {
	Tiles  []tile
	Alerts []alertView
	More   int
	Full   bool
	Errors []string
}

func ageString(now, t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	d := now.Sub(t)
	switch {
	case d < 0:
		return "0s"
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h"
	}
	return strconv.Itoa(int(d.Hours()/24)) + "d"
}

func asOf(now time.Time, sum Summary, key string) string {
	t, ok := sum.AsOf[key]
	if !ok {
		return "no data"
	}
	return "as of " + ageString(now, t) + " ago"
}

func num(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := ""
	if n < 0 {
		neg, s = "-", s[1:]
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return neg + s
}

func (h *handler) build(ctx context.Context, full bool) pageData {
	now := h.s.Now()
	var pd pageData
	sum, err := ComputeSummary(ctx, h.s, h.store)
	if err != nil {
		log.Printf("dashboard/home: summary: %v", err)
		pd.Errors = append(pd.Errors, "summary: "+err.Error())
	}
	dash := func(ok bool, v string) string {
		if !ok {
			return "—"
		}
		return v
	}
	_, hasAgents := sum.AsOf["agents"]
	_, hasCredits := sum.AsOf["credits"]
	_, hasTreasury := sum.AsOf["treasury"]
	_, hasFleets := sum.AsOf["fleets"]
	pd.Tiles = []tile{
		{"Agents", dash(hasAgents, fmt.Sprintf("%d / %d", sum.AgentsRunning, sum.AgentsTotal)), "running / total", asOf(now, sum, "agents")},
		{"Agent credits", dash(hasCredits, num(sum.AgentCredits)), "sum of latest profiles", asOf(now, sum, "credits")},
		{"Treasury", dash(hasTreasury, num(sum.Treasury)), "CRFT faction", asOf(now, sum, "treasury")},
		{"Fleets", dash(hasFleets, fmt.Sprintf("%d / %d", sum.FleetsRunning, sum.FleetsTotal)), "running / total", asOf(now, sum, "fleets")},
	}
	kinds := []string{"stations", "bases", "gates", "outposts"}
	for k := range sum.Bases {
		if !contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	sort.Strings(kinds[4:])
	for _, k := range kinds {
		n, ok := sum.Bases[k]
		pd.Tiles = append(pd.Tiles, tile{Label: k, Value: dash(ok, strconv.Itoa(n)), Sub: "owned", AsOf: asOf(now, sum, "bases")})
	}

	all := RunProviders(ctx, h.s, h.store, Providers())
	limit := topAlerts
	if full {
		limit = -1
	}
	top, more := Rank(all, limit)
	pd.More, pd.Full = more, full
	for _, a := range top {
		pd.Alerts = append(pd.Alerts, alertView{Class: tmplClass(a.Severity), Subject: a.Subject,
			Problem: a.Problem, Link: a.Link, Age: dataAge(now, a.DataAt)})
	}
	return pd
}

func tmplClass(sev int) string {
	switch sev {
	case SevCritical:
		return "crit"
	case SevWarning:
		return "warn"
	}
	return "note"
}

func dataAge(now, t time.Time) string {
	if t.IsZero() {
		return "no data"
	}
	return "data " + ageString(now, t) + " old"
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func (h *handler) render(w http.ResponseWriter, r *http.Request, full bool) {
	pd := h.build(r.Context(), full)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl.Execute(w, pd); err != nil {
		log.Printf("dashboard/home: render: %v", err)
	}
}

func (h *handler) serveHome(w http.ResponseWriter, r *http.Request)   { h.render(w, r, false) }
func (h *handler) serveAlerts(w http.ResponseWriter, r *http.Request) { h.render(w, r, true) }
