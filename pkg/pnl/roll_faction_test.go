package pnl

import "testing"

const factionLogSchema = `
CREATE TABLE faction_log_events (faction_id TEXT NOT NULL, event_id INTEGER NOT NULL, event_type TEXT NOT NULL,
  category TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL DEFAULT '', data_json TEXT NOT NULL DEFAULT '{}',
  PRIMARY KEY (faction_id, event_id));
CREATE TABLE faction_log_cursor (faction_id TEXT PRIMARY KEY, next_since_id INTEGER NOT NULL DEFAULT 0,
  events_stored INTEGER NOT NULL DEFAULT 0, caught_up INTEGER NOT NULL DEFAULT 0, captured_at TEXT NOT NULL DEFAULT '');
`

func (a *assetsFixture) addFaction(t *testing.T, faction string, id int, typ, at, dataJSON string) {
	t.Helper()
	if _, err := a.db.Exec("INSERT INTO faction_log_events(faction_id,event_id,event_type,created_at,data_json) VALUES(?,?,?,?,?)",
		faction, id, typ, at, dataJSON); err != nil {
		t.Fatal(err)
	}
}

func treasuryByBucket(t *testing.T, s *Store, day string) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	rows, err := s.DB().Query("SELECT bucket, SUM(amount) FROM ledger WHERE account='treasury' AND faction_id='F' AND day=? GROUP BY bucket", day)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var b string
		var v float64
		if err := rows.Scan(&b, &v); err != nil {
			t.Fatal(err)
		}
		out[b] = v
	}
	return out
}

func TestRollBooksFactionLog(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	if _, err := a.db.Exec(factionLogSchema); err != nil {
		t.Fatal(err)
	}
	// A member's own deposit: in both logs under one id, booked once.
	a.add(t, "p1", "faction.deposit", "2026-12-27T09:00:00Z", `{"credits":"500","faction_id":"F"}`)
	a.addFaction(t, "F", a.nextID, "faction.deposit", "2026-12-27T09:00:00Z", `{"credits":"500","faction_id":"F"}`)
	// Treasury-only events.
	a.addFaction(t, "F", 9001, "faction.rent_paid", "2026-12-27T10:00:00Z", `{"cost":30,"cycles":1}`)
	a.addFaction(t, "F", 9002, "faction.rent_paid", "2026-12-27T11:00:00Z", `{"cost":12,"cycles":1}`)
	a.addFaction(t, "F", 9003, "faction.maintenance_paid", "2026-12-27T11:00:00Z", `{"labor_cost":80}`)
	a.addFaction(t, "F", 9004, "faction.rent_received", "2026-12-27T12:00:00Z", `{"credits":5}`)
	a.addFaction(t, "F", 9005, "faction.refuel", "2026-12-27T12:00:00Z", `{"fuel":5}`)
	// A day with faction events and no member events still gets them.
	a.addFaction(t, "F", 9006, "faction.rent_paid", "2026-12-26T10:00:00Z", `{"cost":7}`)
	a.add(t, "p1", "trading.exchange_fill", "2026-12-25T10:00:00Z", sale("100"))

	mustRoll(t, a, s, rollOpts())
	got := treasuryByBucket(t, s, "2026-12-27")
	want := map[string]float64{BucketTransfer: 500, BucketRent: -42, BucketFacilityLabor: -80, BucketStationIncome: 5}
	if len(got) != len(want) {
		t.Errorf("27th treasury = %v, want %v", got, want)
	}
	for b, v := range want {
		if got[b] != v {
			t.Errorf("27th %s = %v, want %v", b, got[b], v)
		}
	}
	if got := treasuryByBucket(t, s, "2026-12-26"); got[BucketRent] != -7 {
		t.Errorf("26th rent = %v, want -7", got[BucketRent])
	}
	var n int
	if err := s.DB().QueryRow("SELECT COUNT(*) FROM treasury_events WHERE faction_id='F'").Scan(&n); err != nil || n != 6 {
		t.Errorf("treasury events = %d, %v; want 6", n, err)
	}

	// Rolling again changes nothing.
	before := ledgerDump(t, s)
	mustRoll(t, a, s, rollOpts())
	if after := ledgerDump(t, s); after != before {
		t.Errorf("second roll changed the ledger:\n%s\n---\n%s", before, after)
	}
}

// A faction log still being walked back gains rows on days rolled long ago;
// the next roll must redo them.
func TestRollRedoesHistoryWhileFactionLogBackfills(t *testing.T) {
	a, s := newAssets(t), newTestStore(t)
	if _, err := a.db.Exec(factionLogSchema + `INSERT INTO faction_log_cursor(faction_id, caught_up) VALUES('F', 0);`); err != nil {
		t.Fatal(err)
	}
	a.add(t, "p1", "trading.exchange_fill", "2026-11-02T10:00:00Z", sale("100"))
	a.add(t, "p1", "trading.exchange_fill", "2026-12-27T10:00:00Z", sale("100"))
	mustRoll(t, a, s, rollOpts())

	a.addFaction(t, "F", 9001, "faction.rent_paid", "2026-11-03T10:00:00Z", `{"cost":30}`)
	mustRoll(t, a, s, rollOpts())
	if got := treasuryByBucket(t, s, "2026-11-03"); got[BucketRent] != -30 {
		t.Fatalf("backfilled rent = %v, want -30", got[BucketRent])
	}

	// Once caught up, an old row no longer forces a full roll.
	if _, err := a.db.Exec("UPDATE faction_log_cursor SET caught_up = 1"); err != nil {
		t.Fatal(err)
	}
	a.addFaction(t, "F", 9002, "faction.rent_paid", "2026-11-04T10:00:00Z", `{"cost":99}`)
	if res := mustRoll(t, a, s, rollOpts()); res.From <= "2026-11-04" {
		t.Errorf("caught-up roll started at %s, want an incremental roll", res.From)
	}
}
