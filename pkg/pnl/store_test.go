package pnl

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "pnl.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func sampleDay(day string) DayData {
	at, _ := time.Parse("2006-01-02", day)
	at = at.Add(3 * time.Hour)
	return DayData{
		Rows: []Row{
			{Day: day, PlayerID: "p1", AgentID: "a1", FactionID: "f1", Fleet: "x", Account: "revenue", Bucket: "sales", Counterparty: "c", CounterpartyFaction: "cf", Amount: 10.5, Events: 2},
			{Day: day, PlayerID: "p2", AgentID: "a2", FactionID: "f1", Fleet: "y", Account: "cost", Bucket: "fuel", Amount: 4, Events: 1},
		},
		Prod:     []ProdRow{{Day: day, PlayerID: "p1", AgentID: "a1", FactionID: "f1", Fleet: "x", Kind: "mined", ItemID: "iron", Units: 7}},
		Treasury: []TreasuryEvent{{FactionID: "f1", At: at, Amount: 3}},
		Cash:     map[string]float64{"p1": 100, "p2": 50},
	}
}

func count(t *testing.T, s *Store, table, where string) (int, float64) {
	t.Helper()
	col := "amount"
	switch table {
	case "production":
		col = "units"
	case "cash":
		col = "balance"
	}
	q := "SELECT COUNT(*), COALESCE(SUM(" + col + "),0) FROM " + table + where
	var n int
	var sum float64
	if err := s.DB().QueryRow(q).Scan(&n, &sum); err != nil {
		t.Fatal(err)
	}
	return n, sum
}

func TestReplaceDayIsIdempotent(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	d := sampleDay("2026-12-01")
	for range 2 {
		if err := s.ReplaceDay(ctx, "2026-12-01", d); err != nil {
			t.Fatal(err)
		}
	}
	for table, want := range map[string][2]float64{
		"ledger": {2, 14.5}, "production": {1, 7}, "treasury_events": {1, 3}, "cash": {2, 150},
	} {
		n, sum := count(t, s, table, "")
		if float64(n) != want[0] || sum != want[1] {
			t.Errorf("%s: got %d rows sum %v, want %v", table, n, sum, want)
		}
	}
}

func TestReplaceDayLeavesOtherDays(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	for _, day := range []string{"2026-12-01", "2026-12-02"} {
		if err := s.ReplaceDay(ctx, day, sampleDay(day)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReplaceDay(ctx, "2026-12-01", DayData{}); err != nil {
		t.Fatal(err)
	}
	if n, _ := count(t, s, "ledger", " WHERE day='2026-12-01'"); n != 0 {
		t.Errorf("replaced day ledger rows = %d", n)
	}
	if n, _ := count(t, s, "ledger", " WHERE day='2026-12-02'"); n != 2 {
		t.Errorf("other day ledger rows = %d, want 2", n)
	}
	if n, _ := count(t, s, "production", " WHERE day='2026-12-02'"); n != 1 {
		t.Errorf("other day production rows = %d, want 1", n)
	}
	if n, _ := count(t, s, "cash", " WHERE day='2026-12-02'"); n != 2 {
		t.Errorf("other day cash rows = %d, want 2", n)
	}
	if n, _ := count(t, s, "treasury_events", ""); n != 1 {
		t.Errorf("treasury_events rows = %d, want 1", n)
	}
}

func TestAddReadingsDedupes(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	r := Reading{FactionID: "f1", At: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Balance: 9}
	for range 2 {
		if err := s.AddReadings(ctx, []Reading{r}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := s.DB().QueryRow("SELECT COUNT(*) FROM treasury").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("treasury rows = %d, want 1", n)
	}
}

func TestStateRoundTripKeepsFirstRun(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	first := time.Date(2026, 12, 1, 5, 0, 0, 0, time.UTC)
	if err := s.SetState(ctx, State{LastDay: "2026-12-01", RulesVersion: 1, FirstRun: first}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(ctx, State{LastDay: "2026-12-02", RulesVersion: 2, FirstRun: first.Add(48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	st, err := s.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.FirstRun.Equal(first) || st.LastDay != "2026-12-02" || st.RulesVersion != 2 {
		t.Errorf("state = %+v", st)
	}
}

func TestOpenReadOnlyMissingFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "missing.db")
	if _, err := OpenReadOnly(p); err == nil {
		t.Fatal("want error")
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("file was created")
	}
}
