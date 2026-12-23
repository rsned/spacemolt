package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

func mods(typeIDs ...string) []installedModule {
	out := make([]installedModule, len(typeIDs))
	for i, t := range typeIDs {
		out[i] = installedModule{ID: t + "#" + string(rune('0'+i)), TypeID: t}
	}
	return out
}

var archimedesDefaults = mods("mining_laser_i", "mining_laser_i", "cargo_expander_i", "ship_scanner_i", "pulse_laser_i")

func TestPlanMiningRefitArchimedesDefaults(t *testing.T) {
	strip, add := planMiningRefit(archimedesDefaults, miningFit)
	if !reflect.DeepEqual(typeIDs(strip), []string{"mining_laser_i", "mining_laser_i", "ship_scanner_i", "pulse_laser_i"}) {
		t.Fatalf("strip = %v", typeIDs(strip))
	}
	if !reflect.DeepEqual(add, []string{"modulated_mining_laser", "modulated_mining_laser", "cargo_expander_iii"}) {
		t.Fatalf("add = %v", add)
	}
}

func TestPlanMiningRefitPartial(t *testing.T) {
	strip, add := planMiningRefit(mods("modulated_mining_laser", "cargo_expander_iii"), miningFit)
	if len(strip) != 0 || !reflect.DeepEqual(add, []string{"modulated_mining_laser", "cargo_expander_i"}) {
		t.Fatalf("strip = %v add = %v", typeIDs(strip), add)
	}
}

func TestPlanMiningRefitComplete(t *testing.T) {
	strip, add := planMiningRefit(mods(miningFit...), miningFit)
	if len(strip) != 0 || len(add) != 0 {
		t.Fatalf("strip = %v add = %v", typeIDs(strip), add)
	}
}

type refitFake struct {
	*fakeClient
	withdrawErrs  map[string]error
	uninstallErrs map[string][]error // per instance id, consumed one per call
	pending       []string           // items the server put aboard, visible after get_cargo
}

func (f *refitFake) aboard(item string) {
	cargo := f.state.Ship.Cargo
	for i := range cargo {
		if cargo[i].ItemID == item {
			cargo[i].Quantity++
			return
		}
	}
	f.state.Ship.Cargo = append(cargo, game.CargoItem{ItemID: item, Quantity: 1})
}

func (f *refitFake) UninstallMod(_ context.Context, id string) error {
	f.calls = append(f.calls, "uninstall_mod:"+id)
	if errs := f.uninstallErrs[id]; len(errs) > 0 {
		f.uninstallErrs[id] = errs[1:]
		if errs[0] != nil {
			return errs[0]
		}
	}
	f.pending = append(f.pending, strings.SplitN(id, "#", 2)[0])
	return nil
}
func (f *refitFake) GetCargo(context.Context) error {
	f.calls = append(f.calls, "get_cargo")
	for _, it := range f.pending {
		f.aboard(it)
	}
	f.pending = nil
	return nil
}

// DepositItems refuses an item missing from the CACHED hold, exactly like
// game.Client.DepositItems -- the stale-cache trap behind the 12-15 review.
func (f *refitFake) DepositItems(_ context.Context, item string, qty float64) error {
	f.calls = append(f.calls, "deposit:"+item)
	for i, c := range f.state.Ship.Cargo {
		if c.ItemID == item && c.Quantity >= qty {
			f.state.Ship.Cargo[i].Quantity -= qty
			return nil
		}
	}
	return fmt.Errorf("item %s not found in cargo", item)
}
func (f *refitFake) WithdrawItems(_ context.Context, item string, qty float64) error {
	f.calls = append(f.calls, "withdraw:"+item)
	if err := f.withdrawErrs[item]; err != nil {
		return err
	}
	f.pending = append(f.pending, item)
	return nil
}

func newRefitDispatch(t *testing.T, installed []installedModule, docked bool) (*refitFake, *WorkerDispatch, *bytes.Buffer) {
	t.Helper()
	return newRefitDispatchClass(t, "archimedes", installed, docked)
}

