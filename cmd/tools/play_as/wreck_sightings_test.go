package main

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

const mixedWrecks = `{"count":3,"wrecks":[
{"id":"ship1","type":"ship","ship_class":"gauntlet","poi_id":"alula_belt","system_id":"alula","victim_name":"Soren",
 "salvage_value":33849,"expire_tick":1760000,"modules":[{"type_id":"flak_cannon_ii"}],"cargo":[]},
{"id":"carcass_full","type":"creature","victim_id":"crt_a","victim_name":"Aeonbear","salvage_value":90,
 "cargo":[{"item_id":"exotic_cyst","quantity":1,"size":1}]},
{"id":"carcass_empty","type":"creature","victim_id":"crt_b","victim_name":"Aeonbear","cargo":[]}]}`

// Every wreck a hand-run get_wrecks shows lands in the tow list: ship wrecks
// and loaded carcasses open, a stripped carcass taken, and a blank position
// filled from where the ship is.
func TestRecordWreckSightings(t *testing.T) {
	kb := newCarcassKB(t)
	ctx := context.Background()
	st := carcassState()
	st.CurrentPOI = "alula_belt"
	client := stubCarcassClient{state: st, raw: map[string][]byte{"wrecks": []byte(mixedWrecks)}}

	if n := recordWreckSightings(ctx, client, kb, "looter", io.Discard); n != 3 {
		t.Fatalf("recorded %d wrecks, want 3", n)
	}
	open, err := kb.OpenWreckSightings(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range open {
		got[r.WreckID] = r.SystemID + "/" + r.POIID + "/" + r.SeenBy
	}
	if len(got) != 2 || got["ship1"] != "alula/alula_belt/looter" || got["carcass_full"] != "alula/alula_belt/looter" {
		t.Errorf("open sightings = %v, want ship1 and carcass_full at alula/alula_belt by looter", got)
	}
}

func TestRecordWreckSightings_NoReplyNoRows(t *testing.T) {
	kb := newCarcassKB(t)
	client := stubCarcassClient{state: carcassState(), raw: map[string][]byte{}}
	if n := recordWreckSightings(context.Background(), client, kb, "looter", io.Discard); n != 0 {
		t.Errorf("recorded %d wrecks from no reply, want 0", n)
	}
}

// loot_all emptying a carcass takes it off the tow list; an emptied ship
// wreck stays on it.
func TestMarkEmptiedWreckTaken(t *testing.T) {
	kb := newCarcassKB(t)
	ctx := context.Background()
	client := stubCarcassClient{state: carcassState(), raw: map[string][]byte{"wrecks": []byte(mixedWrecks)}}
	recordWreckSightings(ctx, client, kb, "looter", io.Discard)
	var resp serverapi.GetWrecksResponse
	if err := json.Unmarshal([]byte(mixedWrecks), &resp); err != nil {
		t.Fatal(err)
	}
	markEmptiedWreckTaken(ctx, kb, resp, "carcass_full", io.Discard)
	markEmptiedWreckTaken(ctx, kb, resp, "ship1", io.Discard)
	open, err := kb.OpenWreckSightings(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 || open[0].WreckID != "ship1" {
		t.Errorf("open sightings = %v, want only ship1", open)
	}
}
