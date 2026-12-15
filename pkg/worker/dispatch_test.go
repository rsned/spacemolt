package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/market"
	"github.com/rsned/spacemolt/pkg/outcomes"
)

// fakeClient records which command methods were invoked.
type fakeClient struct {
	sellQtys        []float64 // quantity of each Sell call
	game.GameClient           // embedded; unimplemented methods panic if called
	calls           []string
	state           *game.State
	route           []game.RouteStep // returned by FindRoute
	routeErr        error            // when set, FindRoute returns it instead of route
	jumpCanceled    bool             // Jump returns Canceled=true when set
	disconnected    bool             // when set, IsConnected() returns false (game connection down)
	dockErr         error            // when set, Dock returns it (ship not at a station)
	// dockNeverSettles models a dock that succeeds at the protocol level but
	// never lands in state -- the docked_at_base family of bugs. Without it the
	// fake's Dock always sets Doc, and "the dock never settles" is untestable.
	dockNeverSettles bool
	fuelLow          bool              // when set, Travel fails with insufficient fuel until Refuel clears it
	raw              map[string][]byte // GetRawJSON responses keyed by store key (e.g. "sell", "buy")
	// onGetCargo, when set, runs inside GetCargo so a test can model the hold
	// the SERVER reports differing from the stale clone cached in state --
	// the shape of the mission-grant bug (accept_mission delivers cargo but
	// carries no cargo field, so nothing updates State.Ship.Cargo).
	onGetCargo func()
	// onGetStatus, when set, runs inside GetStatus so a test can model a full
	// player payload landing in state.
	onGetStatus func()

	refuelShipCalls []refuelShipCall // records of RefuelShip(target, quantity) calls
	refuelShipErr   error            // when set, RefuelShip returns it instead of recording success
	refuelErr       error            // when set, Refuel returns it instead of recording success
	refuelCargoErr  error            // when set, RefuelFromCargo returns it
	// refuelCargoCalls records every cargo-cell burn, in order. Cells are scarce
	// at the stations that need them, so tests assert on the count, not just that
	// a call happened.
	refuelCargoCalls []refuelCargoCall
	// refuelFuel, when > 0, is the fuel the *server* now holds after a refuel.
	// The fake applies it to state only on GetStatus, mirroring the real client:
	// State.Fuel is a cache that a refuel alone does not update.
	refuelFuel float64

	acceptErr      error   // when set, AcceptMission returns it instead of recording success
	buyErr         error   // when set, Buy returns it instead of recording success
	sellErr        error   // when set, Sell returns it (models "no local buyer")
	sellOrderErr   error   // when set, CreateSellOrder returns it (models desynced cargo)
	completeReward float64 // credited to state.Credits on CompleteMission (mission tests)

	viewStorageErr error // when set, ViewStorage returns it instead of recording success
	withdrawErr    error // when set, WithdrawItems returns it instead of recording success

	installModErr error // when set, InstallMod returns it (models a full utility rack)
	// installModErrUntilStrip models a starter hull: the bay will not fit until
	// the default module is uninstalled, then it will.
	installModErrUntilStrip error
	uninstallModErr         error    // when set, UninstallMod returns it
	getShipErr              error    // when set, GetShip returns it
	getDronesErr            error    // when set, GetDrones returns it
	suppressRoster          bool     // when set, GetDrones leaves raw["drones"] as the test seeded it
	modStripped             bool     // set once UninstallMod succeeds
	loadDroneErr            error    // when set, LoadDrone returns it
	droneSeq                int      // increments per LoadDrone so each drone gets a unique id
	uploadedScripts         []string // script bodies passed to UploadDroneScript, in order

	shippingErr   map[string]error // per-action error, keyed by shipping action
	shippingCalls []string         // shipping actions issued, in order
	// onShippingAccept fires after a successful ShippingAccept, letting a test
	// model the real server dropping an accepted listing off the /shipping
	// board (e.g. so a static canned shipping_list reply doesn't offer the
	// same contract forever, which the chain refill loop would otherwise
	// re-accept every leg).
	onShippingAccept func(shipmentID string)

	// cloneState makes GetState return a copy, as the real client does, so a
	// stale snapshot is distinguishable from a fresh read.
	cloneState bool
	// onGetActiveMissions fires when GetActiveMissions is called, letting a
	// test model server-side state changes that happen mid-pass (e.g. a resume
	// unloading cargo and freeing the hold).
	onGetActiveMissions func()

	// activeMissionsSeq, when non-nil, supplies successive
	// GetRawJSON("active_missions") results in call order — one entry per
	// GetActiveMissions call in the pass (e.g. empty before accept, then
	// populated with the newly created active instance after). Once
	// exhausted, later calls return the last entry (steady state). Falls
	// back to raw["active_missions"] when nil, for tests that only need a
	// single static snapshot.
	activeMissionsSeq  [][]byte
	activeMissionsCall int

	// Shopkeep plumbing. sellOrderPayloads records every CreateSellOrder
	// payload (the calls entry keeps only item@price); sellOrderReply, when
	// set, is stored as raw["create_sell_order"] on a successful create, the
	// way the real client stores the action_result. viewOrdersErr fails
	// ViewOrders; modifyOrderErr fails ModifyOrder.
	sellOrderPayloads []map[string]any
	sellOrderReply    []byte
	viewOrdersErr     error
	modifyOrderErr    error
}