func newRefitDispatchClass(t *testing.T, class string, installed []installedModule, docked bool) (*refitFake, *WorkerDispatch, *bytes.Buffer) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"ship": map[string]any{"class_id": class}, "modules": installed})
	if err != nil {
		t.Fatal(err)
	}
	fc := &refitFake{fakeClient: &fakeClient{state: &game.State{Doc: docked}, raw: map[string][]byte{"ship": raw}}}
	var out bytes.Buffer
	return fc, NewWorkerDispatch(fc, nil, nil, &out), &out
}

// C1: stripped modules land in cargo but the cached hold only learns of
// them on get_cargo; every stripped module must still be deposited.
func TestRefitMiningDepositsStrippedAfterCargoRefresh(t *testing.T) {
	fc, d, _ := newRefitDispatch(t, archimedesDefaults, true)
	if err := d.RefitMining(context.Background(), "archimedes"); err != nil {
		t.Fatal(err)
	}
	for _, it := range []string{"mining_laser_i", "ship_scanner_i", "pulse_laser_i"} {
		for _, c := range fc.state.Ship.Cargo {
			if c.ItemID == it && c.Quantity > 0 {
				t.Fatalf("%s still aboard: %+v", it, fc.state.Ship.Cargo)
			}
		}
	}
	if n := countCalls(fc.calls, "install_mod:modulated_mining_laser"); n != 2 {
		t.Fatalf("modulated installs = %d, calls %v", n, fc.calls)
	}
	if n := countCalls(fc.calls, "install_mod:cargo_expander_iii"); n != 1 {
		t.Fatalf("ce3 installs = %d", n)
	}
	last := -1
	for i, c := range fc.calls {
		if strings.HasPrefix(c, "deposit:") {
			last = i
		}
		if strings.HasPrefix(c, "withdraw:") && last == -1 {
			t.Fatalf("withdraw before any deposit: %v", fc.calls)
		}
	}
}

// I1: a part already aboard (earlier run withdrew it, install failed) is
// installed from cargo, not withdrawn again.
func TestRefitMiningUsesPartAlreadyInCargo(t *testing.T) {
	fc, d, _ := newRefitDispatch(t, mods("modulated_mining_laser", "cargo_expander_iii", "cargo_expander_i"), true)
	fc.state.Ship.Cargo = []game.CargoItem{{ItemID: "modulated_mining_laser", Quantity: 1}}
	fc.withdrawErrs = map[string]error{"modulated_mining_laser": errors.New("insufficient_storage")}
	if err := d.RefitMining(context.Background(), "archimedes"); err != nil {
		t.Fatal(err)
	}
	if countCalls(fc.calls, "withdraw:modulated_mining_laser") != 0 || countCalls(fc.calls, "install_mod:modulated_mining_laser") != 1 {
		t.Fatalf("calls %v", fc.calls)
	}
}

// I1 cleanup: a re-run finds leftover non-fit modules aboard from an earlier
// failed run and deposits them before withdrawing parts.
func TestRefitMiningRerunDepositsLeftovers(t *testing.T) {
	fc, d, _ := newRefitDispatch(t, mods("cargo_expander_i"), true)
	fc.state.Ship.Cargo = []game.CargoItem{{ItemID: "mining_laser_i", Quantity: 2}, {ItemID: "pulse_laser_i", Quantity: 1}}
	if err := d.RefitMining(context.Background(), "archimedes"); err != nil {
		t.Fatal(err)
	}
	if countCalls(fc.calls, "deposit:mining_laser_i") == 0 || countCalls(fc.calls, "deposit:pulse_laser_i") == 0 {
		t.Fatalf("leftovers not deposited: %v", fc.calls)
	}
}

// I2: an uninstall refused because the rest of the fit still needs what the
// module provides is retried after the others come off.
func TestRefitMiningRetriesRefusedUninstall(t *testing.T) {
	fc, d, _ := newRefitDispatch(t, archimedesDefaults, true)
	fc.uninstallErrs = map[string][]error{"mining_laser_i#0": {errors.New("cpu_exceeded"), nil}}
	if err := d.RefitMining(context.Background(), "archimedes"); err != nil {
		t.Fatal(err)
	}
	if n := countCalls(fc.calls, "uninstall_mod:mining_laser_i#0"); n != 2 {
		t.Fatalf("mining_laser_i#0 uninstalls = %d, calls %v", n, fc.calls)
	}
}

