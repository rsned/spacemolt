package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/market"
)

// currentTick returns the best available game tick from the client state.
// In the worker package there is no global clock, so we always read from state.
func currentTick(state *game.State) int64 {
	if state == nil {
		return 0
	}
	return state.GetTick()
}

// demandHistoryBucket is the time-bucket granularity for demand-history samples.
// Captures within the same bucket upsert the same row (last observation wins).
const demandHistoryBucket = time.Hour

// demandFreshness is how recently a station's demand must have been captured for
// a new capture to be skipped.
const demandFreshness = 5 * time.Minute

// isFresh reports whether a capture at `last` is recent enough (strictly within
// `window` of `now`) that re-capturing should be skipped.
func isFresh(last, now time.Time, window time.Duration) bool {
	return now.Sub(last) < window
}

// extractConnections converts game connection info to knowledge connection structs.
func extractConnections(conns []game.ConnectionInfo) []knowledge.SystemConnection {
	result := make([]knowledge.SystemConnection, len(conns))
	for i, conn := range conns {
		result[i] = knowledge.SystemConnection{
			SystemID: conn.SystemID,
			Distance: conn.Distance,
		}
	}
	return result
}

// parseStationBuyOrders turns a compact view_market response into per-order
// MarketBuyOrderRow values across all items, carrying Source. Skips orders with
// non-positive price or qty.
func parseStationBuyOrders(raw []byte, stationID, systemID string, now time.Time) []knowledge.MarketBuyOrderRow {
	if len(raw) == 0 || stationID == "" {
		return nil
	}
	var resp struct {
		Items []serverapi.ViewMarketItem `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil
	}
	var out []knowledge.MarketBuyOrderRow
	for _, it := range resp.Items {
		for _, o := range it.BuyOrders {
			if o.PriceEach <= 0 || o.Quantity <= 0 {
				continue
			}
			out = append(out, knowledge.MarketBuyOrderRow{
				StationID:  stationID,
				SystemID:   systemID,
				ItemID:     it.ItemID,
				ItemName:   it.ItemName,
				PriceEach:  o.PriceEach,
				Quantity:   o.Quantity,
				MyQuantity: float64(o.MyQuantity),
				Source:     o.Source,
				CapturedAt: now,
			})
		}
	}
	return out
}

// parseStationSellOrders turns a compact view_market response into per-order
// MarketSellOrderRow values across all items — the supply-side mirror of
// parseStationBuyOrders. Skips orders with non-positive price or qty.
func parseStationSellOrders(raw []byte, stationID, systemID string, now time.Time) []knowledge.MarketSellOrderRow {
	if len(raw) == 0 || stationID == "" {
		return nil
	}
	var resp struct {
		Items []serverapi.ViewMarketItem `json:"items"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil
	}
	var out []knowledge.MarketSellOrderRow
	for _, it := range resp.Items {
		for _, o := range it.SellOrders {
			if o.PriceEach <= 0 || o.Quantity <= 0 {
				continue
			}
			out = append(out, knowledge.MarketSellOrderRow{
				StationID:  stationID,
				SystemID:   systemID,
				ItemID:     it.ItemID,
				ItemName:   it.ItemName,
				PriceEach:  o.PriceEach,
				Quantity:   o.Quantity,
				MyQuantity: float64(o.MyQuantity),
				Source:     o.Source,
				CapturedAt: now,
			})
		}
	}
	return out
}

// aggregateDemandHistory collapses per-order buy demand into one
// DemandHistorySample per (station, item): best price and total quantity across
// all orders, plus the Station-Manager split (source=="station"). BucketAt is
// `now` truncated to the bucket size; CapturedAt is `now`. Output preserves
// first-seen order for deterministic rendering and tests. Orders with
// non-positive price or quantity are skipped.
func aggregateDemandHistory(orders []knowledge.MarketBuyOrderRow, now time.Time, bucket time.Duration) []knowledge.DemandHistorySample {
	type acc struct {
		stationID, systemID, itemID, itemName string
		best, total, smBest, smQty            float64
		count                                 int
	}
	key := func(s, i string) string { return s + "\x00" + i }
	order := []string{}
	m := map[string]*acc{}
	for _, o := range orders {
		if o.PriceEach <= 0 || o.Quantity <= 0 {
			continue
		}
		k := key(o.StationID, o.ItemID)
		a, ok := m[k]
		if !ok {
			a = &acc{stationID: o.StationID, systemID: o.SystemID, itemID: o.ItemID, itemName: o.ItemName}
			m[k] = a
			order = append(order, k)
		}
		a.total += o.Quantity
		a.count++
		if o.PriceEach > a.best {
			a.best = o.PriceEach
		}
		if o.Source == "station" {
			a.smQty += o.Quantity
			if o.PriceEach > a.smBest {
				a.smBest = o.PriceEach
			}
		}
	}
	bucketAt := now.UTC().Truncate(bucket)
	out := make([]knowledge.DemandHistorySample, 0, len(order))
	for _, k := range order {
		a := m[k]
		out = append(out, knowledge.DemandHistorySample{
			StationID:   a.stationID,
			SystemID:    a.systemID,
			ItemID:      a.itemID,
			ItemName:    a.itemName,
			BucketAt:    bucketAt,
			CapturedAt:  now,
			BestPrice:   a.best,
			TotalQty:    a.total,
			SMBestPrice: a.smBest,
			SMQty:       a.smQty,
			OrderCount:  a.count,
		})
	}
	return out
}