// refuelShipCall records one RefuelShip(ctx, target, quantity) invocation.
type refuelShipCall struct {
	target   string
	quantity int
}

func (f *fakeClient) Undock(ctx context.Context) error {
	f.calls = append(f.calls, "undock")
	if f.state != nil {
		f.state.Doc = false
	}
	return nil
}
func (f *fakeClient) Dock(ctx context.Context) error {
	f.calls = append(f.calls, "dock")
	if f.dockErr != nil {
		return f.dockErr
	}
	if f.state != nil && !f.dockNeverSettles {
		f.state.Doc = true
	}
	return nil
}
func (f *fakeClient) Mine(ctx context.Context) error { f.calls = append(f.calls, "mine"); return nil }
func (f *fakeClient) Buy(ctx context.Context, itemID string, qty float64) error {
	f.calls = append(f.calls, "buy:"+itemID)
	return f.buyErr
}
func (f *fakeClient) Sell(ctx context.Context, itemID string, qty float64) error {
	f.calls = append(f.calls, "sell:"+itemID)
	f.sellQtys = append(f.sellQtys, qty)
	return f.sellErr
}
func (f *fakeClient) CreateSellOrder(ctx context.Context, payload map[string]any) error {
	f.calls = append(f.calls, fmt.Sprintf("sell_order:%v@%v", payload["item_id"], payload["price_each"]))
	if f.sellOrderErr != nil {
		return f.sellOrderErr
	}
	f.sellOrderPayloads = append(f.sellOrderPayloads, payload)
	if f.sellOrderReply != nil {
		if f.raw == nil {
			f.raw = map[string][]byte{}
		}
		f.raw["create_sell_order"] = f.sellOrderReply
	}
	return nil
}
func (f *fakeClient) ModifyOrder(ctx context.Context, payload map[string]any) error {
	f.calls = append(f.calls, fmt.Sprintf("modify_order:%v@%v", payload["order_id"], payload["new_price"]))
	return f.modifyOrderErr
}
func (f *fakeClient) ViewOrders(ctx context.Context) error {
	f.calls = append(f.calls, "view_orders")
	return f.viewOrdersErr
}
func (f *fakeClient) Refuel(ctx context.Context) error {
	f.calls = append(f.calls, "refuel")
	if f.refuelErr != nil {
		return f.refuelErr
	}
	f.fuelLow = false // a successful refuel clears the fuel shortage
	return nil
}

// CompletedMissions is a no-op that leaves raw["completed_missions"] as the
// test set it: the point of the tests using it is what the DECODER does with a
// given payload, not how the payload arrived.
func (f *fakeClient) CompletedMissions(ctx context.Context) error {
	f.calls = append(f.calls, "completed_missions")
	return nil
}
func (f *fakeClient) Repair(ctx context.Context) error {
	f.calls = append(f.calls, "repair")
	return nil
}
func (f *fakeClient) DepositAllItems(ctx context.Context) error {
	f.calls = append(f.calls, "deposit_all")
	return nil
}
func (f *fakeClient) SellAllBulk(ctx context.Context, reserved []string) error {
	f.calls = append(f.calls, "sell_all")
	return nil
}
func (f *fakeClient) Travel(ctx context.Context, poi string) (*game.TravelResult, error) {
	f.calls = append(f.calls, "travel:"+poi)
	if f.fuelLow {
		return nil, errors.New("Insufficient fuel for travel")
	}
	return &game.TravelResult{}, nil
}
func (f *fakeClient) GetStatus(ctx context.Context) error {
	f.calls = append(f.calls, "get_status")
	if f.onGetStatus != nil {
		f.onGetStatus()
	}
	// Re-reading state is what publishes a server-side fuel change into the
	// cache; nothing else does.
	if f.refuelFuel > 0 && f.state != nil {
		f.state.Fuel = f.refuelFuel
		f.state.Ship.Fuel = f.refuelFuel
	}
	return nil
}
func (f *fakeClient) GetSystem(ctx context.Context) error {
	f.calls = append(f.calls, "get_system")
	return nil
}
func (f *fakeClient) GetCargo(ctx context.Context) error {
	f.calls = append(f.calls, "get_cargo")
	// onGetCargo models the server's reply landing in client state: the real
	// client refreshes State.Ship.Cargo here, so a test that needs a stale
	// cached hold to become accurate hangs the update off this hook.
	if f.onGetCargo != nil {
		f.onGetCargo()
	}
	return nil
}
func (f *fakeClient) GetPOI(ctx context.Context) error {
	f.calls = append(f.calls, "get_poi")
	return nil
}
func (f *fakeClient) GetMissions(ctx context.Context) error {
	f.calls = append(f.calls, "get_missions")
	return nil
}

