package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/outcomes"
)

// depositFake answers view_storage with a fixed stock and records every
// faction deposit payload.
type depositFake struct {
	game.GameClient
	docked   string
	held     map[string]int
	deposits []map[string]any
}

func (f *depositFake) GetState() *game.State {
	s := &game.State{}
	s.Player.DockedAtBase = f.docked
	return s
}

func (f *depositFake) ViewStorage(context.Context) error { return nil }

func (f *depositFake) GetRawJSON(key string) []byte {
	if key != "storage" {
		return nil
	}
	type item struct {
		ItemID   string `json:"item_id"`
		Quantity int    `json:"quantity"`
	}
	items := make([]item, 0, len(f.held))
	for id, q := range f.held {
		items = append(items, item{id, q})
	}
	raw, _ := json.Marshal(map[string]any{"base_id": f.docked, "items": items})
	return raw
}

func (f *depositFake) FactionDepositItemsPayload(_ context.Context, payload map[string]any) error {
	f.deposits = append(f.deposits, payload)
	return nil
}

// Goods gifted to a faction officer land in its own storage, and crafting draws
// a recipe's inputs from one place. With alloy in miningbot_0000's storage and
// liquid hydrogen and steel in faction storage, build_fuel_tank refused every
// hour (2026-10-30). The sweep moves the whole stock of a named item across.
func TestFactionDepositMovesWholeStock(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{"titanium_alloy": 612, "energy_crystal": 40}}

	if err := FactionDeposit(context.Background(), c, "titanium_alloy"); err != nil {
		t.Fatal(err)
	}
	if len(c.deposits) != 1 {
		t.Fatalf("deposits = %+v, want one", c.deposits)
	}
	d := c.deposits[0]
	if d["item_id"] != "titanium_alloy" || d["quantity"] != 612 || d["source"] != "storage" {
		t.Errorf("payload = %+v, want all 612 titanium_alloy from storage", d)
	}
}

// Nothing held is the normal case between deliveries, not an error.
func TestFactionDepositNothingHeld(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{}}

	if err := FactionDeposit(context.Background(), c, "ceramite_plating"); err != nil {
		t.Fatal(err)
	}
	if len(c.deposits) != 0 {
		t.Errorf("deposited %+v with nothing held", c.deposits)
	}
}

// Storage is per station, so an undocked agent has nothing to move.
func TestFactionDepositUndocked(t *testing.T) {
	c := &depositFake{held: map[string]int{"titanium_alloy": 5}}

	if err := FactionDeposit(context.Background(), c, "titanium_alloy"); err != nil {
		t.Fatal(err)
	}
	if len(c.deposits) != 0 {
		t.Errorf("deposited %+v while undocked", c.deposits)
	}
}

// The verb is reachable from a schedule entry.
func TestFactionDepositIsSupported(t *testing.T) {
	if !supported["faction_deposit"] {
		t.Error(`"faction_deposit" missing from the supported command set`)
	}
}

// faction_deposit_all is the Cloverfield dumping ground's second half: leftover
// cargo the haulers gift to miningbot_0000 lands in its own storage, and this
// sweep moves every item across to faction storage -- except energy crystals,
// which are reserved for the drone project and are never moved for it.
func TestFactionDepositAllSkipsReserved(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{"coolant_fluid": 400, "shield_matrix": 29, "energy_crystal": 40}}
	n, err := FactionDepositAll(context.Background(), c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || len(c.deposits) != 2 {
		t.Fatalf("deposited %d (%+v), want coolant_fluid and shield_matrix", n, c.deposits)
	}
	for _, d := range c.deposits {
		if d["item_id"] == "energy_crystal" {
			t.Error("energy crystals moved")
		}
		if d["source"] != "storage" {
			t.Errorf("source = %v, want storage", d["source"])
		}
	}
}

// A collector's consign offers live in its personal storage. Without this skip
// the half-hourly sweep returns them to faction storage, the idle pass pulls
// them back out, and the offer flickers while the goods shuttle in a circle.
func TestFactionDepositAllLeavesOfferedGoods(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{"coolant_fluid": 400, "trade_authenticator": 900}}
	n, err := FactionDepositAll(context.Background(), c, map[string]bool{"trade_authenticator": true})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || len(c.deposits) != 1 {
		t.Fatalf("deposited %d (%+v), want coolant_fluid only", n, c.deposits)
	}
}

