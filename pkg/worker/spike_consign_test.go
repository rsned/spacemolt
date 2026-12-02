package worker

import (
	"context"
	"io"
	"testing"
)

func offerKeep(offers []ConsignOffer, item string) (int, bool) {
	for _, o := range offers {
		if o.Item == item {
			return o.Keep, true
		}
	}
	return 0, false
}

func TestParseSpikeKeep(t *testing.T) {
	got, err := ParseSpikeKeep("ghost_rounds:500, lead_shielding:0")
	if err != nil {
		t.Fatalf("ParseSpikeKeep: %v", err)
	}
	if len(got) != 2 || got["ghost_rounds"] != 500 || got["lead_shielding"] != 0 {
		t.Fatalf("got %v", got)
	}
	if got, err := ParseSpikeKeep(""); err != nil || len(got) != 0 {
		t.Fatalf("empty = %v, %v", got, err)
	}
	for _, bad := range []string{"ghost_rounds", ":5", "x:-1", "x:y", "x:1:2"} {
		if _, err := ParseSpikeKeep(bad); err == nil {
			t.Errorf("ParseSpikeKeep(%q) accepted", bad)
		}
	}
}

func TestMergeSpikeOffersAddsActiveItems(t *testing.T) {
	got := MergeSpikeOffers([]ConsignOffer{{Item: "lead_shielding"}},
		map[string]float64{"nebula_stellar_vintage": 5e5}, nil, nil)
	if len(got) != 2 {
		t.Fatalf("got %+v, want lead_shielding and nebula_stellar_vintage", got)
	}
	if _, ok := offerKeep(got, "lead_shielding"); !ok {
		t.Errorf("explicit offer dropped: %+v", got)
	}
	if k, ok := offerKeep(got, "nebula_stellar_vintage"); !ok || k != 0 {
		t.Errorf("spike offer = %d,%v; want keep 0", k, ok)
	}
}

// A spike item also shopkept would put one item on both --shopkeep and the
// consign offers, the known silent crash loop; the merge must never add it.
func TestMergeSpikeOffersSkipsShopkeepItems(t *testing.T) {
	got := MergeSpikeOffers(nil, map[string]float64{"pirate_moonshine": 5e5, "stolen_art": 6e5}, nil,
		[]ShopRule{{Item: "pirate_moonshine", Start: 100, Floor: 50}})
	if _, ok := offerKeep(got, "pirate_moonshine"); ok {
		t.Fatalf("shopkept item offered: %+v", got)
	}
	if _, ok := offerKeep(got, "stolen_art"); !ok {
		t.Fatalf("stolen_art missing: %+v", got)
	}
}

func TestMergeSpikeOffersRefusesEnergyCrystal(t *testing.T) {
	got := MergeSpikeOffers(nil, map[string]float64{"energy_crystal": 5e5}, nil, nil)
	if len(got) != 0 {
		t.Fatalf("got %+v, want energy_crystal refused", got)
	}
	pulls := MergeSpikePulls(nil, map[string]float64{"energy_crystal": 5e5}, nil, nil)
	if len(pulls) != 0 {
		t.Fatalf("pulls %+v, want energy_crystal refused", pulls)
	}
}

func TestMergeSpikeOffersExplicitKeepWins(t *testing.T) {
	got := MergeSpikeOffers([]ConsignOffer{{Item: "X", Keep: 5}},
		map[string]float64{"X": 5e5}, map[string]int{"X": 9}, nil)
	if len(got) != 1 || got[0].Keep != 5 {
		t.Fatalf("got %+v, want one X with keep 5", got)
	}
}

func TestMergeSpikePullsAppliesSpikeKeep(t *testing.T) {
	got := MergeSpikePulls([]FactionPullRule{{Item: "lead_shielding", Keep: 3}},
		map[string]float64{"ghost_rounds": 5e5, "lead_shielding": 5e5}, map[string]int{"ghost_rounds": 500, "lead_shielding": 99},
		[]ShopRule{{Item: "pirate_moonshine"}})
	if len(got) != 2 {
		t.Fatalf("got %+v, want lead_shielding + ghost_rounds", got)
	}
	for _, r := range got {
		switch r.Item {
		case "ghost_rounds":
			if r.Keep != 500 {
				t.Errorf("ghost_rounds keep %d, want 500", r.Keep)
			}
		case "lead_shielding":
			if r.Keep != 3 {
				t.Errorf("explicit lead_shielding keep %d, want 3", r.Keep)
			}
		default:
			t.Errorf("unexpected rule %+v", r)
		}
	}
}

