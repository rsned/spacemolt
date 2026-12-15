package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/rsned/spacemolt/pkg/game"
)

// shipListing is the part of one browse_ships listing buy_listed_ship reads.
type shipListing struct {
	ListingID string  `json:"listing_id"`
	ClassID   string  `json:"class_id"`
	Price     float64 `json:"price"`
}

// cheapestListings returns the listings of class priced at or below maxPrice,
// cheapest first, from a browse_ships reply.
func cheapestListings(raw []byte, class string, maxPrice float64) ([]shipListing, error) {
	var r struct {
		Listings []shipListing `json:"listings"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("decode browse_ships: %w", err)
	}
	var out []shipListing
	for _, l := range r.Listings {
		if l.ClassID == class && l.Price <= maxPrice {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Price < out[j].Price })
	return out, nil
}

// BuyListedShip buys the cheapest player/station listing of class at or below
// maxPrice at the docked station. Miningbots use it to buy Archimedes hulls
// (2026-12-15 refit). Owning a hull of class already (active or stored) is a
// no-op, so a retry after a crash never buys twice. A listing sold out from
// under us moves on to the next cheapest.
func (d *WorkerDispatch) BuyListedShip(ctx context.Context, class string, maxPrice float64) error {
	if st := d.Client.GetState(); st == nil || !st.IsDocked() {
		return errors.New("buy_listed_ship: not docked")
	}
	if err := d.Client.ListShips(ctx); err != nil {
		return fmt.Errorf("buy_listed_ship: list_ships: %w", err)
	}
	var owned ownedShipsReply
	if err := json.Unmarshal(d.Client.GetRawJSON("owned_ships"), &owned); err != nil {
		return fmt.Errorf("buy_listed_ship: decode list_ships: %w", err)
	}
	if owned.ActiveShipClass == class {
		fmt.Fprintf(d.Out, "buy_listed_ship: already flying %s\n", class) //nolint:errcheck
		return nil
	}
	for _, s := range owned.Ships {
		if s.ClassID == class {
			fmt.Fprintf(d.Out, "buy_listed_ship: already own %s %s\n", class, s.ShipID) //nolint:errcheck
			return nil
		}
	}
	if err := d.Client.BrowseShips(ctx, nil); err != nil {
		return fmt.Errorf("buy_listed_ship: browse_ships: %w", err)
	}
	listings, err := cheapestListings(d.Client.GetRawJSON("ship_listings"), class, maxPrice)
	if err != nil {
		return fmt.Errorf("buy_listed_ship: %w", err)
	}
	if len(listings) == 0 {
		return fmt.Errorf("buy_listed_ship: no %s listing at or below %.0f here", class, maxPrice)
	}
	var lastErr error
	for _, l := range listings {
		if lastErr = d.Client.BuyListedShip(ctx, l.ListingID); lastErr == nil {
			fmt.Fprintf(d.Out, "buy_listed_ship: bought %s listing %s for %.0f\n", class, l.ListingID, l.Price) //nolint:errcheck
			settle(ctx, game.SleepTick)
			return nil
		}
		fmt.Fprintf(d.Out, "buy_listed_ship: listing %s refused: %v\n", l.ListingID, lastErr) //nolint:errcheck
	}
	return fmt.Errorf("buy_listed_ship: every %s listing was refused: %w", class, lastErr)
}
