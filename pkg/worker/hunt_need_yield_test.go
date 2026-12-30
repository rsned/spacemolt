package worker

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/knowledge"
)

// huntYieldFakeKB adds GetWildlifeDropRates to the need fake.
type huntYieldFakeKB struct {
	*huntNeedFakeKB
	rates []knowledge.WildlifeDropRate
}

func (k *huntYieldFakeKB) GetWildlifeDropRates(_ context.Context, species string) ([]knowledge.WildlifeDropRate, error) {
	var out []knowledge.WildlifeDropRate
	for _, r := range k.rates {
		if species == "" || r.Species == species {
			out = append(out, r)
		}
	}
	return out, nil
}

func huntNearbySighting(species string, count int, ago time.Duration) knowledge.WildlifeSighting {
	return knowledge.WildlifeSighting{
		Species: species, SystemID: "pollux", POIID: "pollux_outer_belt",
		Source: knowledge.WildlifeSourceNearby, ObservedCount: count, ObservedUTC: huntAgo(ago),
	}
}

func TestHuntNeedSearchJumps(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		trip, qty int
		perGround float64
		want      int
	}{
		// Voltmanta: 1.6 a look, 1 nodule a kill, 7 wanted: 5 grounds.
		{"rare source", 10, 7, 1.6, 10 + 4*huntGroundHopJumps},
		{"one ground fills it", 10, 7, 10, 10},
		{"nothing left to find", 10, 0, 1.6, 10},
		{"no yield estimate", 10, 7, 0, 10},
	} {
		if got := huntNeedSearchJumps(tc.trip, tc.qty, tc.perGround); got != tc.want {
			t.Errorf("%s: huntNeedSearchJumps(%d, %d, %.1f) = %d, want %d", tc.name, tc.trip, tc.qty, tc.perGround, got, tc.want)
		}
	}
}

func TestHuntNeedPartsPerGround(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base := huntNeedKBFixture(t)
	base.sightings = []knowledge.WildlifeSighting{
		huntNearbySighting("voltmanta", 1, time.Hour),
		huntNearbySighting("voltmanta", 2, 2*time.Hour),
		huntNearbySighting("voltmanta", 1, 3*time.Hour),
		huntNearbySighting("voltmanta", 2, 4*time.Hour),
		huntNearbySighting("voltmanta", 1, 5*time.Hour),
		huntNearbySighting("voltmanta", 2, 6*time.Hour),
		// Older than the window: left out.
		huntNearbySighting("voltmanta", 40, 8*24*time.Hour),
	}
	// A survey estimate is a census, not a count a hunter meets: left out.
	survey := huntNearbySighting("voltmanta", 50, time.Hour)
	survey.Source, survey.SurveyPower = "survey_system", 30
	base.sightings = append(base.sightings, survey)

	kb := &huntYieldFakeKB{huntNeedFakeKB: base, rates: []knowledge.WildlifeDropRate{
		{Species: "voltmanta", ItemID: "ion_nodule", Carcasses: 19, MeanPerCarcass: 1.0},
		{Species: "voltmanta", ItemID: "hide_scrap", Carcasses: 19, MeanPerCarcass: 3.0},
	}}
	got, ok := huntNeedPartsPerGround(ctx, kb, []string{"voltmanta"}, "ion_nodule", huntNeedTestNow)
	if !ok || got != 1.5 {
		t.Fatalf("parts per ground = %.2f ok=%v, want 1.50 (mean 1.5 a look x 1.0 a kill)", got, ok)
	}

	// Without drop rates a kill counts as one part.
	if got, ok := huntNeedPartsPerGround(ctx, base, []string{"voltmanta"}, "ion_nodule", huntNeedTestNow); !ok || got != 1.5 {
		t.Errorf("no drop table: parts per ground = %.2f ok=%v, want 1.50", got, ok)
	}

	// Too few looks: no estimate.
	base.sightings = base.sightings[:huntYieldMinLooks-1]
	if _, ok := huntNeedPartsPerGround(ctx, kb, []string{"voltmanta"}, "ion_nodule", huntNeedTestNow); ok {
		t.Errorf("%d looks must not make an estimate", huntYieldMinLooks-1)
	}
}

// Two needs with the same trip: the rare-creature one pays more but takes
// five grounds, so the plentiful one pays more per jump flown.
func TestHuntPickNeedRanksByEstimatedSearch(t *testing.T) {
	t.Parallel()
	jumpsTo := func(string) int { return 5 }
	rare := huntNeed{MissionID: "ion_nodule", Reward: 6000, GroundSystem: "g", SystemID: "t", EstJumps: 10 + 4*huntGroundHopJumps}
	common := huntNeed{MissionID: "drift_ray", Reward: 4000, GroundSystem: "g", SystemID: "t", EstJumps: 10}
	got, ok := huntPickNeed([]huntNeed{rare, common}, jumpsTo, huntNearbyJumps)
	if !ok || got.MissionID != "drift_ray" {
		t.Fatalf("picked %q ok=%v, want drift_ray (4000/11 beats 6000/43)", got.MissionID, ok)
	}
	// With no estimate the trip alone ranks them, as before.
	rare.EstJumps, common.EstJumps = 0, 0
	if got, _ := huntPickNeed([]huntNeed{rare, common}, jumpsTo, huntNearbyJumps); got.MissionID != "ion_nodule" {
		t.Errorf("no estimates: picked %q, want ion_nodule (higher reward, same trip)", got.MissionID)
	}
}

// The pay check prices a need on its estimated search, not one trip: ten
// belt-grazers' worth of sacs at one grazer a look is ten grounds.
func TestHuntNeedJobPricesTheEstimatedSearch(t *testing.T) {
	base := huntNeedKBFixture(t)
	base.sightings = nil
	for i := range huntYieldMinLooks + 1 {
		base.sightings = append(base.sightings, huntNearbySighting("belt_grazer", 1, time.Duration(i+1)*time.Hour))
	}
	kb := &huntYieldFakeKB{huntNeedFakeKB: base, rates: []knowledge.WildlifeDropRate{
		{Species: "belt_grazer", ItemID: "caustic_sac", Carcasses: 10, MeanPerCarcass: 1.0},
	}}
	f := newHuntNeedFake(t, "gauntlet", huntFakeOpts{creatures: huntGrazers("c1")})
	e := huntCausticNeed(2)
	e.Rewards.Credits = 1000 // clears one 3-jump trip (~96 cr), not ten grounds
	f.raw["missions"] = boardJSON(t, e)
	var log strings.Builder
	if err := Hunt(context.Background(), huntNeedDeps(f, kb, &log)); err != nil {
		t.Fatalf("Hunt: %v", err)
	}
	if called(f.huntFake, "accept:") {
		t.Fatalf("accepted a need whose ten-ground search costs more than it pays; calls %v\n%s", f.calls, log.String())
	}
	want := 3 + 9*huntGroundHopJumps
	if !strings.Contains(log.String(), "fuel for "+strconv.Itoa(want)+" jump(s)") {
		t.Errorf("want the skip priced on %d jumps, got:\n%s", want, log.String())
	}
}
