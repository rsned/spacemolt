package worker

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

type sellFake struct {
	game.GameClient
	state    *game.State
	listings []game.MarketListing
	sold     map[string]float64
	views    int
}

func (f *sellFake) GetState() *game.State { return f.state }
func (f *sellFake) ViewMarket(context.Context, map[string]any) error {
	f.views++
	return nil
}
func (f *sellFake) GetMarketListings() []game.MarketListing { return f.listings }
func (f *sellFake) Sell(_ context.Context, id string, q float64) error {
	if f.sold == nil {
		f.sold = map[string]float64{}
	}
	f.sold[id] += q
	return nil
}

func TestHuntSellAtHomeSellsSparePartsIntoBids(t *testing.T) {
	t.Parallel()
	f := &sellFake{
		state: bankDockedAt(haulDumpPOI, map[string]float64{"drifter_hide": 40, "grazer_horn": 10, "glow_gland": 6, "iron_ore": 90, "hull_patch": 3}),
		listings: []game.MarketListing{
			{ItemID: "drifter_hide", Type: "buy", Quantity: 25, PricePerUnit: 20},
			{ItemID: "drifter_hide", Type: "buy", Quantity: 500, PricePerUnit: 30},
			{ItemID: "grazer_horn", Type: "sell", Quantity: 50, PricePerUnit: 5}, // an ask is not a bid
			{ItemID: "glow_gland", Type: "buy", Quantity: 4, PricePerUnit: 200},
			{ItemID: "iron_ore", Type: "buy", Quantity: 999, PricePerUnit: 9},  // not a creature part
			{ItemID: "hull_patch", Type: "buy", Quantity: 9, PricePerUnit: 99}, // ship's own stock
		},
	}
	var out strings.Builder
	huntSellAtHome(context.Background(), HuntDeps{Client: f, KB: newDropsKB(t)}, &out, "pirate-x", map[string]int{"drifter_hide": 5})
	if len(f.sold) != 2 || f.sold["drifter_hide"] != 35 || f.sold["glow_gland"] != 4 {
		t.Errorf("sold = %v, want 35 drifter_hide (5 kept) and 4 glow_gland (the bid's size)\n%s", f.sold, out.String())
	}
	if !strings.Contains(out.String(), "sold 35 drifter_hide at 30") {
		t.Errorf("output lacks the best-bid sale line:\n%s", out.String())
	}
}

func TestHuntSellAtHomeOnlyAtHomeAndOnlyWithParts(t *testing.T) {
	t.Parallel()
	bid := []game.MarketListing{{ItemID: "drifter_hide", Type: "buy", Quantity: 500, PricePerUnit: 30}}
	for name, st := range map[string]*game.State{
		"elsewhere": bankDockedAt("elsewhere", map[string]float64{"drifter_hide": 40}),
		"no parts":  bankDockedAt(haulDumpPOI, map[string]float64{"iron_ore": 40}),
	} {
		f := &sellFake{state: st, listings: bid}
		huntSellAtHome(context.Background(), HuntDeps{Client: f, KB: newDropsKB(t)}, io.Discard, "pirate-x", nil)
		if len(f.sold) != 0 || f.views != 0 {
			t.Errorf("%s: sold %v after %d market read(s), want nothing", name, f.sold, f.views)
		}
	}
}
