package knowledge

import (
	"context"
	"testing"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func readEffects(t *testing.T, kb *SQLiteKB, poiID string) map[string][4]int64 {
	t.Helper()
	rows, err := kb.db.Query(`SELECT category, extra_output_pct, labor_pct, speed_pct, seen_tick FROM poi_location_effects WHERE poi_id=?`, poiID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string][4]int64{}
	for rows.Next() {
		var c string
		var v [4]int64
		if err := rows.Scan(&c, &v[0], &v[1], &v[2], &v[3]); err != nil {
			t.Fatal(err)
		}
		got[c] = v
	}
	return got
}

// Driftwood IV's get_poi (2026-12-19): a read with effects replaces the POI's
// set; a read without them (every other path) keeps it.
func TestRememberPOI_LocationEffects(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	base := POI{ID: "driftwood_iv", SystemID: "driftwood", Name: "Driftwood IV", Type: "planet"}

	p := base
	p.LastUpdatedTick = 100
	p.LocationEffects = []serverapi.POILocationEffect{
		{Category: "Ice Melting", ExtraOutputPct: 2},
		{Category: "Hydroponic Farming", LaborPct: 10, SpeedPct: -25},
		{Category: "Smelting", ExtraOutputPct: 2},
	}
	if err := kb.RememberPOI(ctx, p); err != nil {
		t.Fatal(err)
	}
	got := readEffects(t, kb, "driftwood_iv")
	if len(got) != 3 || got["Hydroponic Farming"] != [4]int64{0, 10, -25, 100} || got["Ice Melting"] != [4]int64{2, 0, 0, 100} {
		t.Fatalf("first read: %v", got)
	}

	p = base
	p.LastUpdatedTick = 200
	if err := kb.RememberPOI(ctx, p); err != nil {
		t.Fatal(err)
	}
	if kept := readEffects(t, kb, "driftwood_iv"); len(kept) != 3 {
		t.Fatalf("effect-less read must keep the set: %v", kept)
	}

	p.LastUpdatedTick = 300
	p.LocationEffects = []serverapi.POILocationEffect{{Category: "Ice Melting", ExtraOutputPct: 2}, {Category: "Hydroponic Farming", LaborPct: 10, SpeedPct: -25}}
	if err := kb.RememberPOI(ctx, p); err != nil {
		t.Fatal(err)
	}
	got = readEffects(t, kb, "driftwood_iv")
	if _, stale := got["Smelting"]; stale || len(got) != 2 || got["Ice Melting"][3] != 300 {
		t.Fatalf("a newer read replaces the set: %v", got)
	}
}

// The mine gate's arrival read saves effects without creating or changing a
// pois row.
func TestRememberLocationEffects_NoPOIRow(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()
	if err := kb.RememberLocationEffects(ctx, "driftwood_iv", []serverapi.POILocationEffect{{Category: "Ice Melting", ExtraOutputPct: 2}}, 42); err != nil {
		t.Fatal(err)
	}
	if got := readEffects(t, kb, "driftwood_iv"); got["Ice Melting"] != [4]int64{2, 0, 0, 42} {
		t.Fatalf("effects: %v", got)
	}
	var n int
	if err := kb.db.QueryRow(`SELECT COUNT(*) FROM pois WHERE id='driftwood_iv'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("pois rows = %d (%v), want 0", n, err)
	}
	if err := kb.RememberLocationEffects(ctx, "driftwood_iv", nil, 50); err != nil {
		t.Fatal(err)
	}
	if got := readEffects(t, kb, "driftwood_iv"); len(got) != 1 {
		t.Fatalf("an empty read must keep the set: %v", got)
	}
}
