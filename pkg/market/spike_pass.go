package market

import (
	"context"
	"fmt"
	"io"
	"sort"
	"time"
)

const (
	spikeDayFmt      = "2006-01-02"
	spikeHistoryDays = 7
)

// SpikePass runs one spike-detection cycle: current station bids against the
// trailing daily-max history, holdings lookup, persistence and alert output.
// The history read is cached per UTC day.
type SpikePass struct {
	AssetsPath string
	Opts       SpikeOptions
	AlertLog   io.Writer
	Now        func() time.Time

	hist    map[string][]DailyMax
	histDay string
	// loadHist reads daily maxima; tests override it. Defaults to c.DailyMaxBids.
	loadHist func(ctx context.Context, items []string, from, to string) (map[string][]DailyMax, error)
}

// Run executes the pass. If holdings cannot be loaded it returns the error
// without recording anything, so no alert claims "holds 0".
func (p *SpikePass) Run(ctx context.Context, c *Collector) ([]SpikeAlert, error) {
	now := time.Now()
	if p.Now != nil {
		now = p.Now()
	}
	now = now.UTC()
	today := now.Format(spikeDayFmt)

	bids, err := c.CurrentStationBids(ctx, p.Opts.MinPrice)
	if err != nil {
		return nil, err
	}
	items := distinctSorted(len(bids), func(i int) string { return bids[i].ItemID })

	if p.histDay != today || p.hist == nil {
		load := p.loadHist
		if load == nil {
			load = c.DailyMaxBids
		}
		from := now.AddDate(0, 0, -spikeHistoryDays).Format(spikeDayFmt)
		h, herr := load(ctx, items, from, today)
		if herr != nil {
			return nil, herr
		}
		p.hist, p.histDay = h, today
	}

	spikes := DetectSpikes(bids, p.hist, today, p.Opts)

	hold := map[string]SpikeHoldings{}
	if len(spikes) > 0 {
		spikeItems := distinctSorted(len(spikes), func(i int) string { return spikes[i].ItemID })
		hold, err = LoadSpikeHoldings(ctx, p.AssetsPath, spikeItems)
		if err != nil {
			return nil, fmt.Errorf("spike holdings: %w", err)
		}
	}

	alerts, err := c.RecordSpikes(ctx, spikes, hold, p.Opts, now)
	if err != nil {
		return nil, err
	}
	if p.AlertLog != nil {
		for _, a := range alerts {
			if _, err := io.WriteString(p.AlertLog, a.Line+"\n"); err != nil {
				return alerts, fmt.Errorf("write alert log: %w", err)
			}
		}
	}
	return alerts, nil
}

func distinctSorted(n int, at func(int) string) []string {
	seen := make(map[string]bool, n)
	var out []string
	for i := range n {
		if s := at(i); !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
