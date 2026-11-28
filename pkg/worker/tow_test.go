package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/knowledge/knowledgetest"
)

// towTestNow is the fixed clock every tow test runs on.
var towTestNow = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

const towSelfID = "player-self"

// towKB is a MemoryKB galaxy plus a real SQLite wreck sighting store and a
// fixed salvage yard list.
type towKB struct {
	knowledge.Base
	real  *knowledge.SQLiteKB
	yards []knowledge.SalvageYard
}

func (k *towKB) UpsertWreckSightings(ctx context.Context, rows []knowledge.WreckSighting) error {
	return k.real.UpsertWreckSightings(ctx, rows)
}

func (k *towKB) OpenWreckSightings(ctx context.Context, nowTick int64) ([]knowledge.WreckSighting, error) {
	return k.real.OpenWreckSightings(ctx, nowTick)
}

func (k *towKB) MarkWreckSighting(ctx context.Context, id, status string) error {
	return k.real.MarkWreckSighting(ctx, id, status)
}

func (k *towKB) RecordWreckTowFailure(ctx context.Context, id string) (int, error) {
	return k.real.RecordWreckTowFailure(ctx, id)
}

func (k *towKB) SalvageYards(context.Context) ([]knowledge.SalvageYard, error) {
	return k.yards, nil
}

// status returns a sighting's status straight from the table.
func (k *towKB) status(t *testing.T, id string) string {
	t.Helper()
	var s string
	if err := k.real.DB().QueryRow(`SELECT status FROM wreck_sightings WHERE wreck_id = ?`, id).Scan(&s); err != nil {
		t.Fatalf("status of %s: %v", id, err)
	}
	return s
}

func (k *towKB) row(t *testing.T, id string) knowledge.WreckSighting {
	t.Helper()
	rows, err := k.OpenWreckSightings(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.WreckID == id {
			return r
		}
	}
	t.Fatalf("no open sighting %q in %+v", id, rows)
	return knowledge.WreckSighting{}
}