// aggregateSupplyHistory collapses per-order sell supply into one
// SupplyHistorySample per (station, item) — the mirror of aggregateDemandHistory.
// Unlike demand (where "best" is the highest price), supply BestPrice is the
// LOWEST (cheapest) sell price across all orders, and SMBestPrice is the
// cheapest Station-Manager (source=="station") price. Orders with non-positive
// price or quantity are skipped.
func aggregateSupplyHistory(orders []knowledge.MarketSellOrderRow, now time.Time, bucket time.Duration) []knowledge.SupplyHistorySample {
	type acc struct {
		stationID, systemID, itemID, itemName string
		best, total, smBest, smQty            float64
		count                                 int
	}
	key := func(s, i string) string { return s + "\x00" + i }
	order := []string{}
	m := map[string]*acc{}
	for _, o := range orders {
		if o.PriceEach <= 0 || o.Quantity <= 0 {
			continue
		}
		k := key(o.StationID, o.ItemID)
		a, ok := m[k]
		if !ok {
			a = &acc{stationID: o.StationID, systemID: o.SystemID, itemID: o.ItemID, itemName: o.ItemName}
			m[k] = a
			order = append(order, k)
		}
		a.total += o.Quantity
		a.count++
		// Cheapest wins for supply; best==0 means unset (prices are positive).
		if a.best == 0 || o.PriceEach < a.best {
			a.best = o.PriceEach
		}
		if o.Source == "station" {
			a.smQty += o.Quantity
			if a.smBest == 0 || o.PriceEach < a.smBest {
				a.smBest = o.PriceEach
			}
		}
	}
	bucketAt := now.UTC().Truncate(bucket)
	out := make([]knowledge.SupplyHistorySample, 0, len(order))
	for _, k := range order {
		a := m[k]
		out = append(out, knowledge.SupplyHistorySample{
			StationID:   a.stationID,
			SystemID:    a.systemID,
			ItemID:      a.itemID,
			ItemName:    a.itemName,
			BucketAt:    bucketAt,
			CapturedAt:  now,
			BestPrice:   a.best,
			TotalQty:    a.total,
			SMBestPrice: a.smBest,
			SMQty:       a.smQty,
			OrderCount:  a.count,
		})
	}
	return out
}

