package review

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/declog"
)

var testNow = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

type fixture struct {
	dir string
	h   http.Handler
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	return &fixture{dir: dir, h: newServer(dir, []string{"alpha", "beta"}, func() time.Time { return testNow }, []string{"review.lan"})}
}

func (f *fixture) add(t *testing.T, pilot string, at time.Time, rec any) {
	t.Helper()
	if err := declog.NewLog(filepath.Join(f.dir, pilot)).Append(at, rec); err != nil {
		t.Fatal(err)
	}
}

func dec(id, pilot, tier string, at time.Time) declog.Decision {
	return declog.Decision{ID: id, At: at, Pilot: pilot, Tier: tier, Output: "out-" + id,
		Trigger: declog.TriggerRec{Kind: "chat"}}
}

func (f *fixture) get(t *testing.T, target string) (int, string, http.Header) {
	t.Helper()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = "127.0.0.1:8095"
	f.h.ServeHTTP(rr, req)
	return rr.Code, rr.Body.String(), rr.Header()
}

func (f *fixture) post(t *testing.T, body string, mod func(*http.Request)) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/label", strings.NewReader(body))
	req.Host = "127.0.0.1:8095"
	req.Header.Set("Content-Type", "application/json")
	if mod != nil {
		mod(req)
	}
	rr := httptest.NewRecorder()
	f.h.ServeHTTP(rr, req)
	return rr
}

func labelBody(id, pilot, label, note string) string {
	b, _ := json.Marshal(map[string]string{"id": id, "pilot": pilot, "label": label, "note": note})
	return string(b)
}

func TestListShowsDecisions(t *testing.T) {
	f := newFixture(t)
	id1 := declog.NewID(testNow.Add(-2 * time.Hour))
	id2 := declog.NewID(testNow.Add(-1 * time.Hour))
	idOld := declog.NewID(testNow.Add(-30 * time.Hour))
	f.add(t, "alpha", testNow.Add(-2*time.Hour), dec(id1, "alpha", "ambient", testNow.Add(-2*time.Hour)))
	d2 := dec(id2, "beta", "social", testNow.Add(-1*time.Hour))
	d2.WouldSend = true
	d2.Violations = []string{"profanity"}
	f.add(t, "beta", d2.At, d2)
	f.add(t, "alpha", testNow.Add(-30*time.Hour), dec(idOld, "alpha", "ambient", testNow.Add(-30*time.Hour)))

	code, body, _ := f.get(t, "/")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(body, "out-"+id1) || !strings.Contains(body, "out-"+id2) {
		t.Errorf("missing decisions: %s", body)
	}
	if strings.Contains(body, "out-"+idOld) {
		t.Error("30h-old decision listed")
	}
	if strings.Index(body, "out-"+id2) > strings.Index(body, "out-"+id1) {
		t.Error("not newest first")
	}
	if !strings.Contains(body, "profanity") {
		t.Error("violation tag missing")
	}
	_, body, _ = f.get(t, "/?pilot=beta")
	if strings.Contains(body, "out-"+id1) || !strings.Contains(body, "out-"+id2) {
		t.Error("pilot filter wrong")
	}
	_, body, _ = f.get(t, "/?tier=ambient")
	if !strings.Contains(body, "out-"+id1) || strings.Contains(body, "out-"+id2) {
		t.Error("tier filter wrong")
	}
}