// GetState returns the live object by default. The REAL client returns
// state.Clone() (client.go:2095), and that difference matters: with a shared
// pointer, a snapshot taken early in a pass and a fresh read later are the same
// object, so code that wrongly reuses a stale snapshot still looks correct.
// Tests that need to tell those apart set cloneState. It is opt-in because
// cloning unconditionally deadlocks TestKBUpdateMissionsCapturesProceduralToo,
// which relies on observing its own mutations through this pointer.
func (f *fakeClient) GetState() *game.State {
	if f.state == nil {
		return nil
	}
	if f.cloneState {
		return f.state.Clone()
	}
	return f.state
}

// IsConnected reports the game-connection state; connected unless a test sets
// disconnected. The haul/mission passes skip work when disconnected.
func (f *fakeClient) IsConnected() bool { return !f.disconnected }
func (f *fakeClient) ViewMarket(ctx context.Context, params map[string]any) error {
	f.calls = append(f.calls, "view_market")
	return nil
}
func (f *fakeClient) FindRoute(ctx context.Context, target string) ([]game.RouteStep, error) {
	f.calls = append(f.calls, "find_route:"+target)
	if f.routeErr != nil {
		return nil, f.routeErr
	}
	return f.route, nil
}
func (f *fakeClient) Jump(ctx context.Context, sys string) (*game.JumpResult, error) {
	f.calls = append(f.calls, "jump:"+sys)
	return &game.JumpResult{Canceled: f.jumpCanceled}, nil
}

// SurveySystem models the common ship with no survey scanner: the explore step
// surveys on arrival and must carry on past this refusal.
func (f *fakeClient) SurveySystem(context.Context) error {
	f.calls = append(f.calls, "survey_system")
	return errors.New("survey_system requires a survey scanner")
}

func (f *fakeClient) GetRawJSON(key string) []byte {
	if key == "active_missions" && f.activeMissionsSeq != nil {
		idx := f.activeMissionsCall
		f.activeMissionsCall++
		if idx < len(f.activeMissionsSeq) {
			return f.activeMissionsSeq[idx]
		}
		if n := len(f.activeMissionsSeq); n > 0 {
			return f.activeMissionsSeq[n-1] // exhausted: steady-state on the last entry
		}
	}
	if f.raw != nil {
		return f.raw[key]
	}
	return nil
}
func (f *fakeClient) ViewStorage(ctx context.Context) error {
	f.calls = append(f.calls, "view_storage")
	return f.viewStorageErr
}
func (f *fakeClient) WithdrawItems(ctx context.Context, itemID string, quantity float64) error {
	f.calls = append(f.calls, fmt.Sprintf("withdraw:%s:%.0f", itemID, quantity))
	return f.withdrawErr
}

// Drone-bay fitting. LoadDrone stamps a distinct drone_id into raw["_last"]
// exactly as the server does, because FitDrones reads that reply to learn which
// drone the matching upload_drone_script should target -- a fake returning one
// fixed id would let a bug that scripts the same drone N times pass.
func (f *fakeClient) InstallMod(ctx context.Context, moduleID string) error {
	f.calls = append(f.calls, "install_mod:"+moduleID)
	// installModErrUntilStrip models the real constraint: a starter hull has too
	// little CPU/power for a drone bay while its default module is fitted, so the
	// install fails until an uninstall frees the budget.
	if f.installModErrUntilStrip != nil && !f.modStripped {
		return f.installModErrUntilStrip
	}
	return f.installModErr
}
func (f *fakeClient) UninstallMod(ctx context.Context, moduleID string) error {
	f.calls = append(f.calls, "uninstall_mod:"+moduleID)
	if f.uninstallModErr != nil {
		return f.uninstallModErr
	}
	f.modStripped = true
	return nil
}
func (f *fakeClient) GetShip(ctx context.Context) error {
	f.calls = append(f.calls, "get_ship")
	return f.getShipErr
}
func (f *fakeClient) LoadDrone(ctx context.Context, itemID string) error {
	f.calls = append(f.calls, "load_drone:"+itemID)
	if f.loadDroneErr != nil {
		return f.loadDroneErr
	}
	// The real load_drone is action_result-wrapped: its immediate reply carries
	// only "pending" and NO drone_id, which is why fit_drones reads the roster
	// instead. The fake reproduces that by never stamping an id here -- it only
	// grows the roster get_drones will report.
	f.droneSeq++
	return nil
}
func (f *fakeClient) GetDrones(ctx context.Context) error {
	f.calls = append(f.calls, "get_drones")
	if f.getDronesErr != nil {
		return f.getDronesErr
	}
	if f.suppressRoster {
		return nil // keep whatever the test seeded in raw["drones"]
	}
	if f.raw == nil {
		f.raw = map[string][]byte{}
	}
	rows := make([]string, 0, f.droneSeq)
	for i := 1; i <= f.droneSeq; i++ {
		rows = append(rows, fmt.Sprintf(`{"id":"drone-%d","type":"mining_drone"}`, i))
	}
	f.raw["drones"] = []byte(`{"drones":[` + strings.Join(rows, ",") + `]}`)
	return nil
}
func (f *fakeClient) UploadDroneScript(ctx context.Context, droneID, script string) error {
	f.calls = append(f.calls, "upload_script:"+droneID)
	f.uploadedScripts = append(f.uploadedScripts, script)
	return nil
}
func (f *fakeClient) DeployDrone(ctx context.Context, droneID string, all bool) error {
	f.calls = append(f.calls, fmt.Sprintf("deploy_drone:all=%t", all))
	return nil
}
func (f *fakeClient) RawCommand(ctx context.Context, command string, args map[string]any) error {
	f.calls = append(f.calls, "raw:"+command)
	return nil
}
func (f *fakeClient) RefuelFromCargo(ctx context.Context, itemID string, quantity int) error {
	f.refuelCargoCalls = append(f.refuelCargoCalls, refuelCargoCall{itemID: itemID, quantity: quantity})
	if f.refuelCargoErr != nil {
		return f.refuelCargoErr
	}
	f.fuelLow = false
	return nil
}

