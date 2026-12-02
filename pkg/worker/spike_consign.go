package worker

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/market"
)

// SpikeSource lists the items with an active Station Manager bid spike, each
// with its minimum route value. *market.Collector satisfies it.
type SpikeSource interface {
	ActiveSpikeItems(ctx context.Context, now time.Time) (map[string]float64, error)
}

var _ SpikeSource = (*market.Collector)(nil)

// spikeRefused are items a spike never adds to offers or pulls: energy
// crystals are reserved (ParseFactionPull refuses them too).
func spikeRefused(item string, shop []ShopRule, consign []ConsignRule) bool {
	if item == "energy_crystal" {
		return true
	}
	// An item both shopkept and consigned is a silent crash loop, and the
	// same units cannot sit on the exchange and in a hauler's route.
	if slices.ContainsFunc(shop, func(r ShopRule) bool { return r.Item == item }) {
		return true
	}
	// A --consign item is already gifted to its named recipient each pass;
	// advertising it too would send a claiming hauler for goods that leave.
	return slices.ContainsFunc(consign, func(r ConsignRule) bool { return r.Item == item })
}

// ParseSpikeKeep decodes --spike-keep: comma-separated item:keep entries, the
// units of each spike item that stay behind when a spike adds it to the
// offers or pulls. Unlisted spike items keep 0.
func ParseSpikeKeep(spec string) (map[string]int, error) {
	out := map[string]int{}
	if strings.TrimSpace(spec) == "" {
		return out, nil
	}
	for raw := range strings.SplitSeq(spec, ",") {
		parts := strings.Split(strings.TrimSpace(raw), ":")
		if len(parts) != 2 || parts[0] == "" {
			return nil, fmt.Errorf("spike keep %q: want item:keep", raw)
		}
		keep, err := strconv.Atoi(parts[1])
		if err != nil || keep < 0 {
			return nil, fmt.Errorf("spike keep %q: keep must be a non-negative integer", raw)
		}
		out[parts[0]] = keep
	}
	return out, nil
}

// MergeSpikeOffers returns explicit followed by one offer per active spike
// item (sorted) that explicit does not already list, marked Spike. Explicit
// entries win; a spike never adds energy_crystal, a shopkept item or a
// --consign (standing gift) item.
func MergeSpikeOffers(explicit []ConsignOffer, spike map[string]float64, keep map[string]int, shop []ShopRule, consign []ConsignRule) []ConsignOffer {
	out := slices.Clone(explicit)
	for _, item := range slices.Sorted(maps.Keys(spike)) {
		if spikeRefused(item, shop, consign) || slices.ContainsFunc(out, func(o ConsignOffer) bool { return o.Item == item }) {
			continue
		}
		out = append(out, ConsignOffer{Item: item, Keep: keep[item], Spike: true})
	}
	return out
}

// MergeSpikePulls is MergeSpikeOffers for --faction-pull rules. The result
// still needs SizeFactionPullRules.
func MergeSpikePulls(explicit []FactionPullRule, spike map[string]float64, keep map[string]int, shop []ShopRule, consign []ConsignRule) []FactionPullRule {
	out := slices.Clone(explicit)
	for _, item := range slices.Sorted(maps.Keys(spike)) {
		if spikeRefused(item, shop, consign) || slices.ContainsFunc(out, func(r FactionPullRule) bool { return r.Item == item }) {
			continue
		}
		out = append(out, FactionPullRule{Item: item, Keep: keep[item]})
	}
	return out
}

// SpikeOnlyItems is the set of items in merged that explicit does not list:
// the ones advertised only because a spike is active.
func SpikeOnlyItems(explicit, merged []ConsignOffer) map[string]bool {
	out := map[string]bool{}
	for _, o := range merged {
		if !slices.ContainsFunc(explicit, func(e ConsignOffer) bool { return e.Item == o.Item }) {
			out[o.Item] = true
		}
	}
	return out
}

// SpikeItemSet reads src's active spike items as a set, without the items a
// spike never offers. A read error is no spike items this pass.
func SpikeItemSet(ctx context.Context, src SpikeSource, shop []ShopRule, consign []ConsignRule) (map[string]bool, error) {
	spike, err := src.ActiveSpikeItems(ctx, time.Now().UTC())
	if err != nil {
		return map[string]bool{}, err
	}
	out := make(map[string]bool, len(spike))
	for item := range spike {
		if !spikeRefused(item, shop, consign) {
			out[item] = true
		}
	}
	return out, nil
}

// SpikeConsignTracker remembers which spike-only items the worker advertised,
// so that when a spike ends it can withdraw the offer with a zero report
// rather than leave the scanner routing it until the report ages out.
// In memory only: a restart forgets, and the stale report ages out instead.
type SpikeConsignTracker struct {
	advertised map[string]bool
}

// ZeroEnded reports 0 units for each item advertised on an earlier pass that
// is not in current (this pass's spike-only items), then remembers current.
// Undocked, or on a failed write, the unzeroed items are kept for the next
// pass.
func (t *SpikeConsignTracker) ZeroEnded(ctx context.Context, client game.GameClient, store ConsignStockStore,
	holder string, current map[string]bool,
) error {
	var ended []string
	for item := range t.advertised {
		if !current[item] {
			ended = append(ended, item)
		}
	}
	slices.Sort(ended)
	next := maps.Clone(current)
	if next == nil {
		next = map[string]bool{}
	}
	defer func() { t.advertised = next }()
	if len(ended) == 0 {
		return nil
	}
	var state *game.State
	if client != nil {
		state = client.GetState()
	}
	if store == nil || state == nil || !state.Doc || state.Player.DockedAtBase == "" || state.CurrentPOI == "" {
		for _, item := range ended {
			next[item] = true
		}
		return nil
	}
	now := time.Now().UTC()
	for i, item := range ended {
		if err := store.UpsertConsignStock(ctx, market.ConsignStock{
			Holder:    holder,
			StationID: state.CurrentPOI,
			BaseID:    state.Player.DockedAtBase,
			ItemID:    item,
			Units:     0,
			UpdatedAt: now,
			Spike:     true,
		}); err != nil {
			for _, left := range ended[i:] {
				next[left] = true
			}
			return fmt.Errorf("zero ended spike offer %s: %w", item, err)
		}
	}
	return nil
}