// towKBFixture: home (cj_poi, base cj_base, a salvage yard) - field (field_belt)
// - far (far_yard, another salvage yard). The looter flies a tier-2 gauntlet;
// skiff is tier 1.
func towKBFixture(t *testing.T) *towKB {
	t.Helper()
	ctx := context.Background()
	kb := knowledge.NewMemoryKB()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(kb.RememberSystem(ctx, knowledge.System{
		ID: "home", Name: "Home", PoliceLevel: 80, LastVisitedTick: 1,
		Connections: []knowledge.SystemConnection{{SystemID: "field"}},
	}))
	must(kb.RememberSystem(ctx, knowledge.System{
		ID: "field", Name: "Field", PoliceLevel: 50, LastVisitedTick: 1,
		Connections: []knowledge.SystemConnection{{SystemID: "home"}, {SystemID: "far"}},
	}))
	must(kb.RememberSystem(ctx, knowledge.System{
		ID: "far", Name: "Far", PoliceLevel: 50, LastVisitedTick: 1,
		Connections: []knowledge.SystemConnection{{SystemID: "field"}},
	}))
	must(kb.RememberPOI(ctx, knowledge.POI{ID: "cj_poi", SystemID: "home", Type: "station"}))
	must(kb.RememberPOI(ctx, knowledge.POI{ID: "field_belt", SystemID: "field", Type: "asteroid_belt"}))
	must(kb.RememberPOI(ctx, knowledge.POI{ID: "far_yard", SystemID: "far", Type: "station"}))
	must(kb.StoreShipClasses(ctx, []knowledge.ShipClassDef{
		{ID: "gauntlet", Category: "Combat", Tier: 2},
		{ID: "skiff", Category: "Utility", Tier: 1},
		{ID: "dreadnought", Category: "Combat", Tier: 5},
	}))
	real, err := knowledge.NewSQLiteKB(knowledge.Config{DBPath: knowledgetest.Path(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = real.Close() })
	return &towKB{
		Base: kb, real: real,
		yards: []knowledge.SalvageYard{
			{BaseID: "cj_base", BaseName: "CJ", POIID: "cj_poi", SystemID: "home"},
			{BaseID: "far_base", BaseName: "Far Yard", POIID: "far_yard", SystemID: "far"},
		},
	}
}

// towSighting is an open skiff wreck at field_belt seen an hour ago.
func towSighting(id string) knowledge.WreckSighting {
	return knowledge.WreckSighting{
		WreckID: id, Type: "ship", ShipClass: "skiff", POIID: "field_belt", SystemID: "field",
		SalvageValue: 1000, SeenAt: towTestNow.Add(-time.Hour), SeenBy: "explorer-1", Status: "open",
	}
}

func (k *towKB) seed(t *testing.T, rows ...knowledge.WreckSighting) {
	t.Helper()
	if err := k.UpsertWreckSightings(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
}

// towFakeClient is fakeClient with wrecks scripted per POI, a hold, a tow line
// and the salvage-yard verbs. Every call lands in calls.
type towFakeClient struct {
	*fakeClient
	wrecks    map[string][]serverapi.Wreck // by POI
	towErr    error
	scrapErr  error
	fleeErrs  []error // successive Battle(stance flee) results; nil when exhausted
	deposited []string
	towing    string
	// routes, when set for a target system, is what FindRoute returns for it.
	routes map[string][]game.RouteStep
	// statusErr, when set, makes GetStatus fail (the cached state stands).
	statusErr error
}

func (f *towFakeClient) GetStatus(ctx context.Context) error {
	if f.statusErr != nil {
		f.calls = append(f.calls, "get_status")
		return f.statusErr
	}
	return f.fakeClient.GetStatus(ctx)
}

func (f *towFakeClient) FindRoute(ctx context.Context, target string) ([]game.RouteStep, error) {
	if r, ok := f.routes[target]; ok {
		f.calls = append(f.calls, "find_route:"+target)
		return r, nil
	}
	return f.fakeClient.FindRoute(ctx, target)
}

func newTowFake(t *testing.T) *towFakeClient {
	t.Helper()
	st := &game.State{CurrentPOI: "cj_poi", CurrentSystem: "home", CurrentTick: 1000, Doc: true}
	st.System.ID = "home"
	st.Player.ID = towSelfID
	st.Player.DockedAtBase = "cj_base"
	st.Ship.ClassID = "gauntlet"
	st.Ship.CargoCapacity = 100
	st.Ship.Speed = 5
	return &towFakeClient{
		fakeClient: &fakeClient{state: st, raw: map[string][]byte{}},
		wrecks:     map[string][]serverapi.Wreck{},
	}
}

func (f *towFakeClient) Undock(context.Context) error {
	f.calls = append(f.calls, "undock")
	f.state.Doc = false
	f.state.Player.DockedAtBase = ""
	return nil
}

func (f *towFakeClient) Travel(_ context.Context, poi string) (*game.TravelResult, error) {
	f.calls = append(f.calls, "travel:"+poi)
	sys := map[string]string{"cj_poi": "home", "field_belt": "field", "far_yard": "far"}[poi]
	f.state.CurrentPOI, f.state.CurrentSystem, f.state.System.ID = poi, sys, sys
	return &game.TravelResult{POI: poi}, nil
}

func (f *towFakeClient) Dock(context.Context) error {
	f.calls = append(f.calls, "dock")
	f.state.Doc = true
	f.state.Player.DockedAtBase = map[string]string{"cj_poi": "cj_base", "far_yard": "far_base"}[f.state.CurrentPOI]
	return nil
}

func (f *towFakeClient) GetWrecks(context.Context) error {
	f.calls = append(f.calls, "get_wrecks")
	b, err := json.Marshal(serverapi.GetWrecksResponse{Wrecks: f.wrecks[f.state.CurrentPOI]})
	if err != nil {
		return err
	}
	f.raw["wrecks"] = b
	return nil
}

func (f *towFakeClient) LootWreck(_ context.Context, wreckID, itemID string, qty float64) error {
	f.calls = append(f.calls, "loot_wreck:"+wreckID+":"+itemID)
	f.state.Ship.CargoUsed += qty
	f.state.Ship.Cargo = append(f.state.Ship.Cargo, game.CargoItem{ItemID: itemID, Quantity: qty})
	return nil
}

func (f *towFakeClient) TowWreck(_ context.Context, wreckID string) error {
	f.calls = append(f.calls, "tow_wreck:"+wreckID)
	if f.towErr != nil {
		return f.towErr
	}
	f.towing = wreckID
	f.state.Player.TowingWreckID = wreckID
	return nil
}

func (f *towFakeClient) ReleaseTow(context.Context) error {
	f.calls = append(f.calls, "release_tow")
	f.towing = ""
	f.state.Player.TowingWreckID = ""
	return nil
}

func (f *towFakeClient) ScrapWreck(context.Context) error {
	f.calls = append(f.calls, "scrap_wreck")
	if f.scrapErr != nil {
		return f.scrapErr
	}
	f.state.Player.TowingWreckID = ""
	f.state.Ship.Cargo = append(f.state.Ship.Cargo, game.CargoItem{ItemID: "salvage_metal", Quantity: 12})
	return nil
}

func (f *towFakeClient) SellWreck(context.Context) error {
	f.calls = append(f.calls, "sell_wreck")
	f.state.Player.TowingWreckID = ""
	return nil
}

func (f *towFakeClient) GetCargo(context.Context) error {
	f.calls = append(f.calls, "get_cargo")
	return nil
}

func (f *towFakeClient) DepositItemsPayload(_ context.Context, p map[string]any) error {
	id, _ := p["item_id"].(string)
	f.calls = append(f.calls, "deposit:"+id)
	f.deposited = append(f.deposited, id)
	return nil
}

func (f *towFakeClient) ViewStorage(context.Context) error {
	f.calls = append(f.calls, "view_storage")
	items := make([]map[string]any, 0, len(f.deposited))
	for _, id := range f.deposited {
		items = append(items, map[string]any{"item_id": id, "quantity": 1})
	}
	b, err := json.Marshal(map[string]any{"base_id": f.state.Player.DockedAtBase, "items": items})
	if err != nil {
		return err
	}
	f.raw["storage"] = b
	return nil
}

func (f *towFakeClient) FactionDepositItemsPayload(_ context.Context, p map[string]any) error {
	id, _ := p["item_id"].(string)
	f.calls = append(f.calls, "faction_deposit:"+id)
	return nil
}

func (f *towFakeClient) Battle(_ context.Context, action string, payload map[string]any) error {
	s, _ := payload["stance"].(string)
	f.calls = append(f.calls, "battle:"+action+":"+s)
	if len(f.fleeErrs) == 0 {
		return nil
	}
	err := f.fleeErrs[0]
	f.fleeErrs = f.fleeErrs[1:]
	return err
}

func towTestDeps(f *towFakeClient, kb *towKB, out *strings.Builder) TowDeps {
	return TowDeps{
		Client: f, KB: kb, Out: out, AgentID: "looter-1", Mode: "scrap", HomeBaseID: "cj_base",
		AvoidSystemsPath: "/nonexistent/avoid.json",
		Now:              func() time.Time { return towTestNow },
	}
}

// towOnly drops the movement and read noise, leaving the salvage verbs.
func towOnly(calls []string) []string {
	var out []string
	for _, c := range calls {
		switch {
		case c == "get_wrecks", strings.HasPrefix(c, "tow_wreck"), c == "dock", c == "scrap_wreck",
			c == "sell_wreck", c == "release_tow", strings.HasPrefix(c, "loot_wreck"), strings.HasPrefix(c, "battle:"):
			out = append(out, c)
		}
	}
	return out
}

func TestTowTripTowsAndScraps(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt", SystemID: "field", SalvageValue: 1000}}
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	want := []string{"get_wrecks", "tow_wreck:w1", "dock", "scrap_wreck"}
	if got := towOnly(f.calls); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v\n%s", got, want, log.String())
	}
	if s := kb.status(t, "w1"); s != "taken" {
		t.Errorf("status = %q, want taken", s)
	}
}

func TestTowTripSellMode(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt"}}
	var log strings.Builder
	deps := towTestDeps(f, kb, &log)
	deps.Mode = "sell"
	if err := TowTrip(context.Background(), deps); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	got := towOnly(f.calls)
	if !slices.Contains(got, "sell_wreck") || slices.Contains(got, "scrap_wreck") {
		t.Errorf("calls = %v, want sell_wreck and no scrap_wreck", got)
	}
	if s := kb.status(t, "w1"); s != "taken" {
		t.Errorf("status = %q, want taken", s)
	}
}

// Finding 6: the sweep loots ship-wreck cargo as well as carcasses, the
// target first, within hold space, before tow_wreck.
func TestTowTripSweepsPOI(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.state.Ship.CargoCapacity = 10
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{
		{ID: "c1", Type: "creature", POIID: "field_belt", SystemID: "field", Cargo: []serverapi.CargoItem{{ItemID: "hide_scrap", Quantity: 4}}},
		{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt", SystemID: "field", Cargo: []serverapi.CargoItem{{ItemID: "iron_ore", Quantity: 3}}},
		{ID: "ship2", Type: "ship", ShipClass: "dreadnought", POIID: "field_belt", SystemID: "field", SalvageValue: 9000,
			Cargo: []serverapi.CargoItem{{ItemID: "copper_ore", Quantity: 2}}},
		{ID: "c2", Type: "creature", POIID: "field_belt", SystemID: "field", Cargo: []serverapi.CargoItem{{ItemID: "caustic_sac", Quantity: 4}}},
	}
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	got := towOnly(f.calls)
	var loots []string
	for _, c := range got {
		if strings.HasPrefix(c, "loot_wreck:") {
			loots = append(loots, c)
		}
	}
	want := []string{"loot_wreck:w1:iron_ore", "loot_wreck:c1:hide_scrap", "loot_wreck:ship2:copper_ore", "loot_wreck:c2:caustic_sac"}
	if !slices.Equal(loots, want) {
		t.Errorf("loots = %v, want %v (target first, then the rest in order)\n%s", loots, want, log.String())
	}
	if i, j := slices.Index(got, "loot_wreck:c2:caustic_sac"), slices.Index(got, "tow_wreck:w1"); i < 0 || j < i {
		t.Errorf("sweep not before tow_wreck: %v", got)
	}
	if f.state.Ship.CargoUsed > 10 {
		t.Errorf("looted %.0f into a 10-unit hold", f.state.Ship.CargoUsed)
	}
	if kb.row(t, "ship2").SalvageValue != 9000 {
		t.Error("other ship wreck not recorded open with its detail")
	}
}

func TestTowTripSkipsFreshHunterCarcass(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	fresh := knowledge.WreckSighting{
		WreckID: "c1", Type: "creature", POIID: "field_belt", SystemID: "field",
		CargoJSON: `[{"item_id":"hide_scrap","quantity":4}]`, SeenAt: towTestNow.Add(-time.Minute), SeenBy: "pirate-6", Status: "open",
	}
	kb.seed(t, towSighting("w1"), fresh)
	f.wrecks["field_belt"] = []serverapi.Wreck{
		{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt"},
		{ID: "c1", Type: "creature", POIID: "field_belt", KillerName: "SomeHunter", Cargo: []serverapi.CargoItem{{ItemID: "hide_scrap", Quantity: 4}}},
	}
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "loot_wreck:c1") }) {
		t.Errorf("looted a carcass seen a minute ago: %v", f.calls)
	}
}