// KBUpdateSystem fetches the current system data and saves it to the knowledge
// base. detectedBy records which agent observed the data (POI provenance).
// KBWaypointCapture is the per-hop capture autopilot runs on arrival in each
// system: the system, the POI, and — in lawless space only — who else is in
// the system. Player sightings flow to the KB through the client's
// PlayerObserver, so nothing is stored here directly. Each capture is
// attempted even if an earlier one fails; the joined error is reported once.
//
// The sighting call is gated on police_level 0 because every info call is
// paid from the same rate-limit budget whose exhaustion stranded ships in the
// open, and hunters work lawless space. Widen the gate if more data is wanted.
// It asks get_nearby rather than get_system_agents: v0.618.0 emptied the latter,
// so system-wide visibility now needs a fitted ship scanner and own-POI is all
// an unequipped hull can see.
func KBWaypointCapture(ctx context.Context, client game.GameClient, kb knowledge.Base) error {
	if kb == nil {
		return nil
	}
	var errs []error
	if err := KBUpdateSystem(ctx, client, kb, ""); err != nil {
		errs = append(errs, err)
	}
	if st := client.GetState(); st != nil && st.System.PoliceLevel == 0 {
		if err := client.GetNearby(ctx); err != nil {
			errs = append(errs, fmt.Errorf("get_nearby failed: %w", err))
		}
	}
	if err := KBUpdatePOI(ctx, client, kb, ""); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func KBUpdateSystem(ctx context.Context, client game.GameClient, kb knowledge.Base, detectedBy string) error {
	if kb == nil {
		return fmt.Errorf("knowledge base not configured (use --db-path)")
	}

	if err := client.GetSystem(ctx); err != nil {
		return fmt.Errorf("get_system failed: %w", err)
	}
	settle(ctx, game.SleepQuick)

	state := client.GetState()
	if state.System.ID == "" {
		return fmt.Errorf("no system data available")
	}

	kbSystem := knowledge.System{
		ID:             state.System.ID,
		Name:           state.System.Name,
		Description:    state.System.Description,
		PoliceLevel:    state.System.PoliceLevel,
		SecurityStatus: state.System.SecurityStatus,
		Empire:         state.System.Empire,
		IsStronghold:   state.System.IsStronghold,
		Connections:    extractConnections(state.System.Connections),
		// Only a get_system reply that describes THIS system and carries a
		// lane list (empty included) is the complete list; a transit reply or
		// a race with a jump arrival must never prune a real system's lanes.
		ReplaceConnections: liveLaneList(client.GetRawJSON("system"), state.System.ID, state.System.Name),
		LastUpdatedTick:    currentTick(state),
		LastVisitedTick:    currentTick(state),
		Position: game.Position{
			X: state.System.Position.X,
			Y: state.System.Position.Y,
		},
	}

	if err := kb.RememberSystem(ctx, kbSystem); err != nil {
		return fmt.Errorf("failed to save system: %w", err)
	}

	// Save each POI from the system data
	poiCount := 0
	for _, poi := range state.System.POIs {
		kbPOI := knowledge.POI{
			ID:       poi.ID,
			SystemID: state.System.ID,
			Name:     poi.Name,
			Type:     poi.Type,
			Class:    poi.Class,
			Position: game.Position{
				X: poi.Position.X,
				Y: poi.Position.Y,
			},
			LastUpdatedTick: currentTick(state),
			DetectedBy:      detectedBy,
			ParentID:        poi.ParentID,
		}
		if poi.Hazard != nil {
			kbPOI.HazardType, kbPOI.HazardSeverity = poi.Hazard.Type, poi.Hazard.Severity
		}
		if err := kb.RememberPOI(ctx, kbPOI); err != nil {
			fmt.Printf("  Warning: failed to save POI %s: %v\n", poi.Name, err)
		} else {
			poiCount++
		}
	}

	fmt.Printf("Saved system: %s (%d POIs, %d connections, tick %d)\n",
		state.System.Name, poiCount, len(state.System.Connections), kbSystem.LastUpdatedTick)
	return nil
}

// GetPOI fetches the current POI via the get_poi command.
//
// It replaces GetLocationPOI, which asked get_location. That was wrong twice
// over. get_location is not in the server spec at all -- 216 paths as of
// 2026-08-27 document /get_poi and no /get_location -- so every POI we captured
// came through an undocumented endpoint that the API drift monitor cannot watch,
// because the monitor only checks fields on responses we already model. And
// get_location omits `hidden` and `reveal_difficulty`, so GetLocationPOI had to
// borrow structural fields from the cached get_system POI list and left those
// two zero. A POI a survey had only just revealed is not in that cached list at
// all, which meant a hidden-POI sweep recorded every reveal as an ordinary POI.
//
// The comments claiming the server retired get_poi on 2026-06-24 were simply
// wrong; it is live and returns strictly more than get_location: resources,
// description, class and position directly, plus hidden and reveal_difficulty.
//
// In transit the server answers with the transit variant (kind="transit",
// in_transit=true) and no POI. That is an error here rather than a partial
// capture: a half-populated POI would overwrite a good KB row with blanks.
func GetPOI(ctx context.Context, client game.GameClient) (game.POI, error) {
	if err := client.GetPOI(ctx); err != nil {
		return game.POI{}, fmt.Errorf("get_poi failed: %w", err)
	}
	settle(ctx, game.SleepQuick)

	rawJSON := client.GetRawJSON("poi")
	if rawJSON == nil {
		return game.POI{}, fmt.Errorf("no poi data in response")
	}

	var resp serverapi.GetPOIResponse
	if err := json.Unmarshal(rawJSON, &resp); err != nil {
		return game.POI{}, fmt.Errorf("failed to parse get_poi response: %w", err)
	}
	if resp.Kind == "transit" || resp.InTransit {
		return game.POI{}, fmt.Errorf("in transit: no current POI")
	}
	p := resp.POI
	if p.ID == "" {
		return game.POI{}, fmt.Errorf("get_poi response has no current POI")
	}

	poi := game.POI{
		ID:               p.ID,
		SystemID:         p.SystemID,
		Name:             p.Name,
		Type:             p.Type,
		Class:            p.Class,
		Description:      p.Description,
		Position:         game.Position{X: p.Position.X, Y: p.Position.Y},
		BaseID:           p.BaseID,
		HasBase:          p.HasBase,
		BaseType:         p.BaseType,
		BaseName:         p.BaseName,
		Online:           p.Online,
		Hidden:           p.Hidden,
		RevealDifficulty: p.RevealDifficulty,
		ExpiresAt:        p.ExpiresAt,
	}
	// A wormhole reports its life as a RELATIVE duration on the response
	// ("wormhole_expires_in":"12h"), never as the absolute expires_at the POI
	// object carries. Nothing bridged the two, so every wormhole row in the KB
	// had an empty expires_at -- for the one POI type whose whole significance
	// is that it closes, on a column that exists and is indexed for exactly
	// this.
	if poi.ExpiresAt == "" && resp.WormholeExpiresIn != "" {
		if at, ok := wormholeExpiryAt(time.Now().UTC(), resp.WormholeExpiresIn); ok {
			poi.ExpiresAt = at
		}
	}
	// The prediction hint is the only statement of what a hole DEMANDS before
	// it will name its destination. Only "needed" is kept: it is a property of
	// the hole, while the power quoted alongside belongs to whichever agent
	// asked and would be wrong on a shared POI row.
	if _, needed, ok := wormholePrediction(resp.WormholePredictionHint); ok {
		poi.WormholePredictionNeeded = needed
	}
	poi.WormholeDestination = resp.WormholeDestination
	poi.LocationEffects = resp.LocationEffects
	for _, r := range p.Resources {
		poi.Resources = append(poi.Resources, game.POIResource{
			ResourceID: r.ResourceID,
			Richness:   r.Richness,
			Remaining:  r.Remaining,
			// Capacity, and only get_poi reports it -- dropping it here
			// emptied the map mergePOIDetail builds, so every KB row read
			// max_remaining 0. Remaining 0 alongside a real capacity is a
			// normal reading, not a depleted deposit.
			MaxRemaining: r.MaxRemaining,
		})
	}
	// The system id is not always echoed; fall back to where we are standing.
	if poi.SystemID == "" {
		if st := client.GetState(); st != nil {
			poi.SystemID = st.System.ID
		}
	}
	return poi, nil
}

// GetLocationPOI fetches the current POI via the get_location command and
// returns it as a fully-populated game.POI.
//
// The server retired get_poi (2026-06-24); resource richness/remaining is now
// only available from get_location, while structural fields (class, description,
// position, base linkage) come from get_system. This helper reads the live
// resources from get_location and enriches the static structural fields from the
// cached system data in client state (populated by a prior get_system, which the
// capture flows always run first). Fields absent from both commands — per-POI
// description (when not already cached), hidden, reveal_difficulty — are left
// zero and preserved across updates by the knowledge base's merge-UPSERT.
func GetLocationPOI(ctx context.Context, client game.GameClient) (game.POI, error) {
	if err := client.RawCommand(ctx, "get_location", nil); err != nil {
		return game.POI{}, fmt.Errorf("get_location failed: %w", err)
	}
	settle(ctx, game.SleepQuick)

	rawJSON := client.GetRawJSON("location")
	if rawJSON == nil {
		return game.POI{}, fmt.Errorf("no location data in response")
	}

	var resp struct {
		Location struct {
			POIID     string `json:"poi_id"`
			POIName   string `json:"poi_name"`
			POIType   string `json:"poi_type"`
			SystemID  string `json:"system_id"`
			Resources []struct {
				ItemID    string  `json:"item_id"`
				Richness  float64 `json:"richness"`
				Remaining float64 `json:"remaining"`
			} `json:"resources"`
		} `json:"location"`
	}
	if err := json.Unmarshal(rawJSON, &resp); err != nil {
		return game.POI{}, fmt.Errorf("failed to parse location response: %w", err)
	}
	l := resp.Location
	if l.POIID == "" {
		return game.POI{}, fmt.Errorf("location response has no current POI")
	}

	poi := game.POI{
		ID:       l.POIID,
		SystemID: l.SystemID,
		Name:     l.POIName,
		Type:     l.POIType,
	}
	for _, r := range l.Resources {
		poi.Resources = append(poi.Resources, game.POIResource{
			ResourceID: r.ItemID,
			Richness:   r.Richness,
			Remaining:  r.Remaining,
		})
	}

	// Enrich structural fields from the cached system data (get_system carries
	// class/description/position/base but no resources).
	state := client.GetState()
	if poi.SystemID == "" {
		poi.SystemID = state.System.ID
	}
	for i := range state.System.POIs {
		sp := state.System.POIs[i]
		if sp.ID != poi.ID {
			continue
		}
		poi.Class = sp.Class
		poi.Description = sp.Description
		poi.Position = sp.Position
		poi.BaseID = sp.BaseID
		poi.HasBase = sp.HasBase
		poi.BaseType = sp.BaseType
		poi.BaseName = sp.BaseName
		poi.Hidden = sp.Hidden
		poi.RevealDifficulty = sp.RevealDifficulty
		poi.ExpiresAt = sp.ExpiresAt
		break
	}
	return poi, nil
}

// mergePOIDetail folds a get_poi reading into a get_location one.
//
// The two commands see different things and neither is a superset. get_location
// has the live resource numbers, nearby players/pirates/NPCs and the system's
// connections; get_poi has description, class, position, hidden,
// reveal_difficulty, expires_at and each resource's max_remaining. Both are
// captured at every POI rather than special-casing which POIs "deserve" the
// second query: the fields that only get_poi carries appear on wormholes and
// hidden belts, and deciding in advance which POI is which is the same
// discriminator-trusting that silently dropped twelve harvesters from
// item_mining.
//
// Merge rule: detail only ever FILLS, never blanks. A failed or empty get_poi
// therefore degrades to exactly today's behaviour instead of wiping a row.
func mergePOIDetail(dst *game.POI, detail game.POI) {
	if dst == nil {
		return
	}
	if dst.Class == "" {
		dst.Class = detail.Class
	}
	if dst.Description == "" {
		dst.Description = detail.Description
	}
	if dst.Position.X == 0 && dst.Position.Y == 0 {
		dst.Position = detail.Position
	}
	if detail.Hidden {
		dst.Hidden = true
	}
	if detail.RevealDifficulty != 0 {
		dst.RevealDifficulty = detail.RevealDifficulty
	}
	if detail.ExpiresAt != "" {
		dst.ExpiresAt = detail.ExpiresAt
	}
	if detail.ParentID != "" {
		dst.ParentID = detail.ParentID
	}
	if len(detail.LocationEffects) > 0 {
		dst.LocationEffects = detail.LocationEffects
	}
	// Capacity is per resource and only get_poi reports it. Match by id: a
	// resource the detail omits keeps whatever it already had.
	caps := make(map[string]float64, len(detail.Resources))
	for _, r := range detail.Resources {
		if r.MaxRemaining > 0 {
			caps[r.ResourceID] = r.MaxRemaining
		}
	}
	for i := range dst.Resources {
		if c, ok := caps[dst.Resources[i].ResourceID]; ok {
			dst.Resources[i].MaxRemaining = c
		}
	}
}

// KBUpdatePOI fetches current POI data and saves it to the knowledge base.
// detectedBy records which agent observed the data (POI provenance).
func KBUpdatePOI(ctx context.Context, client game.GameClient, kb knowledge.Base, detectedBy string) error {
	_, err := KBUpdatePOIData(ctx, client, kb, detectedBy)
	return err
}

// KBUpdatePOIData is like KBUpdatePOI but also returns the captured POI so
// callers can reuse it (e.g. play_as's faction-intel file side effect) without
// issuing a second get_location query.
func KBUpdatePOIData(ctx context.Context, client game.GameClient, kb knowledge.Base, detectedBy string) (game.POI, error) {
	if kb == nil {
		return game.POI{}, fmt.Errorf("knowledge base not configured (use --db-path)")
	}

	poi, err := GetLocationPOI(ctx, client)
	if err != nil {
		return game.POI{}, err
	}
	// Both commands, every POI. get_poi is a query and costs no tick; its
	// failure is not fatal because the merge only fills.
	if detail, derr := GetPOI(ctx, client); derr == nil {
		mergePOIDetail(&poi, detail)
	} else {
		fmt.Printf("Warning: get_poi detail for %s: %v\n", poi.ID, derr)
	}
	state := client.GetState()

	kbPOI := knowledge.POI{
		ID:          poi.ID,
		SystemID:    poi.SystemID,
		Name:        poi.Name,
		Type:        poi.Type,
		Class:       poi.Class,
		Description: poi.Description,
		Position: game.Position{
			X: poi.Position.X,
			Y: poi.Position.Y,
		},
		Hidden:           poi.Hidden,
		RevealDifficulty: poi.RevealDifficulty,
		// Carried through at last: the row had no ExpiresAt at all, so the nine
		// live wormholes we hold all had a blank expiry even when one was known.
		ExpiresAt:                poi.ExpiresAt,
		WormholePredictionNeeded: poi.WormholePredictionNeeded,
		WormholeDestination:      poi.WormholeDestination,
		Resources:                poi.Resources,
		LastUpdatedTick:          currentTick(state),
		DetectedBy:               detectedBy,
		ParentID:                 poi.ParentID,
		LocationEffects:          poi.LocationEffects,
	}
	if poi.Hazard != nil {
		kbPOI.HazardType, kbPOI.HazardSeverity = poi.Hazard.Type, poi.Hazard.Severity
	}
	if kbPOI.SystemID == "" {
		kbPOI.SystemID = state.System.ID
	}

	if err := kb.RememberPOI(ctx, kbPOI); err != nil {
		return game.POI{}, fmt.Errorf("failed to save POI: %w", err)
	}

	fmt.Printf("Saved POI: %s (%s, %d resources, tick %d)\n",
		kbPOI.Name, kbPOI.Type, len(kbPOI.Resources), kbPOI.LastUpdatedTick)
	return poi, nil
}

// KBUpdateStation fetches base details, market listings, and ship listings at the
// current station and saves them to the knowledge base. source is the tool tag
// recorded as the origin of the captured data (e.g. "play_as" or "worker").
// mc is optional: when non-nil, the market snapshot is also written to the
// market collector DB via mc.WriteSnapshot.
func KBUpdateStation(ctx context.Context, client game.GameClient, kb knowledge.Base, mc *market.Collector, source string) error {
	if kb == nil {
		return fmt.Errorf("knowledge base not configured (use --db-path)")
	}

	state := client.GetState()
	if !state.Doc {
		return fmt.Errorf("must be docked at a station")
	}

	systemID := state.System.ID
	systemName := state.System.Name
	poiID := state.CurrentPOI
	poiName := "" // Will be filled from base response.

	// --- Base details ---
	if err := client.GetBase(ctx); err != nil {
		fmt.Printf("Warning: get_base failed: %v\n", err)
	} else {
		settle(ctx, game.SleepQuick)

		rawJSON := client.GetRawJSON("base")
		if rawJSON != nil {
			base, err := knowledge.BaseDataFromRawJSON(rawJSON, source, currentTick(state))
			if err != nil {
				fmt.Printf("Warning: failed to parse base data: %v\n", err)
			} else {
				poiName = base.Name
				// Merge dock story from game state if get_base didn't include it.
				if base.Story == "" {
					if s := client.GetState(); s != nil && s.LastDockStory != "" {
						base.Story = s.LastDockStory
					}
				}
				if err := kb.RememberBase(ctx, *base); err != nil {
					fmt.Printf("Warning: failed to save base: %v\n", err)
				} else {
					fmt.Printf("Saved base: %s (%d facilities, %d services)\n",
						base.Name, len(base.Facilities), len(base.Services))
				}
			}
		}
	}

	if poiName == "" {
		poiName = poiID
	}

	// --- Market listings ---
	if err := client.GetListings(ctx); err != nil {
		fmt.Printf("Warning: get_listings failed: %v\n", err)
	} else {
		settle(ctx, game.SleepQuick)

		listings := client.GetMarketListings()
		if mc != nil {
			now := time.Now().UTC()
			snap := market.MarketSnapshot{
				StationID:   poiID,
				StationName: poiName,
				SystemID:    systemID,
				SystemName:  systemName,
				CapturedAt:  now,
				Orders:      market.OrdersFromListings(poiID, listings, source, now),
			}
			if err := mc.WriteSnapshot(ctx, snap); err != nil {
				fmt.Printf("Warning: failed to save market snapshot: %v\n", err)
			} else {
				fmt.Printf("Saved market snapshot: %d listings\n", len(listings))
			}
		}
	}

	// --- Ship listings ---
	if err := client.BrowseShips(ctx, nil); err != nil {
		fmt.Printf("Warning: browse_ships failed: %v\n", err)
	} else {
		settle(ctx, game.SleepQuick)

		rawJSON := client.GetRawJSON("ship_listings")
		if rawJSON == nil {
			// Never skip silently: the old "ships" raw-key drift no-opped this
			// block from 2026-02-18 to 2026-07-04 without a single log line.
			fmt.Println("Warning: browse_ships succeeded but no ship_listings payload was stored (response-shape drift?)")
		} else if _, ships, err := knowledge.ShipListingsFromBrowseJSON(rawJSON); err != nil {
			fmt.Printf("Warning: failed to parse ship listings: %v\n", err)
		} else {
			shipListings := knowledge.ShipListings{
				SystemID:    systemID,
				SystemName:  systemName,
				StationID:   poiID,
				StationName: poiName,
				GameTick:    currentTick(state),
				CapturedAt:  time.Now().UTC(),
				Listings:    ships,
			}
			if err := kb.StoreShipListings(ctx, shipListings, source); err != nil {
				fmt.Printf("Warning: failed to save ship listings: %v\n", err)
			} else {
				fmt.Printf("Saved ship listings: %d ships\n", len(ships))
			}
		}
	}

	return nil
}

// publicFacilityStore is the subset of the KB that owns the public facility
// catalog; SQLiteKB implements it, in-memory/mocks may not.
//
// Replace, not Upsert: a facility listing is the complete truth for one
// station, so capturing it has to be able to REMOVE a line that is no longer
// there, not just add the ones that are.
type publicFacilityStore interface {
	ReplacePublicFacilitiesAtStation(ctx context.Context, stationID string, rows []knowledge.PublicFacility) (int, error)
}

// facStr reads a string field from a decoded JSON object, returning "" if the
// key is missing or not a string.
func facStr(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

// facInt reads a numeric field from a decoded JSON object. JSON numbers
// decode to float64 when unmarshaled into map[string]any/any, so this
// converts rather than type-asserting directly to int.
func facInt(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	default:
		return 0
	}
}

// upsertPublicFromFacilityList parses a raw `facility list` response and makes
// the catalog for that station match it: public production lines are upserted,
// and any line still on file for the station that this listing did not return
// is pruned. Returns (captured, pruned). Best-effort on fields: unknown/renamed
// ones are preserved in DetailsJSON.
//
// Public production lines are spread across three sections, and many stations
// return no public_facilities section at all: station_facilities holds NPC
// station-owned lines, faction_facilities our own faction's, and
// public_facilities other factions'. All three must be scanned.
//
// Those first two sections mix public and private lines, and a private line
// signals that by OMITTING production.public rather than setting it false (e.g.
// voss_redoubt's "The Red Room"). So public requires an explicit true.
//
// The prune is what makes the two early returns below load-bearing rather than
// cosmetic. Pruning deletes, so it must only run against a listing we believe
// is complete for the station: the payload has to decode, name its station, and
// carry at least one facility section. A reply that fails any of those is a
// failed or mis-routed capture (GetRawJSON("_last") can hand back another
// command's reply), and treating it as "this station has no facilities" would
// erase live ones. A listing that decodes and DOES name sections but returns no
// public production line is a real observation — that station's public lines
// are gone — and must prune.
func upsertPublicFromFacilityList(ctx context.Context, kb publicFacilityStore, raw []byte, tick int) (captured, pruned int, err error) {
	var resp struct {
		BaseID            string           `json:"base_id"`
		StationFacilities []map[string]any `json:"station_facilities"`
		FactionFacilities []map[string]any `json:"faction_facilities"`
		PublicFacilities  []map[string]any `json:"public_facilities"`
		// AllyFacilities is the fifth section, and the one that hid our own
		// public lines for months. The sections are VIEWER-RELATIVE: a
		// faction's own lines are always in faction_facilities, and an ALLIED
		// faction's lines come here rather than in public_facilities. CRFT's
		// five public lines at grand_exchange_station were therefore invisible
		// to every capture we run there, because the only resident is a Data
		// Bots marketbot and CRFT lists DB as an ally. Ally use is fee-free,
		// which is why those lines advertise a Fee/hr where a genuinely public
		// line carries rental_fee_per_run.
		AllyFacilities []map[string]any `json:"ally_facilities"`
	}
	if err = json.Unmarshal(raw, &resp); err != nil {
		return 0, 0, err
	}
	all := make([]map[string]any, 0,
		len(resp.StationFacilities)+len(resp.FactionFacilities)+
			len(resp.PublicFacilities)+len(resp.AllyFacilities))
	all = append(all, resp.StationFacilities...)
	all = append(all, resp.FactionFacilities...)
	all = append(all, resp.PublicFacilities...)
	all = append(all, resp.AllyFacilities...)
	if resp.BaseID == "" || len(all) == 0 {
		return 0, 0, nil
	}
	var rows []knowledge.PublicFacility
	for _, m := range all {
		// A production line is one that HAS a production object.
		//
		// CORRECTION to what 36d36652 claimed: that commit said our own
		// faction's entries carry no "category" field and that this was why
		// CRFT's five public lines at grand_exchange_station were missing from
		// public_facilities. BOTH halves were wrong. The claim came from the
		// simplified fixture in facility_format_test.go; a live member payload
		// shows our entries DO carry "category":"production". And the real
		// cause was the missing ally_facilities section, confirmed by running
		// `facility list` as a non-member.
		//
		// Dropping the category gate is still right -- the production object is
		// the better discriminator and the code already required it on the next
		// line, so the test was redundant where it worked -- but it fixed
		// nothing that was actually broken.
		prod, _ := m["production"].(map[string]any)
		if prod == nil {
			continue
		}
		if pub, ok := prod["public"].(bool); !ok || !pub {
			continue
		}
		name := facStr(m, "custom_name")
		if name == "" {
			name = facStr(m, "name")
		}
		recipe := facStr(m, "recipe_id")
		if recipe == "" {
			recipe = facStr(prod, "recipe")
		}
		owner := facStr(m, "faction_id")
		if owner == "" {
			owner = facStr(m, "owner_id")
		}
		// Station-owned lines carry no faction_id; owner stays empty by design.
		fee := facInt(prod, "rental_fee_per_run")
		details, _ := json.Marshal(m)
		rows = append(rows, knowledge.PublicFacility{
			StationID:       resp.BaseID,
			FacilityID:      facStr(m, "facility_id"),
			RecipeID:        recipe,
			FacilityName:    name,
			Category:        facStr(m, "category"),
			OwnerFaction:    owner,
			Level:           facInt(m, "level"),
			RentalFeePerRun: fee,
			LastSeenTick:    tick,
			DetailsJSON:     string(details),
		})
	}
	// rows may legitimately be empty here; that prunes the station.
	pruned, err = kb.ReplacePublicFacilitiesAtStation(ctx, resp.BaseID, rows)
	if err != nil {
		return 0, 0, err
	}
	return len(rows), pruned, nil
}

// facilityDetail matches the structure returned by the facility list command.
type facilityDetail struct {
	FacilityID           string `json:"facility_id"`
	Type                 string `json:"type"`
	Name                 string `json:"name"`
	Description          string `json:"description"`
	Category             string `json:"category"`
	Active               bool   `json:"active"`
	MaintenanceSatisfied bool   `json:"maintenance_satisfied"`
	Service              string `json:"service,omitempty"`
	RecipeID             string `json:"recipe_id,omitempty"`
}

// KBUpdateFacilities fetches facility details via 'facility list' and saves enriched
// data (description, active, maintenance, service, recipe_id) to the knowledge base.
func KBUpdateFacilities(ctx context.Context, client game.GameClient, kb knowledge.Base) error {
	if kb == nil {
		return fmt.Errorf("knowledge base not configured (use --db-path)")
	}

	state := client.GetState()
	if !state.Doc {
		return fmt.Errorf("must be docked at a station")
	}

	// Call facility list
	if err := client.RawCommand(ctx, "facility", map[string]any{"action": "list"}); err != nil {
		return fmt.Errorf("facility list failed: %w", err)
	}
	settle(ctx, game.SleepQuick)

	rawJSON := client.GetRawJSON("_last")
	if rawJSON == nil {
		return fmt.Errorf("no facility list data in response")
	}

	if up, ok := kb.(publicFacilityStore); ok {
		n, pruned, perr := upsertPublicFromFacilityList(ctx, up, rawJSON, int(currentTick(state)))
		switch {
		case perr != nil:
			fmt.Printf("public facility capture failed: %v\n", perr)
		default:
			if n > 0 {
				fmt.Printf("Captured %d public facilities\n", n)
			}
			// Always report a prune: it is the one destructive thing this
			// capture does, so it should never happen silently.
			if pruned > 0 {
				fmt.Printf("Pruned %d public facilities no longer listed at this station\n", pruned)
			}
		}
	}

	// Our OWN faction's lines, from the same reply. Nothing else writes
	// faction_facilities on a schedule: `capture_faction` is a different path
	// (assets.db) that touches no facilities, and pkg/faction.Collector runs
	// only from play_as, kb_update and faction-dashboard. Before this, we could
	// see every other faction's public factories live and none of our own.
	if fs, ok := kb.(factionFacilityStore); ok {
		factionID := ""
		if state != nil {
			factionID = state.Player.FactionID
		}
		if n, ferr := upsertFactionFromFacilityList(ctx, fs, rawJSON, factionID); ferr != nil {
			fmt.Printf("faction facility capture failed: %v\n", ferr)
		} else if n > 0 {
			fmt.Printf("Captured %d faction facilities\n", n)
		}
	}

	var resp struct {
		BaseID            string           `json:"base_id"`
		StationFacilities []facilityDetail `json:"station_facilities"`
		PlayerFacilities  []facilityDetail `json:"player_facilities"`
		FactionFacilities []facilityDetail `json:"faction_facilities"`
	}
	if err := json.Unmarshal(rawJSON, &resp); err != nil {
		return fmt.Errorf("failed to parse facility list: %w", err)
	}

	if resp.BaseID == "" {
		return fmt.Errorf("no base_id in facility list response")
	}

	// Merge all facility lists
	var allFacilities []facilityDetail
	allFacilities = append(allFacilities, resp.StationFacilities...)
	allFacilities = append(allFacilities, resp.PlayerFacilities...)
	allFacilities = append(allFacilities, resp.FactionFacilities...)

	// Load existing base from KB, update facilities
	base, err := kb.GetBase(ctx, resp.BaseID)
	if err != nil || base == nil {
		return fmt.Errorf("base %s not found in KB (run update_station first)", resp.BaseID)
	}

	// Build enriched facility list
	var facilities []knowledge.Facility
	for _, f := range allFacilities {
		facility := knowledge.Facility{
			ID:                   f.Type,
			InstanceID:           f.FacilityID,
			Name:                 f.Name,
			Description:          f.Description,
			Category:             f.Category,
			Active:               f.Active,
			MaintenanceSatisfied: f.MaintenanceSatisfied,
			Service:              f.Service,
			RecipeID:             f.RecipeID,
			LastUpdated:          currentTick(state),
		}
		facilities = append(facilities, facility)
	}

	base.Facilities = facilities
	base.LastUpdatedTick = currentTick(state)

	if err := kb.RememberBase(ctx, *base); err != nil {
		return fmt.Errorf("failed to save base with facilities: %w", err)
	}

	fmt.Printf("Saved %d facilities for %s\n", len(facilities), base.Name)
	return nil
}

// KBUpdateMissions fetches the mission board at the current station and
// upserts each keyable entry into the KB mission catalog. Procedural
// missions (no template_id) are keyed by a synthetic id (mission_id with the
// ~<hash> suffix stripped) and captured; only entries with neither a
// template_id nor a mission_id are skipped. Ported from play_as so the
// worker fleet's hourly kb_update captures mission boards fleet-wide.
func KBUpdateMissions(ctx context.Context, client game.GameClient, kb knowledge.Base) error {
	if kb == nil {
		return fmt.Errorf("knowledge base not configured (use --db-path)")
	}

	state := client.GetState()
	if !state.Doc {
		return fmt.Errorf("must be docked at a station")
	}

	if err := client.GetMissions(ctx); err != nil {
		return fmt.Errorf("get_missions: %w", err)
	}
	settle(ctx, game.SleepQuick)

	raw := client.GetRawJSON("missions")
	if len(raw) == 0 {
		return fmt.Errorf("get_missions returned no data")
	}

	var resp serverapi.GetMissionsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("parse get_missions response: %w", err)
	}

	baseID := resp.BaseID
	if baseID == "" {
		baseID = state.CurrentPOI
	}
	systemID := state.System.ID
	tick := currentTick(state)

	var inserted, unchanged, changed, skipped int
	for _, entry := range resp.Missions {
		id, _ := knowledge.MissionCatalogID(entry)
		if id == "" {
			skipped++
			continue
		}
		res, err := kb.UpsertMissionTemplate(ctx, entry, baseID, systemID, tick)
		if err != nil {
			fmt.Printf("Warning: upsert %s: %v\n", entry.MissionID, err)
			continue
		}
		switch {
		case res.Inserted:
			inserted++
		case len(res.Diffs) > 0:
			changed++
			for _, d := range res.Diffs {
				fmt.Printf("mission template %s changed at %s: %s: %q -> %q\n",
					id, baseID, d.Field, d.OldValue, d.NewValue)
			}
		default:
			unchanged++
		}
	}

	fmt.Printf("update_missions: %d new, %d unchanged, %d changed, %d unkeyed skipped\n",
		inserted, unchanged, changed, skipped)
	return nil
}

