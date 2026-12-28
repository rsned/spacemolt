package pnl

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"testing"
	"time"
)

const assetsSchema = `
CREATE TABLE agents (player_id TEXT PRIMARY KEY, agent_id TEXT NOT NULL DEFAULT '', username TEXT NOT NULL DEFAULT '',
  first_seen TEXT NOT NULL DEFAULT '', last_seen TEXT NOT NULL DEFAULT '');
CREATE TABLE agent_profile (player_id TEXT PRIMARY KEY, username TEXT NOT NULL DEFAULT '', faction_id TEXT NOT NULL DEFAULT '',
  captured_at TEXT NOT NULL DEFAULT '');
CREATE TABLE faction_profile (faction_id TEXT PRIMARY KEY, name TEXT NOT NULL DEFAULT '', tag TEXT NOT NULL DEFAULT '',
  treasury INTEGER NOT NULL DEFAULT 0, captured_at TEXT NOT NULL DEFAULT '');
CREATE TABLE action_log_events (player_id TEXT NOT NULL, event_id INTEGER NOT NULL, event_type TEXT NOT NULL,
  category TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL DEFAULT '', data_json TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (player_id, event_id));
CREATE INDEX idx_action_log_events_type ON action_log_events(event_type, created_at DESC);
CREATE INDEX idx_action_log_events_player ON action_log_events(player_id, created_at DESC);
INSERT INTO agents(player_id, agent_id, username) VALUES('p1','miner-1','Miner One'),('p2','hauler-1','Hauler One');
INSERT INTO agent_profile(player_id, username, faction_id) VALUES('p1','Miner One','F'),('p2','Hauler One','F');
`

var rollNow = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

type assetsFixture struct {
	db     *sql.DB
	nextID int
}

func newAssets(t *testing.T) *assetsFixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "assets.db")
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath())
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(assetsSchema); err != nil {
		t.Fatal(err)
	}
	return &assetsFixture{db: db}
}

func (a *assetsFixture) add(t *testing.T, player, typ, at, dataJSON string) {
	t.Helper()
	a.nextID++
	if _, err := a.db.Exec("INSERT INTO action_log_events(player_id,event_id,event_type,created_at,data_json) VALUES(?,?,?,?,?)",
		player, a.nextID, typ, at, dataJSON); err != nil {
		t.Fatal(err)
	}
}

func rollOpts() RollOptions {
	return RollOptions{FleetOf: map[string]string{"miner-1": "miners"}, Now: rollNow}
}

func mustRoll(t *testing.T, a *assetsFixture, s *Store, opt RollOptions) RollResult {
	t.Helper()
	res, err := Roll(context.Background(), a.db, s, opt)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func sale(total string) string { return `{"role":"seller","total":"` + total + `","base_id":"b"}` }

func TestRollBackfillsFromEarliestEvent(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "trading.exchange_fill", "2026-12-20T10:00:00Z", sale("100"))
	a.add(t, "p1", "trading.exchange_fill", "2026-12-21T10:00:00Z", sale("200"))
	a.add(t, "p2", "trading.exchange_fill", "2026-12-22T10:00:00Z", sale("300"))
	a.add(t, "p2", "trading.exchange_fill", "2026-12-28T01:00:00Z", sale("999")) // today: not rolled
	res := mustRoll(t, a, s, rollOpts())
	if res.From != "2026-12-20" || res.To != "2026-12-27" || res.Days != 8 {
		t.Fatalf("result = %+v", res)
	}
	var days int
	if err := s.DB().QueryRow("SELECT COUNT(DISTINCT day) FROM ledger").Scan(&days); err != nil {
		t.Fatal(err)
	}
	if days != 3 {
		t.Fatalf("ledger days = %d, want 3", days)
	}
	if _, sum := count(t, s, "ledger", ""); sum != 600 {
		t.Fatalf("sum = %v, want 600", sum)
	}
	var agent, fleet, faction string
	if err := s.DB().QueryRow("SELECT agent_id, fleet, faction_id FROM ledger WHERE day='2026-12-20'").Scan(&agent, &fleet, &faction); err != nil {
		t.Fatal(err)
	}
	if agent != "miner-1" || fleet != "miners" || faction != "F" {
		t.Fatalf("row = %s %s %s", agent, fleet, faction)
	}
	st, err := s.State(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.LastDay != "2026-12-27" || st.RulesVersion != RulesVersion || st.FirstRun.IsZero() {
		t.Fatalf("state = %+v", st)
	}
}

func TestRollIsIdempotent(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "trading.exchange_fill", "2026-12-25T10:00:00Z", sale("100"))
	a.add(t, "p1", "trading.exchange_fill", "2026-12-26T10:00:00Z", sale("200"))
	a.add(t, "p1", "trading.exchange_fill", "2026-12-26T11:00:00Z", sale("50"))
	a.add(t, "p2", "ship.refuel", "2026-12-27T10:00:00Z", `{"base_id":"x","total_cost":"30","tax_amount":"3"}`)
	mustRoll(t, a, s, rollOpts())
	n1, sum1 := count(t, s, "ledger", "")
	mustRoll(t, a, s, rollOpts())
	n2, sum2 := count(t, s, "ledger", "")
	if n1 != n2 || sum1 != sum2 {
		t.Fatalf("first (%d, %v) second (%d, %v)", n1, sum1, n2, sum2)
	}
	if sum1 != 320 {
		t.Fatalf("sum = %v, want 320", sum1)
	}
	var events int
	if err := s.DB().QueryRow("SELECT events FROM ledger WHERE day='2026-12-26'").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 2 {
		t.Fatalf("events = %d, want 2", events)
	}
}