func TestTowTripTargetGone(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{
		{ID: "c1", Type: "creature", POIID: "field_belt", Cargo: []serverapi.CargoItem{{ItemID: "hide_scrap", Quantity: 2}}},
	}
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "tow_wreck") }) {
		t.Errorf("towed a wreck that is gone: %v", f.calls)
	}
	if !slices.Contains(f.calls, "loot_wreck:c1:hide_scrap") {
		t.Errorf("sweep did not run: %v", f.calls)
	}
	if s := kb.status(t, "w1"); s != "gone" {
		t.Errorf("status = %q, want gone", s)
	}
}

func TestTowTripDeliveryFailureKeepsTow(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.scrapErr = errors.New("salvage yard closed")
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt"}}
	var log strings.Builder
	err := TowTrip(context.Background(), towTestDeps(f, kb, &log))
	if err == nil {
		t.Fatal("TowTrip returned nil on a failed scrap")
	}
	if slices.Contains(f.calls, "release_tow") {
		t.Errorf("released the tow on a failed delivery: %v", f.calls)
	}
	if f.towing != "w1" {
		t.Errorf("tow = %q, want w1 kept", f.towing)
	}
}

func TestTowTripNoTarget(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v", err)
	}
	if !strings.Contains(log.String(), "tow: no towable wreck") {
		t.Errorf("log missing no-target line:\n%s", log.String())
	}
	if len(towOnly(f.calls)) != 0 {
		t.Errorf("acted with no target: %v", f.calls)
	}
}

