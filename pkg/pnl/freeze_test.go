package pnl

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var freezeCfg = Config{FactionTags: map[string]string{"A": "AAA", "B": "BBB"}}

// w52Files are the files frozen for the fixture week: factions "", A and B.
var w52Files = []string{"2026-W52-aaa.html", "2026-W52-bbb.html", "2026-W52-none.html", "2026-W52.html", "2026-W52.json"}

// freezeStore is the fixture ledger with FirstRun inside the fixture week.
func freezeStore(t *testing.T, firstRun time.Time) *Store {
	t.Helper()
	st := fixture().store(t)
	if err := st.SetState(context.Background(), State{LastDay: "2026-12-27", RulesVersion: RulesVersion, FirstRun: firstRun}); err != nil {
		t.Fatal(err)
	}
	return st
}

func listDir(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	slices.Sort(out)
	return out
}

// addSale adds a 777 sale for a1 on 2026-12-23, a day the fixture leaves empty.
func addSale(t *testing.T, st *Store) {
	t.Helper()
	f := newFx()
	f.ext("2026-12-23", "a1", "A", "haul", BucketSales, 777)
	if err := st.ReplaceDay(context.Background(), "2026-12-23", *f.d("2026-12-23")); err != nil {
		t.Fatal(err)
	}
}

func TestFreezeDueWaits48Hours(t *testing.T) {
	ctx := context.Background()
	st := freezeStore(t, tAt("2026-12-22T05:00:00Z"))
	dir := filepath.Join(t.TempDir(), "statements")

	got, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, wkTo.Add(47*time.Hour), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 || len(listDir(t, dir)) != 0 {
		t.Fatalf("47h after the week: froze %v, files %v; want nothing", got, listDir(t, dir))
	}

	got, err = FreezeDue(ctx, st, freezeCfg, nil, nil, dir, wkTo.Add(48*time.Hour), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"2026-W52"}) {
		t.Fatalf("48h after the week: froze %v, want [2026-W52]", got)
	}
	if files := listDir(t, dir); !slices.Equal(files, w52Files) {
		t.Fatalf("files %v, want %v", files, w52Files)
	}
}

func TestFreezeDueNeverRewrites(t *testing.T) {
	ctx := context.Background()
	st := freezeStore(t, tAt("2026-12-22T05:00:00Z"))
	dir := t.TempDir()
	now := wkTo.Add(48 * time.Hour)
	if _, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, now, ""); err != nil {
		t.Fatal(err)
	}
	before := map[string][]byte{}
	for _, name := range w52Files {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		before[name] = b
	}

	addSale(t, st)
	got, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, now.Add(24*time.Hour), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("second FreezeDue froze %v, want nothing", got)
	}
	for name, b := range before {
		after, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, b) {
			t.Errorf("%s changed after a second FreezeDue", name)
		}
	}
}

func TestFreezeDueSkipsBackfilledWeeks(t *testing.T) {
	ctx := context.Background()
	st := freezeStore(t, tAt("2026-12-23T00:20:00Z"))
	f := newFx()
	f.ext("2026-12-15", "a1", "A", "haul", BucketSales, 100) // week 51, before the first run
	f.ext("2026-12-08", "a1", "A", "haul", BucketSales, 100) // week 50
	for dy, dd := range f.days {
		if err := st.ReplaceDay(ctx, dy, *dd); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	got, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, tAt("2027-01-05T00:20:00Z"), "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"2026-W52"}) {
		t.Fatalf("froze %v, want [2026-W52]", got)
	}
	for _, w := range []string{"2026-W50", "2026-W51"} {
		if _, ok, err := LoadFrozen(dir, w); err != nil || ok {
			t.Errorf("LoadFrozen(%s) = ok %v, err %v; want a week before the first run never frozen", w, ok, err)
		}
	}
}

