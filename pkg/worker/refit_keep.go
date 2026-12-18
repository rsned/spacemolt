package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// RefitKeep runs refit_ship on the docked ship so it takes the current class
// specs (v0.806.0 hull/armor/shield/cargo/CPU), then puts back the fit it had
// plus extras (e.g. a cargo_expander_iii for a new utility slot). refit_ship
// moves every module and all cargo to the station's storage and installs the
// class default loadout, so:
//   - the old fit is restored first, in its original order, then the extras;
//     a missing extra fails naming it, with the old fit already back on;
//   - the old hold is withdrawn again afterwards, best effort (a smaller hold
//     or a vanished stack is reported, not fatal);
//   - a hull the server calls already_current is not refitted: the extras
//     are fitted onto the current fit and the hold is left alone.
func (d *WorkerDispatch) RefitKeep(ctx context.Context, extras []string) error {
	if st := d.Client.GetState(); st == nil || !st.IsDocked() {
		return errors.New("refit_keep: not docked")
	}
	if err := d.Client.GetShip(ctx); err != nil {
		return fmt.Errorf("refit_keep: get_ship: %w", err)
	}
	old, err := shipModules(d.Client.GetRawJSON("ship"))
	if err != nil {
		return fmt.Errorf("refit_keep: %w", err)
	}
	if err = d.Client.GetCargo(ctx); err != nil {
		return fmt.Errorf("refit_keep: get_cargo: %w", err)
	}
	type lot struct {
		item string
		qty  float64
	}
	var hold []lot
	if st := d.Client.GetState(); st != nil {
		for _, c := range st.Ship.Cargo {
			if c.Quantity > 0 {
				hold = append(hold, lot{c.ItemID, c.Quantity})
			}
		}
	}
	want := append(typeIDs(old), extras...)
	fmt.Fprintf(d.Out, "refit_keep: old fit %s; extras %s\n", strings.Join(typeIDs(old), ","), strings.Join(extras, ",")) //nolint:errcheck

	if err = d.Client.RefitShip(ctx); err != nil {
		if !strings.Contains(err.Error(), "already_current") {
			return fmt.Errorf("refit_keep: refit_ship: %w", err)
		}
		// Hull already on current specs: nothing moved to storage, so
		// only the extras go on and the hold stays put.
		fmt.Fprintln(d.Out, "refit_keep: hull already current; fitting extras only") //nolint:errcheck
		return d.applyFit(ctx, "refit_keep", old, want, false)
	}
	if err = d.Client.GetShip(ctx); err != nil {
		return fmt.Errorf("refit_keep: get_ship after refit: %w", err)
	}
	defaults, err := shipModules(d.Client.GetRawJSON("ship"))
	if err != nil {
		return fmt.Errorf("refit_keep: %w", err)
	}
	fitErr := d.applyFit(ctx, "refit_keep", defaults, want, false)

	for _, l := range hold {
		if werr := d.Client.WithdrawItems(ctx, l.item, l.qty); werr != nil {
			fmt.Fprintf(d.Out, "refit_keep: hold %s x%g left in storage: %v\n", l.item, l.qty, werr) //nolint:errcheck
		}
	}
	return fitErr
}