func TestTowTripHomeYardDeposits(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{
		{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt"},
		{ID: "c1", Type: "creature", POIID: "field_belt", Cargo: []serverapi.CargoItem{{ItemID: "hide_scrap", Quantity: 3}}},
	}
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	for _, want := range []string{"faction_deposit:hide_scrap", "faction_deposit:salvage_metal"} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("calls %v missing %s\n%s", f.calls, want, log.String())
		}
	}
	if i, j := slices.Index(f.calls, "scrap_wreck"), slices.Index(f.calls, "faction_deposit:salvage_metal"); i < 0 || j < i {
		t.Errorf("deposit not after scrap: %v", f.calls)
	}
}

func TestTowTripFleeRefusedReleasesTow(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.state.Doc = false
	f.state.Player.DockedAtBase = ""
	f.state.CurrentPOI, f.state.CurrentSystem, f.state.System.ID = "field_belt", "field", "field"
	f.state.Player.TowingWreckID = "w1"
	f.towing = "w1"
	f.state.InBattle = true
	f.fleeErrs = []error{errors.New("cannot flee while towing a wreck")}
	kb := towKBFixture(t)
	s := towSighting("w1")
	s.POIID, s.SystemID, s.TowedBy = "home_belt", "home", towSelfID
	kb.seed(t, s)
	var log strings.Builder
	err := TowTrip(context.Background(), towTestDeps(f, kb, &log))
	if !errors.Is(err, ErrFleeingBattle) {
		t.Fatalf("err = %v, want ErrFleeingBattle\n%s", err, log.String())
	}
	want := []string{"battle:stance:flee", "release_tow", "battle:stance:flee"}
	if got := towOnly(f.calls); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v\n%s", got, want, log.String())
	}
	row := kb.row(t, "w1")
	if row.POIID != "field_belt" || row.SystemID != "field" || row.TowedBy != "" {
		t.Errorf("reopened row = %+v, want open at field_belt untowed", row)
	}
}