func TestFreezeForce(t *testing.T) {
	ctx := context.Background()
	st := freezeStore(t, tAt("2026-12-22T05:00:00Z"))
	dir := t.TempDir()
	now := wkTo.Add(48 * time.Hour)
	if _, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, now, ""); err != nil {
		t.Fatal(err)
	}
	first, ok, err := LoadFrozen(dir, "2026-W52")
	if err != nil || !ok {
		t.Fatalf("LoadFrozen: ok %v, err %v", ok, err)
	}

	addSale(t, st)
	got, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, now, "2026-W52")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"2026-W52"}) {
		t.Fatalf("forced FreezeDue froze %v, want [2026-W52]", got)
	}
	second, ok, err := LoadFrozen(dir, "2026-W52")
	if err != nil || !ok {
		t.Fatalf("LoadFrozen: ok %v, err %v", ok, err)
	}
	if !near(second.Global.TotalRevenue-first.Global.TotalRevenue, 777) {
		t.Errorf("global revenue %v -> %v, want +777", first.Global.TotalRevenue, second.Global.TotalRevenue)
	}
	if !near(second.Factions["A"].TotalRevenue-first.Factions["A"].TotalRevenue, 777) {
		t.Errorf("faction A revenue %v -> %v, want +777", first.Factions["A"].TotalRevenue, second.Factions["A"].TotalRevenue)
	}

	if _, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, now, "2026-W99"); err == nil {
		t.Error("force with a bad week id: want an error")
	}
	// W53 starts 2026-12-28; it may not be frozen before 2027-01-06 00:00.
	if got, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, tAt("2027-01-05T23:59:59Z"), "2026-W53"); err == nil ||
		!strings.Contains(err.Error(), "48h") {
		t.Errorf("force on a week not yet due: froze %v, err %v; want a 48h error", got, err)
	}
	if _, ok, _ := LoadFrozen(dir, "2026-W53"); ok {
		t.Error("refused force still wrote the week")
	}
}

func TestLoadFrozenRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := freezeStore(t, tAt("2026-12-22T05:00:00Z"))
	dir := t.TempDir()
	now := wkTo.Add(50 * time.Hour)
	if _, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, now, ""); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadFrozen(dir, "2026-W52")
	if err != nil || !ok {
		t.Fatalf("LoadFrozen: ok %v, err %v", ok, err)
	}
	if got.WeekID != "2026-W52" || !got.FrozenAt.Equal(now) {
		t.Errorf("week %q frozen at %v, want 2026-W52 at %v", got.WeekID, got.FrozenAt, now)
	}

	want := func(sc Scope) Statement {
		s, err := Build(ctx, st, freezeCfg, sc, wkFrom, wkTo)
		if err != nil {
			t.Fatal(err)
		}
		if s.Memo, err = Memo(ctx, st, nil, nil, sc, wkFrom, wkTo); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if w := want(scAll); !reflect.DeepEqual(got.Global, w) {
		t.Errorf("global after round trip:\n got %+v\nwant %+v", got.Global, w)
	}
	if len(got.Factions) != 3 {
		t.Errorf("factions %d, want 3 (\"\", A, B)", len(got.Factions))
	}
	for _, sc := range []Scope{scA, scB, scNone} {
		if w := want(sc); !reflect.DeepEqual(got.Factions[sc.FactionID], w) {
			t.Errorf("faction %q after round trip:\n got %+v\nwant %+v", sc.FactionID, got.Factions[sc.FactionID], w)
		}
	}

	if _, ok, err := LoadFrozen(dir, "2026-W40"); ok || err != nil {
		t.Errorf("missing week: ok %v, err %v; want false, nil", ok, err)
	}
}