func TestRollPicksUpLateEvent(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "trading.exchange_fill", "2026-12-20T10:00:00Z", sale("100"))
	mustRoll(t, a, s, rollOpts())
	a.add(t, "p1", "trading.exchange_fill", "2026-12-26T10:00:00Z", sale("40"))
	res := mustRoll(t, a, s, rollOpts())
	if res.From != "2026-12-25" || res.To != "2026-12-27" {
		t.Fatalf("result = %+v", res)
	}
	if _, sum := count(t, s, "ledger", ""); sum != 140 {
		t.Fatalf("sum = %v, want 140", sum)
	}
}

func TestRollIgnoresEventOlderThanTrailingWindow(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "trading.exchange_fill", "2026-12-10T10:00:00Z", sale("100"))
	mustRoll(t, a, s, rollOpts())
	a.add(t, "p1", "trading.exchange_fill", "2026-12-18T10:00:00Z", sale("40"))
	mustRoll(t, a, s, rollOpts())
	if _, sum := count(t, s, "ledger", ""); sum != 100 {
		t.Fatalf("sum = %v, want 100 (late event outside the window is not picked up)", sum)
	}
}

func TestRollUnknownPlayer(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "stranger", "trading.exchange_fill", "2026-12-27T10:00:00Z", sale("10"))
	w, err := LoadWorld(context.Background(), a.db, rollOpts())
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Actors["stranger"]; got != (Actor{PlayerID: "stranger", AgentID: "stranger", Fleet: "other"}) {
		t.Fatalf("actor = %+v", got)
	}
	mustRoll(t, a, s, rollOpts())
	var agent, faction, fleet string
	if err := s.DB().QueryRow("SELECT agent_id, faction_id, fleet FROM ledger WHERE player_id='stranger'").Scan(&agent, &faction, &fleet); err != nil {
		t.Fatal(err)
	}
	if agent != "stranger" || faction != "" || fleet != "other" {
		t.Fatalf("row = %q %q %q", agent, faction, fleet)
	}
}

