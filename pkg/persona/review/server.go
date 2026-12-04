// Package review is the persona layer's local review page: it lists what each
// pilot's persona would have said, and lets the operator label each line. The
// page shows other players' chat text, so every dynamic value goes through
// html/template escaping and the label endpoint validates all input.
package review

import (
	"bufio"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/rsned/spacemolt/pkg/persona/declog"
)

const (
	maxBody    = 8 << 10
	maxNote    = 500
	listWindow = 24 * time.Hour
	csp        = "default-src 'self'; style-src 'self' 'unsafe-inline'"
)

var (
	//go:embed templates/*.html
	templateFS embed.FS
	//go:embed static/review.js
	staticFS embed.FS

	tmpl = template.Must(template.ParseFS(templateFS, "templates/*.html"))

	validLabels = []string{"good", "bad", "off_voice", "unsafe"}
	// idShape matches declog.NewID output: UTC stamp, '.', nanoseconds, '-', hex.
	idShape = regexp.MustCompile(`^[0-9T.\-a-f]{1,64}$`)
)

type server struct {
	agentsDir string
	pilots    []string
	now       func() time.Time
}

// NewServer returns the review page handler reading <agentsDir>/<pilot>/
// persona-decisions for each of pilots. Only those pilots can be labelled.
func NewServer(agentsDir string, pilots []string) http.Handler {
	return newServer(agentsDir, pilots, time.Now)
}

func newServer(agentsDir string, pilots []string, now func() time.Time) http.Handler {
	s := &server{agentsDir: agentsDir, pilots: slices.Clone(pilots), now: now}
	mux := http.NewServeMux()
	mux.HandleFunc("/{$}", s.handleList)
	mux.HandleFunc("/summary", s.handleSummary)
	mux.HandleFunc("/label", s.handleLabel)
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	return secure(mux)
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// row is one decision plus its current label.
type row struct {
	declog.Decision
	Label     string
	Note      string
	ShortIDs  []string
	LabelOpts []string
}

// data is everything loaded for one request.
type data struct {
	rows     []row // newest first, last 24h
	all      []row // everything read, including the month so far
	badLines int
}

func (s *server) knownPilot(p string) bool { return slices.Contains(s.pilots, p) }

// load reads the dated files from the start of the current UTC month (or 24h
// ago, whichever is earlier) through now.
func (s *server) load() data {
	now := s.now().UTC()
	from := now.Add(-listWindow)
	if ms := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC); ms.Before(from) {
		from = ms
	}
	var d data
	for _, pilot := range s.pilots {
		labels := map[string]declog.Label{}
		var decs []declog.Decision
		dir := filepath.Join(s.agentsDir, pilot, declog.DecisionsDir)
		for day := from.Truncate(24 * time.Hour); !day.After(now); day = day.AddDate(0, 0, 1) {
			f, err := os.Open(filepath.Join(dir, day.Format("2006-01-02")+".jsonl"))
			if err != nil {
				continue
			}
			d.badLines += readRecords(f, &decs, labels)
			_ = f.Close()
		}
		for _, dec := range decs {
			r := row{Decision: dec}
			if l, ok := labels[dec.ID]; ok {
				r.Label, r.Note = l.Label, l.Note
			}
			for _, id := range dec.Trigger.OutsideIDs {
				r.ShortIDs = append(r.ShortIDs, shortID(id))
			}
			r.LabelOpts = validLabels
			d.all = append(d.all, r)
			if !dec.At.Before(now.Add(-listWindow)) {
				d.rows = append(d.rows, r)
			}
		}
	}
	sort.SliceStable(d.rows, func(i, j int) bool { return d.rows[i].At.After(d.rows[j].At) })
	return d
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// readRecords parses one file, returning the count of unusable lines. Labels
// later in the stream replace earlier ones for the same id.
func readRecords(r io.Reader, decs *[]declog.Decision, labels map[string]declog.Label) int {
	bad := 0
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			var head struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(line, &head) != nil {
				bad++
			} else {
				switch head.Type {
				case "decision":
					var d declog.Decision
					if json.Unmarshal(line, &d) != nil || d.ID == "" {
						bad++
					} else {
						*decs = append(*decs, d)
					}
				case "label":
					var l declog.Label
					if json.Unmarshal(line, &l) != nil || l.ID == "" {
						bad++
					} else if old, ok := labels[l.ID]; !ok || !l.At.Before(old.At) {
						labels[l.ID] = l
					}
				default:
					bad++
				}
			}
		}
		if err != nil {
			return bad
		}
	}
}

