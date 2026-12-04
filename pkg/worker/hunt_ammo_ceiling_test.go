package worker

import (
	"context"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

// provPriced gives the two autocannon ammo items catalog base values.
func provPriced(t *testing.T, e *provEnv) {
	t.Helper()
	if err := e.deps.KB.StoreItems(context.Background(), []knowledge.CatalogItem{
		{ID: "standard_rounds_box", Name: "standard_rounds_box", BaseValue: 6, Ammo: &knowledge.ItemAmmo{AmmoType: "autocannon"}},
		{ID: "armor_piercing_rounds_box", Name: "armor_piercing_rounds_box", BaseValue: 18, Ammo: &knowledge.ItemAmmo{AmmoType: "autocannon"}},
	}); err != nil {
		t.Fatal(err)
	}
}

// pirate-13 paid 100 a box for standard rounds (base value 6) at Node Alpha
// on 2026-11-27.
func TestHuntProvisionRefusesAmmoOverThePriceCeiling(t *testing.T) {
	e := newProvEnv(t, provCannons(3))
	provPriced(t, e)
	e.fake.listings = []game.MarketListing{{ItemID: "standard_rounds_box", Type: "sell", Quantity: 100, PricePerUnit: 100}}
	e.run(0)
	eqCalls(t, "buys", e.fake.called("buy:"), nil)
	if !strings.Contains(e.out.String(), "over the 30 ceiling") {
		t.Errorf("want the refusal logged\n%s", e.out)
	}
}

func TestHuntProvisionBuysAmmoAtThePriceCeiling(t *testing.T) {
	e := newProvEnv(t, provCannons(3))
	provPriced(t, e)
	e.fake.listings = []game.MarketListing{
		{ItemID: "standard_rounds_box", Type: "sell", Quantity: 2, PricePerUnit: 30},
		{ItemID: "standard_rounds_box", Type: "sell", Quantity: 100, PricePerUnit: 31},
	}
	e.run(0)
	eqCalls(t, "buys", e.fake.called("buy:"), []string{"buy:standard_rounds_box:2"})
}

func TestHuntAmmoPriceCeilingUnpricedItemHasNone(t *testing.T) {
	e := newProvEnv(t, provCannons(3))
	if got := huntAmmoPriceCeiling(context.Background(), e.deps.KB, "standard_rounds_box"); got != 0 {
		t.Errorf("ceiling = %v, want 0 for an item with no base value", got)
	}
}
