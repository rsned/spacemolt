package market

import (
	"cmp"
	"slices"
	"time"
)

// OperatorAgent is the agent whose station-manager bids the spike watch reads.
const OperatorAgent = "craftsman-1"

const (
	spikeDayLayout     = "2006-01-02"
	blockerRatio       = 50.0
	blockerMaxDepth    = 2.0
	noBaselineMultiple = 10.0
	rampSteps          = 4
	rampMinRises       = 3
	rampMinStations    = 2
)

// StationBid is the top station-manager buy level for an item at a station.
type StationBid struct {
	ItemID, StationID string
	Price, Depth      float64
}

// DailyMax is the highest bid seen for an item on a calendar day ("2006-01-02").
type DailyMax struct {
	Day   string
	Price float64
}

// SpikeOptions tunes detection. MinValue is carried for callers that gate on
// order value; DetectSpikes itself does not use it.
type SpikeOptions struct {
	Ratio, MinPrice, MinValue float64
}

// DefaultSpikeOptions returns the standard thresholds.
func DefaultSpikeOptions() SpikeOptions {
	return SpikeOptions{Ratio: 5, MinPrice: 1000, MinValue: 500000}
}

// Spike is a bid that stands far above the item's recent history.
type Spike struct {
	ItemID, StationID, Kind     string  // Kind: "blocker" | "ramp" | "shortage"
	Bid, Depth, Baseline, Ratio float64 // Ratio is 0 when Baseline == 0
}

// Baseline is the median of the daily maxima in the 7 days before today
// (today excluded); 0 when there are none.
func Baseline(history []DailyMax, today string) float64 {
	t, err := time.Parse(spikeDayLayout, today)
	if err != nil {
		return 0
	}
	lo := t.AddDate(0, 0, -7).Format(spikeDayLayout)
	hi := t.AddDate(0, 0, -1).Format(spikeDayLayout)
	var vals []float64
	for _, d := range history {
		if d.Day >= lo && d.Day <= hi {
			vals = append(vals, d.Price)
		}
	}
	if len(vals) == 0 {
		return 0
	}
	slices.Sort(vals)
	n := len(vals)
	if n%2 == 1 {
		return vals[n/2]
	}
	return (vals[n/2-1] + vals[n/2]) / 2
}

// DetectSpikes returns qualifying spikes ordered by item, then station.
func DetectSpikes(bids []StationBid, history map[string][]DailyMax, today string, o SpikeOptions) []Spike {
	byItem := map[string][]StationBid{}
	for _, b := range bids {
		byItem[b.ItemID] = append(byItem[b.ItemID], b)
	}
	var out []Spike
	for item, ibids := range byItem {
		hist := history[item]
		base := Baseline(hist, today)
		var qual []Spike
		for _, b := range ibids {
			if b.Price < o.MinPrice {
				continue
			}
			s := Spike{ItemID: item, StationID: b.StationID, Bid: b.Price, Depth: b.Depth, Baseline: base}
			if base > 0 {
				s.Ratio = b.Price / base
				if s.Ratio < o.Ratio {
					continue
				}
			} else if b.Price < noBaselineMultiple*o.MinPrice {
				continue
			}
			qual = append(qual, s)
		}
		if len(qual) == 0 {
			continue
		}
		ramp := len(qual) >= rampMinStations && isRamp(hist, today, qual)
		for i := range qual {
			s := &qual[i]
			switch {
			case ramp:
				s.Kind = "ramp"
			case len(qual) == 1 && (base == 0 || s.Ratio >= blockerRatio) && s.Depth <= blockerMaxDepth:
				s.Kind = "blocker"
			default:
				s.Kind = "shortage"
			}
		}
		out = append(out, qual...)
	}
	slices.SortFunc(out, func(a, b Spike) int {
		if c := cmp.Compare(a.ItemID, b.ItemID); c != 0 {
			return c
		}
		return cmp.Compare(a.StationID, b.StationID)
	})
	return out
}

// isRamp reports whether the item's daily maxima over the four days before
// today, followed by today's top qualifying bid, rose on at least 3 of 4 steps.
func isRamp(hist []DailyMax, today string, qual []Spike) bool {
	t, err := time.Parse(spikeDayLayout, today)
	if err != nil {
		return false
	}
	byDay := map[string]float64{}
	for _, d := range hist {
		byDay[d.Day] = d.Price
	}
	series := make([]float64, 0, rampSteps+1)
	for i := rampSteps; i >= 1; i-- {
		series = append(series, byDay[t.AddDate(0, 0, -i).Format(spikeDayLayout)])
	}
	top := 0.0
	for _, s := range qual {
		top = max(top, s.Bid)
	}
	series = append(series, top)
	rises := 0
	for i := 1; i < len(series); i++ {
		if series[i] > series[i-1] {
			rises++
		}
	}
	return rises >= rampMinRises
}