func TestFreezeHTML(t *testing.T) {
	ctx := context.Background()
	st := freezeStore(t, tAt("2026-12-22T05:00:00Z"))
	dir := t.TempDir()
	if _, err := FreezeDue(ctx, st, freezeCfg, nil, nil, dir, wkTo.Add(48*time.Hour), ""); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "2026-W52-bbb.html"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	for _, want := range []string{"Profit and loss: BBB", "2026-12-21 to 2026-12-27", "Estimate, not in any total",
		"Facility builds and upgrades", "(1,000)", "Net profit"} {
		if !strings.Contains(page, want) {
			t.Errorf("BBB page lacks %q", want)
		}
	}
	timing := strings.Index(page, "Treasury timing (readings not at week boundaries)")
	unexplained := strings.Index(page, "Unexplained, net")
	if timing < 0 || unexplained < 0 || timing > unexplained {
		t.Errorf("treasury timing at %d, unexplained at %d: want timing on its own line above", timing, unexplained)
	}
	if strings.Contains(page, "<script") || strings.Contains(page, "<link") {
		t.Error("page is not self-contained")
	}

	// An empty ledger: every section empty, the page still renders.
	empty, err := Build(ctx, newTestStore(t), Config{}, scAll, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeHTML(dir, "empty.html", "All factions", empty, wkTo); err != nil {
		t.Fatalf("empty statement: %v", err)
	}
}

var (
	recRow  = regexp.MustCompile(`<tr class="rec"><td[^>]*>([^<]*)</td><td class="n">([^<]*)</td>`)
	cashRow = regexp.MustCompile(`<tr class="total cash"><td>([^<]*)</td><td class="n">([^<]*)</td>`)
)

// printed parses a figure as money prints it: "1,234" or "(1,234)".
func printed(t *testing.T, s string) float64 {
	t.Helper()
	neg := strings.HasPrefix(s, "(")
	v, err := strconv.ParseFloat(strings.NewReplacer(",", "", "(", "", ")", "").Replace(s), 64)
	if err != nil {
		t.Fatalf("figure %q: %v", s, err)
	}
	if neg {
		v = -v
	}
	return v
}

// checkCashAddsUp renders s and checks the printed reconciliation lines sum
// to the printed change in cash, within rounding; it returns the line labels.
func checkCashAddsUp(t *testing.T, s Statement) []string {
	t.Helper()
	dir := t.TempDir()
	if err := writeHTML(dir, "s.html", "test", s, wkTo); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "s.html"))
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	var sum float64
	for _, m := range recRow.FindAllStringSubmatch(string(b), -1) {
		labels = append(labels, m[1])
		sum += printed(t, m[2])
	}
	c := cashRow.FindStringSubmatch(string(b))
	if c == nil {
		t.Fatal("no change-in-cash row")
	}
	if total := printed(t, c[2]); math.Abs(sum-total) > float64(len(labels)) {
		t.Errorf("printed lines %v sum to %v, printed %q is %v", labels, sum, c[1], total)
	}
	return labels
}

func TestFreezeHTMLCashAddsUp(t *testing.T) {
	ctx := context.Background()
	// Captured: faction B has readings on both sides of the week.
	st := fixture().store(t)
	sB, err := Build(ctx, st, Config{}, scB, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	if !sB.TreasuryCaptured || sB.CashChange == 0 {
		t.Fatalf("fixture B: captured %v, cash change %v", sB.TreasuryCaptured, sB.CashChange)
	}
	labels := checkCashAddsUp(t, sB)
	if !slices.Equal(labels, []string{"Net profit", "Capital", "Transfers, net",
		"Treasury timing (readings not at week boundaries)", "Unexplained, net"}) {
		t.Errorf("captured lines %v", labels)
	}

	// Uncaptured: no readings, so the treasury rows are out of cash and the
	// wallet rows explain it.
	f := fixture()
	f.readings = nil
	sAll, err := Build(ctx, f.store(t), Config{}, scAll, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	if sAll.TreasuryCaptured {
		t.Fatal("fixture without readings: want uncaptured")
	}
	if math.Abs(sAll.WalletRowsNet+sAll.Unexplained-sAll.CashChange) > tol {
		t.Errorf("wallet rows %v + unexplained %v != cash change %v", sAll.WalletRowsNet, sAll.Unexplained, sAll.CashChange)
	}
	labels = checkCashAddsUp(t, sAll)
	if !slices.Equal(labels, []string{"Wallet activity, net (all logged wallet movements)", "Unexplained, net"}) {
		t.Errorf("uncaptured lines %v", labels)
	}
}

// A one-sided internal transfer prints on its own line above Unexplained, and
// the printed lines still add up.
func TestFreezeHTMLInternalUnmatched(t *testing.T) {
	s, err := Build(context.Background(), oneSidedGift().store(t), Config{}, scNone, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	labels := checkCashAddsUp(t, s)
	if !slices.Equal(labels, []string{"Net profit", "Capital", "Transfers, net",
		"Treasury timing (readings not at week boundaries)", "Internal transfers, other side not logged", "Unexplained, net"}) {
		t.Errorf("lines %v", labels)
	}
}