func TestRollStoresCashAndReadings(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "session.daily_balance", "2026-12-20T00:30:00Z", `{"balance":"400","date":"2026-12-20"}`)
	a.add(t, "p1", "session.daily_balance", "2026-12-20T00:40:00Z", `{"balance":"500","date":"2026-12-20"}`)
	if _, err := a.db.Exec("INSERT INTO faction_profile(faction_id, treasury, captured_at) VALUES('F', 12345, '2026-12-27T09:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	mustRoll(t, a, s, rollOpts())
	var bal float64
	// The reading dated the 20th is logged at the start of the 20th: the 19th's closing balance.
	if err := s.DB().QueryRow("SELECT balance FROM cash WHERE day='2026-12-19' AND player_id='p1'").Scan(&bal); err != nil {
		t.Fatal(err)
	}
	if bal != 500 {
		t.Fatalf("cash = %v, want 500", bal)
	}
	mustRoll(t, a, s, rollOpts())
	var n int
	var sum float64
	if err := s.DB().QueryRow("SELECT COUNT(*), SUM(balance) FROM treasury").Scan(&n, &sum); err != nil {
		t.Fatal(err)
	}
	if n != 1 || sum != 12345 {
		t.Fatalf("treasury readings = %d, %v", n, sum)
	}
}

// A session.daily_balance dated D is logged around 00:xx UTC on D, after the
// whole of D-1 (live: a 1,002,966 buy at 03:46 on 2026-12-27 shows first in the
// reading dated 2026-12-28), so it is D-1's closing balance. Yesterday's
// closing comes from a reading logged today, outside the days rolled.
func TestRollCashIsNextDaysReading(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "session.daily_balance", "2026-12-27T00:59:00Z", `{"balance":"22021223","date":"2026-12-27"}`)
	a.add(t, "p1", "trading.exchange_fill", "2026-12-27T03:46:29Z",
		`{"role":"buyer","base_id":"b","item_id":"frame","total":"1000000","sales_tax":"2966"}`)
	a.add(t, "p1", "session.daily_balance", "2026-12-28T00:36:15Z", `{"balance":"21018257","date":"2026-12-28"}`)
	mustRoll(t, a, s, rollOpts())
	cash := func(day string) float64 {
		t.Helper()
		var bal float64
		if err := s.DB().QueryRow("SELECT balance FROM cash WHERE day=? AND player_id='p1'", day).Scan(&bal); err != nil {
			t.Fatalf("cash %s: %v", day, err)
		}
		return bal
	}
	if got := cash("2026-12-26"); got != 22021223 {
		t.Errorf("closing 2026-12-26 = %v, want 22021223", got)
	}
	if got := cash("2026-12-27"); got != 21018257 {
		t.Errorf("closing 2026-12-27 = %v, want 21018257 (from the reading logged today)", got)
	}
	if n, _ := count(t, s, "cash", " WHERE day='2026-12-28'"); n != 0 {
		t.Errorf("%d cash rows for today, want none", n)
	}

	// An incremental roll (from 2026-12-25) keeps the closing of the day before its range.
	a.add(t, "p1", "session.daily_balance", "2026-12-25T00:10:00Z", `{"balance":"7","date":"2026-12-25"}`)
	a.add(t, "p1", "session.daily_balance", "2026-12-26T00:10:00Z", `{"balance":"22021223","date":"2026-12-26"}`)
	if err := s.ReplaceDay(context.Background(), "2026-12-24", DayData{Cash: map[string]float64{"p1": 9}}); err != nil {
		t.Fatal(err)
	}
	mustRoll(t, a, s, rollOpts())
	if got := cash("2026-12-24"); got != 9 {
		t.Errorf("closing 2026-12-24 = %v, want 9 (the day before the range is left alone)", got)
	}
	if got := cash("2026-12-25"); got != 22021223 {
		t.Errorf("closing 2026-12-25 = %v, want 22021223", got)
	}
}

func TestRollDerivesOwnStations(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "faction.facility_built", "2026-12-24T10:00:00Z", `{"base_id":"0123456789abcdef0123456789abcdef","cost":"1000","materials":"[]"}`)
	a.add(t, "p2", "ship.refuel", "2026-12-25T10:00:00Z", `{"base_id":"0123456789abcdef0123456789abcdef","total_cost":"50","tax_amount":"0"}`)
	w, err := LoadWorld(context.Background(), a.db, rollOpts())
	if err != nil {
		t.Fatal(err)
	}
	if w.OwnStations["0123456789abcdef0123456789abcdef"] != "F" {
		t.Fatalf("own stations = %v", w.OwnStations)
	}
	mustRoll(t, a, s, rollOpts())
	n, sum := count(t, s, "ledger", " WHERE day='2026-12-25' AND counterparty='internal'")
	if n != 2 || sum != 0 {
		t.Fatalf("internal rows = %d, sum %v", n, sum)
	}
	tn, tsum := count(t, s, "treasury_events", "")
	if tn != 2 || tsum != -950 {
		t.Fatalf("treasury events = %d, sum %v (want build -1000 and station income +50)", tn, tsum)
	}
}

