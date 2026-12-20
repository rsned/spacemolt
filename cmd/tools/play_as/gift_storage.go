package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// giftStorageBatch is the most lines the server takes in one bulk storage
// action (the storage command's items array caps at 100 entries).
const giftStorageBatch = 100

// giftManifestPath is the append-only JSONL record of every stack gift_storage
// moved, so the recipient's onward hand-off can tell gifted stacks from its own
// stock at the same station.
const giftManifestPath = "data/overmind/gift-manifest.jsonl"

// giftStorageDefaultMax is the default per-stack cap: personal storage holds at
// most 100,000 of one item, so a bigger gift is refused outright. Older stacks
// above the cap (they predate it) go in 100k slices, one per round.
const giftStorageDefaultMax = 100000

// giftStorageOptions mirrors the flags accepted by the `gift_storage` command.
type giftStorageOptions struct {
	recipient string // player username or ID
	category  string // catalog category, or "all" (default)
	dryRun    bool   // print the plan without gifting
	max       int    // most units of one stack per gift; 0 = no cap
}

// giftManifestEntry is one line of giftManifestPath.
type giftManifestEntry struct {
	At        string `json:"at"`
	From      string `json:"from"`
	Recipient string `json:"recipient"`
	BaseID    string `json:"base_id"`
	ItemID    string `json:"item_id"`
	Quantity  int    `json:"quantity"`
}

// parseGiftStorageArgs reads `gift_storage <recipient> [--category=<c>|all]
// [--max=N] [--dry-run]`. The category defaults to all and may also be given as
// `--category <c>` or `--all`; --max defaults to giftStorageDefaultMax and 0
// lifts the cap.
func parseGiftStorageArgs(args []string) (giftStorageOptions, error) {
	opts := giftStorageOptions{category: fillCategoryAll, max: giftStorageDefaultMax}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--dry-run":
			opts.dryRun = true
		case arg == "--all":
			opts.category = fillCategoryAll
		case arg == "--category":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
				return opts, fmt.Errorf("gift_storage: --category needs a value")
			}
			i++
			opts.category = args[i]
		case strings.HasPrefix(arg, "--category="):
			opts.category = strings.TrimPrefix(arg, "--category=")
		case arg == "--max" || strings.HasPrefix(arg, "--max="):
			val, found := strings.CutPrefix(arg, "--max=")
			if !found {
				if i+1 >= len(args) {
					return opts, fmt.Errorf("gift_storage: --max needs a value")
				}
				i++
				val = args[i]
			}
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 {
				return opts, fmt.Errorf("gift_storage: --max must be a whole number >= 0, got %q", val)
			}
			opts.max = n
		case !strings.HasPrefix(arg, "--") && opts.recipient == "":
			opts.recipient = arg
		default:
			return opts, fmt.Errorf("gift_storage: unknown argument %q", arg)
		}
	}
	if opts.recipient == "" || opts.category == "" {
		return opts, fmt.Errorf("usage: gift_storage <recipient> [--category=<category>|all] [--max=N] [--dry-run]  (default all, max 100000 per stack, 0 = no cap; quote names with spaces)")
	}
	return opts, nil
}

// buildGiftBatches picks every whole-unit storage stack of the category (or all
// of them) in item_id order, caps each at maxQty units (0 = no cap), and splits
// them into batches of at most size lines.
func buildGiftBatches(items []storageItem, category string, maxQty, size int, categoryOf func(string) string) [][]game.StorageItem {
	var lines []game.StorageItem
	for _, it := range items {
		qty := int(it.Quantity)
		if qty < 1 {
			continue
		}
		if !strings.EqualFold(category, fillCategoryAll) && !strings.EqualFold(categoryOf(it.ItemID), category) {
			continue
		}
		if maxQty > 0 {
			qty = min(qty, maxQty)
		}
		lines = append(lines, game.StorageItem{ItemID: it.ItemID, Quantity: qty})
	}
	slices.SortFunc(lines, func(a, b game.StorageItem) int { return strings.Compare(a.ItemID, b.ItemID) })
	var batches [][]game.StorageItem
	for chunk := range slices.Chunk(lines, size) {
		batches = append(batches, chunk)
	}
	return batches
}

