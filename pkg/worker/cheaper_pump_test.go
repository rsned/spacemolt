package worker

import (
	"context"
	"testing"

	"github.com/rsned/spacemolt/pkg/knowledge"
)

// A dear pump is passed up only for a cheaper public empire pump the fuel
// aboard reaches with cheaperPumpMarginJumps to spare.
func TestCheaperPumpAhead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	kb := knowledge.NewMemoryKB()
	for id, empire := range map[string]string{"dear": "", "player": "", "empire": "crimson"} {
		if err := kb.RememberPOI(ctx, knowledge.POI{ID: id + "_station", SystemID: id, Type: "station"}); err != nil {
			t.Fatal(err)
		}
		if err := kb.RememberBase(ctx, knowledge.SpaceBase{ID: id + "_station", POIID: id + "_station", PublicAccess: true,
			Empire: empire, Services: map[string]bool{"refuel": true}}); err != nil {
			t.Fatal(err)
		}
	}
	prices := map[string]float64{"dear_station": 25, "player_station": 5, "empire_station": 9}
	at := func(over map[string]float64) FuelPriceAt {
		return func(id string) (float64, bool) {
			if p, ok := over[id]; ok {
				return p, p >= 0 // negative: unknown
			}
			p, ok := prices[id]
			return p, ok
		}
	}
	cases := []struct {
		name  string
		price FuelPriceAt
		fuel  float64
		ahead []string
		want  string
	}{
		{"cheaper empire pump in reach", at(nil), 50, []string{"void", "void2", "empire"}, "empire_station"},
		{"one unit short of the margin", at(nil), 49, []string{"void", "void2", "empire"}, ""},
		{"player pump ahead does not count", at(nil), 200, []string{"player"}, ""},
		{"dearer ahead", at(map[string]float64{"empire_station": 30}), 200, []string{"empire"}, ""},
		{"price ahead unknown", at(map[string]float64{"empire_station": -1}), 200, []string{"empire"}, ""},
		{"price here unknown", at(map[string]float64{"dear_station": -1}), 200, []string{"empire"}, ""},
		{"no price source", nil, 200, []string{"empire"}, ""},
	}
	for _, c := range cases {
		got, ok := cheaperPumpAhead(ctx, kb, c.price, "dear_station", c.fuel, 10, c.ahead)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, ok, c.want)
		}
	}
}
