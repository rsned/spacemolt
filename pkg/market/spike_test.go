package market

import (
	"math"
	"slices"
	"testing"
)

var vintageHist = []DailyMax{{"2026-11-24", 1349}, {"2026-11-25", 1709}, {"2026-11-26", 3280},
	{"2026-11-27", 3281}, {"2026-11-28", 19332}, {"2026-11-29", 33175}, {"2026-11-30", 73873}}

func TestBaselineIsMedianOfPriorSevenDays(t *testing.T) {
	if got := Baseline(vintageHist, "2026-12-01"); got != 3281 {
		t.Fatalf("got %v want 3281", got)
	}
}

func TestBaselineIgnoresToday(t *testing.T) {
	h := append(slices.Clone(vintageHist), DailyMax{"2026-12-01", 316254})
	if got := Baseline(h, "2026-12-01"); got != 3281 {
		t.Fatalf("got %v", got)
	}
}

func TestBaselineEmptyAndEven(t *testing.T) {
	if got := Baseline(nil, "2026-12-01"); got != 0 {
		t.Fatalf("empty: got %v", got)
	}
	h := []DailyMax{{"2026-11-29", 10}, {"2026-11-30", 20}}
	if got := Baseline(h, "2026-12-01"); got != 15 {
		t.Fatalf("even: got %v want 15", got)
	}
}

func TestDetectRampAcrossStations(t *testing.T) {
	bids := []StationBid{{"nebula_stellar_vintage", "market_prime_exchange", 316254, 1},
		{"nebula_stellar_vintage", "gold_run_extraction_hub", 316254, 1},
		{"nebula_stellar_vintage", "sol_central", 22, 1}}
	got := DetectSpikes(bids, map[string][]DailyMax{"nebula_stellar_vintage": vintageHist}, "2026-12-01", DefaultSpikeOptions())
	if len(got) != 2 {
		t.Fatalf("got %d spikes: %+v", len(got), got)
	}
	for _, s := range got {
		if s.Kind != "ramp" || math.Abs(s.Ratio-96.39) > 0.01 || s.Baseline != 3281 {
			t.Fatalf("bad spike %+v", s)
		}
	}
	if got[0].StationID != "gold_run_extraction_hub" || got[1].StationID != "market_prime_exchange" {
		t.Fatalf("order: %+v", got)
	}
}

func TestDetectBlocker(t *testing.T) {
	h := []DailyMax{{"2026-11-28", 23}, {"2026-11-29", 23}, {"2026-11-30", 23}}
	bids := []StationBid{{"heavy_mass_driver", "blood_forge_smelting_works", 637079, 1}}
	got := DetectSpikes(bids, map[string][]DailyMax{"heavy_mass_driver": h}, "2026-12-01", DefaultSpikeOptions())
	if len(got) != 1 || got[0].Kind != "blocker" || got[0].Baseline != 23 {
		t.Fatalf("got %+v", got)
	}
}

func TestDetectShortageWhenSingleStationButDeep(t *testing.T) {
	h := []DailyMax{{"2026-11-28", 23}, {"2026-11-29", 23}, {"2026-11-30", 23}}
	bids := []StationBid{{"heavy_mass_driver", "blood_forge_smelting_works", 637079, 30}}
	got := DetectSpikes(bids, map[string][]DailyMax{"heavy_mass_driver": h}, "2026-12-01", DefaultSpikeOptions())
	if len(got) != 1 || got[0].Kind != "shortage" {
		t.Fatalf("got %+v", got)
	}
}

func TestNoBaselineQualifiesOnlyAtTenTimesMinPrice(t *testing.T) {
	o := DefaultSpikeOptions()
	if got := DetectSpikes([]StationBid{{"x", "s", 9999, 1}}, nil, "2026-12-01", o); len(got) != 0 {
		t.Fatalf("9999: got %+v", got)
	}
	got := DetectSpikes([]StationBid{{"x", "s", 10000, 1}}, nil, "2026-12-01", o)
	if len(got) != 1 || got[0].Ratio != 0 || got[0].Kind != "blocker" {
		t.Fatalf("10000: got %+v", got)
	}
}

func TestBelowMinPriceNeverSpikes(t *testing.T) {
	h := []DailyMax{{"2026-11-29", 10}, {"2026-11-30", 10}}
	got := DetectSpikes([]StationBid{{"x", "s", 900, 1}}, map[string][]DailyMax{"x": h}, "2026-12-01", DefaultSpikeOptions())
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestDetectDepthThreeSingleStationIsShortage(t *testing.T) {
	h := []DailyMax{{"2026-11-28", 23}, {"2026-11-29", 23}, {"2026-11-30", 23}}
	bids := []StationBid{{"heavy_mass_driver", "blood_forge_smelting_works", 637079, 3}}
	got := DetectSpikes(bids, map[string][]DailyMax{"heavy_mass_driver": h}, "2026-12-01", DefaultSpikeOptions())
	if len(got) != 1 || got[0].Kind != "shortage" {
		t.Fatalf("got %+v", got)
	}
}