// KBUpdateAll runs update_system, update_poi, and (if docked) update_station,
// update_facilities, and update_missions. detectedBy records which agent
// observed the system/POI data (provenance).
// mc is optional: when non-nil, the market snapshot is written via the collector.
func KBUpdateAll(ctx context.Context, client game.GameClient, kb knowledge.Base, mc *market.Collector, detectedBy string) error {
	if kb == nil {
		return fmt.Errorf("knowledge base not configured (use --db-path)")
	}

	if err := KBUpdateSystem(ctx, client, kb, detectedBy); err != nil {
		fmt.Printf("Warning: update_system: %v\n", err)
	}
	if err := KBUpdatePOI(ctx, client, kb, detectedBy); err != nil {
		fmt.Printf("Warning: update_poi: %v\n", err)
	}

	state := client.GetState()
	if state.Doc {
		if err := KBUpdateStation(ctx, client, kb, mc, "worker"); err != nil {
			fmt.Printf("Warning: update_station: %v\n", err)
		}
		if err := KBUpdateFacilities(ctx, client, kb); err != nil {
			fmt.Printf("Warning: update_facilities: %v\n", err)
		}
		if err := KBUpdateMissions(ctx, client, kb); err != nil {
			fmt.Printf("Warning: update_missions: %v\n", err)
		}
	} else {
		fmt.Println("(Not docked — skipping station/facilities update)")
	}

	return nil
}