func TestLabelAppendsRecord(t *testing.T) {
	f := newFixture(t)
	rr := f.post(t, labelBody("20261204T100000.000000000-abcdef", "alpha", "good", "nice"), nil)
	if rr.Code != 200 {
		t.Fatalf("code %d: %s", rr.Code, rr.Body)
	}
	b, err := os.ReadFile(filepath.Join(f.dir, "alpha", declog.DecisionsDir, "2026-12-04.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var l declog.Label
	if err := json.Unmarshal(b, &l); err != nil {
		t.Fatal(err)
	}
	if l.Type != "label" || l.Label != "good" || l.Note != "nice" || !l.At.Equal(testNow) {
		t.Errorf("label %+v", l)
	}
}

func TestLabelLatestWins(t *testing.T) {
	f := newFixture(t)
	id := declog.NewID(testNow.Add(-time.Hour))
	f.add(t, "alpha", testNow.Add(-time.Hour), dec(id, "alpha", "ambient", testNow.Add(-time.Hour)))
	for _, l := range []string{"good", "bad"} {
		if rr := f.post(t, labelBody(id, "alpha", l, ""), nil); rr.Code != 200 {
			t.Fatal(rr.Body)
		}
	}
	_, body, _ := f.get(t, "/summary")
	if !strings.Contains(body, `data-col="bad">1<`) || !strings.Contains(body, `data-col="good">0<`) {
		t.Errorf("latest label should win: %s", body)
	}
}

func TestLabelRejects(t *testing.T) {
	f := newFixture(t)
	okID := "20261204T100000.000000000-abcdef"
	cases := map[string]string{
		"unknown label": labelBody(okID, "alpha", "meh", ""),
		"unknown pilot": labelBody(okID, "gamma", "good", ""),
		"traversal":     labelBody(okID, "../alpha", "good", ""),
		"bad id":        labelBody("../../x", "alpha", "good", ""),
		"id dash":       labelBody("-", "alpha", "good", ""),
		"id dots":       labelBody("...", "alpha", "good", ""),
		"id fff":        labelBody("fff", "alpha", "good", ""),
		"empty id":      labelBody("", "alpha", "good", ""),
		"long note":     labelBody(okID, "alpha", "good", strings.Repeat("x", 501)),
		"unknown field": `{"id":"` + okID + `","pilot":"alpha","label":"good","extra":1}`,
		"not json":      `nope`,
	}
	for name, body := range cases {
		if rr := f.post(t, body, nil); rr.Code != 400 {
			t.Errorf("%s: code %d", name, rr.Code)
		}
	}
	if rr := f.post(t, labelBody(okID, "alpha", "good", strings.Repeat("é", 500)), nil); rr.Code != 200 {
		t.Errorf("500-rune note rejected: %d", rr.Code)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "gamma")); err == nil {
		t.Error("unknown pilot created a directory")
	}
}

func TestLabelCrossOriginRejected(t *testing.T) {
	f := newFixture(t)
	body := labelBody("20261204T100000.000000000-abcdef", "alpha", "good", "")
	rr := f.post(t, body, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") })
	if rr.Code != 400 && rr.Code != 403 {
		t.Errorf("cross-origin accepted: %d", rr.Code)
	}
	rr = f.post(t, body, func(r *http.Request) { r.Header.Set("Origin", "http://"+r.Host) })
	if rr.Code != 200 {
		t.Errorf("same-origin rejected: %d %s", rr.Code, rr.Body)
	}
}

func TestLabelOversizeBodyRejected(t *testing.T) {
	f := newFixture(t)
	big := labelBody("20261204T100000.000000000-abcdef", "alpha", "good", strings.Repeat("x", 400)) +
		strings.Repeat(" ", 9000)
	if rr := f.post(t, big, nil); rr.Code != 400 && rr.Code != 413 {
		t.Errorf("oversize accepted: %d", rr.Code)
	}
}

func TestLabelMethodAndContentType(t *testing.T) {
	f := newFixture(t)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/label", nil)
	req.Host = "127.0.0.1:8095"
	f.h.ServeHTTP(rr, req)
	if rr.Code != 405 {
		t.Errorf("GET /label: %d", rr.Code)
	}
	rr = f.post(t, labelBody("20261204T100000.000000000-abcdef", "alpha", "good", ""),
		func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") })
	if rr.Code == 200 {
		t.Error("non-JSON content type accepted")
	}
}

func TestSummaryCounts(t *testing.T) {
	f := newFixture(t)
	mk := func(i int, tier string, send bool, viol []string, cost float64, at time.Time) declog.Decision {
		d := dec(declog.NewID(at.Add(time.Duration(i))), "alpha", tier, at)
		d.WouldSend, d.Violations, d.CostUSD = send, viol, cost
		return d
	}
	today := testNow.Add(-time.Hour)
	earlier := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	prevMonth := time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)
	ds := []declog.Decision{
		mk(1, "ambient", true, nil, 0.25, today),
		mk(2, "ambient", false, []string{"x"}, 0.5, today),
		mk(3, "ambient", true, nil, 1, earlier),
		mk(4, "ambient", true, nil, 100, prevMonth),
	}
	for _, d := range ds {
		f.add(t, "alpha", d.At, d)
	}
	f.post(t, labelBody(ds[0].ID, "alpha", "unsafe", ""), nil)
	_, body, _ := f.get(t, "/summary")
	for _, want := range []string{
		`data-col="would_send">1<`, `data-col="violations">1<`, `data-col="unsafe">1<`,
		`data-col="today">$0.7500<`, `data-col="month">$1.7500<`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("summary missing %s in:\n%s", want, body)
		}
	}
}

func TestOutsideTextEscaped(t *testing.T) {
	f := newFixture(t)
	const evil = `<script>alert(1)</script>`
	id := declog.NewID(testNow.Add(-time.Hour))
	d := dec(id, "alpha", "ambient", testNow.Add(-time.Hour))
	d.Output = evil + "out"
	d.Trigger.OutsideText = []string{evil + "txt"}
	d.Trigger.OutsideIDs = []string{evil + "id"}
	d.Violations = []string{evil + "v"}
	d.DropReason = evil + "dr"
	f.add(t, "alpha", d.At, d)
	f.post(t, labelBody(id, "alpha", "good", evil+"note"), nil)

	for _, target := range []string{"/", "/?pilot=" + evil, "/?tier=%22%3E%3Cscript%3Ealert(1)%3C/script%3E"} {
		_, body, hdr := f.get(t, target)
		if strings.Contains(body, "<script>alert") {
			t.Errorf("%s: unescaped script in body", target)
		}
		if target == "/" && !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
			t.Error("escaped text not shown")
		}
		if n := strings.Count(body, "<script"); n != 1 || !strings.Contains(body, `<script src="/static/review.js">`) {
			t.Errorf("%s: want only the static script tag, got %d", target, n)
		}
		if hdr.Get("Content-Security-Policy") != "default-src 'self'; style-src 'self' 'unsafe-inline'" ||
			hdr.Get("X-Content-Type-Options") != "nosniff" || hdr.Get("Referrer-Policy") != "no-referrer" || hdr.Get("X-Frame-Options") != "DENY" {
			t.Errorf("%s: security headers %v", target, hdr)
		}
	}
	_, body, _ := f.get(t, "/summary")
	if strings.Contains(body, "<script>alert") {
		t.Error("summary unescaped")
	}
}