func TestTowTripStaleTowStateDeliversKBTow(t *testing.T) {
	t.Parallel()
	f := newTowFake(t) // TowingWreckID empty: the payload never said
	f.statusErr = errors.New("get_status timed out")
	kb := towKBFixture(t)
	mine := towSighting("w1")
	mine.TowedBy = towSelfID
	kb.seed(t, mine, towSighting("w2"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w2", Type: "ship", ShipClass: "skiff", POIID: "field_belt"}}
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	want := []string{"dock", "scrap_wreck"}
	if got := towOnly(f.calls); !slices.Equal(got, want) {
		t.Errorf("calls = %v, want %v\n%s", got, want, log.String())
	}
	if s := kb.status(t, "w1"); s != "taken" {
		t.Errorf("w1 status = %q, want taken", s)
	}
	if s := kb.status(t, "w2"); s != "open" {
		t.Errorf("w2 status = %q, want open", s)
	}
}

func TestTowTripOwnTowRefusalNotGone(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.towErr = errors.New("You are already towing a wreck")
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt"}}
	var log strings.Builder
	_ = TowTrip(context.Background(), towTestDeps(f, kb, &log))
	if s := kb.status(t, "w1"); s != "open" {
		t.Errorf("status = %q, want open (the refusal was about our own line)\n%s", s, log.String())
	}
	if !slices.Contains(f.calls, "scrap_wreck") {
		t.Errorf("did not go deliver the tow it already has: %v", f.calls)
	}
}

func TestTowTripScrapNotTowingClears(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.state.Player.TowingWreckID = "w1" // stale: the scrap already happened
	f.scrapErr = errors.New("You are not towing a wreck")
	kb := towKBFixture(t)
	mine := towSighting("w1")
	mine.TowedBy = towSelfID
	kb.seed(t, mine)
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	if s := kb.status(t, "w1"); s == "open" {
		t.Errorf("status = %q, want cleared", s)
	}
}

func TestTowTripTowRefusedSkips(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.towErr = &game.ServerError{Code: "wreck_too_large", Message: "Your ship cannot tow a wreck of this class"}
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt"}}
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	if s := kb.status(t, "w1"); s == "open" {
		t.Errorf("status = %q, want out of the open set", s)
	}
	if !strings.Contains(log.String(), "cannot tow a wreck of this class") {
		t.Errorf("refusal text not logged:\n%s", log.String())
	}
}

func TestTowTripTowTransientErrorKeepsOpen(t *testing.T) {
	t.Parallel()
	for name, towErr := range map[string]error{
		"transport":    errors.New("write: connection reset by peer"),
		"send_failed":  &game.ServerError{Code: "send_failed", Message: "websocket closed"},
		"timeout":      context.DeadlineExceeded,
		"out_of_range": &game.ServerError{Code: "out_of_range", Message: "Wreck is out of range"},
		"rate_limited": &game.ServerError{Code: "rate_limited", Message: "slow down"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newTowFake(t)
			f.towErr = towErr
			kb := towKBFixture(t)
			kb.seed(t, towSighting("w1"))
			f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt"}}
			var log strings.Builder
			if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err == nil {
				t.Errorf("TowTrip returned nil on a transient tow_wreck error\n%s", log.String())
			}
			if s := kb.status(t, "w1"); s != "open" {
				t.Errorf("status = %q, want open\n%s", s, log.String())
			}
		})
	}
}

// A canceled context is never a skip, even with a server refusal in hand (a
// whole-trip test cannot show this: the canceled context also blocks the KB
// write, so the row stays open either way).
func TestTowSkippableRefusalCanceledContext(t *testing.T) {
	t.Parallel()
	refusal := &game.ServerError{Code: "wreck_too_large", Message: "cannot tow"}
	if !towSkippableRefusal(context.Background(), refusal) {
		t.Fatal("live context: a server refusal about the wreck should skip")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if towSkippableRefusal(ctx, refusal) {
		t.Error("canceled context: refusal must not skip")
	}
}

// towAvoidFile writes an avoid list naming systems and returns its path.
func towAvoidFile(t *testing.T, systems ...string) string {
	t.Helper()
	m := map[string]string{}
	for _, s := range systems {
		m[s] = "test kill zone"
	}
	b, err := json.Marshal(map[string]any{"systems": m})
	if err != nil {
		t.Fatal(err)
	}
	p := t.TempDir() + "/avoid.json"
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Finding 2: a wreck reachable only through an avoided system is never
// chosen; the reachable one is.
func TestTowPickTargetSkipsAvoidedSystem(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	rich := towSighting("w-far")
	rich.POIID, rich.SystemID, rich.SalvageValue = "far_yard", "far", 50000
	kb.seed(t, towSighting("w1"), rich)
	deps := towTestDeps(f, kb, &strings.Builder{})
	deps.AvoidSystemsPath = towAvoidFile(t, "far")
	sightings, err := kb.OpenWreckSightings(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := towPickTarget(context.Background(), deps, f.state, sightings)
	if !ok || got.Sighting.WreckID != "w1" {
		t.Errorf("picked %+v (ok=%v), want w1 (w-far sits in an avoided system)", got.Sighting.WreckID, ok)
	}
}

// Finding 2: a stronghold this agent may not enter drops out of target
// selection the same way.
func TestTowPickTargetSkipsStronghold(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	if err := kb.RememberSystem(context.Background(), knowledge.System{
		ID: "far", Name: "Far", PoliceLevel: 0, IsStronghold: true, LastVisitedTick: 1,
		Connections: []knowledge.SystemConnection{{SystemID: "field"}},
	}); err != nil {
		t.Fatal(err)
	}
	rich := towSighting("w-far")
	rich.POIID, rich.SystemID, rich.SalvageValue = "far_yard", "far", 50000
	kb.seed(t, towSighting("w1"), rich)
	deps := towTestDeps(f, kb, &strings.Builder{})
	sightings, err := kb.OpenWreckSightings(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := towPickTarget(context.Background(), deps, f.state, sightings)
	if !ok || got.Sighting.WreckID != "w1" {
		t.Errorf("picked %+v (ok=%v), want w1 (w-far sits in a stronghold)", got.Sighting.WreckID, ok)
	}
}

// Finding 2: the home yard behind an avoided system loses to a reachable yard.
func TestTowDeliverSkipsAvoidedYard(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.state.Doc = false
	f.state.Player.DockedAtBase = ""
	f.state.CurrentPOI, f.state.CurrentSystem, f.state.System.ID = "field_belt", "field", "field"
	f.state.Player.TowingWreckID = "w1"
	f.towing = "w1"
	kb := towKBFixture(t)
	var log strings.Builder
	deps := towTestDeps(f, kb, &log)
	deps.AvoidSystemsPath = towAvoidFile(t, "home")
	if err := TowTrip(context.Background(), deps); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	if !slices.Contains(f.calls, "travel:far_yard") || !slices.Contains(f.calls, "scrap_wreck") {
		t.Errorf("calls = %v, want delivery at far_yard\n%s", f.calls, log.String())
	}
}

// Finding 2: when the route to the chosen target is refused (an avoided hop
// the KB map did not show), the target is marked skip, not retried forever.
func TestTowTripTransitRefusedAvoidedMarksSkip(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.routes = map[string][]game.RouteStep{"field": {{SystemID: "home"}, {SystemID: "field", Name: "Kill Zone"}}}
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	var log strings.Builder
	deps := towTestDeps(f, kb, &log)
	deps.AvoidSystemsPath = towAvoidFile(t, "Kill Zone")
	err := TowTrip(context.Background(), deps)
	if err == nil {
		t.Fatalf("TowTrip returned nil on a refused route\n%s", log.String())
	}
	if s := kb.status(t, "w1"); s != towStatusSkip {
		t.Errorf("status = %q, want %s\n%s", s, towStatusSkip, log.String())
	}
}

// Finding 2: a refused route to the chosen yard falls back to another yard
// in the same trip, keeping the tow.
func TestTowDeliverRetriesNextYardOnRefusedRoute(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.state.Doc = false
	f.state.Player.DockedAtBase = ""
	f.state.CurrentPOI, f.state.CurrentSystem, f.state.System.ID = "field_belt", "field", "field"
	f.state.Player.TowingWreckID = "w1"
	f.towing = "w1"
	f.routes = map[string][]game.RouteStep{"home": {{SystemID: "field"}, {SystemID: "home", Name: "Kill Zone"}}}
	kb := towKBFixture(t)
	var log strings.Builder
	deps := towTestDeps(f, kb, &log)
	deps.AvoidSystemsPath = towAvoidFile(t, "Kill Zone")
	if err := TowTrip(context.Background(), deps); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	if !slices.Contains(f.calls, "travel:far_yard") || !slices.Contains(f.calls, "scrap_wreck") {
		t.Errorf("calls = %v, want delivery at far_yard after home refused\n%s", f.calls, log.String())
	}
	if slices.Contains(f.calls, "release_tow") {
		t.Errorf("released the tow: %v", f.calls)
	}
}

// Finding 3a: a tow_wreck refusal that reads transient ("out of range",
// "power", ...) keeps the wreck open for a retry, but not forever: the third
// consecutive failure marks it skip.
func TestTowTripRepeatedTowFailuresSkip(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.towErr = &game.ServerError{Code: "insufficient_power", Message: "Not enough power to tow"}
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt", SystemID: "field"}}
	var log strings.Builder
	for trip := 1; trip <= 3; trip++ {
		_ = TowTrip(context.Background(), towTestDeps(f, kb, &log))
		want := "open"
		if trip == 3 {
			want = towStatusSkip
		}
		if s := kb.status(t, "w1"); s != want {
			t.Fatalf("after trip %d: status = %q, want %q\n%s", trip, s, want, log.String())
		}
	}
}

// Finding 3b: a skipped wreck seen again by the sweep (or a hunter) is not
// reopened, so the next trip does not fly for it again.
func TestTowTripSkipSurvivesResighting(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.towErr = &game.ServerError{Code: "wreck_too_large", Message: "Your ship cannot tow a wreck of this class"}
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt", SystemID: "field"}}
	var log strings.Builder
	_ = TowTrip(context.Background(), towTestDeps(f, kb, &log))
	kb.seed(t, towSighting("w1")) // a hunter sights it again
	f.calls = nil
	_ = TowTrip(context.Background(), towTestDeps(f, kb, &log))
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "tow_wreck") }) {
		t.Errorf("flew for a skipped wreck again: %v\n%s", f.calls, log.String())
	}
}

// Finding 4: a successful get_status with no towing_wreck_id is the truth;
// an open towed_by=self KB row (a tow the server dropped) must not send the
// ship to a yard with nothing on the line.
func TestTowTripFreshStatusOverridesKBTow(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	mine := towSighting("w1")
	mine.TowedBy = towSelfID
	kb.seed(t, mine, towSighting("w2"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w2", Type: "ship", ShipClass: "skiff", POIID: "field_belt", SystemID: "field"}}
	var log strings.Builder
	if err := TowTrip(context.Background(), towTestDeps(f, kb, &log)); err != nil {
		t.Fatalf("TowTrip: %v\n%s", err, log.String())
	}
	if !slices.Contains(f.calls, "tow_wreck:w2") {
		t.Errorf("calls = %v, want a fresh tow of w2\n%s", f.calls, log.String())
	}
}

// Finding 4: with get_status down, the KB tow is trusted once; a scrap that
// then fails while the state shows nothing in tow clears the row whatever
// the refusal says, so the next trip does not repeat the empty delivery.
func TestTowTripKBTowScrapFailsMarksGone(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.statusErr = errors.New("get_status timed out")
	f.scrapErr = &game.ServerError{Code: "invalid_state", Message: "Nothing to scrap"}
	kb := towKBFixture(t)
	mine := towSighting("w1")
	mine.TowedBy = towSelfID
	kb.seed(t, mine)
	var log strings.Builder
	_ = TowTrip(context.Background(), towTestDeps(f, kb, &log))
	if s := kb.status(t, "w1"); s != "gone" {
		t.Errorf("status = %q, want gone\n%s", s, log.String())
	}
}

// Minor M-1: the home deposit sweeps personal storage into faction storage
// but never the ship's own consumables (repair kits, fuel, ammo) already
// sitting in personal storage.
func TestTowDepositHomeKeepsReservedStorage(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	f.deposited = []string{"repair_kit", "hide_scrap"}
	kb := towKBFixture(t)
	var log strings.Builder
	towDepositHome(context.Background(), towTestDeps(f, kb, &log))
	if slices.Contains(f.calls, "faction_deposit:repair_kit") {
		t.Errorf("swept a reserved repair_kit into faction storage: %v", f.calls)
	}
	if !slices.Contains(f.calls, "faction_deposit:hide_scrap") {
		t.Errorf("calls = %v, want hide_scrap swept", f.calls)
	}
}
