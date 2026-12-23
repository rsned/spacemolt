package home

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
)

func TestAlert_StationDanger(t *testing.T) {
	e := newEnv(t)
	e.facility(t, "b1", time.Minute, 0, "")
	e.facility(t, "b2", time.Minute, 0, "")
	e.facility(t, "b3", time.Minute, 0, "")
	e.base(t, "b1", time.Minute, "condition, hull, max_hull", "wrecked", 100, 100)
	e.base(t, "b2", time.Minute, "condition, hull, max_hull", "operational", 40, 100)
	e.base(t, "b3", time.Minute, "condition, hull, max_hull", "operational", 90, 100)
	a := run(t, e, stationDanger)
	if len(a) != 2 || !hasAlert(a, SevCritical, "b1") || !hasAlert(a, SevCritical, "station damaged") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_Upkeep(t *testing.T) {
	e := newEnv(t)
	burn := `{"steel":10}`
	e.facility(t, "red", time.Minute, 0, burn)
	e.facility(t, "yel", time.Minute, 0, burn)
	e.facility(t, "ok", time.Minute, 0, burn)
	e.base(t, "red", time.Minute, "fuel_reserve", 0)
	e.base(t, "yel", time.Minute, "fuel_reserve", 0)
	e.base(t, "ok", time.Minute, "fuel_reserve", 0)
	perDay := 10 * assets.CyclesPerDay
	stock := func(base string, days float64) {
		e.exec(t, `INSERT INTO faction_storage_items (faction_id, base_id, item_id, quantity, captured_at) VALUES (?,?,?,?,?)`,
			testFaction, base, "steel", perDay*days, ts(time.Minute))
	}
	stock("red", 0.5)
	stock("yel", 2)
	stock("ok", 10)
	a := run(t, e, upkeepRunway)
	if len(a) != 2 || !hasAlert(a, SevCritical, "red") || !hasAlert(a, SevWarning, "yel") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_PowerDeficit(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"p", "l", "n"} {
		e.facility(t, id, time.Minute, 0, "")
	}
	e.base(t, "p", time.Minute, "power_supply, power_draw", 10, 20)
	e.base(t, "l", time.Minute, "life_support_supply, life_support_demand", 5, 9)
	e.base(t, "n", time.Minute, "power_supply, power_draw", 20, 10)
	a := run(t, e, powerDeficit)
	if len(a) != 2 || !hasAlert(a, SevCritical, "power deficit") || !hasAlert(a, SevCritical, "life support") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_DamagedFacility(t *testing.T) {
	e := newEnv(t)
	e.facility(t, "old", 2*time.Hour, 1, "") // superseded by a clean newer capture
	e.facility(t, "old", time.Minute, 0, "")
	e.facility(t, "bad", time.Minute, 1, "")
	a := run(t, e, damagedFacility)
	if len(a) != 1 || !hasAlert(a, SevWarning, "bad") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_Rescue(t *testing.T) {
	e := newEnv(t)
	q := fmt.Sprintf(`[
	 {"agent_id":"t1","status":"failed","reason":"fuel-dead","error":"x","system":"S","updated_at":%q},
	 {"agent_id":"t2","status":"pending","reason":"stalled","updated_at":%q},
	 {"agent_id":"t3","status":"claimed","reason":"stalled","updated_at":%q},
	 {"agent_id":"t4","status":"done","updated_at":%q}]`, ts(time.Hour), ts(time.Minute), ts(time.Minute), ts(time.Minute))
	if err := os.WriteFile(filepath.Join(e.src.OvermindDir, "rescue-queue.json"), []byte(q), 0o644); err != nil {
		t.Fatal(err)
	}
	a := run(t, e, rescueQueue)
	if len(a) != 3 || !hasAlert(a, SevCritical, "t1") || !hasAlert(a, SevNotice, "t2") || !hasAlert(a, SevNotice, "t3") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_RescueMissingFile(t *testing.T) {
	e := newEnv(t)
	if a := run(t, e, rescueQueue); len(a) != 0 {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_ShipDestroyed(t *testing.T) {
	e := newEnv(t)
	e.exec(t, `INSERT INTO agent_profile (player_id, username, captured_at) VALUES ('ours','trucker-9',?)`, ts(0))
	ins := func(pid string, id int, ago time.Duration) {
		e.exec(t, `INSERT INTO action_log_events (player_id, event_id, event_type, created_at, data_json) VALUES (?,?,?,?,?)`,
			pid, id, "combat.ship_destroyed", ts(ago), `{"cause":"combat","ship_class":"prospect","system_id":"mebsuta"}`)
	}
	ins("ours", 1, time.Hour)
	ins("ours", 2, 30*time.Hour)  // too old
	ins("stranger", 3, time.Hour) // not ours
	a := run(t, e, shipDestroyed)
	if len(a) != 1 || !hasAlert(a, SevCritical, "trucker-9") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_Stale(t *testing.T) {
	e := newEnv(t)
	e.facility(t, "fresh", time.Minute, 0, "")
	e.facility(t, "old", time.Minute, 0, "")
	e.base(t, "fresh", 10*time.Minute, "hull", 1)
	e.base(t, "old", 3*time.Hour, "hull", 1)
	e.exec(t, `INSERT INTO faction_storage_items (faction_id, base_id, item_id, captured_at) VALUES (?,?,?,?)`,
		testFaction, "fresh", "x", ts(5*time.Hour))
	a := run(t, e, staleData)
	if len(a) != 2 || !hasAlert(a, SevWarning, "old") || !hasAlert(a, SevWarning, "faction storage") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_StaleEmptyDB(t *testing.T) {
	e := newEnv(t)
	a := run(t, e, staleData)
	if !hasAlert(a, SevWarning, "no station captures") || !hasAlert(a, SevWarning, "storage snapshot missing") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlerts_RankTop5(t *testing.T) {
	var in []Alert
	for i := range 7 {
		in = append(in, Alert{Severity: 1 + i%3, Subject: fmt.Sprint(i), DataAt: testNow.Add(-time.Duration(i) * time.Minute)})
	}
	top, more := Rank(in, 5)
	if len(top) != 5 || more != 2 {
		t.Fatalf("len %d more %d", len(top), more)
	}
	for i := 1; i < len(top); i++ {
		p, c := top[i-1], top[i]
		if p.Severity < c.Severity || (p.Severity == c.Severity && p.DataAt.Before(c.DataAt)) {
			t.Errorf("order broken at %d: %+v then %+v", i, p, c)
		}
	}
}

func TestRunProviders_SkipsErrors(t *testing.T) {
	e := newEnv(t)
	bad := func(_ context.Context, _ Sources, _ *assets.Store) ([]Alert, error) { return nil, fmt.Errorf("boom") }
	good := func(_ context.Context, _ Sources, _ *assets.Store) ([]Alert, error) {
		return []Alert{{Severity: 1}}, nil
	}
	if a := RunProviders(context.Background(), e.src, e.store, []Provider{bad, good}); len(a) != 1 {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_RescueFailedAgeBoundary(t *testing.T) {
	e := newEnv(t)
	q := fmt.Sprintf(`[{"agent_id":"fresh","status":"failed","updated_at":%q},
	 {"agent_id":"old","status":"failed","updated_at":%q},
	 {"agent_id":"unknown","status":"failed","error":"jump failed"}]`, ts(23*time.Hour), ts(25*time.Hour))
	if err := os.WriteFile(filepath.Join(e.src.OvermindDir, "rescue-queue.json"), []byte(q), 0o644); err != nil {
		t.Fatal(err)
	}
	a := run(t, e, rescueQueue)
	if !hasAlert(a, SevCritical, "fresh") || !hasAlert(a, SevNotice, "old") || !hasAlert(a, SevNotice, "unknown") || !hasAlert(a, SevNotice, "jump failed") {
		t.Errorf("alerts %+v", a)
	}
}

func TestAlert_StaleSeverityBoundary(t *testing.T) {
	e := newEnv(t)
	e.facility(t, "w", time.Minute, 0, "")
	e.facility(t, "c", time.Minute, 0, "")
	e.base(t, "w", 23*time.Hour, "hull", 1)
	e.base(t, "c", 25*time.Hour, "hull", 1)
	e.exec(t, `INSERT INTO faction_storage_items (faction_id, base_id, item_id, captured_at) VALUES (?,?,?,?)`,
		testFaction, "w", "x", ts(time.Minute))
	a := run(t, e, staleData)
	if !hasAlert(a, SevWarning, "w stale") || !hasAlert(a, SevCritical, "c stale") || len(a) != 2 {
		t.Errorf("alerts %+v", a)
	}
}

func TestRank_ZeroDataAtFirstWithinSeverity(t *testing.T) {
	top, _ := Rank([]Alert{{Severity: 2, Subject: "old", DataAt: testNow.Add(-time.Hour)}, {Severity: 2, Subject: "none"}}, 5)
	if top[0].Subject != "none" {
		t.Errorf("order %+v", top)
	}
}

// Operator 2026-12-22: failed-rescue alerts from 11, 18 and 43 days ago sat on
// the alerts page. Anything whose data is older than AlertExpiry drops off;
// fleets restart more often than that, so a live problem re-raises itself.
// Stale-data alerts are exempt: an old DataAt IS their problem.
func TestRunProviders_ExpiresOldAlerts(t *testing.T) {
	e := newEnv(t)
	p := func(_ context.Context, _ Sources, _ *assets.Store) ([]Alert, error) {
		return []Alert{
			{Severity: SevNotice, Subject: "fresh", DataAt: testNow.Add(-AlertExpiry + time.Hour)},
			{Severity: SevNotice, Subject: "expired", DataAt: testNow.Add(-AlertExpiry - time.Hour)},
			{Severity: SevNotice, Subject: "undated"},
			{Severity: SevCritical, Subject: "stale", DataAt: testNow.Add(-43 * 24 * time.Hour), NoExpiry: true},
		}, nil
	}
	got := map[string]bool{}
	for _, a := range RunProviders(context.Background(), e.src, e.store, []Provider{p}) {
		got[a.Subject] = true
	}
	if !got["fresh"] || got["expired"] || !got["undated"] || !got["stale"] {
		t.Errorf("kept %v, want fresh, undated and stale only", got)
	}
}