func TestDepositHeldIncludesActiveSpikeItems(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{"nebula_stellar_vintage": 40, "coolant_fluid": 10}}
	d := &WorkerDispatch{Client: c, Out: io.Discard,
		SpikeItems: func(context.Context) map[string]bool { return map[string]bool{"nebula_stellar_vintage": true} }}
	if err := d.Run(context.Background(), []string{"faction_deposit", "nebula_stellar_vintage"}); err != nil {
		t.Fatal(err)
	}
	if len(c.deposits) != 0 {
		t.Fatalf("deposited %+v, want the spike item left alone", c.deposits)
	}
	if err := d.Run(context.Background(), []string{"faction_deposit_all"}); err != nil {
		t.Fatal(err)
	}
	if len(c.deposits) != 1 || c.deposits[0]["item_id"] != "coolant_fluid" {
		t.Fatalf("deposit_all moved %+v, want coolant_fluid only", c.deposits)
	}
}

func TestDepositHeldDropsEndedSpikeItems(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{"nebula_stellar_vintage": 40}}
	d := &WorkerDispatch{Client: c, Out: io.Discard,
		ConsignOffered: map[string]bool{"lead_shielding": true},
		SpikeItems:     func(context.Context) map[string]bool { return map[string]bool{} }}
	if err := d.Run(context.Background(), []string{"faction_deposit", "nebula_stellar_vintage"}); err != nil {
		t.Fatal(err)
	}
	if len(c.deposits) != 1 {
		t.Fatalf("deposits %+v, want the ended spike item returned to faction storage", c.deposits)
	}
	if held := d.depositHeld(context.Background()); !held["lead_shielding"] || held["nebula_stellar_vintage"] {
		t.Fatalf("depositHeld = %v, want lead_shielding only", held)
	}
}

// When a spike ends, the item the worker advertised only because of it must
// be reported at zero units, or the scanner keeps emitting its route (at the
// ordinary min-profit floor) until the report ages out.
func TestSpikeConsignZeroesEndedSpikeItems(t *testing.T) {
	client := newOfferClient(map[string]float64{"nebula_stellar_vintage": 40, "lead_shielding": 10})
	store := &fakeConsignStockStore{}
	explicit := []ConsignOffer{{Item: "lead_shielding"}}
	var tr SpikeConsignTracker
	ctx := context.Background()

	// Pass 1: spike active — advertised, nothing to zero.
	offers := MergeSpikeOffers(explicit, map[string]float64{"nebula_stellar_vintage": 5e5}, nil, nil)
	if err := tr.ZeroEnded(ctx, client, store, "marketbot_x", SpikeOnlyItems(explicit, offers)); err != nil {
		t.Fatal(err)
	}
	if len(store.upserts) != 0 {
		t.Fatalf("pass 1 zeroed %+v", store.upserts)
	}

	// Pass 2: spike over — one zero report for the spike item, none for the explicit offer.
	offers = MergeSpikeOffers(explicit, nil, nil, nil)
	if err := tr.ZeroEnded(ctx, client, store, "marketbot_x", SpikeOnlyItems(explicit, offers)); err != nil {
		t.Fatal(err)
	}
	if len(store.upserts) != 1 {
		t.Fatalf("pass 2 upserts %+v, want one zero", store.upserts)
	}
	s := store.upserts[0]
	if s.ItemID != "nebula_stellar_vintage" || s.Units != 0 || s.Holder != "marketbot_x" ||
		s.StationID != "voss_redoubt" || s.BaseID != "voss_redoubt_station" || s.UpdatedAt.IsZero() {
		t.Fatalf("zero report = %+v", s)
	}

	// Pass 3: already zeroed — not reported again.
	if err := tr.ZeroEnded(ctx, client, store, "marketbot_x", SpikeOnlyItems(explicit, offers)); err != nil {
		t.Fatal(err)
	}
	if len(store.upserts) != 1 {
		t.Fatalf("pass 3 re-zeroed: %+v", store.upserts)
	}
}

// Undocked, the zero has no station to land on; it waits for a docked pass.
func TestSpikeConsignZeroWaitsForDock(t *testing.T) {
	client := newOfferClient(map[string]float64{})
	store := &fakeConsignStockStore{}
	var tr SpikeConsignTracker
	ctx := context.Background()
	if err := tr.ZeroEnded(ctx, client, store, "h", map[string]bool{"x": true}); err != nil {
		t.Fatal(err)
	}
	client.state.Doc = false
	if err := tr.ZeroEnded(ctx, client, store, "h", nil); err != nil {
		t.Fatal(err)
	}
	if len(store.upserts) != 0 {
		t.Fatalf("zeroed while undocked: %+v", store.upserts)
	}
	client.state.Doc = true
	if err := tr.ZeroEnded(ctx, client, store, "h", nil); err != nil {
		t.Fatal(err)
	}
	if len(store.upserts) != 1 || store.upserts[0].ItemID != "x" {
		t.Fatalf("upserts %+v, want x zeroed once docked", store.upserts)
	}
}
