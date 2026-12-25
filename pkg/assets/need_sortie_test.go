package assets

import (
	"context"
	"testing"
	"time"
)

// NeedSortieJumps averages the jumps flown between taking a creature need
// and delivering it, per delivered item. Krypton Bladder needs averaged ~100
// jumps on 2026-12-23..24 against ~10 for the rest, which a one-trip fuel
// estimate could not see.
func TestNeedSortieJumpsAveragesPerItem(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	ev := func(id int64, typ, at string, data map[string]string) ActionLogEvent {
		return ActionLogEvent{EventID: id, EventType: typ, Category: "x", CreatedAt: at, Data: data}
	}
	jump := func(id int64, at string) ActionLogEvent { return ev(id, "navigation.jumped", at, nil) }
	evs := []ActionLogEvent{
		// Need A: krypton, 3 jumps.
		ev(1, "mission.accepted", "2026-12-24T10:00:00Z", map[string]string{"mission_id": "creature_a_krypton_bladder~1"}),
		jump(2, "2026-12-24T10:01:00Z"), jump(3, "2026-12-24T10:02:00Z"), jump(4, "2026-12-24T10:03:00Z"),
		ev(5, "mission.items_delivered", "2026-12-24T10:04:00Z", map[string]string{"mission_id": "creature_a_krypton_bladder~1", "items": `{"krypton_bladder":10}`}),
		// Need B: krypton, 1 jump.
		ev(6, "mission.accepted", "2026-12-24T11:00:00Z", map[string]string{"mission_id": "creature_a_krypton_bladder~2"}),
		jump(7, "2026-12-24T11:01:00Z"),
		ev(8, "mission.items_delivered", "2026-12-24T11:02:00Z", map[string]string{"mission_id": "creature_a_krypton_bladder~2", "items": `{"krypton_bladder":10}`}),
		// Need C: grazer hide, delivered with no jumps.
		ev(9, "mission.accepted", "2026-12-24T12:00:00Z", map[string]string{"mission_id": "creature_b_grazer_hide~3"}),
		ev(10, "mission.items_delivered", "2026-12-24T12:00:30Z", map[string]string{"mission_id": "creature_b_grazer_hide~3", "items": `{"grazer_hide":5}`}),
		// A jump outside any need does not count.
		jump(11, "2026-12-24T13:00:00Z"),
		// A non-creature delivery is ignored.
		ev(12, "mission.accepted", "2026-12-24T14:00:00Z", map[string]string{"mission_id": "trade_x~4"}),
		jump(13, "2026-12-24T14:01:00Z"),
		ev(14, "mission.items_delivered", "2026-12-24T14:02:00Z", map[string]string{"mission_id": "trade_x~4", "items": `{"steel":5}`}),
	}
	if _, err := st.InsertActionLogEvents(ctx, "p1", evs); err != nil {
		t.Fatal(err)
	}
	// Another player's jumps inside p1's window are not p1's.
	if _, err := st.InsertActionLogEvents(ctx, "p2", []ActionLogEvent{jump(1, "2026-12-24T10:02:30Z")}); err != nil {
		t.Fatal(err)
	}
	since, _ := time.Parse(time.RFC3339, "2026-12-20T00:00:00Z")
	got, err := st.NeedSortieJumps(ctx, since)
	if err != nil {
		t.Fatal(err)
	}
	if k := got["krypton_bladder"]; k.Samples != 2 || k.MeanJumps != 2 {
		t.Errorf("krypton_bladder = %+v, want 2 samples averaging 2 jumps", k)
	}
	if g := got["grazer_hide"]; g.Samples != 1 || g.MeanJumps != 0 {
		t.Errorf("grazer_hide = %+v, want 1 sample, 0 jumps", g)
	}
	if _, ok := got["steel"]; ok {
		t.Error("a non-creature delivery was counted")
	}
	// The window excludes older needs.
	late, _ := time.Parse(time.RFC3339, "2026-12-24T10:30:00Z")
	if got, _ := st.NeedSortieJumps(ctx, late); got["krypton_bladder"].Samples != 1 {
		t.Errorf("since 10:30: krypton samples = %d, want 1", got["krypton_bladder"].Samples)
	}
}
