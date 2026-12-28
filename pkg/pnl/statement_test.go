package pnl

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"
)

const tol = 0.005

func near(a, b float64) bool { return math.Abs(a-b) < tol }

func tDay(s string) time.Time {
	t, err := time.Parse(dayLayout, s)
	if err != nil {
		panic(err)
	}
	return t
}

func tAt(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// fx accumulates DayData per day, then writes every day at once.
type fx struct {
	days     map[string]*DayData
	readings []Reading
}

func newFx() *fx { return &fx{days: map[string]*DayData{}} }

func (f *fx) d(dy string) *DayData {
	dd, ok := f.days[dy]
	if !ok {
		dd = &DayData{Cash: map[string]float64{}}
		f.days[dy] = dd
	}
	return dd
}

// row adds a ledger row. ag is the agent: a1/b1/n1/x1 (player id "p"+ag).
func (f *fx) row(dy, ag, faction, fleet, account, bucket, cp, cpf string, amount float64) {
	f.d(dy).Rows = append(f.d(dy).Rows, Row{Day: dy, PlayerID: "p" + ag, AgentID: ag, FactionID: faction, Fleet: fleet,
		Account: account, Bucket: bucket, Counterparty: cp, CounterpartyFaction: cpf, Amount: amount, Events: 1})
}

func (f *fx) ext(dy, ag, faction, fleet, bucket string, amount float64) {
	f.row(dy, ag, faction, fleet, AccountWallet, bucket, CounterpartyExternal, "", amount)
}

func (f *fx) cash(dy, ag string, bal float64) { f.d(dy).Cash["p"+ag] = bal }

func (f *fx) tev(faction, when string, amount float64) {
	dy := when[:10]
	f.d(dy).Treasury = append(f.d(dy).Treasury, TreasuryEvent{FactionID: faction, At: tAt(when), Amount: amount})
}

func (f *fx) reading(faction, when string, bal float64) {
	f.readings = append(f.readings, Reading{FactionID: faction, At: tAt(when), Balance: bal})
}

func (f *fx) store(t *testing.T) *Store {
	t.Helper()
	st := newTestStore(t)
	ctx := context.Background()
	for dy, dd := range f.days {
		if err := st.ReplaceDay(ctx, dy, *dd); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.AddReadings(ctx, f.readings); err != nil {
		t.Fatal(err)
	}
	return st
}

var (
	wkFrom = tDay("2026-12-21")
	wkTo   = tDay("2026-12-28")
	scAll  = Scope{All: true}
	scA    = Scope{FactionID: "A"}
	scB    = Scope{FactionID: "B"}
	scNone = Scope{FactionID: ""}
)

// fixture is the week of 2026-12-21 for factions A and B and the no-faction
// agent n1. Cash and treasury readings are consistent with the rows plus a
// facility-labor drain of 50 (A) and 100 (B), so every view reconciles to 0.
func fixture() *fx {
	f := newFx()
	const d = "2026-12-22"
	f.ext(d, "a1", "A", "haul", BucketSales, 1000)
	f.ext(d, "a1", "A", "haul", BucketPurchases, -400)
	f.ext(d, "b1", "B", "mining", BucketMissions, 500)
	f.ext(d, "b1", "B", "mining", BucketFuel, -100)
	f.ext(d, "b1", "B", "mining", BucketTaxFuel, -20)
	f.ext(d, "b1", "B", "mining", BucketTaxProperty, -5)
	f.ext(d, "n1", "", "other", BucketSales, 50)
	// a1 (A) refuels (34) and pays a toll (200) at B's station.
	f.row(d, "a1", "A", "haul", AccountWallet, BucketFuel, CounterpartyInternal, "B", -34)
	f.row(d, "a1", "A", "haul", AccountWallet, BucketServiceFees, CounterpartyInternal, "B", -200)
	f.row(d, "a1", "B", "haul", AccountTreasury, BucketStationIncome, CounterpartyInternal, "A", 234)
	f.tev("B", d+"T10:00:00Z", 234)
	// n1 (no faction) pays a toll of 10 at A's station.
	f.row(d, "n1", "", "other", AccountWallet, BucketServiceFees, CounterpartyInternal, "A", -10)
	f.row(d, "n1", "A", "other", AccountTreasury, BucketStationIncome, CounterpartyInternal, "", 10)
	f.tev("A", d+"T10:00:00Z", 10)
	// a1 deposits 300 into A's treasury.
	f.row(d, "a1", "A", "haul", AccountWallet, BucketTransfer, CounterpartyInternal, "A", -300)
	f.row(d, "a1", "A", "haul", AccountTreasury, BucketTransfer, CounterpartyInternal, "A", 300)
	f.tev("A", d+"T11:00:00Z", 300)
	// n1 gifts 40 to b1.
	f.row(d, "n1", "", "other", AccountWallet, BucketTransfer, CounterpartyInternal, "B", -40)
	f.row(d, "b1", "B", "mining", AccountWallet, BucketTransfer, CounterpartyInternal, "", 40)
	// B builds a facility from its treasury.
	f.row(d, "b1", "B", "mining", AccountTreasury, BucketCapexFacilities, CounterpartyExternal, "", -1000)
	f.tev("B", d+"T12:00:00Z", -1000)
	f.d(d).Rows = append(f.d(d).Rows, Row{Day: d, PlayerID: "pa1", AgentID: "a1", FactionID: "A", Fleet: "haul",
		Bucket: BucketUnclassified, Counterparty: CounterpartyUnknown, Events: 2})

	f.reading("A", "2026-12-20T12:00:00Z", 1000)
	f.reading("A", "2026-12-27T12:00:00Z", 1000+10+300-50)
	f.reading("B", "2026-12-20T12:00:00Z", 5000)
	f.reading("B", "2026-12-27T12:00:00Z", 5000+234-1000-100)

	f.cash("2026-12-20", "a1", 10000)
	f.cash("2026-12-19", "b1", 20000) // no row on the 20th: the latest earlier row counts
	f.cash("2026-12-20", "n1", 500)
	f.cash("2026-12-27", "a1", 10000+1000-400-34-200-300)
	f.cash("2026-12-27", "b1", 20000+500-100-20-5+40)
	f.cash("2026-12-27", "n1", 500+50-10-40)
	return f
}

func build(t *testing.T, st *Store, sc Scope) Statement {
	t.Helper()
	s, err := Build(context.Background(), st, Config{}, sc, wkFrom, wkTo)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func line(ls []Line, key string) (Line, bool) {
	for _, l := range ls {
		if l.Key == key {
			return l, true
		}
	}
	return Line{}, false
}

func netTransfers(s Statement) float64 {
	var n float64
	for _, l := range s.Transfers {
		n += l.Amount
	}
	return n
}

func reconciles(s Statement) bool {
	return near(s.NetProfit+s.TotalCapital+netTransfers(s)+s.TreasuryTiming+s.InternalUnmatched+s.Unexplained, s.CashChange)
}

func TestWeekHelpers(t *testing.T) {
	if got := WeekStart(time.Date(2026, 12, 27, 15, 4, 0, 0, time.UTC)); !got.Equal(tDay("2026-12-21")) {
		t.Errorf("WeekStart(Sun 27th) = %v", got)
	}
	if got := WeekStart(tDay("2026-12-21")); !got.Equal(tDay("2026-12-21")) {
		t.Errorf("WeekStart(Mon 21st) = %v", got)
	}
	if got := WeekID(tDay("2026-12-21")); got != "2026-W52" {
		t.Errorf("WeekID = %q", got)
	}
	for _, id := range []string{"2026-W52", "2026-W01", "2027-W01", "2020-W53"} {
		mon, err := ParseWeekID(id)
		if err != nil {
			t.Fatalf("ParseWeekID(%q): %v", id, err)
		}
		if mon.Weekday() != time.Monday || WeekID(mon) != id {
			t.Errorf("ParseWeekID(%q) = %v (%s)", id, mon, WeekID(mon))
		}
	}
	if mon, _ := ParseWeekID("2026-W52"); !mon.Equal(tDay("2026-12-21")) {
		t.Errorf("ParseWeekID(2026-W52) = %v", mon)
	}
	for _, bad := range []string{"x", "2026-W00", "2026-W54", "2026-52", "2025-W53"} {
		if _, err := ParseWeekID(bad); err == nil {
			t.Errorf("ParseWeekID(%q) did not fail", bad)
		}
	}
}

func TestBuildGlobalTotals(t *testing.T) {
	f := newFx()
	f.ext("2026-12-23", "a1", "A", "haul", BucketSales, 1000)
	f.ext("2026-12-23", "a1", "A", "haul", BucketMissions, 500)
	f.ext("2026-12-23", "a1", "A", "haul", BucketPurchases, -400)
	f.ext("2026-12-24", "a1", "A", "haul", BucketFuel, -100)
	f.ext("2026-12-24", "a1", "A", "haul", BucketTaxFuel, -20)
	f.ext("2026-12-28", "a1", "A", "haul", BucketSales, 9999) // after the range
	s := build(t, f.store(t), scAll)
	if !near(s.TotalRevenue, 1500) || !near(s.GrossProfit, 1100) || !near(s.NetProfit, 980) {
		t.Errorf("revenue %v gross %v net %v", s.TotalRevenue, s.GrossProfit, s.NetProfit)
	}
	if !near(s.TotalOperating, -100) || !near(s.TotalTaxes, -20) {
		t.Errorf("operating %v taxes %v", s.TotalOperating, s.TotalTaxes)
	}
	if l, ok := line(s.Revenue, BucketSales); !ok || !near(l.Amount, 1000) || l.Events != 1 {
		t.Errorf("sales line %+v", l)
	}
	if s.WeekID != "2026-W52" || s.From != "2026-12-21" || s.To != "2026-12-28" {
		t.Errorf("week %q from %q to %q", s.WeekID, s.From, s.To)
	}
	if s.Memo != nil || s.Provisional {
		t.Errorf("memo %v provisional %v", s.Memo, s.Provisional)
	}
}

func TestBuildReconciles(t *testing.T) {
	st := fixture().store(t)
	for _, sc := range []Scope{scAll, scA, scB, scNone} {
		s := build(t, st, sc)
		if !reconciles(s) {
			t.Errorf("%+v: net %v capital %v transfers %v timing %v unexplained %v != change %v",
				sc, s.NetProfit, s.TotalCapital, netTransfers(s), s.TreasuryTiming, s.Unexplained, s.CashChange)
		}
		if !near(s.Unexplained, 0) {
			t.Errorf("%+v: unexplained %v, want 0", sc, s.Unexplained)
		}
	}
	s := build(t, st, scAll)
	if !near(s.OpeningCash, 36500) || !near(s.ClosingCash, 36375) || !near(s.CashChange, -125) {
		t.Errorf("opening %v closing %v change %v", s.OpeningCash, s.ClosingCash, s.CashChange)
	}
	if !near(s.NetProfit, 875) || !near(s.TotalCapital, -1000) || !s.TreasuryCaptured {
		t.Errorf("net %v capital %v captured %v", s.NetProfit, s.TotalCapital, s.TreasuryCaptured)
	}
	if s.Unclassified != 2 {
		t.Errorf("unclassified %d", s.Unclassified)
	}
}

func TestBuildEliminatesOwnStationPayment(t *testing.T) {
	s := build(t, fixture().store(t), scAll)
	if l, _ := line(s.Operating, BucketFuel); !near(l.Amount, -100) {
		t.Errorf("fuel %v, want -100 (b1's external refuel only)", l.Amount)
	}
	for _, key := range []string{BucketServiceFees, keyInterFactionCosts} {
		if l, ok := line(s.Operating, key); ok {
			t.Errorf("global operating has %+v", l)
		}
	}
	if l, ok := line(s.Revenue, keyInterFactionIncome); ok {
		t.Errorf("global revenue has %+v", l)
	}
	if s.InterFactionIncome != 0 || s.InterFactionCosts != 0 || len(s.Transfers) != 0 {
		t.Errorf("inter-faction %v/%v transfers %v", s.InterFactionIncome, s.InterFactionCosts, s.Transfers)
	}
	if !near(s.TotalRevenue, 1550) {
		t.Errorf("revenue %v", s.TotalRevenue)
	}
}

func TestBuildFactionView(t *testing.T) {
	st := fixture().store(t)
	g, a, b, n := build(t, st, scAll), build(t, st, scA), build(t, st, scB), build(t, st, scNone)
	if !near(a.InterFactionCosts, -234) {
		t.Errorf("A inter-faction costs %v", a.InterFactionCosts)
	}
	if l, _ := line(a.Operating, keyInterFactionCosts); !near(l.Amount, -234) || l.Label != "Inter-faction costs" {
		t.Errorf("A line %+v", l)
	}
	if !near(b.InterFactionIncome, 234) {
		t.Errorf("B inter-faction income %v", b.InterFactionIncome)
	}
	if l, _ := line(b.Revenue, keyInterFactionIncome); !near(l.Amount, 234) || l.Label != "Inter-faction income" {
		t.Errorf("B line %+v", l)
	}
	if !near(a.NetProfit+b.NetProfit+n.NetProfit, g.NetProfit) {
		t.Errorf("A %v + B %v + none %v != global %v", a.NetProfit, b.NetProfit, n.NetProfit, g.NetProfit)
	}
	if !near(a.TotalCapital+b.TotalCapital+n.TotalCapital, g.TotalCapital) {
		t.Errorf("capital does not sum")
	}
	// a1's treasury deposit stays inside A; n1's gift to b1 crosses into B.
	if len(a.Transfers) != 0 {
		t.Errorf("A transfers %+v", a.Transfers)
	}
	if !near(netTransfers(b), 40) || !near(netTransfers(n), -40) {
		t.Errorf("transfers B %v none %v", netTransfers(b), netTransfers(n))
	}
	if !near(a.NetProfit, 326) || !near(b.NetProfit, 509) || !near(n.NetProfit, 40) {
		t.Errorf("net A %v B %v none %v", a.NetProfit, b.NetProfit, n.NetProfit)
	}
}

func TestBuildNoFactionPayer(t *testing.T) {
	st := fixture().store(t)
	a, n := build(t, st, scA), build(t, st, scNone)
	if !near(a.InterFactionIncome, 10) {
		t.Errorf("A inter-faction income %v, want 10 from n1's toll", a.InterFactionIncome)
	}
	if !near(n.InterFactionCosts, -10) {
		t.Errorf("no-faction inter-faction costs %v, want -10", n.InterFactionCosts)
	}
	if l, ok := line(n.Operating, BucketServiceFees); ok {
		t.Errorf("no-faction view books the toll as a service fee too: %+v", l)
	}
}

func TestBuildPurchasesSplitByFleet(t *testing.T) {
	f := newFx()
	f.ext("2026-12-22", "a1", "A", "haul", BucketPurchases, -400)
	f.ext("2026-12-22", "b1", "B", "mining", BucketPurchases, -70)
	s := build(t, f.store(t), scAll)
	if l, _ := line(s.CostOfGoods, BucketPurchases); !near(l.Amount, -400) {
		t.Errorf("cost of goods %+v", s.CostOfGoods)
	}
	l, ok := line(s.Operating, keyGoodsBought)
	if !ok || !near(l.Amount, -70) || l.Label != "Goods and materials bought" {
		t.Errorf("operating %+v", s.Operating)
	}
	if !near(s.GrossProfit, -400) || !near(s.NetProfit, -470) {
		t.Errorf("gross %v net %v", s.GrossProfit, s.NetProfit)
	}
}

func TestBuildTreasuryResidual(t *testing.T) {
	f := newFx()
	f.reading("A", "2026-12-20T00:00:00Z", 1_000_000)
	f.reading("A", "2026-12-25T00:00:00Z", 900_000)
	f.row("2026-12-23", "a1", "A", "haul", AccountTreasury, BucketCapexFacilities, CounterpartyExternal, "", -60_000)
	f.tev("A", "2026-12-23T08:00:00Z", -60_000)
	s := build(t, f.store(t), scAll)
	if !s.TreasuryCaptured {
		t.Fatal("not captured")
	}
	l, ok := line(s.Operating, keyTreasuryResidual)
	if !ok || !near(l.Amount, -40_000) || l.Label != "Treasury, net of unlogged items" {
		t.Errorf("residual %+v", l)
	}
	shared := s.Lines[len(s.Lines)-1]
	if shared.Label != "Shared costs" || !near(shared.Costs, -40_000) {
		t.Errorf("shared line %+v", shared)
	}
	if !near(s.OpeningCash, 1_000_000) || !near(s.ClosingCash, 900_000) || !near(s.Unexplained, 0) {
		t.Errorf("cash %v -> %v unexplained %v", s.OpeningCash, s.ClosingCash, s.Unexplained)
	}
}

func TestBuildTreasuryNotCaptured(t *testing.T) {
	f := newFx()
	f.reading("A", "2026-12-24T00:00:00Z", 1_000_000)
	f.ext("2026-12-23", "a1", "A", "haul", BucketSales, 100)
	f.row("2026-12-23", "a1", "A", "haul", AccountTreasury, BucketCapexFacilities, CounterpartyExternal, "", -60_000)
	f.cash("2026-12-20", "a1", 1000)
	f.cash("2026-12-27", "a1", 1100)
	s := build(t, f.store(t), scAll)
	if s.TreasuryCaptured {
		t.Error("captured with one reading")
	}
	if l, ok := line(s.Operating, keyTreasuryResidual); ok {
		t.Errorf("treasury line present: %+v", l)
	}
	if !slices.Contains(s.Notes, "Treasury: not yet captured (no readings bracketing the period for A)") {
		t.Errorf("notes %v", s.Notes)
	}
	if !near(s.OpeningCash, 1000) || !near(s.ClosingCash, 1100) {
		t.Errorf("cash %v -> %v includes the treasury", s.OpeningCash, s.ClosingCash)
	}
	// The treasury's own flows are not folded into Unexplained while it is uncaptured.
	if !near(s.Unexplained, 0) {
		t.Errorf("unexplained %v", s.Unexplained)
	}
	if !near(s.TotalCapital, -60_000) {
		t.Errorf("capital %v", s.TotalCapital)
	}
}

func TestBuildNoFactionScope(t *testing.T) {
	s := build(t, fixture().store(t), scNone)
	if len(s.Revenue) != 1 || s.Revenue[0].Key != BucketSales || !near(s.TotalRevenue, 50) {
		t.Errorf("revenue %+v", s.Revenue)
	}
	if _, ok := line(s.Operating, keyTreasuryResidual); ok {
		t.Error("no-faction view has a treasury line")
	}
	if !near(s.OpeningCash, 500) || !near(s.ClosingCash, 500) {
		t.Errorf("cash %v -> %v", s.OpeningCash, s.ClosingCash)
	}
	for _, bl := range s.Lines {
		if bl.Fleet != "" && bl.Fleet != "other" {
			t.Errorf("business line %+v from another faction", bl)
		}
	}
}

func TestBuildBusinessLines(t *testing.T) {
	s := build(t, fixture().store(t), scAll)
	var sum float64
	byFleet := map[string]BusinessLine{}
	for _, bl := range s.Lines {
		sum += bl.Net
		byFleet[bl.Label] = bl
	}
	if !near(sum, s.NetProfit) {
		t.Errorf("business lines sum %v, net %v", sum, s.NetProfit)
	}
	if s.Lines[len(s.Lines)-1].Label != "Shared costs" {
		t.Errorf("last line %+v", s.Lines[len(s.Lines)-1])
	}
	m := byFleet["mining"]
	if !m.CostCenter || !near(m.Revenue, 500) || !near(m.Costs, -120) || m.Agents != 1 {
		t.Errorf("mining %+v", m)
	}
	if h := byFleet["haul"]; h.CostCenter || !near(h.Net, 600) {
		t.Errorf("haul %+v", h)
	}
	// property tax and the residual of both treasuries
	if sh := byFleet["Shared costs"]; !near(sh.Costs, -155) {
		t.Errorf("shared %+v", sh)
	}
}

func TestBuildMissingAgents(t *testing.T) {
	f := fixture()
	f.ext("2026-12-10", "x1", "A", "haul", BucketSales, 5)
	f.cash("2026-12-11", "y1", 7) // cash only, never a ledger row: no faction or agent id known
	st := f.store(t)
	if got := build(t, st, scAll).MissingAgents; !slices.Equal(got, []string{"py1", "x1"}) {
		t.Errorf("global missing %v", got)
	}
	if got := build(t, st, scA).MissingAgents; !slices.Equal(got, []string{"x1"}) {
		t.Errorf("A missing %v", got)
	}
	if got := build(t, st, scB).MissingAgents; len(got) != 0 {
		t.Errorf("B missing %v", got)
	}
}

func TestBuildProduction(t *testing.T) {
	f := fixture()
	f.d("2026-12-23").Prod = []ProdRow{
		{Day: "2026-12-23", PlayerID: "pb1", AgentID: "b1", FactionID: "B", Fleet: "mining", Kind: KindMined, ItemID: "iron_ore", Units: 30},
		{Day: "2026-12-23", PlayerID: "pa1", AgentID: "a1", FactionID: "A", Fleet: "haul", Kind: KindMined, ItemID: "iron_ore", Units: 5},
	}
	st := f.store(t)
	if p := build(t, st, scAll).Production; len(p) != 1 || !near(p[0].Units, 35) {
		t.Errorf("global production %+v", p)
	}
	if p := build(t, st, scB).Production; len(p) != 1 || !near(p[0].Units, 30) {
		t.Errorf("B production %+v", p)
	}
}

func TestRunRates(t *testing.T) {
	f := newFx()
	const d = "2026-12-27"
	f.ext(d, "a1", "A", "haul", BucketSales, 745716)
	f.ext(d, "a1", "A", "haul", BucketPurchases, -100000)
	f.ext(d, "a1", "A", "haul", BucketFuel, -50000)
	f.ext(d, "a1", "A", "haul", BucketTaxFuel, -24039)
	f.ext(d, "a1", "A", "haul", BucketCapexShips, -999999) // capital: not recurring
	f.ext("2026-12-26", "a1", "A", "haul", BucketSales, 7)
	dy, avg, err := RunRates(context.Background(), f.store(t), scAll, tDay(d))
	if err != nil {
		t.Fatal(err)
	}
	if !near(dy.Income, 745716) || !near(dy.Costs, -174039) || !near(dy.Net, 571677) {
		t.Errorf("day %+v", dy)
	}
	if math.Round(dy.CoveredPct) != 428 || !near(dy.NetPerHour, 23819.875) || !near(dy.CostsBeforeTaxes, -150000) {
		t.Errorf("day %+v", dy)
	}
	if dy.IncomeEvents != 1 || dy.CostEvents != 3 {
		t.Errorf("day events %d/%d", dy.IncomeEvents, dy.CostEvents)
	}
	if !near(avg.Income, (745716+7)/7.0) || !near(avg.Costs, -174039/7.0) {
		t.Errorf("avg %+v", avg)
	}
	empty, _, err := RunRates(context.Background(), f.store(t), scAll, tDay("2026-11-01"))
	if err != nil || empty.CoveredPct != 0 {
		t.Errorf("empty day %+v %v", empty, err)
	}
}

func TestTrendWeekly(t *testing.T) {
	f := newFx()
	for k, mon := range []string{"2026-12-07", "2026-12-14", "2026-12-21"} {
		m := float64(k + 1)
		f.ext(mon, "a1", "A", "haul", BucketSales, 100*m)
		f.ext(mon, "a1", "A", "haul", BucketFuel, -10*m)
	}
	f.ext("2026-12-15", "a1", "A", "haul", BucketCapexShips, -1000)
	f.ext("2026-12-28", "a1", "A", "haul", BucketSales, 5555) // incomplete week
	st := f.store(t)
	pts, err := Trend(context.Background(), st, scAll, true, 3, tDay("2026-12-28"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 3 {
		t.Fatalf("points %+v", pts)
	}
	for k, want := range []string{"2026-12-07", "2026-12-14", "2026-12-21"} {
		p := pts[k]
		m := float64(k + 1)
		if p.Start != want || !near(p.Revenue, 100*m) || !near(p.Costs, -10*m) || !near(p.Net, 90*m) {
			t.Errorf("point %d %+v", k, p)
		}
	}
	if !near(pts[1].Capital, -1000) || pts[0].Capital != 0 {
		t.Errorf("capital %+v", pts)
	}

	daily, err := Trend(context.Background(), st, scAll, false, 2, tDay("2026-12-15"))
	if err != nil {
		t.Fatal(err)
	}
	if len(daily) != 2 || daily[0].Start != "2026-12-14" || daily[1].Start != "2026-12-15" ||
		!near(daily[0].Revenue, 200) || !near(daily[1].Capital, -1000) {
		t.Errorf("daily %+v", daily)
	}
}

func TestFactions(t *testing.T) {
	f := fixture()
	f.reading("C", "2026-12-20T00:00:00Z", 1)
	got, err := Factions(context.Background(), f.store(t))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []string{"", "A", "B", "C"}) {
		t.Errorf("factions %q", got)
	}
}

// While the treasury is uncaptured, the wallet legs of a deposit and of a toll
// at our own station still move wallet cash; they must not land in Unexplained.
func TestBuildUncapturedTreasuryEliminatedLegs(t *testing.T) {
	f := newFx()
	const d = "2026-12-23"
	f.reading("A", "2026-12-24T00:00:00Z", 5000) // one reading only: not captured
	f.row(d, "a1", "A", "haul", AccountWallet, BucketTransfer, CounterpartyInternal, "A", -300)
	f.row(d, "a1", "A", "haul", AccountTreasury, BucketTransfer, CounterpartyInternal, "A", 300)
	f.tev("A", d+"T10:00:00Z", 300)
	f.row(d, "a1", "A", "haul", AccountWallet, BucketServiceFees, CounterpartyInternal, "A", -50)
	f.row(d, "a1", "A", "haul", AccountTreasury, BucketStationIncome, CounterpartyInternal, "A", 50)
	f.tev("A", d+"T11:00:00Z", 50)
	f.cash("2026-12-20", "a1", 1000)
	f.cash("2026-12-27", "a1", 650)
	st := f.store(t)
	for _, sc := range []Scope{scAll, scA} {
		s := build(t, st, sc)
		if s.TreasuryCaptured || !near(s.CashChange, -350) || !near(s.Unexplained, 0) || s.TreasuryTiming != 0 {
			t.Errorf("%+v: captured %v change %v unexplained %v timing %v",
				sc, s.TreasuryCaptured, s.CashChange, s.Unexplained, s.TreasuryTiming)
		}
		if !near(s.NetProfit, 0) {
			t.Errorf("%+v: net %v, want 0 (both legs eliminated)", sc, s.NetProfit)
		}
	}
}

// A treasury event between the closing reading and the end of the week is
// cash of the next week; TreasuryTiming carries it across the boundary.
func TestBuildTreasuryTiming(t *testing.T) {
	f := newFx()
	f.reading("A", "2026-12-20T12:00:00Z", 20_000_000)
	f.reading("A", "2026-12-27T12:00:00Z", 20_000_000)
	f.reading("A", "2027-01-01T00:00:00Z", 10_000_000)
	f.row("2026-12-27", "a1", "A", "haul", AccountTreasury, BucketCapexFacilities, CounterpartyExternal, "", -10_000_000)
	f.tev("A", "2026-12-27T18:00:00Z", -10_000_000)
	st := f.store(t)

	for _, sc := range []Scope{scAll, scA} {
		s := build(t, st, sc)
		if !s.TreasuryCaptured || !near(s.TreasuryTiming, 10_000_000) || !near(s.Unexplained, 0) || !reconciles(s) {
			t.Errorf("week 52 %+v: timing %v unexplained %v", sc, s.TreasuryTiming, s.Unexplained)
		}
		if l, _ := line(s.Capital, BucketCapexFacilities); !near(l.Amount, -10_000_000) {
			t.Errorf("week 52 capital %+v", s.Capital)
		}
		if l, _ := line(s.Operating, keyTreasuryResidual); !near(l.Amount, 0) {
			t.Errorf("week 52 residual %v", l.Amount)
		}
	}

	next, err := Build(context.Background(), st, Config{}, scAll, tDay("2026-12-28"), tDay("2027-01-04"))
	if err != nil {
		t.Fatal(err)
	}
	if !next.TreasuryCaptured || !near(next.TreasuryTiming, -10_000_000) || !near(next.Unexplained, 0) || !reconciles(next) {
		t.Errorf("week 53: captured %v timing %v unexplained %v", next.TreasuryCaptured, next.TreasuryTiming, next.Unexplained)
	}
	if !near(next.CashChange, -10_000_000) || next.TotalCapital != 0 {
		t.Errorf("week 53: change %v capital %v", next.CashChange, next.TotalCapital)
	}
	if l, _ := line(next.Operating, keyTreasuryResidual); !near(l.Amount, 0) {
		t.Errorf("week 53 residual %v", l.Amount)
	}
}

// A reading exactly at from opens the week; the drain before it belongs to
// the previous week.
func TestBuildTreasuryReadingAtFrom(t *testing.T) {
	f := newFx()
	f.reading("A", "2026-12-14T00:00:00Z", 1000)
	f.reading("A", "2026-12-21T00:00:00Z", 800)
	f.reading("A", "2026-12-25T00:00:00Z", 790)
	s := build(t, f.store(t), scAll)
	if !s.TreasuryCaptured || !near(s.OpeningCash, 800) || !near(s.ClosingCash, 790) {
		t.Errorf("captured %v cash %v -> %v", s.TreasuryCaptured, s.OpeningCash, s.ClosingCash)
	}
	if l, _ := line(s.Operating, keyTreasuryResidual); !near(l.Amount, -10) {
		t.Errorf("residual %v, want -10 (not -210)", l.Amount)
	}
	if !near(s.Unexplained, 0) || !reconciles(s) {
		t.Errorf("unexplained %v", s.Unexplained)
	}
}

func TestRunRatesExcludeInterFactionIncome(t *testing.T) {
	st := fixture().store(t)
	dy, _, err := RunRates(context.Background(), st, scB, tDay("2026-12-22"))
	if err != nil {
		t.Fatal(err)
	}
	// B's revenue that day: missions 500 plus 234 inter-faction income from a1.
	if !near(dy.Income, 500) || dy.IncomeEvents != 1 {
		t.Errorf("B income %v (%d events), want 500 external only", dy.Income, dy.IncomeEvents)
	}
}

// A faction with treasury rows in the range but no reading at all leaves the
// scope uncaptured, so its rows do not land in Unexplained.
func TestBuildTreasuryRowsWithoutReadings(t *testing.T) {
	f := newFx()
	const d = "2026-12-23"
	f.row(d, "a1", "A", "craft", AccountTreasury, BucketJobFees, CounterpartyExternal, "", -500)
	f.tev("A", d+"T10:00:00Z", -500)
	f.ext(d, "a1", "A", "craft", BucketSales, 100)
	f.cash("2026-12-20", "a1", 1000)
	f.cash("2026-12-27", "a1", 1100)
	f.reading("B", "2026-12-20T00:00:00Z", 10)
	f.reading("B", "2026-12-27T00:00:00Z", 10)
	st := f.store(t)
	for _, sc := range []Scope{scAll, scA} {
		s, err := Build(context.Background(), st, Config{FactionTags: map[string]string{"A": "AAA"}}, sc, wkFrom, wkTo)
		if err != nil {
			t.Fatal(err)
		}
		if s.TreasuryCaptured || !slices.Contains(s.Notes, "Treasury: not yet captured (no readings bracketing the period for AAA)") {
			t.Errorf("%+v: captured %v notes %v", sc, s.TreasuryCaptured, s.Notes)
		}
		if !near(s.Unexplained, 0) || s.TreasuryTiming != 0 || !near(s.NetProfit, -400) {
			t.Errorf("%+v: unexplained %v timing %v net %v", sc, s.Unexplained, s.TreasuryTiming, s.NetProfit)
		}
	}
	if s := build(t, st, scNone); !s.TreasuryCaptured || len(s.Notes) != 0 {
		t.Errorf("no-faction view: captured %v notes %v", s.TreasuryCaptured, s.Notes)
	}
}

// oneSidedGift is the no-faction pair n1, n2: n1 receives 300 from an own
// agent whose side is not logged (the_banker), and n2 gifts 40 to n1 with
// both legs logged.
func oneSidedGift() *fx {
	f := newFx()
	const d = "2026-12-22"
	f.row(d, "n1", "", "other", AccountWallet, BucketTransfer, CounterpartyInternal, "", 300)
	f.row(d, "n2", "", "other", AccountWallet, BucketTransfer, CounterpartyInternal, "", -40)
	f.row(d, "n1", "", "other", AccountWallet, BucketTransfer, CounterpartyInternal, "", 40)
	f.ext(d, "n1", "", "other", BucketSales, 50)
	f.cash("2026-12-20", "n1", 1000)
	f.cash("2026-12-20", "n2", 1000)
	f.cash("2026-12-27", "n1", 1000+300+40+50)
	f.cash("2026-12-27", "n2", 1000-40)
	return f
}

// A captured view eliminates internal rows with both sides in scope; when one
// side was never logged the remainder is shown as InternalUnmatched, not as
// unexplained.
func TestBuildInternalUnmatched(t *testing.T) {
	s := build(t, oneSidedGift().store(t), scNone)
	if !s.TreasuryCaptured {
		t.Fatal("no-faction view not captured")
	}
	if !near(s.InternalUnmatched, 300) || !near(s.Unexplained, 0) {
		t.Errorf("internal unmatched %v unexplained %v; want 300 and 0", s.InternalUnmatched, s.Unexplained)
	}
	if !near(s.NetProfit+s.TotalCapital+netTransfers(s)+s.TreasuryTiming+s.InternalUnmatched+s.Unexplained, s.CashChange) {
		t.Errorf("identity: net %v capital %v internal %v unexplained %v cash change %v",
			s.NetProfit, s.TotalCapital, s.InternalUnmatched, s.Unexplained, s.CashChange)
	}
	// The fixture's internal rows all have both sides logged.
	for _, sc := range []Scope{scAll, scA, scB, scNone} {
		if s := build(t, fixture().store(t), sc); s.InternalUnmatched != 0 {
			t.Errorf("%+v: internal unmatched %v, want 0", sc, s.InternalUnmatched)
		}
	}
}
