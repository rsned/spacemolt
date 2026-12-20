package main

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func fillCats(m map[string]string) func(string) string {
	return func(id string) string {
		if c, ok := m[id]; ok {
			return c
		}
		return "unknown"
	}
}

func TestBuildFillPlan_AlphabeticalUntilFull(t *testing.T) {
	items := []storageItem{
		{ItemID: "zeta_rations", Quantity: 100, Size: 1},
		{ItemID: "algae_wafer", Quantity: 30, Size: 2},
		{ItemID: "iron_ore", Quantity: 500, Size: 1},
		{ItemID: "biogas_fizz", Quantity: 95, Size: 1},
	}
	cats := fillCats(map[string]string{
		"zeta_rations": "consumable", "algae_wafer": "consumable",
		"biogas_fizz": "consumable", "iron_ore": "ore",
	})

	got := buildFillPlan(items, 200, "consumable", true, cats)

	want := []fillStep{
		{ItemID: "algae_wafer", Quantity: 30, Space: 60},
		{ItemID: "biogas_fizz", Quantity: 95, Space: 95},
		{ItemID: "zeta_rations", Quantity: 45, Space: 45},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %+v, want %+v", got, want)
	}
}

func TestBuildFillPlan_SkipsTooBigKeepsSmallerLater(t *testing.T) {
	items := []storageItem{
		{ItemID: "a_big", Quantity: 10, Size: 50},
		{ItemID: "b_small", Quantity: 10, Size: 1},
	}
	cats := fillCats(map[string]string{"a_big": "component", "b_small": "component"})

	got := buildFillPlan(items, 20, "Component", false, cats)

	want := []fillStep{{ItemID: "b_small", Quantity: 10, Space: 10}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %+v, want %+v", got, want)
	}
}

func TestBuildFillPlan_NoSpaceOrNoMatch(t *testing.T) {
	items := []storageItem{{ItemID: "x", Quantity: 5, Size: 1}}
	cats := fillCats(map[string]string{"x": "ore"})
	if got := buildFillPlan(items, 0, "ore", true, cats); len(got) != 0 {
		t.Fatalf("zero space: plan = %+v, want empty", got)
	}
	if got := buildFillPlan(items, 100, "ammo", true, cats); len(got) != 0 {
		t.Fatalf("no match: plan = %+v, want empty", got)
	}
}

func TestBuildFillPlan_ZeroSizeTreatedAsOne(t *testing.T) {
	items := []storageItem{{ItemID: "x", Quantity: 5, Size: 0}}
	cats := fillCats(map[string]string{"x": "misc"})
	got := buildFillPlan(items, 3, "misc", true, cats)
	want := []fillStep{{ItemID: "x", Quantity: 3, Space: 3}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %+v, want %+v", got, want)
	}
}

func TestParseFillCargoArgs(t *testing.T) {
	opts, err := parseFillCargoArgs([]string{"--category=consumable", "--dry-run"})
	if err != nil || opts.category != "consumable" || !opts.dryRun {
		t.Fatalf("got %+v, %v", opts, err)
	}
	opts, err = parseFillCargoArgs([]string{"ore"})
	if err != nil || opts.category != "ore" || opts.dryRun {
		t.Fatalf("positional: got %+v, %v", opts, err)
	}
	if _, err := parseFillCargoArgs(nil); err == nil {
		t.Fatal("missing category: want error")
	}
	if _, err := parseFillCargoArgs([]string{"--bogus"}); err == nil {
		t.Fatal("unknown flag: want error")
	}
}

// `all` takes every stack regardless of category, still alphabetical, still
// skipping stacks too big for the space left.
func TestBuildFillPlan_AllCategories(t *testing.T) {
	items := []storageItem{
		{ItemID: "zeta_rations", Quantity: 100, Size: 1},
		{ItemID: "iron_ore", Quantity: 50, Size: 1},
		{ItemID: "big_hull_part", Quantity: 3, Size: 400},
		{ItemID: "copper_wiring", Quantity: 20, Size: 2},
	}
	cats := fillCats(map[string]string{
		"zeta_rations": "consumable", "iron_ore": "ore",
		"big_hull_part": "component", "copper_wiring": "refined",
	})

	got := buildFillPlan(items, 120, "ALL", true, cats)

	want := []fillStep{
		{ItemID: "copper_wiring", Quantity: 20, Space: 40},
		{ItemID: "iron_ore", Quantity: 50, Space: 50},
		{ItemID: "zeta_rations", Quantity: 30, Space: 30},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan = %+v, want %+v", got, want)
	}
}