// writeGiftManifest appends one JSON line per successful result to w.
func writeGiftManifest(w io.Writer, at time.Time, from, recipient, baseID string, results []serverapi.BulkStorageItemResult) error {
	enc := json.NewEncoder(w)
	for _, r := range results {
		if !r.Success {
			continue
		}
		e := giftManifestEntry{
			At: at.UTC().Format(time.RFC3339), From: from, Recipient: recipient,
			BaseID: baseID, ItemID: r.ItemID, Quantity: r.Quantity,
		}
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return nil
}

// appendGiftManifest records the successful lines in giftManifestPath.
func appendGiftManifest(from, recipient, baseID string, results []serverapi.BulkStorageItemResult) error {
	if err := os.MkdirAll(filepath.Dir(giftManifestPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(giftManifestPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if err := writeGiftManifest(f, time.Now(), from, recipient, baseID, results); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// runGiftStorage gifts the docked station's personal storage (one category or
// all of it) to recipient, 100 stacks per bulk storage action, and records what
// moved in the gift manifest.
func runGiftStorage(ctx context.Context, client game.GameClient, opts giftStorageOptions) error {
	bulk, ok := client.(bulkStorageClient)
	if !ok {
		return fmt.Errorf("gift_storage: this transport has no bulk storage transfers")
	}
	if err := client.ViewStorage(ctx); err != nil {
		return fmt.Errorf("gift_storage: view_storage (are you docked?): %w", err)
	}
	var storage struct {
		BaseID string        `json:"base_id"`
		Items  []storageItem `json:"items"`
	}
	if raw := client.GetRawJSON("storage"); len(raw) > 0 {
		if err := json.Unmarshal(raw, &storage); err != nil {
			return fmt.Errorf("gift_storage: parse storage: %w", err)
		}
	}

	batches := buildGiftBatches(storage.Items, opts.category, opts.max, giftStorageBatch, itemCategory)
	stacks, units := 0, 0
	for _, b := range batches {
		for _, l := range b {
			stacks++
			units += l.Quantity
		}
	}
	if stacks == 0 {
		fmt.Printf("No %q stacks in storage at %s.\n", opts.category, storage.BaseID)
		return nil
	}
	verb := "Gifting"
	if opts.dryRun {
		verb = "Would gift"
	}
	fmt.Printf("%s %d stack(s), %d units of %q at %s to %s in %d request(s):\n",
		verb, stacks, units, opts.category, storage.BaseID, opts.recipient, len(batches))
	if opts.dryRun {
		for _, b := range batches {
			for _, l := range b {
				fmt.Printf("  %-32s %8d\n", l.ItemID, l.Quantity)
			}
		}
		return nil
	}

	extra := map[string]any{"target": opts.recipient, "source": "storage"}
	sentStacks, sentUnits, failed := 0, 0, 0
	for i, b := range batches {
		results, err := bulk.BulkStorageTransfer(ctx, "deposit_items", b, extra)
		if err != nil {
			fmt.Printf("Request %d/%d failed: %v\n", i+1, len(batches), err)
			failed += len(b)
			continue
		}
		for _, r := range results {
			if !r.Success {
				reason := r.Error
				if r.Message != "" {
					reason = r.Message
				}
				fmt.Printf("  ❌ %-30s %8d  %s\n", r.ItemID, r.Quantity, reason)
				failed++
				continue
			}
			sentStacks++
			sentUnits += r.Quantity
		}
		if err := appendGiftManifest(globalAgentID, opts.recipient, storage.BaseID, results); err != nil {
			fmt.Printf("  ⚠ manifest write failed: %v\n", err)
		}
		fmt.Printf("Request %d/%d: %d line(s) sent\n", i+1, len(batches), len(results))
	}
	fmt.Printf("Gifted %d stack(s), %d units to %s; %d failed. Manifest: %s\n",
		sentStacks, sentUnits, opts.recipient, failed, giftManifestPath)
	return nil
}