// I2 bound: an uninstall refused on every pass fails instead of looping.
func TestRefitMiningStuckUninstallFails(t *testing.T) {
	fc, d, _ := newRefitDispatch(t, archimedesDefaults, true)
	e := errors.New("cpu_exceeded")
	fc.uninstallErrs = map[string][]error{"pulse_laser_i#4": {e, e, e, e, e, e, e, e, e, e}}
	err := d.RefitMining(context.Background(), "archimedes")
	if err == nil || !strings.Contains(err.Error(), "pulse_laser_i") {
		t.Fatalf("err = %v", err)
	}
}

// I2b: never strip a hull that is not the target class.
func TestRefitMiningWrongClassRefuses(t *testing.T) {
	fc, d, _ := newRefitDispatchClass(t, "cobble", archimedesDefaults, true)
	err := d.RefitMining(context.Background(), "archimedes")
	if err == nil || !strings.Contains(err.Error(), "cobble") {
		t.Fatalf("err = %v", err)
	}
	for _, c := range fc.calls {
		if strings.HasPrefix(c, "uninstall") {
			t.Fatalf("stripped a cobble: %v", fc.calls)
		}
	}
}

func TestRefitMiningMissingPart(t *testing.T) {
	fc, d, _ := newRefitDispatch(t, archimedesDefaults, true)
	fc.withdrawErrs = map[string]error{"cargo_expander_iii": errors.New("insufficient_storage")}
	err := d.RefitMining(context.Background(), "archimedes")
	if err == nil || !strings.Contains(err.Error(), "cargo_expander_iii") {
		t.Fatalf("err = %v", err)
	}
}

func TestRefitMiningCompleteIsNoop(t *testing.T) {
	fc, d, out := newRefitDispatch(t, mods(miningFit...), true)
	if err := d.RefitMining(context.Background(), "archimedes"); err != nil {
		t.Fatal(err)
	}
	for _, c := range fc.calls {
		if strings.HasPrefix(c, "uninstall") || strings.HasPrefix(c, "withdraw") || strings.HasPrefix(c, "install") {
			t.Fatalf("unexpected call %s", c)
		}
	}
	if !strings.Contains(out.String(), "already fitted") {
		t.Fatalf("output %q", out.String())
	}
}

func TestRefitMiningUndocked(t *testing.T) {
	_, d, _ := newRefitDispatch(t, archimedesDefaults, false)
	if err := d.RefitMining(context.Background(), "archimedes"); err == nil || !strings.Contains(err.Error(), "not docked") {
		t.Fatalf("err = %v", err)
	}
}

// A fit list after the class replaces the Archimedes default (operator
// 2026-12-23: cobble miners drop pulse_laser_i and take a cargo_expander_iii,
// keeping their mining_laser_i).
func TestRefitMiningCustomFitCobble(t *testing.T) {
	fc, d, _ := newRefitDispatchClass(t, "cobble", mods("mining_laser_i", "pulse_laser_i"), true)
	if err := d.RefitMining(context.Background(), "cobble", "mining_laser_i", "cargo_expander_iii"); err != nil {
		t.Fatal(err)
	}
	if countCalls(fc.calls, "uninstall_mod:pulse_laser_i#1") != 1 {
		t.Fatalf("pulse laser not stripped: %v", fc.calls)
	}
	if countCalls(fc.calls, "uninstall_mod:mining_laser_i#0") != 0 {
		t.Fatalf("kept laser stripped: %v", fc.calls)
	}
	if countCalls(fc.calls, "install_mod:cargo_expander_iii") != 1 || countCalls(fc.calls, "install_mod:mining_laser_i") != 0 {
		t.Fatalf("installs wrong: %v", fc.calls)
	}
}
