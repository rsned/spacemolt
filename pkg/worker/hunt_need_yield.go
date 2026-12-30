package worker

import (
	"context"
	"math"
	"time"

	"github.com/rsned/spacemolt/pkg/knowledge"
)

// A Station Need is rarely filled at one ground. A hunter kills what the
// ground holds and moves on, so a need for 7 Ion Nodules, dropped one a kill
// by a Voltmanta that turns up 1.6 to a look, takes about five grounds
// (pirate-6 spent 2026-12-27..28 on two of them). Ranking by the first trip
// alone made those needs look as cheap as one for Drift Rays, 10 to a look.

const (
	// huntYieldWindow is how far back sightings count towards a species'
	// numbers at a ground.
	huntYieldWindow = 7 * 24 * time.Hour
	// huntYieldMinLooks is the fewest get_nearby sightings in the window
	// before a species' mean is trusted; with fewer, a need is ranked on its
	// trip alone, as before.
	huntYieldMinLooks = 5
	// huntGroundHopJumps is the jumps between one exhausted ground and the
	// next. pirate-6's Ion Nodule sorties on 2026-12-28 hopped 2 to 16 jumps,
	// 8.75 on average.
	huntGroundHopJumps = 8
)

// huntDropRateKB is the optional KB read for parts per kill. A KB without it
// counts a kill as one part.
type huntDropRateKB interface {
	GetWildlifeDropRates(ctx context.Context, species string) ([]knowledge.WildlifeDropRate, error)
}

var _ huntDropRateKB = (*knowledge.SQLiteKB)(nil)

// huntNeedPartsPerGround is the parts of itemID one ground is expected to
// give: the mean count of a source species at a get_nearby look that saw it,
// over the last huntYieldWindow, times the species' mean drop of itemID per
// carcass. Across species it takes the best, since the hunter goes where the
// best one is. ok is false when no species has huntYieldMinLooks looks.
func huntNeedPartsPerGround(ctx context.Context, nk huntNeedKB, species []string, itemID string, now time.Time) (float64, bool) {
	dk, _ := nk.(huntDropRateKB)
	var best float64
	found := false
	for _, sp := range species {
		sightings, err := nk.GetWildlifeSightings(ctx, sp, huntNeedSightingLimit)
		if err != nil {
			continue
		}
		looks, total := 0, 0
		for _, s := range sightings {
			if s.SurveyPower > 0 || s.POIID == "" || s.ObservedCount <= 0 {
				continue
			}
			at, ok := huntParseUTC(s.ObservedUTC)
			if !ok || now.Sub(at) > huntYieldWindow {
				continue
			}
			looks++
			total += s.ObservedCount
		}
		if looks < huntYieldMinLooks {
			continue
		}
		perGround := float64(total) / float64(looks) * huntPartsPerKill(ctx, dk, sp, itemID)
		if !found || perGround > best {
			best, found = perGround, true
		}
	}
	return best, found
}

// huntPartsPerKill is species' mean drop of itemID per carcass read, or 1
// when there is no drop table or no carcass of it read yet.
func huntPartsPerKill(ctx context.Context, dk huntDropRateKB, species, itemID string) float64 {
	if dk == nil {
		return 1
	}
	rates, err := dk.GetWildlifeDropRates(ctx, species)
	if err != nil {
		return 1
	}
	for _, r := range rates {
		if r.ItemID == itemID && r.Carcasses > 0 && r.MeanPerCarcass > 0 {
			return r.MeanPerCarcass
		}
	}
	return 1
}

// huntNeedSearchJumps is the jumps a need is expected to take: the trip out
// and on to the delivery, plus huntGroundHopJumps for every ground beyond the
// first that wanted parts at perGround a ground call for. perGround <= 0
// means no estimate: the trip alone.
func huntNeedSearchJumps(trip, wanted int, perGround float64) int {
	if wanted <= 0 || perGround <= 0 {
		return trip
	}
	grounds := int(math.Ceil(float64(wanted) / perGround))
	if grounds < 1 {
		grounds = 1
	}
	return trip + (grounds-1)*huntGroundHopJumps
}