func TestRollRulesVersionChangeRerollsAll(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "trading.exchange_fill", "2026-12-10T10:00:00Z", sale("100"))
	mustRoll(t, a, s, rollOpts())
	a.add(t, "p1", "trading.exchange_fill", "2026-12-12T10:00:00Z", sale("40"))
	if err := s.SetState(context.Background(), State{LastDay: "2026-12-27", RulesVersion: RulesVersion - 1}); err != nil {
		t.Fatal(err)
	}
	res := mustRoll(t, a, s, rollOpts())
	if res.From != "2026-12-10" || res.To != "2026-12-27" {
		t.Fatalf("result = %+v", res)
	}
	if _, sum := count(t, s, "ledger", ""); sum != 140 {
		t.Fatalf("sum = %v, want 140", sum)
	}
}

func TestRollBooksSalesTaxOncePerOrder(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	fill := `{"role":"buyer","base_id":"b","item_id":"iron_ore","total":"100","sales_tax":"7"}`
	a.add(t, "p1", "trading.exchange_fill", "2026-12-27T10:00:00Z", fill)
	a.add(t, "p1", "trading.exchange_fill", "2026-12-27T10:00:00Z", fill)
	mustRoll(t, a, s, rollOpts())
	if n, sum := count(t, s, "ledger", " WHERE bucket='tax_sales'"); n != 1 || sum != -7 {
		t.Fatalf("tax_sales = %d rows, sum %v; want one -7", n, sum)
	}
	if _, sum := count(t, s, "ledger", " WHERE bucket='purchases'"); sum != -200 {
		t.Fatalf("purchases = %v, want -200", sum)
	}
}

func TestRollCountsUnclassified(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	a.add(t, "p1", "mystery.charge", "2026-12-27T10:00:00Z", `{"amount":"55"}`)
	a.add(t, "p1", "mystery.charge", "2026-12-27T11:00:00Z", `{"amount":55}`)
	res := mustRoll(t, a, s, rollOpts())
	if res.Unclassified != 2 {
		t.Fatalf("unclassified = %d, want 2", res.Unclassified)
	}
	var amount float64
	var events int
	if err := s.DB().QueryRow("SELECT amount, events FROM ledger WHERE bucket='unclassified'").Scan(&amount, &events); err != nil {
		t.Fatal(err)
	}
	if amount != 0 || events != 2 {
		t.Fatalf("unclassified row = %v, %d", amount, events)
	}
}