func (s *server) render(w http.ResponseWriter, name string, v any) {
	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, name, v); err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

func (s *server) handleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	pilot, tier := r.URL.Query().Get("pilot"), r.URL.Query().Get("tier")
	d := s.load()
	var rows []row
	tiers := map[string]bool{}
	for _, x := range d.rows {
		tiers[x.Tier] = true
		if (pilot == "" || x.Pilot == pilot) && (tier == "" || x.Tier == tier) {
			rows = append(rows, x)
		}
	}
	tierList := make([]string, 0, len(tiers))
	for t := range tiers {
		tierList = append(tierList, t)
	}
	sort.Strings(tierList)
	s.render(w, "list.html", map[string]any{
		"Rows": rows, "Pilots": s.pilots, "Tiers": tierList,
		"Pilot": pilot, "Tier": tier, "BadLines": d.badLines,
	})
}

type tally struct {
	Pilot, Tier                      string
	Decisions, WouldSend, Violations int
	Good, Bad, OffVoice, Unsafe      int
	Today, Month                     float64
}

func (s *server) handleSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	d := s.load()
	now := s.now().UTC()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	byKey := map[[2]string]*tally{}
	get := func(x row) *tally {
		k := [2]string{x.Pilot, x.Tier}
		if byKey[k] == nil {
			byKey[k] = &tally{Pilot: x.Pilot, Tier: x.Tier}
		}
		return byKey[k]
	}
	for _, x := range d.all {
		at := x.At.UTC()
		t := get(x)
		if !at.Before(monthStart) && !at.After(now) {
			t.Month += x.CostUSD
			if !at.Before(dayStart) {
				t.Today += x.CostUSD
			}
		}
	}
	for _, x := range d.rows {
		t := get(x)
		t.Decisions++
		if x.WouldSend {
			t.WouldSend++
		}
		if len(x.Violations) > 0 {
			t.Violations++
		}
		switch x.Label {
		case "good":
			t.Good++
		case "bad":
			t.Bad++
		case "off_voice":
			t.OffVoice++
		case "unsafe":
			t.Unsafe++
		}
	}
	rows := make([]*tally, 0, len(byKey))
	for _, t := range byKey {
		rows = append(rows, t)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Pilot != rows[j].Pilot {
			return rows[i].Pilot < rows[j].Pilot
		}
		return rows[i].Tier < rows[j].Tier
	})
	s.render(w, "summary.html", map[string]any{"Rows": rows, "BadLines": d.badLines})
}

type labelReq struct {
	ID    string `json:"id"`
	Pilot string `json:"pilot"`
	Label string `json:"label"`
	Note  string `json:"note"`
}

func (s *server) handleLabel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || u.Host != r.Host {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		http.Error(w, "content type must be application/json", http.StatusBadRequest)
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	var req labelReq
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "body too large", http.StatusBadRequest)
			return
		}
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		http.Error(w, "bad json or body too large", http.StatusBadRequest)
		return
	}
	switch {
	case !s.knownPilot(req.Pilot):
		http.Error(w, "unknown pilot", http.StatusBadRequest)
	case !slices.Contains(validLabels, req.Label):
		http.Error(w, "unknown label", http.StatusBadRequest)
	case !idShape.MatchString(req.ID):
		http.Error(w, "bad id", http.StatusBadRequest)
	case utf8.RuneCountInString(req.Note) > maxNote:
		http.Error(w, "note too long", http.StatusBadRequest)
	default:
		now := s.now().UTC()
		l := declog.Label{ID: req.ID, At: now, Label: req.Label, Note: req.Note}
		if err := declog.NewLog(filepath.Join(s.agentsDir, req.Pilot)).Append(now, l); err != nil {
			http.Error(w, "write failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok\n")
	}
}