// CaptureMarket persists the full source-classified market data from the
// client's most recent (full, no-item_id) view_market response: buy-order demand
// into the demand tables and sell-order supply into the supply tables, each
// replacing the station's entire order set. Best-effort: silently no-ops when
// the KB is absent, there is no market data, or the player is not at a station.
// A single freshness gate (keyed on the demand ledger) guards both sides, since
// they come from the same read.
func CaptureMarket(ctx context.Context, client game.GameClient, kb knowledge.Base) {
	if kb == nil {
		return
	}
	sqlite, ok := kb.(*knowledge.SQLiteKB)
	if !ok {
		return
	}
	state := client.GetState()
	if state == nil {
		return
	}
	now := time.Now()
	raw := client.GetRawJSON("market")
	if !market.ReplyIsLocal(raw, state.Player.DockedAtBase) {
		return // another station's book (view_market base_id), not this one's
	}
	buyOrders := parseStationBuyOrders(raw, state.CurrentPOI, state.CurrentSystem, now)
	sellOrders := parseStationSellOrders(raw, state.CurrentPOI, state.CurrentSystem, now)
	if len(buyOrders) == 0 && len(sellOrders) == 0 {
		return
	}
	// Skip all writes if this station's market was captured recently (possibly by
	// another agent) — avoids redundant work across many agents sharing a station.
	if last, ok, err := sqlite.LatestDemandCapture(ctx, state.CurrentPOI); err == nil && ok && isFresh(last, now, demandFreshness) {
		return
	}
	_ = sqlite.ReplaceStationBuyOrders(ctx, state.CurrentPOI, buyOrders)
	_ = sqlite.RecordDemandHistory(ctx, aggregateDemandHistory(buyOrders, now, demandHistoryBucket))
	_ = sqlite.ReplaceStationSellOrders(ctx, state.CurrentPOI, sellOrders)
	_ = sqlite.RecordSupplyHistory(ctx, aggregateSupplyHistory(sellOrders, now, demandHistoryBucket))
}

