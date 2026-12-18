package worker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

// keepFake models refit_ship: the fit is replaced by the class defaults and
// the hold is emptied into station storage.
type keepFake struct {
	*refitFake
	defaults []installedModule
	refitErr error
}

func (f *keepFake) RefitShip(context.Context) error {
	f.calls = append(f.calls, "refit_ship")
	if f.refitErr != nil {
		return f.refitErr
	}
	raw, err := json.Marshal(map[string]any{"ship": map[string]any{"class_id": "compendium"}, "modules": f.defaults})
	if err != nil {
		return err
	}
	f.raw["ship"] = raw
	f.state.Ship.Cargo = nil
	return nil
}

func newKeepDispatch(t *testing.T, old, defaults []installedModule, cargo []game.CargoItem) (*keepFake, *WorkerDispatch) {
	t.Helper()
	rf, _, out := newRefitDispatchClass(t, "compendium", old, true)
	rf.state.Ship.Cargo = cargo
	kf := &keepFake{refitFake: rf, defaults: defaults}
	return kf, NewWorkerDispatch(kf, nil, nil, out)
}

func callIndex(calls []string, want string) int {
	for i, c := range calls {
		if c == want {
			return i
		}
	}
	return -1
}

func TestRefitKeepRestoresOldFitPlusExtras(t *testing.T) {
	kf, d := newKeepDispatch(t, mods("cargo_expander_iii", "survey_scanner"), mods("ship_scanner_i"), nil)
	if err := d.RefitKeep(context.Background(), []string{"cargo_expander_iii"}); err != nil {
		t.Fatal(err)
	}
	refit := callIndex(kf.calls, "refit_ship")
	if refit < 0 {
		t.Fatalf("no refit_ship: %v", kf.calls)
	}
	if n := countCalls(kf.calls, "install_mod:cargo_expander_iii"); n != 2 {
		t.Fatalf("ce3 installs = %d, calls %v", n, kf.calls)
	}
	if countCalls(kf.calls, "install_mod:survey_scanner") != 1 || countCalls(kf.calls, "uninstall_mod:ship_scanner_i#0") != 1 {
		t.Fatalf("calls %v", kf.calls)
	}
	for i, c := range kf.calls {
		if strings.HasPrefix(c, "install_mod:") && i < refit {
			t.Fatalf("install before refit: %v", kf.calls)
		}
	}
}

// A missing extra must not stop the old fit from being restored first.
func TestRefitKeepMissingExtraStillRestoresOldFit(t *testing.T) {
	kf, d := newKeepDispatch(t, mods("survey_scanner"), nil, nil)
	kf.withdrawErrs = map[string]error{"cargo_expander_iii": errors.New("insufficient_storage")}
	err := d.RefitKeep(context.Background(), []string{"cargo_expander_iii"})
	if err == nil || !strings.Contains(err.Error(), "cargo_expander_iii") {
		t.Fatalf("err = %v", err)
	}
	if countCalls(kf.calls, "install_mod:survey_scanner") != 1 {
		t.Fatalf("old fit not restored: %v", kf.calls)
	}
}

// The hold goes to station storage on refit; it is withdrawn again.
func TestRefitKeepWithdrawsOldCargo(t *testing.T) {
	kf, d := newKeepDispatch(t, mods("survey_scanner"), nil, []game.CargoItem{{ItemID: "fuel_cell", Quantity: 5}})
	if err := d.RefitKeep(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	w := callIndex(kf.calls, "withdraw:fuel_cell")
	if w < 0 || w < callIndex(kf.calls, "refit_ship") {
		t.Fatalf("cargo not withdrawn after refit: %v", kf.calls)
	}
}

func TestRefitKeepRefitFailsLeavesFit(t *testing.T) {
	kf, d := newKeepDispatch(t, mods("survey_scanner"), nil, nil)
	kf.refitErr = errors.New("not_docked")
	if err := d.RefitKeep(context.Background(), nil); err == nil {
		t.Fatal("want error")
	}
	for _, c := range kf.calls {
		if strings.HasPrefix(c, "install") || strings.HasPrefix(c, "uninstall") {
			t.Fatalf("touched fit after failed refit: %v", kf.calls)
		}
	}
}

func TestRefitKeepUndocked(t *testing.T) {
	rf, _, out := newRefitDispatchClass(t, "compendium", mods("survey_scanner"), false)
	d := NewWorkerDispatch(&keepFake{refitFake: rf}, nil, nil, out)
	if err := d.RefitKeep(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "not docked") {
		t.Fatalf("err = %v", err)
	}
}

// A hull already on the current specs (v0.806.0 Compendium: only slots
// changed) skips the refit and still gets the extras.
func TestRefitKeepAlreadyCurrentStillFitsExtras(t *testing.T) {
	kf, d := newKeepDispatch(t, mods("survey_scanner"), nil, []game.CargoItem{{ItemID: "fuel_cell", Quantity: 5}})
	kf.refitErr = errors.New("already_current: Your ship already has the latest class specifications. No refit is needed.")
	if err := d.RefitKeep(context.Background(), []string{"cargo_expander_iii"}); err != nil {
		t.Fatal(err)
	}
	if countCalls(kf.calls, "install_mod:cargo_expander_iii") != 1 || countCalls(kf.calls, "install_mod:survey_scanner") != 0 {
		t.Fatalf("calls %v", kf.calls)
	}
	if countCalls(kf.calls, "deposit:fuel_cell") != 0 || countCalls(kf.calls, "withdraw:fuel_cell") != 0 {
		t.Fatalf("hold touched on a no-refit fit: %v", kf.calls)
	}
}
