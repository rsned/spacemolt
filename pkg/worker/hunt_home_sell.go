package worker

import (
	"context"
	"fmt"
	"io"

	"github.com/rsned/spacemolt/pkg/game"
)

// Selling at home (operator, 2026-12-05). Conjunction Junction now carries
// buy orders for creature parts. A hunter docked there sells the parts in its
// hold into those orders before banking the rest: the station gets the parts
// it asked for and the hunter is paid for its fuel and ammunition.

// huntHomeSellFloor is the least a bid may pay, as a share of the item's
// catalog base value, for a hunter to sell into it. Anyone can post a bid at
// a station; a part is not given away to a one-credit order. An item the
// catalog does not price has no floor.
const huntHomeSellFloor = 0.5

// huntSellAtHome sells the hold's spare creature parts into Conjunction
// Junction's buy orders. keep[item] units stay aboard (held missions). Call it
// docked; a failure is logged and the pass goes on to bank what is left.
func huntSellAtHome(ctx context.Context, deps HuntDeps, out io.Writer, who string, keep map[string]int) {
	st := deps.Client.GetState()
	if st == nil || !huntAtStation(ctx, deps.KB, st, haulDumpPOI) {
		return
	}
	spare := map[string]int{}
	var order []string
	for _, c := range st.Ship.Cargo {
		qty := int(c.Quantity) - keep[c.ItemID]
		if qty <= 0 || huntBankIsReserved(ctx, deps.KB, c.ItemID) || !huntIsCreatureDrop(ctx, deps.KB, c.ItemID) {
			continue
		}
		if _, seen := spare[c.ItemID]; !seen {
			order = append(order, c.ItemID)
		}
		spare[c.ItemID] += qty
	}
	if len(order) == 0 {
		return // nothing to sell: do not read the market every pass
	}
	if err := deps.Client.ViewMarket(ctx, map[string]any{}); err != nil {
		fmt.Fprintf(out, "hunt[%s]: selling at home: view_market: %v\n", who, err) //nolint:errcheck
		return
	}
	listings := deps.Client.GetMarketListings()
	for _, id := range order {
		bid, ok := huntBestBid(listings, id)
		if !ok {
			continue
		}
		if deps.KB != nil {
			if it, err := deps.KB.GetItem(ctx, id); err == nil && it != nil && it.BaseValue > 0 &&
				bid.PricePerUnit < huntHomeSellFloor*float64(it.BaseValue) {
				fmt.Fprintf(out, "hunt[%s]: not selling %s at %.0f: under %.0f%% of its base value %d\n", //nolint:errcheck
					who, id, bid.PricePerUnit, huntHomeSellFloor*100, it.BaseValue)
				continue
			}
		}
		qty := min(spare[id], int(bid.Quantity))
		if qty <= 0 {
			continue
		}
		if err := deps.Client.Sell(ctx, id, float64(qty)); err != nil {
			fmt.Fprintf(out, "hunt[%s]: sell %d %s: %v\n", who, qty, id, err) //nolint:errcheck
			continue
		}
		fmt.Fprintf(out, "hunt[%s]: sold %d %s at %.0f into a buy order at %s\n", who, qty, id, bid.PricePerUnit, haulDumpSystem) //nolint:errcheck
	}
}

// huntBestBid is the highest-paying buy order for itemID with units wanted.
func huntBestBid(listings []game.MarketListing, itemID string) (game.MarketListing, bool) {
	var best game.MarketListing
	found := false
	for _, l := range listings {
		if l.ItemID != itemID || l.Type != "buy" || l.Quantity < 1 || l.PricePerUnit <= 0 {
			continue
		}
		if !found || l.PricePerUnit > best.PricePerUnit {
			best, found = l, true
		}
	}
	return best, found
}