// refuelCargoCall records one RefuelFromCargo invocation. The item_id matters:
// naming it is what selects the server's cargo-cell mode over the station desk.
type refuelCargoCall struct {
	itemID   string
	quantity int
}

func (f *fakeClient) RefuelShip(ctx context.Context, target string, quantity int) error {
	f.refuelShipCalls = append(f.refuelShipCalls, refuelShipCall{target: target, quantity: quantity})
	return f.refuelShipErr
}
func (f *fakeClient) GetBase(ctx context.Context) error {
	f.calls = append(f.calls, "get_base")
	return nil
}
func (f *fakeClient) GetListings(ctx context.Context) error {
	f.calls = append(f.calls, "get_listings")
	return nil
}
func (f *fakeClient) GetMarketListings() []game.MarketListing { return nil }
func (f *fakeClient) BrowseShips(ctx context.Context, payload map[string]any) error {
	f.calls = append(f.calls, "browse_ships")
	return nil
}
func (f *fakeClient) ShippingList(ctx context.Context, sort string) error {
	f.calls = append(f.calls, "shipping_list")
	f.shippingCalls = append(f.shippingCalls, "list")
	return f.shippingErr["list"]
}
func (f *fakeClient) Shipping(ctx context.Context, action string, payload map[string]any) error {
	f.calls = append(f.calls, "shipping_"+action)
	f.shippingCalls = append(f.shippingCalls, action)
	return f.shippingErr[action]
}
func (f *fakeClient) ShippingProfile(ctx context.Context) error {
	f.calls = append(f.calls, "shipping_profile")
	f.shippingCalls = append(f.shippingCalls, "profile")
	return f.shippingErr["profile"]
}
func (f *fakeClient) ShippingAccept(ctx context.Context, shipmentID, carrier string) error {
	f.calls = append(f.calls, "shipping_accept:"+shipmentID)
	f.shippingCalls = append(f.shippingCalls, "accept")
	err := f.shippingErr["accept"]
	if err == nil && f.onShippingAccept != nil {
		f.onShippingAccept(shipmentID)
	}
	return err
}
func (f *fakeClient) ShippingDeliver(ctx context.Context, shipmentID string) error {
	f.calls = append(f.calls, "shipping_deliver:"+shipmentID)
	f.shippingCalls = append(f.shippingCalls, "deliver")
	return f.shippingErr["deliver"]
}
func (f *fakeClient) ShippingReturn(ctx context.Context, shipmentID string) error {
	f.calls = append(f.calls, "shipping_return:"+shipmentID)
	f.shippingCalls = append(f.shippingCalls, "return")
	return f.shippingErr["return"]
}
func (f *fakeClient) ShippingGet(ctx context.Context, shipmentID string) error {
	f.calls = append(f.calls, "shipping_get:"+shipmentID)
	f.shippingCalls = append(f.shippingCalls, "get")
	return f.shippingErr["get"]
}

func TestDispatchRunsKnownCommands(t *testing.T) {
	// Starts DOCKED so undock and dock are each a genuine transition: Run now
	// skips a command that its state says is already satisfied.
	f := &fakeClient{state: &game.State{Doc: true}}
	d := NewWorkerDispatch(f, nil, nil, io.Discard)
	for _, tc := range [][]string{
		{"undock"}, {"mine"}, {"dock"}, {"refuel"}, {"deposit_all"},
		{"sell_all"}, {"repair"}, {"get_status"}, {"get_system"}, {"get_cargo"},
	} {
		if err := d.Run(context.Background(), tc); err != nil {
			t.Fatalf("Run(%v): %v", tc, err)
		}
	}
	want := []string{
		"undock", "mine", "dock", "refuel", "deposit_all",
		"sell_all", "repair", "get_status", "get_system", "get_cargo",
	}
	if len(f.calls) != len(want) {
		t.Fatalf("calls=%v want=%v", f.calls, want)
	}
	for i, got := range f.calls {
		if got != want[i] {
			t.Errorf("call %d = %q, want %q", i, got, want[i])
		}
	}
}