func TestDecodeData(t *testing.T) {
	got, err := decodeData(`{"s":"x","n":12.5,"b":true,"a":[{"item_id":"i","quantity":2}],"z":null}`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"s": "x", "n": "12.5", "b": "true", "a": `[{"item_id":"i","quantity":2}]`}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestLoadWorldOwnStationsOnlyPlayerBases(t *testing.T) {
	a := newAssets(t)
	hex := "c976fa7df53c87f9616165d7d411b41a"
	a.add(t, "p1", "faction.facility_built", "2026-12-24T10:00:00Z", `{"base_id":"voss_redoubt_station","cost":"10"}`)
	a.add(t, "p1", "faction.facility_upgraded", "2026-12-24T11:00:00Z", `{"base_id":"`+hex+`","cost":"10"}`)
	a.add(t, "p1", "faction.facility_built", "2026-12-24T12:00:00Z", `{"base_id":"C976FA7DF53C87F9616165D7D411B41A","cost":"10"}`)
	opt := rollOpts()
	opt.OwnStations = map[string]string{"grand_exchange_station": "G"}
	w, err := LoadWorld(context.Background(), a.db, opt)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{hex: "F", "grand_exchange_station": "G"}
	if len(w.OwnStations) != len(want) {
		t.Fatalf("own stations = %v, want %v", w.OwnStations, want)
	}
	for k, v := range want {
		if w.OwnStations[k] != v {
			t.Fatalf("own stations = %v, want %v", w.OwnStations, want)
		}
	}
}

// faction.station_revenue is the payer's record of a station payment. With a
// ship.refuel (or service fee, repair) in the same second it is the same money
// and is dropped; alone it is the only record and is booked.
func TestRollStationRevenueMirrorDropped(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	const at = "2026-12-25T00:27:17Z"
	a.add(t, "p2", "faction.station_revenue", at,
		`{"amount":"1950","base_id":"ecd8eb6e6eecf2285445266f9d771d73","payer":"Hauler One","payer_id":"p2","reason":"refuel"}`)
	a.add(t, "p2", "ship.refuel", at,
		`{"ally_fuel":"0","base_id":"ecd8eb6e6eecf2285445266f9d771d73","faction_fuel":"0","fuel":"78","market_cost":"1950","tax_amount":"0","total_cost":"1950"}`)
	a.add(t, "p2", "faction.station_revenue", "2026-12-25T01:27:20Z",
		`{"amount":"2125","base_id":"ecd8eb6e6eecf2285445266f9d771d73","payer":"Hauler One","payer_id":"p2","reason":"refuel"}`)
	a.add(t, "p2", "credits.service_fee", "2026-12-25T02:00:00Z",
		`{"amount":"200","base_id":"c4d82c6e3075aca98e20c990bfa5c615","reason":"gate toll"}`)
	a.add(t, "p2", "faction.station_revenue", "2026-12-25T02:00:00Z",
		`{"amount":"200","base_id":"c4d82c6e3075aca98e20c990bfa5c615","payer_id":"p2","reason":"gate toll"}`)
	mustRoll(t, a, s, rollOpts())
	if n, sum := count(t, s, "ledger", " WHERE bucket='fuel'"); sum != -1950-2125 {
		t.Fatalf("fuel = %d rows, sum %v; want -4075 (refuel once, the unmatched revenue once)", n, sum)
	}
	if _, sum := count(t, s, "ledger", " WHERE bucket='service_fees'"); sum != -200 {
		t.Fatalf("service fees = %v, want -200", sum)
	}
}

func refuelAt(t *testing.T, a *assetsFixture, at, cost string) {
	t.Helper()
	a.add(t, "p2", "ship.refuel", at, `{"base_id":"ecd8eb6e6eecf2285445266f9d771d73","fuel":"78","tax_amount":"0","total_cost":"`+cost+`"}`)
}

func mirrorAt(t *testing.T, a *assetsFixture, at, amount string) {
	t.Helper()
	a.add(t, "p2", "faction.station_revenue", at,
		`{"amount":"`+amount+`","base_id":"ecd8eb6e6eecf2285445266f9d771d73","payer_id":"p2","reason":"refuel"}`)
}

func fuelByDay(t *testing.T, s *Store) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	rows, err := s.DB().Query("SELECT day, SUM(amount) FROM ledger WHERE bucket='fuel' GROUP BY day")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var day string
		var sum float64
		if err := rows.Scan(&day, &sum); err != nil {
			t.Fatal(err)
		}
		out[day] = sum
	}
	return out
}

func TestRollStationRevenuePairsWithinOneSecond(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	mirrorAt(t, a, "2026-12-25T10:00:00Z", "1950")
	refuelAt(t, a, "2026-12-25T10:00:01Z", "1950")
	mirrorAt(t, a, "2026-12-25T11:00:00Z", "500") // 1s apart but a different amount: both book
	refuelAt(t, a, "2026-12-25T11:00:01Z", "400")
	mustRoll(t, a, s, rollOpts())
	if got := fuelByDay(t, s); got["2026-12-25"] != -1950-500-400 {
		t.Fatalf("fuel = %v, want -2850", got)
	}
}

// Pairing stays within a UTC day: a record and its refuel on either side of
// midnight both book (the documented limit).
func TestRollStationRevenueMidnightBooksBoth(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	mirrorAt(t, a, "2026-12-24T23:59:59Z", "1950")
	refuelAt(t, a, "2026-12-25T00:00:00Z", "1950")
	mustRoll(t, a, s, rollOpts())
	if got := fuelByDay(t, s); got["2026-12-24"] != -1950 || got["2026-12-25"] != -1950 {
		t.Fatalf("fuel by day = %v, want -1950 on each day", got)
	}
}