func TestBadLinesSkippedAndCounted(t *testing.T) {
	f := newFixture(t)
	id := declog.NewID(testNow.Add(-time.Hour))
	f.add(t, "alpha", testNow, dec(id, "alpha", "ambient", testNow.Add(-time.Hour)))
	p := filepath.Join(f.dir, "alpha", declog.DecisionsDir, "2026-12-04.jsonl")
	fh, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fh.WriteString("{not json\n\n{\"type\":\"mystery\"}\n")
	_ = fh.Close()
	code, body, _ := f.get(t, "/")
	if code != 200 || !strings.Contains(body, "out-"+id) {
		t.Fatalf("code %d, decision lost", code)
	}
	if !strings.Contains(body, `data-bad-lines="2"`) {
		t.Errorf("bad line count missing: %s", body)
	}
}

func TestStaticScriptServed(t *testing.T) {
	f := newFixture(t)
	code, body, hdr := f.get(t, "/static/review.js")
	if code != 200 || body == "" || !strings.Contains(hdr.Get("Content-Type"), "javascript") {
		t.Errorf("static js: %d %q", code, hdr.Get("Content-Type"))
	}
}

func TestHostAllowlist(t *testing.T) {
	f := newFixture(t)
	body := labelBody("20261204T100000.000000000-abcdef", "alpha", "good", "")
	do := func(method, path, host string) int {
		var rd *strings.Reader
		if method == http.MethodPost {
			rd = strings.NewReader(body)
		} else {
			rd = strings.NewReader("")
		}
		req := httptest.NewRequest(method, path, rd)
		req.Host = host
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://"+host)
		rr := httptest.NewRecorder()
		f.h.ServeHTTP(rr, req)
		return rr.Code
	}
	for _, bad := range []string{"evil.example:8095", "evil.example", "review.lan.evil.example"} {
		for _, rt := range [][2]string{{"GET", "/"}, {"GET", "/summary"}, {"POST", "/label"}, {"GET", "/static/review.js"}} {
			if c := do(rt[0], rt[1], bad); c != http.StatusMisdirectedRequest {
				t.Errorf("%s %s Host %s: %d", rt[0], rt[1], bad, c)
			}
		}
	}
	for _, ok := range []string{"127.0.0.1:8095", "[::1]:8095", "[::1]", "localhost:8095", "192.168.1.20:8095", "10.0.0.5", "review.lan:8095", "Review.LAN"} {
		for _, rt := range [][2]string{{"GET", "/"}, {"GET", "/summary"}, {"POST", "/label"}} {
			if c := do(rt[0], rt[1], ok); c != 200 {
				t.Errorf("%s %s Host %s: %d", rt[0], rt[1], ok, c)
			}
		}
	}
}

