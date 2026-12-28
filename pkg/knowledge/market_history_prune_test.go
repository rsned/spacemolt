package knowledge

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

func TestPruneMarketHistory(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()

	old := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	var demand []DemandHistorySample
	var supply []SupplyHistorySample
	for _, at := range []time.Time{old, recent} {
		demand = append(demand, DemandHistorySample{StationID: "stn1", ItemID: "iron_ore", BucketAt: at, CapturedAt: at, BestPrice: 5})
		supply = append(supply, SupplyHistorySample{StationID: "stn1", ItemID: "iron_ore", BucketAt: at, CapturedAt: at, BestPrice: 6})
	}
	if err := kb.RecordDemandHistory(ctx, demand); err != nil {
		t.Fatalf("RecordDemandHistory: %v", err)
	}
	if err := kb.RecordSupplyHistory(ctx, supply); err != nil {
		t.Fatalf("RecordSupplyHistory: %v", err)
	}

	cutoff := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	d, s, err := kb.PruneMarketHistory(ctx, cutoff)
	if err != nil {
		t.Fatalf("PruneMarketHistory: %v", err)
	}
	if d != 1 || s != 1 {
		t.Fatalf("deleted demand=%d supply=%d, want 1 and 1", d, s)
	}

	gotD, err := kb.LoadDemandHistory(ctx, "iron_ore", "", 0)
	if err != nil {
		t.Fatalf("LoadDemandHistory: %v", err)
	}
	gotS, err := kb.LoadSupplyHistory(ctx, "iron_ore", "", 0)
	if err != nil {
		t.Fatalf("LoadSupplyHistory: %v", err)
	}
	if len(gotD) != 1 || !gotD[0].BucketAt.Equal(recent) || len(gotS) != 1 || !gotS[0].BucketAt.Equal(recent) {
		t.Fatalf("kept demand=%v supply=%v, want only the %s bucket", gotD, gotS, recent)
	}

	// Idempotent at the same cutoff.
	if d, s, err = kb.PruneMarketHistory(ctx, cutoff); err != nil || d != 0 || s != 0 {
		t.Fatalf("second prune = (%d, %d, %v), want (0, 0, nil)", d, s, err)
	}
}

// More expired rows than one delete batch: every batch must be applied and
// rows inside the retention window left alone.
func TestPruneMarketHistoryManyBatches(t *testing.T) {
	kb := newTestKB(t)
	ctx := context.Background()

	historyPruneBatchPause = 0
	t.Cleanup(func() { historyPruneBatchPause = game.SleepQuick })

	const expired = 2*historyPruneBatchSize + 37
	old := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	demand := []DemandHistorySample{{StationID: "keep", ItemID: "iron_ore", BucketAt: recent, CapturedAt: recent, BestPrice: 5}}
	for i := range expired {
		demand = append(demand, DemandHistorySample{StationID: fmt.Sprintf("stn%d", i), ItemID: "iron_ore", BucketAt: old, CapturedAt: old, BestPrice: 5})
	}
	if err := kb.RecordDemandHistory(ctx, demand); err != nil {
		t.Fatalf("RecordDemandHistory: %v", err)
	}

	cutoff := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	d, s, err := kb.PruneMarketHistory(ctx, cutoff)
	if err != nil {
		t.Fatalf("PruneMarketHistory: %v", err)
	}
	if d != expired || s != 0 {
		t.Fatalf("deleted demand=%d supply=%d, want %d and 0", d, s, expired)
	}
	got, err := kb.LoadDemandHistory(ctx, "iron_ore", "", 0)
	if err != nil {
		t.Fatalf("LoadDemandHistory: %v", err)
	}
	if len(got) != 1 || !got[0].BucketAt.Equal(recent) {
		t.Fatalf("kept %d rows, want only the %s bucket", len(got), recent)
	}
}