func TestDispatchTravelArg(t *testing.T) {
	f := &fakeClient{state: &game.State{}}
	d := NewWorkerDispatch(f, nil, nil, io.Discard)
	if err := d.Run(context.Background(), []string{"travel", "POI-1"}); err != nil {
		t.Fatalf("travel: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "travel:POI-1" {
		t.Fatalf("calls=%v", f.calls)
	}
}

func TestDispatchUpdateMarketRequiresCollector(t *testing.T) {
	f := &fakeClient{state: &game.State{}}
	d := NewWorkerDispatch(f, nil, nil, io.Discard)
	if err := d.Run(context.Background(), []string{"update_market"}); err == nil {
		t.Fatal("expected error when market collector is nil")
	}
	if !d.Supports("update_market") {
		t.Fatal("update_market should be in the curated vocabulary")
	}
}

func TestDispatchUpdateMarketPrimesAndCaptures(t *testing.T) {
	// CurrentPOI is empty, so CaptureFromClient gracefully no-ops after the
	// ViewMarket prime — we assert the prime happened and no error surfaced.
	f := &fakeClient{state: &game.State{}}
	mc, err := market.Open(market.Config{DBPath: filepath.Join(t.TempDir(), "m.db")})
	if err != nil {
		t.Fatalf("market.Open: %v", err)
	}
	t.Cleanup(func() { _ = mc.Close() })

	d := NewWorkerDispatch(f, nil, mc, io.Discard)
	if err := d.Run(context.Background(), []string{"update_market"}); err != nil {
		t.Fatalf("update_market: %v", err)
	}
	found := false
	for _, c := range f.calls {
		if c == "view_market" {
			found = true
		}
	}
	if !found {
		t.Fatalf("update_market must call ViewMarket to prime the cache; calls=%v", f.calls)
	}
}

func TestDispatchUnknownCommandErrors(t *testing.T) {
	f := &fakeClient{state: &game.State{}}
	d := NewWorkerDispatch(f, nil, nil, io.Discard)
	if err := d.Run(context.Background(), []string{"frobnicate"}); err == nil {
		t.Fatal("expected error for unknown command")
	}
	if d.Supports("frobnicate") {
		t.Fatal("Supports should be false for unknown command")
	}
	if !d.Supports("mine") {
		t.Fatal("Supports should be true for mine")
	}
}

func TestDispatchJump(t *testing.T) {
	f := &fakeClient{state: &game.State{}}
	d := NewWorkerDispatch(f, nil, nil, io.Discard)
	if !d.Supports("jump") {
		t.Fatal("jump should be supported")
	}
	if err := d.Run(context.Background(), []string{"jump", "sys_z"}); err != nil {
		t.Fatalf("Run jump: %v", err)
	}
	if !slices.Contains(f.calls, "jump:sys_z") {
		t.Errorf("expected jump:sys_z, got %v", f.calls)
	}
}

func TestDispatchAutopilot(t *testing.T) {
	f := autopilotFake()
	d := NewWorkerDispatch(f, nil, nil, io.Discard)
	if !d.Supports("autopilot") {
		t.Fatal("autopilot should be supported")
	}
	if err := d.Run(context.Background(), []string{"autopilot", "sys_c"}); err != nil {
		t.Fatalf("Run autopilot: %v", err)
	}
	if !slices.Contains(f.calls, "find_route:sys_c") || !slices.Contains(f.calls, "jump:sys_c") {
		t.Errorf("expected find_route + jumps, got %v", f.calls)
	}
}

func (f *fakeClient) Scan(ctx context.Context) error {
	f.calls = append(f.calls, "scan")
	return nil
}

func TestDispatchScan(t *testing.T) {
	f := &fakeClient{state: &game.State{}}
	d := NewWorkerDispatch(f, nil, nil, io.Discard)
	if !d.Supports("scan") {
		t.Fatal("scan should be supported")
	}
	if err := d.Run(context.Background(), []string{"scan"}); err != nil {
		t.Fatalf("Run scan: %v", err)
	}
	if !slices.Contains(f.calls, "scan") {
		t.Errorf("expected scan call, got %v", f.calls)
	}
}

func TestDispatchExploreAutopilotsToFrontier(t *testing.T) {
	// Current system id "a" with a frontier neighbour "b". explore should pick b
	// and autopilot there (find_route + jump). Selection must key on the system
	// ID (state.System.ID), NOT the display name: CurrentSystem is deliberately
	// "A" (≠ id "a") here — the KB graph uses ids, so a name would reach no node.
	f := &fakeClient{
		state: &game.State{
			CurrentSystem: "A",
			System:        game.SystemData{ID: "a", Name: "A"},
			Fuel:          100, MaxFuel: 100,
		},
		route: []game.RouteStep{{SystemID: "a", Name: "A"}, {SystemID: "b", Name: "B"}},
	}
	kb := &fakeKB{
		systems: []knowledge.System{{ID: "a", LastVisitedTick: 5, LastUpdatedTick: 1}},
		conns:   undirected([2]string{"a", "b"}),
	}
	d := NewWorkerDispatch(f, kb, nil, io.Discard)
	if !d.Supports("explore") {
		t.Fatal("explore should be supported")
	}
	if err := d.Run(context.Background(), []string{"explore"}); err != nil {
		t.Fatalf("Run explore: %v", err)
	}
	if !slices.Contains(f.calls, "find_route:b") || !slices.Contains(f.calls, "jump:b") {
		t.Errorf("expected autopilot to frontier b, got %v", f.calls)
	}
}

func TestDispatchExploreNoTargetNoOp(t *testing.T) {
	// No connections -> nothing reachable -> explore no-ops without navigating.
	f := &fakeClient{state: &game.State{CurrentSystem: "A", System: game.SystemData{ID: "a", Name: "A"}}}
	kb := &fakeKB{systems: []knowledge.System{{ID: "a", LastVisitedTick: 5}}}
	d := NewWorkerDispatch(f, kb, nil, io.Discard)
	if err := d.Run(context.Background(), []string{"explore"}); err != nil {
		t.Fatalf("Run explore (no target): %v", err)
	}
	for _, c := range f.calls {
		if len(c) >= 11 && c[:11] == "find_route:" {
			t.Errorf("explore with no target must not navigate, got %v", f.calls)
		}
	}
}

func TestHaulIsSupported(t *testing.T) {
	d := NewWorkerDispatch(nil, nil, nil, nil)
	if !d.Supports("haul") {
		t.Fatal("haul should be in the supported command set")
	}
}

func TestHaulNilMarketIsSafeNoop(t *testing.T) {
	// No market collector configured -> haul logs and returns nil, never panics.
	d := NewWorkerDispatch(nil, nil, nil, nil)
	if err := d.Run(context.Background(), []string{"haul"}); err != nil {
		t.Fatalf("haul with nil market should no-op, got %v", err)
	}
}

func TestEnsureHomeNoStation(t *testing.T) {
	c := &fakeClient{state: &game.State{}}
	d := NewWorkerDispatch(c, nil, nil, io.Discard)
	d.Station = "" // no home configured
	navigated := false
	d.ensureHomeNav = func(ctx context.Context, system, poi string) error {
		navigated = true
		return nil
	}
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatalf("ensure_home: %v", err)
	}
	if navigated {
		t.Error("navigated despite no home configured")
	}
	for _, call := range c.calls {
		if strings.HasPrefix(call, "find_route") {
			t.Errorf("called %q with no home", call)
		}
	}
}

