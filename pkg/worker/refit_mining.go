package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/rsned/spacemolt/pkg/game"
)

// miningFit is the Archimedes mining fit (operator 2026-12-15): two
// modulated lasers (variable power, so thin deposits still lock), one
// Cargo Expander III and one Cargo Expander I -- exactly the hull's 18 CPU.
// Two CE IIIs would need 20.
var miningFit = []string{"modulated_mining_laser", "modulated_mining_laser", "cargo_expander_iii", "cargo_expander_i"}

// planMiningRefit splits the installed modules into the ones to strip (not
// part of want, or surplus copies) and the want items still missing. Modules
// already matching want are kept, so a partly fitted ship gets only the
// shortfall.
func planMiningRefit(installed []installedModule, want []string) (strip []installedModule, add []string) {
	need := map[string]int{}
	for _, w := range want {
		need[w]++
	}
	for _, m := range installed {
		if need[m.TypeID] > 0 {
			need[m.TypeID]--
			continue
		}
		strip = append(strip, m)
	}
	for _, w := range want {
		if need[w] > 0 {
			need[w]--
			add = append(add, w)
		}
	}
	return strip, add
}

// RefitMining fits the active hull, which must be of class, with miningFit
// from the docked station's storage. Order matters (review 2026-12-15):
//   - strip in passes: an uninstall refused because the rest of the fit still
//     needs the CPU/power/cargo it provides is retried after the others;
//   - refresh the hold (uninstalled modules land in cargo, but the client
//     cache only learns of that on get_cargo, and DepositItems checks the
//     cache), then deposit everything aboard that the fit does not need --
//     this also clears leftovers of an earlier failed run. A just-bought
//     hull's hold is empty apart from stripped modules;
//   - install each missing part, withdrawing only what is not already aboard.
//
// A missing part fails naming the item; what installed stays, so a re-run
// after restocking finishes the job.
//
// fit, when given, replaces miningFit (e.g. a cobble keeping its
// mining_laser_i and adding a cargo_expander_iii); modules not in it are
// stripped.
func (d *WorkerDispatch) RefitMining(ctx context.Context, class string, fit ...string) error {
	if st := d.Client.GetState(); st == nil || !st.IsDocked() {
		return errors.New("refit_mining: not docked")
	}
	if err := d.Client.GetShip(ctx); err != nil {
		return fmt.Errorf("refit_mining: get_ship: %w", err)
	}
	raw := d.Client.GetRawJSON("ship")
	var hdr struct {
		Ship struct {
			ClassID string `json:"class_id"`
		} `json:"ship"`
	}
	if err := json.Unmarshal(raw, &hdr); err != nil {
		return fmt.Errorf("refit_mining: decode get_ship: %w", err)
	}
	if hdr.Ship.ClassID != class {
		return fmt.Errorf("refit_mining: flying %q, not %s; switch hulls first", hdr.Ship.ClassID, class)
	}
	installed, err := shipModules(raw)
	if err != nil {
		return fmt.Errorf("refit_mining: %w", err)
	}
	if len(fit) == 0 {
		fit = miningFit
	}
	return d.applyFit(ctx, "refit_mining", installed, fit, true)
}

// applyFit fits the docked ship from installed to want: strip what want does
// not list, deposit what is aboard but not needed, then install the shortfall
// in want order, withdrawing from station storage only what is not aboard.
// verb prefixes errors and output. depositAll also deposits cargo that has
// nothing to do with the fit (refit_mining clears an earlier failed run's
// leftovers); without it only the stripped modules go to storage, so a ship
// keeps its hold.
func (d *WorkerDispatch) applyFit(ctx context.Context, verb string, installed []installedModule, want []string, depositAll bool) error {
	var err error
	strip, add := planMiningRefit(installed, want)
	if err = d.stripModules(ctx, strip); err != nil {
		return err
	}
	if err = d.Client.GetCargo(ctx); err != nil {
		return fmt.Errorf("%s: get_cargo: %w", verb, err)
	}
	aboard := map[string]int{}
	if st := d.Client.GetState(); st != nil {
		for _, c := range st.Ship.Cargo {
			aboard[c.ItemID] += int(c.Quantity)
		}
	}
	need := map[string]int{}
	for _, item := range add {
		need[item]++
	}
	stripped := map[string]int{}
	for _, m := range strip {
		stripped[m.TypeID]++
	}
	for item, n := range aboard {
		extra := n - need[item]
		if !depositAll {
			extra = min(extra, stripped[item])
		}
		if extra > 0 {
			if err = d.Client.DepositItems(ctx, item, float64(extra)); err != nil {
				return fmt.Errorf("%s: deposit %d %s: %w", verb, extra, item, err)
			}
			aboard[item] -= extra
		}
	}
	if len(add) == 0 {
		if len(strip) == 0 {
			fmt.Fprintf(d.Out, "%s: already fitted\n", verb) //nolint:errcheck
		}
		return nil
	}
	for _, item := range add {
		if aboard[item] > 0 {
			aboard[item]--
		} else if err = d.Client.WithdrawItems(ctx, item, 1); err != nil {
			return fmt.Errorf("%s: withdraw %s: %w", verb, item, err)
		}
		if err = d.Client.InstallMod(ctx, item); err != nil {
			return fmt.Errorf("%s: install %s: %w", verb, item, err)
		}
		settle(ctx, game.SleepQuick)
	}
	if err = d.Client.GetShip(ctx); err != nil {
		return fmt.Errorf("%s: get_ship after fit: %w", verb, err)
	}
	final, err := shipModules(d.Client.GetRawJSON("ship"))
	if err != nil {
		return fmt.Errorf("%s: %w", verb, err)
	}
	fmt.Fprintf(d.Out, "%s: fitted %s\n", verb, strings.Join(typeIDs(final), ",")) //nolint:errcheck
	return d.Client.GetCargo(ctx)
}

// stripModules uninstalls strip in passes. The server refuses an uninstall
// (cpu_exceeded, power_exceeded, cargo_capacity_exceeded) while the rest of
// the fit still needs what the module provides, so refused ones are retried
// once others have come off; a pass that removes nothing fails.
func (d *WorkerDispatch) stripModules(ctx context.Context, strip []installedModule) error {
	left := strip
	for len(left) > 0 {
		var refused []installedModule
		var lastErr error
		for _, m := range left {
			if err := d.Client.UninstallMod(ctx, m.ID); err != nil {
				refused, lastErr = append(refused, m), err
				fmt.Fprintf(d.Out, "refit_mining: uninstall %s refused, retrying after the others: %v\n", m.TypeID, err) //nolint:errcheck
				continue
			}
			settle(ctx, game.SleepQuick)
		}
		if len(refused) == len(left) {
			return fmt.Errorf("refit_mining: uninstall %s: %w", strings.Join(typeIDs(refused), ","), lastErr)
		}
		left = refused
	}
	return nil
}

// typeIDs lists the catalogue ids of modules, in order.
func typeIDs(ms []installedModule) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.TypeID)
	}
	return out
}