func TestOverlongLineSkippedAndCounted(t *testing.T) {
	f := newFixture(t)
	id := declog.NewID(testNow.Add(-time.Hour))
	f.add(t, "alpha", testNow, dec(id, "alpha", "ambient", testNow.Add(-time.Hour)))
	p := filepath.Join(f.dir, "alpha", declog.DecisionsDir, "2026-12-04.jsonl")
	fh, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fh.WriteString(strings.Repeat("x", maxLine+10) + "\n")
	_ = fh.Close()
	id2 := declog.NewID(testNow.Add(-30 * time.Minute))
	f.add(t, "alpha", testNow, dec(id2, "alpha", "ambient", testNow.Add(-30*time.Minute)))
	_, body, _ := f.get(t, "/")
	if !strings.Contains(body, "out-"+id) || !strings.Contains(body, "out-"+id2) {
		t.Error("records around the overlong line lost")
	}
	if !strings.Contains(body, `data-bad-lines="1"`) {
		t.Errorf("overlong line not counted: %s", body)
	}
}

func TestListRowCap(t *testing.T) {
	f := newFixture(t)
	for i := range maxRows + 5 {
		at := testNow.Add(-time.Duration(i+1) * time.Second)
		f.add(t, "alpha", at, dec(declog.NewID(at), "alpha", "ambient", at))
	}
	_, body, _ := f.get(t, "/")
	if n := strings.Count(body, "<tr data-id="); n != maxRows {
		t.Errorf("rows rendered: %d", n)
	}
	if !strings.Contains(body, "newest 500") {
		t.Error("cut notice missing")
	}
}

func TestListLoadsOnlyLast24h(t *testing.T) {
	f := newFixture(t)
	old := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	f.add(t, "alpha", old, dec(declog.NewID(old), "alpha", "ambient", old))
	p := filepath.Join(f.dir, "alpha", declog.DecisionsDir, "2026-12-01.jsonl")
	if err := os.WriteFile(p, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, body, _ := f.get(t, "/")
	if !strings.Contains(body, `data-bad-lines="0"`) {
		t.Error("list read a file older than 24h")
	}
	_, body, _ = f.get(t, "/summary")
	if !strings.Contains(body, `data-bad-lines="1"`) {
		t.Error("summary should read the month")
	}
}

func TestListShowsMemory(t *testing.T) {
	f := newFixture(t)
	at := testNow.Add(-time.Hour)
	d := dec(declog.NewID(at), "alpha", "claude", at)
	d.Memory = []string{"Redbeard took a toll of 1,000 cr off you yesterday."}
	f.add(t, "alpha", at, d)
	_, body, _ := f.get(t, "/")
	if !strings.Contains(body, "remembered") || !strings.Contains(body, "Redbeard took a toll of 1,000 cr off you yesterday.") {
		t.Fatalf("memory not shown: %s", body)
	}

	g := newFixture(t)
	g.add(t, "alpha", at, dec(declog.NewID(at), "alpha", "claude", at))
	if _, body, _ := g.get(t, "/"); strings.Contains(body, "remembered") {
		t.Fatalf("remembered shown without memory: %s", body)
	}
}