func TestEnsureHomeAlreadyDocked(t *testing.T) {
	c := &fakeClient{state: &game.State{CurrentPOI: "grand_exchange", Doc: true}}
	d := NewWorkerDispatch(c, nil, nil, io.Discard)
	d.Station = "grand_exchange"
	navigated := false
	d.ensureHomeNav = func(ctx context.Context, system, poi string) error {
		navigated = true
		return nil
	}
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatalf("ensure_home: %v", err)
	}
	if navigated {
		t.Error("navigated while already docked at home")
	}
	for _, call := range c.calls {
		if strings.HasPrefix(call, "find_route") || call == "dock" {
			t.Errorf("unexpected call %q when already home", call)
		}
	}
}

func TestEnsureHomeDisplacedTravelsAndDocks(t *testing.T) {
	c := &fakeClient{
		state: &game.State{CurrentPOI: "unknown_edge_waystation", Doc: true},
		route: []game.RouteStep{{SystemID: "market_prime"}},
	}
	d := NewWorkerDispatch(c, nil, nil, io.Discard)
	d.Station = "market_prime_exchange"
	var gotSystem, gotPOI string
	d.ensureHomeNav = func(ctx context.Context, system, poi string) error {
		gotSystem, gotPOI = system, poi
		return nil
	}
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatalf("ensure_home: %v", err)
	}
	if gotSystem != "market_prime" || gotPOI != "market_prime_exchange" {
		t.Errorf("navigated to %s/%s, want market_prime/market_prime_exchange", gotSystem, gotPOI)
	}
	if !slices.Contains(c.calls, "find_route:market_prime_exchange") {
		t.Errorf("find_route not called; calls=%v", c.calls)
	}
	if !slices.Contains(c.calls, "dock") {
		t.Errorf("dock not called; calls=%v", c.calls)
	}
}

func TestEnsureHomeEmptyRouteUsesCurrentSystem(t *testing.T) {
	// In the home system already (route empty) but parked at a belt, not the station.
	c := &fakeClient{
		state: &game.State{CurrentPOI: "market_prime_belt", Doc: false, System: game.SystemData{ID: "market_prime"}},
		route: nil,
	}
	d := NewWorkerDispatch(c, nil, nil, io.Discard)
	d.Station = "market_prime_exchange"
	var gotSystem string
	d.ensureHomeNav = func(ctx context.Context, system, poi string) error {
		gotSystem = system
		return nil
	}
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatalf("ensure_home: %v", err)
	}
	if gotSystem != "market_prime" {
		t.Errorf("system=%q, want market_prime from current state", gotSystem)
	}
}