func TestDispatchFactionDepositLeavesOfferedGoods(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{"trade_authenticator": 900}}
	d := &WorkerDispatch{Client: c, Out: io.Discard, ConsignOffered: map[string]bool{"trade_authenticator": true}}
	if err := d.Run(context.Background(), []string{"faction_deposit", "trade_authenticator"}); err != nil {
		t.Fatal(err)
	}
	if len(c.deposits) != 0 {
		t.Fatalf("deposited %+v, want the offered item left alone", c.deposits)
	}
}

func TestFactionDepositAllUndockedIsNoop(t *testing.T) {
	c := &depositFake{held: map[string]int{"coolant_fluid": 400}}
	if n, err := FactionDepositAll(context.Background(), c, nil); err != nil || n != 0 || len(c.deposits) != 0 {
		t.Errorf("undocked = %d, %v, %v", n, err, c.deposits)
	}
}

func TestFactionDepositAllIsSupported(t *testing.T) {
	if !supported["faction_deposit_all"] {
		t.Error(`"faction_deposit_all" missing from the supported command set`)
	}
}

// A deposit the hold list stops is not a failure, but it did not happen
// either: the runner leaves a note saying so, which the task outcome carries
// (live 2027-01-01: faction_deposit purified_water reported ok at two stations
// while the water stayed in the crafters' own storage and a life support
// plant starved).
func TestDispatchFactionDepositHeldLeavesANote(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{"purified_water": 736}}
	d := &WorkerDispatch{Client: c, Out: io.Discard, ConsignOffered: map[string]bool{"purified_water": true}}
	if err := d.Run(context.Background(), []string{"faction_deposit", "purified_water"}); err != nil {
		t.Fatal(err)
	}
	if len(c.deposits) != 0 {
		t.Fatalf("deposited %+v, want the held item left alone", c.deposits)
	}
	note := d.TakeNote()
	if !strings.Contains(note, "purified_water") || !strings.Contains(note, "not deposited") {
		t.Fatalf("note = %q, want it to say purified_water was not deposited", note)
	}
	if again := d.TakeNote(); again != "" {
		t.Fatalf("second TakeNote = %q, want it cleared", again)
	}
}

// An ordinary deposit leaves no note, and does not inherit one from an
// earlier command.
func TestDispatchFactionDepositUnheldLeavesNoNote(t *testing.T) {
	c := &depositFake{docked: "cj", held: map[string]int{"purified_water": 5, "coolant_fluid": 40}}
	d := &WorkerDispatch{Client: c, Out: io.Discard, ConsignOffered: map[string]bool{"purified_water": true}}
	if err := d.Run(context.Background(), []string{"faction_deposit", "purified_water"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Run(context.Background(), []string{"faction_deposit", "coolant_fluid"}); err != nil {
		t.Fatal(err)
	}
	if note := d.TakeNote(); note != "" {
		t.Fatalf("note = %q after a real deposit, want none", note)
	}
}

type noteRunner struct{ note string }

func (n *noteRunner) Run(context.Context, []string) error { return nil }
func (n *noteRunner) TakeNote() string                    { s := n.note; n.note = ""; return s }

// recordTask stores a runner's note as the reason on an ok outcome, so
// fleet-do and the line dashboard show "ok: <note>" instead of a bare ok.
func TestRecordTaskCarriesTheRunnersNote(t *testing.T) {
	dir := t.TempDir()
	deps := StandingDeps{
		Outcomes: outcomes.New(dir),
		Runner:   &noteRunner{note: "purified_water not deposited: held"},
		NowFn:    func() time.Time { return time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC) },
	}
	deps.recordTask("task:7", "faction_deposit purified_water", nil)
	deps.recordTask("task:8", "faction_deposit coolant_fluid", nil)
	deps.Runner = &noteRunner{note: "ignored on failure"}
	deps.recordTask("task:9", "dock", errors.New("boom"))

	got, err := outcomes.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if o := got["task:7"]; o.Status != outcomes.StatusOK || o.Reason != "purified_water not deposited: held" {
		t.Errorf("task:7 = %+v, want ok with the note as its reason", o)
	}
	if o := got["task:8"]; o.Status != outcomes.StatusOK || o.Reason != "" {
		t.Errorf("task:8 = %+v, want a bare ok", o)
	}
	if o := got["task:9"]; o.Status != outcomes.StatusFailed || o.Reason != "boom" {
		t.Errorf("task:9 = %+v, want failed: boom", o)
	}
}
