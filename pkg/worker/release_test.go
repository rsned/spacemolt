package worker

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

const releaseStorage = `{"items":[{"item_id":"carbon_ore","quantity":99985},{"item_id":"iron_ore","quantity":5}]}`

func newReleaseDispatch(t *testing.T, docked bool, base, poi string) (*fakeClient, *WorkerDispatch, *bytes.Buffer) {
	t.Helper()
	st := &game.State{Doc: docked, CurrentPOI: poi}
	st.Player.DockedAtBase = base
	fc := &fakeClient{state: st, raw: map[string][]byte{"storage": []byte(releaseStorage)}}
	var out bytes.Buffer
	d := NewWorkerDispatch(fc, nil, nil, &out)
	d.AgentID = "prophet-1"
	d.AgentsDir = t.TempDir()
	dir := filepath.Join(d.AgentsDir, "trucker-101")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(`{"username":"u_mother_trucker_101"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return fc, d, &out
}

// An owner docked at the route's station gifts its stock straight from
// storage to the route's trucker (2026-11-20 route fleet).
func TestReleaseGiftsStorageAboveKeepToTrucker(t *testing.T) {
	fc, d, out := newReleaseDispatch(t, true, "treasure_cache_trading_post", "treasure_cache_poi")
	if err := d.Run(context.Background(), []string{"release", "carbon_ore", "treasure_cache_trading_post", "trucker-101", "50000"}); err != nil {
		t.Fatal(err)
	}
	want := "gift:u_mother_trucker_101:carbon_ore:49985:storage"
	if !slices.Contains(fc.calls, want) {
		t.Fatalf("calls %v, want %s", fc.calls, want)
	}
	if !strings.Contains(out.String(), "release: gifted 49985 carbon_ore to trucker-101") {
		t.Errorf("log %q", out.String())
	}
}

// Stations are dual-named: the POI id must match as well as the base id.
func TestReleaseMatchesStationByPOI(t *testing.T) {
	fc, d, _ := newReleaseDispatch(t, true, "treasure_cache_trading_post", "treasure_cache_poi")
	if err := d.Run(context.Background(), []string{"release", "carbon_ore", "treasure_cache_poi", "trucker-101"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(fc.calls, "gift:u_mother_trucker_101:carbon_ore:99985:storage") {
		t.Fatalf("calls %v", fc.calls)
	}
}

// Elsewhere, or undocked, it costs nothing: owners run it ten-minutely.
func TestReleaseElsewhereIsANoCallNoop(t *testing.T) {
	for _, tc := range []struct {
		docked bool
		base   string
	}{{true, "ironhearth_station"}, {false, ""}} {
		fc, d, _ := newReleaseDispatch(t, tc.docked, tc.base, "x")
		if err := d.Run(context.Background(), []string{"release", "carbon_ore", "treasure_cache_trading_post", "trucker-101"}); err != nil {
			t.Fatal(err)
		}
		if len(fc.calls) != 0 {
			t.Fatalf("docked=%v base=%q: calls %v, want none", tc.docked, tc.base, fc.calls)
		}
	}
}

func TestReleaseAtOrBelowKeepGiftsNothing(t *testing.T) {
	fc, d, _ := newReleaseDispatch(t, true, "treasure_cache_trading_post", "p")
	if err := d.Run(context.Background(), []string{"release", "iron_ore", "treasure_cache_trading_post", "trucker-101", "5"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range fc.calls {
		if strings.HasPrefix(c, "gift:") {
			t.Fatalf("gifted at the keep floor: %v", fc.calls)
		}
	}
}

func TestReleaseBadArgs(t *testing.T) {
	_, d, _ := newReleaseDispatch(t, true, "s", "p")
	for _, args := range [][]string{{"release", "carbon_ore", "s"}, {"release", "carbon_ore", "s", "trucker-101", "-1"}} {
		if err := d.Run(context.Background(), args); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

// release_at flies to and docks at STATION first, then gifts the stock from
// storage in one send_gift: an owner away from its stock (craftsman-2's
// 16,329 neodymium_ore at Sable Port, 2026-11-30) hands it over in one pass
// instead of cargo-sized deliver chunks.
func TestReleaseAtTravelsThenGiftsFromStorageInOnePass(t *testing.T) {
	kb := newBuyDirectedTestKB(t)
	agentsDir := t.TempDir()
	writeDeliverCreds(t, agentsDir, "marketbot_barnard_44", "marketbot_barnard_44")
	client := &deliverFakeClient{fakeClient: &fakeClient{
		state: &game.State{Ship: game.Ship{CargoCapacity: 379}},
		raw:   map[string][]byte{"storage": []byte(`{"items":[{"item_id":"neodymium_ore","quantity":16329}]}`)},
	}, storageStock: map[string]float64{"neodymium_ore": 16329}}
	var out bytes.Buffer
	d := NewWorkerDispatch(client, kb, nil, &out)
	d.AgentID = "craftsman-2"
	d.AgentsDir = agentsDir

	if err := d.Run(context.Background(), []string{"release_at", "neodymium_ore", "station_base", "marketbot_barnard_44"}); err != nil {
		t.Fatalf("release_at: %v", err)
	}
	if !slices.Contains(client.calls, "dock") {
		t.Errorf("calls %v: want a dock at the station before the gift", client.calls)
	}
	if len(client.giftCalls) != 1 {
		t.Fatalf("gifts %+v: want exactly one storage gift", client.giftCalls)
	}
	g := client.giftCalls[0]
	if g["item_id"] != "neodymium_ore" || g["quantity"] != float64(16329) || g["source"] != "storage" || g["recipient"] != "marketbot_barnard_44" {
		t.Fatalf("gift %+v: want 16329 neodymium_ore from storage to marketbot_barnard_44", g)
	}
}