func TestEnsureHomeFindRouteErrorIsBestEffort(t *testing.T) {
	c := &fakeClient{
		state:    &game.State{CurrentPOI: "somewhere", Doc: false},
		routeErr: errors.New("You are not in a system"),
	}
	d := NewWorkerDispatch(c, nil, nil, io.Discard)
	d.Station = "market_prime_exchange"
	navigated := false
	d.ensureHomeNav = func(ctx context.Context, system, poi string) error {
		navigated = true
		return nil
	}
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatalf("ensure_home must be best-effort nil, got %v", err)
	}
	if navigated {
		t.Error("navigated despite find_route error")
	}
}

// TestEnsureHomeFallsBackToKBWhenFindRouteCannotResolvePOI: the server's
// find_route does not accept a faction outpost's POI id ("Target system not
// found", the CRFT Alhena gate-site outpost 2026-11-30), but the KB knows the
// POI's system, so ensure_home navigates there and docks instead of stalling.
func TestEnsureHomeFallsBackToKBWhenFindRouteCannotResolvePOI(t *testing.T) {
	kb := newBuyDirectedTestKB(t)
	c := &fakeClient{
		state:    &game.State{CurrentPOI: "treasure_cache_trading_post", Doc: true},
		routeErr: errors.New("Target system not found"),
	}
	d := NewWorkerDispatch(c, kb, nil, io.Discard)
	d.Station = "station_poi"
	var gotSystem, gotPOI string
	d.ensureHomeNav = func(ctx context.Context, system, poi string) error {
		gotSystem, gotPOI = system, poi
		return nil
	}
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatalf("ensure_home: %v", err)
	}
	if gotSystem != "station_sys" || gotPOI != "station_poi" {
		t.Errorf("navigated to %q/%q, want station_sys/station_poi", gotSystem, gotPOI)
	}
	if !slices.Contains(c.calls, "dock") {
		t.Errorf("dock not called; calls=%v", c.calls)
	}
}

func TestEnsureHomeToleratesAlreadyDockedError(t *testing.T) {
	c := &fakeClient{
		state:   &game.State{CurrentPOI: "market_prime_belt", Doc: false, System: game.SystemData{ID: "market_prime"}},
		dockErr: errors.New("Already docked at this station"),
	}
	d := NewWorkerDispatch(c, nil, nil, io.Discard)
	d.Station = "market_prime_exchange"
	d.ensureHomeNav = func(ctx context.Context, system, poi string) error { return nil }
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatalf("ensure_home must swallow 'Already docked', got %v", err)
	}
}

func TestCaptureFuelWritesRow(t *testing.T) {
	c, err := market.Open(market.Config{DBPath: filepath.Join(t.TempDir(), "test.db")})
	if err != nil {
		t.Fatalf("open collector: %v", err)
	}
	defer c.Close() //nolint:errcheck

	fc := &fakeClient{
		state: &game.State{CurrentPOI: "sol_central"},
		raw:   map[string][]byte{"base": []byte(`{"action":"get_base","fuel_price":2,"fuel_tax_per_unit":5,"fuel_price_all_in":7}`)},
	}
	d := NewWorkerDispatch(fc, nil, c, io.Discard)
	d.AgentID = "marketbot_sol"

	if err = d.Run(context.Background(), []string{"capture_fuel"}); err != nil {
		t.Fatalf("capture_fuel: %v", err)
	}
	allIn, _, ok, err := c.GetStationFuelPrice(context.Background(), "sol_central")
	if err != nil || !ok || allIn != 7 {
		t.Fatalf("row not written: allIn=%d ok=%v err=%v", allIn, ok, err)
	}
	if !slices.Contains(fc.calls, "get_base") {
		t.Errorf("get_base not issued; calls=%v", fc.calls)
	}
}

func TestDispatchMissionsCommand(t *testing.T) {
	fc := &fakeClient{state: missionState(true, 5000, 0), raw: map[string][]byte{}}
	d := NewWorkerDispatch(fc, nil, nil, io.Discard)
	if !d.Supports("missions") {
		t.Fatal("missions must be a supported worker command")
	}
	// No market collector configured -> logs and returns nil (degraded no-op),
	// matching the haul command's contract.
	if err := d.Run(context.Background(), []string{"missions"}); err != nil {
		t.Fatalf("missions without market collector must no-op, got %v", err)
	}
}

// TestCaptureProfileIsSupported pins that capture_profile is in the curated
// worker vocabulary. roles_test.go enforces that every command named in
// data/overmind/roles.yaml appears in the supported map, so a schedule line
// without this entry fails the build.
func TestCaptureProfileIsSupported(t *testing.T) {
	d := &WorkerDispatch{}
	if !d.Supports("capture_profile") {
		t.Error("capture_profile must be in the supported command set")
	}
}

