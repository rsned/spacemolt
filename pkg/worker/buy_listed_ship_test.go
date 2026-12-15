package worker

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

// browse_ships reply shape (data/game-api/latest/browse_ships.json, trimmed).
const listingsGrandExchange = `{"base_id":"grand_exchange_station","listings":[
 {"listing_id":"b","class_id":"archimedes","price":22000},
 {"listing_id":"a","class_id":"archimedes","price":20000},
 {"listing_id":"c","class_id":"archimedes","price":30000},
 {"listing_id":"z","class_id":"cobble","price":100}]}`

const ownedOnlyCobble = `{"active_ship_class":"cobble","ships":[{"class_id":"cobble","ship_id":"cob1","is_active":true}]}`

type buyFake struct {
	*fakeClient
	bought  []string
	buyErrs map[string]error
}

func (f *buyFake) ListShips(context.Context) error { return nil }
func (f *buyFake) BuyListedShip(_ context.Context, id string) error {
	f.bought = append(f.bought, id)
	return f.buyErrs[id]
}

func newBuyDispatch(owned, listings string, docked bool) (*buyFake, *WorkerDispatch, *bytes.Buffer) {
	fc := &buyFake{fakeClient: &fakeClient{state: &game.State{Doc: docked}, raw: map[string][]byte{
		"owned_ships": []byte(owned), "ship_listings": []byte(listings)}}}
	var out bytes.Buffer
	return fc, NewWorkerDispatch(fc, nil, nil, &out), &out
}

func TestCheapestListingsFiltersAndSorts(t *testing.T) {
	got, err := cheapestListings([]byte(listingsGrandExchange), "archimedes", 25000)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, l := range got {
		ids = append(ids, l.ListingID)
	}
	if !reflect.DeepEqual(ids, []string{"a", "b"}) {
		t.Fatalf("ids = %v, want [a b]", ids)
	}
}

func TestBuyListedShipBuysCheapest(t *testing.T) {
	fc, d, out := newBuyDispatch(ownedOnlyCobble, listingsGrandExchange, true)
	if err := d.BuyListedShip(context.Background(), "archimedes", 25000); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fc.bought, []string{"a"}) {
		t.Fatalf("bought = %v, want [a]", fc.bought)
	}
	if s := out.String(); !strings.Contains(s, "listing a") || !strings.Contains(s, "20000") {
		t.Fatalf("output %q lacks listing id and price", s)
	}
}

func TestBuyListedShipSkipsWhenHullAlreadyHere(t *testing.T) {
	for name, owned := range map[string]string{
		"stored": `{"active_ship_class":"cobble","ships":[{"class_id":"cobble","ship_id":"cob1","is_active":true},{"class_id":"archimedes","ship_id":"ar1","is_active":false}]}`,
		"active": `{"active_ship_class":"archimedes","ships":[{"class_id":"archimedes","ship_id":"ar1","is_active":true}]}`,
	} {
		fc, d, _ := newBuyDispatch(owned, listingsGrandExchange, true)
		if err := d.BuyListedShip(context.Background(), "archimedes", 25000); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(fc.bought) != 0 {
			t.Fatalf("%s: bought %v, want none", name, fc.bought)
		}
	}
}

func TestBuyListedShipTriesNextWhenSold(t *testing.T) {
	fc, d, _ := newBuyDispatch(ownedOnlyCobble, listingsGrandExchange, true)
	fc.buyErrs = map[string]error{"a": errors.New("listing_not_found")}
	if err := d.BuyListedShip(context.Background(), "archimedes", 25000); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fc.bought, []string{"a", "b"}) {
		t.Fatalf("bought = %v, want [a b]", fc.bought)
	}
}

func TestBuyListedShipNoneUnderCeiling(t *testing.T) {
	_, d, _ := newBuyDispatch(ownedOnlyCobble, `{"listings":[{"listing_id":"c","class_id":"archimedes","price":30000}]}`, true)
	err := d.BuyListedShip(context.Background(), "archimedes", 25000)
	if err == nil || !strings.Contains(err.Error(), "no archimedes listing at or below 25000") {
		t.Fatalf("err = %v", err)
	}
}

func TestBuyListedShipUndocked(t *testing.T) {
	_, d, _ := newBuyDispatch(ownedOnlyCobble, listingsGrandExchange, false)
	err := d.BuyListedShip(context.Background(), "archimedes", 25000)
	if err == nil || !strings.Contains(err.Error(), "not docked") {
		t.Fatalf("err = %v", err)
	}
}
