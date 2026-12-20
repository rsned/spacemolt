package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func TestParseGiftStorageArgs(t *testing.T) {
	opts, err := parseGiftStorageArgs([]string{"Scout Sullivan"})
	if err != nil || opts.recipient != "Scout Sullivan" || opts.category != "all" || opts.dryRun || opts.max != 100000 {
		t.Fatalf("default: got %+v, %v", opts, err)
	}
	opts, err = parseGiftStorageArgs([]string{"marketbot_sol", "--category", "ore", "--dry-run"})
	if err != nil || opts.recipient != "marketbot_sol" || opts.category != "ore" || !opts.dryRun {
		t.Fatalf("category: got %+v, %v", opts, err)
	}
	for _, bad := range [][]string{nil, {"--dry-run"}, {"a", "b"}, {"a", "--category"}, {"a", "--bogus"}, {"a", "--max"}, {"a", "--max=-1"}, {"a", "--max=lots"}} {
		if _, err := parseGiftStorageArgs(bad); err == nil {
			t.Errorf("%v: want error", bad)
		}
	}
}

func TestBuildGiftBatches_SortsFiltersAndChunks(t *testing.T) {
	items := []storageItem{
		{ItemID: "zinc_ore", Quantity: 5},
		{ItemID: "algae", Quantity: 0.5}, // under one unit: skipped
		{ItemID: "iron_ore", Quantity: 12.9},
		{ItemID: "laser", Quantity: 1},
	}
	cats := fillCats(map[string]string{"zinc_ore": "ore", "iron_ore": "ore", "laser": "module", "algae": "consumable"})

	got := buildGiftBatches(items, "all", 0, 2, cats)
	want := [][]game.StorageItem{
		{{ItemID: "iron_ore", Quantity: 12}, {ItemID: "laser", Quantity: 1}},
		{{ItemID: "zinc_ore", Quantity: 5}},
	}
	if len(got) != len(want) {
		t.Fatalf("batches = %+v, want %+v", got, want)
	}
	for i := range want {
		if len(got[i]) != len(want[i]) {
			t.Fatalf("batch %d = %+v, want %+v", i, got[i], want[i])
		}
		for j := range want[i] {
			if got[i][j] != want[i][j] {
				t.Fatalf("batch %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	}

	ore := buildGiftBatches(items, "ORE", 0, giftStorageBatch, cats)
	if len(ore) != 1 || len(ore[0]) != 2 || ore[0][0].ItemID != "iron_ore" {
		t.Fatalf("ore = %+v", ore)
	}
	if got := buildGiftBatches(nil, "all", 0, giftStorageBatch, cats); len(got) != 0 {
		t.Fatalf("empty = %+v", got)
	}
}

func TestBuildGiftBatches_HundredPerRequest(t *testing.T) {
	var items []storageItem
	for i := range 250 {
		items = append(items, storageItem{ItemID: fmt.Sprintf("item_%03d", i), Quantity: 1})
	}
	got := buildGiftBatches(items, "all", 0, giftStorageBatch, fillCats(nil))
	if len(got) != 3 || len(got[0]) != 100 || len(got[1]) != 100 || len(got[2]) != 50 {
		t.Fatalf("batch sizes wrong: %d batches", len(got))
	}
}

// Only successful lines reach the manifest.
func TestWriteGiftManifest_SuccessOnly(t *testing.T) {
	var buf bytes.Buffer
	at := time.Date(2026, 12, 20, 21, 0, 0, 0, time.UTC)
	err := writeGiftManifest(&buf, at, "craftsman-1", "marketbot_sol", "confederacy_central_command", []serverapi.BulkStorageItemResult{
		{ItemID: "copper_ore", Quantity: 50531, Success: true},
		{ItemID: "neon_gas", Quantity: 10, Success: false, Error: "storage_full"},
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("lines = %q", lines)
	}
	var e giftManifestEntry
	if err := json.Unmarshal([]byte(lines[0]), &e); err != nil {
		t.Fatal(err)
	}
	want := giftManifestEntry{At: "2026-12-20T21:00:00Z", From: "craftsman-1", Recipient: "marketbot_sol",
		BaseID: "confederacy_central_command", ItemID: "copper_ore", Quantity: 50531}
	if e != want {
		t.Fatalf("entry = %+v, want %+v", e, want)
	}
}

func TestParseGiftStorageArgs_Max(t *testing.T) {
	for _, args := range [][]string{{"r", "--max=5000"}, {"r", "--max", "5000"}} {
		opts, err := parseGiftStorageArgs(args)
		if err != nil || opts.max != 5000 {
			t.Fatalf("%v: got %+v, %v", args, opts, err)
		}
	}
	opts, err := parseGiftStorageArgs([]string{"r", "--max=0"})
	if err != nil || opts.max != 0 {
		t.Fatalf("no cap: got %+v, %v", opts, err)
	}
}

// Stacks above the cap go as a capped slice; smaller ones go whole.
func TestBuildGiftBatches_CapsBigStacks(t *testing.T) {
	items := []storageItem{
		{ItemID: "palladium_ore", Quantity: 706283},
		{ItemID: "gold_ore", Quantity: 68002},
	}
	got := buildGiftBatches(items, "all", giftStorageDefaultMax, giftStorageBatch, fillCats(nil))
	want := []game.StorageItem{{ItemID: "gold_ore", Quantity: 68002}, {ItemID: "palladium_ore", Quantity: 100000}}
	if len(got) != 1 || len(got[0]) != 2 || got[0][0] != want[0] || got[0][1] != want[1] {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