// wormholeExpiryAt turns a relative wormhole lifetime into an absolute UTC
// timestamp, so the value survives being written down. "12h" means nothing a
// day later; a timestamp still does.
//
// The server's own units are coarse (a bare "12h" for a hole that may have
// 12h59m left), so the result is an UNDER-estimate of the true expiry: it
// errs toward the hole closing sooner than it will, which is the safe
// direction for anything planning a trip through one.
//
// time.ParseDuration handles h/m/s but NOT days, and the server is free to say
// "2d", so a leading day count is peeled off first.
func wormholeExpiryAt(now time.Time, in string) (string, bool) {
	rest := strings.TrimSpace(in)
	if rest == "" {
		return "", false
	}
	var total time.Duration
	if i := strings.IndexByte(rest, 'd'); i >= 0 {
		days, err := strconv.Atoi(rest[:i])
		if err != nil {
			return "", false
		}
		total += time.Duration(days) * 24 * time.Hour
		rest = rest[i+1:]
	}
	if rest != "" {
		d, err := time.ParseDuration(rest)
		if err != nil {
			return "", false
		}
		total += d
	}
	if total <= 0 {
		return "", false
	}
	return now.Add(total).Format(time.RFC3339), true
}

// wormholePrediction pulls the two figures out of a get_poi prediction hint,
// which arrives as prose:
//
//	"Wormhole path unknown. Requires wormhole_navigation skill
//	 (current prediction power: 12, needed: 39)."
//
// Both are returned because both are worth knowing, but they belong to
// different things: needed is a property of the hole, power is a property of
// the agent that asked. Only needed is stored on the POI.
//
// The open question the capture exists to answer is whether needed is constant
// per hole, or scales with how far the hole reaches -- whether a longer jump
// demands more skill. Neither is answerable without recording it first.
func wormholePrediction(hint string) (power, needed int, ok bool) {
	m := wormholePredictionRe.FindStringSubmatch(hint)
	if m == nil {
		return 0, 0, false
	}
	p, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil {
		return 0, 0, false
	}
	return p, n, true
}

var wormholePredictionRe = regexp.MustCompile(`(?i)prediction power:\s*(\d+),\s*needed:\s*(\d+)`)

// liveLaneList reports whether raw, the last get_system reply, describes the
// system id/name and includes a "connections" list (an empty one counts:
// a Pathfinder-only system has none). Anything else is not authoritative.
func liveLaneList(raw []byte, id, name string) bool {
	if len(raw) == 0 {
		return false
	}
	var r struct {
		Result *struct {
			System *struct {
				ID          string           `json:"id"`
				Name        string           `json:"name"`
				Connections *json.RawMessage `json:"connections"`
			} `json:"system"`
		} `json:"result"`
		System *struct {
			ID          string           `json:"id"`
			Name        string           `json:"name"`
			Connections *json.RawMessage `json:"connections"`
		} `json:"system"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return false
	}
	sys := r.System
	if sys == nil && r.Result != nil {
		sys = r.Result.System
	}
	if sys == nil || sys.Connections == nil {
		return false
	}
	return (sys.ID != "" && sys.ID == id) || (sys.ID == "" && sys.Name != "" && sys.Name == name)
}