// Without --partial a stack that does not fit whole is skipped, and later
// stacks that do fit whole still go in.
func TestBuildFillPlan_WholeStacksByDefault(t *testing.T) {
	items := []storageItem{
		{ItemID: "a_ore", Quantity: 80, Size: 1},
		{ItemID: "b_ore", Quantity: 500, Size: 1},
		{ItemID: "c_ore", Quantity: 15, Size: 1},
	}
	cats := fillCats(map[string]string{"a_ore": "ore", "b_ore": "ore", "c_ore": "ore"})

	got := buildFillPlan(items, 100, "ore", false, cats)
	want := []fillStep{
		{ItemID: "a_ore", Quantity: 80, Space: 80},
		{ItemID: "c_ore", Quantity: 15, Space: 15},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("whole: plan = %+v, want %+v", got, want)
	}

	got = buildFillPlan(items, 100, "ore", true, cats)
	want = []fillStep{
		{ItemID: "a_ore", Quantity: 80, Space: 80},
		{ItemID: "b_ore", Quantity: 20, Space: 20},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("partial: plan = %+v, want %+v", got, want)
	}
}

func TestParseFillCargoArgs_Partial(t *testing.T) {
	opts, err := parseFillCargoArgs([]string{"all", "--partial", "--dry-run"})
	if err != nil || opts.category != "all" || !opts.partial || !opts.dryRun {
		t.Fatalf("got %+v, %v", opts, err)
	}
	opts, err = parseFillCargoArgs([]string{"ore"})
	if err != nil || opts.partial {
		t.Fatalf("default must be whole stacks: got %+v, %v", opts, err)
	}
}

func TestParseFillCargoArgs_AllAndSpacedCategory(t *testing.T) {
	for _, args := range [][]string{{"all"}, {"--all"}, {"--category=all"}, {"--category", "all"}} {
		opts, err := parseFillCargoArgs(args)
		if err != nil || opts.category != "all" {
			t.Fatalf("%v: got %+v, %v", args, opts, err)
		}
	}
	opts, err := parseFillCargoArgs([]string{"--category", "ore", "--dry-run"})
	if err != nil || opts.category != "ore" || !opts.dryRun {
		t.Fatalf("spaced category: got %+v, %v", opts, err)
	}
	if _, err := parseFillCargoArgs([]string{"--category"}); err == nil {
		t.Fatal("--category with no value: want error")
	}
}

type fakeBulkWithdraw struct {
	calls   int
	command string
	items   []game.StorageItem
	results []serverapi.BulkStorageItemResult
}

func (f *fakeBulkWithdraw) BulkStorageTransfer(_ context.Context, command string, items []game.StorageItem, _ map[string]any) ([]serverapi.BulkStorageItemResult, error) {
	f.calls++
	f.command = command
	f.items = items
	return f.results, nil
}

// fill_cargo sends the whole plan as ONE bulk withdraw_items and counts only
// the space of lines that moved.
func TestFillCargoBulk_OneRequestCountsMovedSpace(t *testing.T) {
	plan := []fillStep{
		{ItemID: "fuel_cell", Quantity: 10, Space: 20},
		{ItemID: "repair_kit", Quantity: 5, Space: 5},
	}
	f := &fakeBulkWithdraw{results: []serverapi.BulkStorageItemResult{
		{ItemID: "fuel_cell", Quantity: 10, Success: true},
		{ItemID: "repair_kit", Quantity: 5, Success: false, Error: "no_space"},
	}}
	moved, err := fillCargoBulk(context.Background(), f, plan)
	if err != nil {
		t.Fatalf("fillCargoBulk: %v", err)
	}
	if f.calls != 1 || f.command != "withdraw_items" {
		t.Errorf("calls=%d command=%q, want 1 withdraw_items", f.calls, f.command)
	}
	want := []game.StorageItem{{ItemID: "fuel_cell", Quantity: 10}, {ItemID: "repair_kit", Quantity: 5}}
	if !slices.Equal(f.items, want) {
		t.Errorf("items %v, want %v", f.items, want)
	}
	if moved != 20 {
		t.Errorf("moved %d, want 20", moved)
	}
}