// TestCaptureProfileWithoutStoreIsANoOp pins that a worker launched without
// --assets-db-path runs the command harmlessly rather than erroring every
// scheduled pass.
func TestCaptureProfileWithoutStoreIsANoOp(t *testing.T) {
	d := &WorkerDispatch{Client: &fakeClient{state: &game.State{}}, Out: io.Discard}
	if err := d.Run(context.Background(), []string{"capture_profile"}); err != nil {
		t.Errorf("capture_profile without a store must be a no-op, got %v", err)
	}
}

// TestCaptureStorageAndFactionAreSupported pins both new commands into the
// curated vocabulary. roles_test.go requires every command named in
// data/overmind/roles.yaml to appear here, so a schedule line without a map
// entry fails the build.
func TestCaptureStorageAndFactionAreSupported(t *testing.T) {
	d := &WorkerDispatch{}
	for _, cmd := range []string{"capture_storage", "capture_faction"} {
		if !d.Supports(cmd) {
			t.Errorf("%s must be in the supported command set", cmd)
		}
	}
}

// TestCaptureStorageWithoutStoreIsANoOp pins that a worker launched without
// --assets-db-path runs the command harmlessly rather than erroring every
// scheduled pass.
func TestCaptureStorageWithoutStoreIsANoOp(t *testing.T) {
	d := &WorkerDispatch{Client: &fakeClient{state: &game.State{}}, Out: io.Discard}
	for _, cmd := range []string{"capture_storage", "capture_faction"} {
		if err := d.Run(context.Background(), []string{cmd}); err != nil {
			t.Errorf("%s without a store must be a no-op, got %v", cmd, err)
		}
	}
}

// ensure_home stays best-effort (nil) but records why it could not get home,
// so the line dashboard can name a route the agent cannot fly.
func TestEnsureHomeRecordsRouteRefusal(t *testing.T) {
	dir := t.TempDir()
	c := &fakeClient{
		state: &game.State{CurrentPOI: "ironhearth_station", Doc: true},
		route: []game.RouteStep{{SystemID: "cloverfield"}},
	}
	d := NewWorkerDispatch(c, nil, nil, io.Discard)
	d.Station = "862e07fa76571d0a76cab3cbaf4046e7"
	d.Outcomes = outcomes.New(dir)
	d.ensureHomeNav = func(context.Context, string, string) error {
		return errors.New("insufficient fuel for route: route to cloverfield needs ~638 fuel, 550 available")
	}
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatalf("ensure_home must stay best-effort nil, got %v", err)
	}
	got, err := outcomes.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if o := got["behaviour:ensure_home"]; o.Status != outcomes.StatusFailed || !strings.Contains(o.Reason, "needs ~638 fuel") {
		t.Errorf("behaviour:ensure_home = %+v", o)
	}

	d.ensureHomeNav = func(context.Context, string, string) error { return nil }
	if err := d.Run(context.Background(), []string{"ensure_home"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := outcomes.Load(dir); got["behaviour:ensure_home"].Status != outcomes.StatusOK {
		t.Errorf("a successful trip home did not clear the refusal: %+v", got["behaviour:ensure_home"])
	}
}

// SendGift records "gift:<recipient>:<item>:<qty>:<source>".
func (f *fakeClient) SendGift(_ context.Context, p map[string]any) error {
	f.calls = append(f.calls, fmt.Sprintf("gift:%v:%v:%v:%v", p["recipient"], p["item_id"], p["quantity"], p["source"]))
	return nil
}

// A visited system two days old is stale at the 1-day default but fresh when
// the fleet sets explore_stale_days: 7 (weekly sweep, 2026-11-26).
func TestDispatchExploreStaleDaysWidensFreshWindow(t *testing.T) {
	const now = int64(100_000)
	run := func(days int) []string {
		f := &fakeClient{
			state: &game.State{
				CurrentSystem: "A",
				System:        game.SystemData{ID: "a", Name: "A"},
				Fuel:          100, MaxFuel: 100,
				CurrentTick: now,
			},
			route: []game.RouteStep{{SystemID: "a", Name: "A"}, {SystemID: "b", Name: "B"}},
		}
		kb := &fakeKB{
			systems: []knowledge.System{
				{ID: "a", LastVisitedTick: 5, LastUpdatedTick: now},
				{ID: "b", LastVisitedTick: 5, LastUpdatedTick: now - 2*DefaultExploreStaleTicks},
			},
			conns: undirected([2]string{"a", "b"}),
		}
		d := NewWorkerDispatch(f, kb, nil, io.Discard)
		d.ExploreStaleDays = days
		if err := d.Run(context.Background(), []string{"explore"}); err != nil {
			t.Fatalf("Run explore (days=%d): %v", days, err)
		}
		return f.calls
	}
	if calls := run(0); !slices.Contains(calls, "find_route:b") {
		t.Errorf("default 1-day window: want find_route:b, got %v", calls)
	}
	if calls := run(7); slices.Contains(calls, "find_route:b") {
		t.Errorf("7-day window: b is fresh, want no route, got %v", calls)
	}
}