func fuelTotal(t *testing.T, s *Store) float64 {
	t.Helper()
	var total float64
	for _, v := range fuelByDay(t, s) {
		total += v
	}
	return total
}

func TestRollStationRevenuePairing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		events func(*testing.T, *assetsFixture)
		want   float64
	}{
		{"trailing records", func(t *testing.T, a *assetsFixture) {
			refuelAt(t, a, "2026-12-25T10:00:00Z", "100")
			mirrorAt(t, a, "2026-12-25T10:00:01Z", "100")
			refuelAt(t, a, "2026-12-25T10:00:01Z", "100")
			mirrorAt(t, a, "2026-12-25T10:00:02Z", "100")
		}, -200},
		{"leading records", func(t *testing.T, a *assetsFixture) {
			mirrorAt(t, a, "2026-12-25T10:00:00Z", "100")
			refuelAt(t, a, "2026-12-25T10:00:01Z", "100")
			mirrorAt(t, a, "2026-12-25T10:00:01Z", "100")
			refuelAt(t, a, "2026-12-25T10:00:02Z", "100")
		}, -200},
		{"one refuel, two records", func(t *testing.T, a *assetsFixture) {
			refuelAt(t, a, "2026-12-25T10:00:00Z", "100")
			mirrorAt(t, a, "2026-12-25T10:00:00Z", "100")
			mirrorAt(t, a, "2026-12-25T10:00:01Z", "100")
		}, -200},
		{"same second, different amounts", func(t *testing.T, a *assetsFixture) {
			refuelAt(t, a, "2026-12-25T10:00:00Z", "34")
			mirrorAt(t, a, "2026-12-25T10:00:00Z", "50")
		}, -84},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, s := newAssets(t), newTestStore(t)
			tc.events(t, a)
			mustRoll(t, a, s, rollOpts())
			if got := fuelTotal(t, s); got != tc.want {
				t.Fatalf("fuel = %v, want %v", got, tc.want)
			}
		})
	}
}

// Rolling the same days again, or only the later day, reproduces every sum.
func TestRollStationRevenueIdempotent(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	refuelAt(t, a, "2026-12-26T23:59:58Z", "100")
	mirrorAt(t, a, "2026-12-26T23:59:59Z", "100")
	mirrorAt(t, a, "2026-12-26T23:59:59Z", "70")  // fallback
	mirrorAt(t, a, "2026-12-27T00:00:00Z", "100") // across midnight: books
	refuelAt(t, a, "2026-12-27T00:00:00Z", "40")
	mirrorAt(t, a, "2026-12-27T00:00:01Z", "40")
	sums := func() string {
		var out string
		rows, err := s.DB().Query("SELECT day, bucket, SUM(amount), SUM(events) FROM ledger GROUP BY day, bucket ORDER BY day, bucket")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var day, bucket string
			var amount float64
			var events int
			if err := rows.Scan(&day, &bucket, &amount, &events); err != nil {
				t.Fatal(err)
			}
			out += fmt.Sprintf("%s %s %v %d; ", day, bucket, amount, events)
		}
		return out
	}
	mustRoll(t, a, s, rollOpts())
	want := sums()
	if got := fuelTotal(t, s); got != -100-70-100-40 {
		t.Fatalf("fuel = %v, want -310", got)
	}
	mustRoll(t, a, s, rollOpts()) // incremental, both days again
	if got := sums(); got != want {
		t.Fatalf("after a re-roll:\n got %s\nwant %s", got, want)
	}
	if err := s.SetState(context.Background(), State{LastDay: "2026-12-29", RulesVersion: RulesVersion}); err != nil {
		t.Fatal(err)
	}
	mustRoll(t, a, s, RollOptions{FleetOf: rollOpts().FleetOf, Now: rollNow}) // from 2026-12-27: only the later day
	if got := sums(); got != want {
		t.Fatalf("after rolling the later day alone:\n got %s\nwant %s", got, want)
	}
}
