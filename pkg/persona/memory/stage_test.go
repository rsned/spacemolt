package memory

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestStageOutcomeDeterministic(t *testing.T) {
	w := DefaultStageWeights()
	want := StageOutcome("pirate-2", "trader-1", "2026-03-04", w)
	for range 20 {
		if got := StageOutcome("pirate-2", "trader-1", "2026-03-04", w); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestStageOutcomeSingleWeight(t *testing.T) {
	cases := []struct {
		w    StageWeights
		want []Kind
	}{
		{StageWeights{1, 0, 0}, []Kind{TollPaid}},
		{StageWeights{0, 1, 0}, []Kind{TollRefused}},
		{StageWeights{0, 0, 1}, []Kind{TollRefused, FiredOn}},
		{StageWeights{0, 0, 0}, nil},
	}
	for _, c := range cases {
		for i := range 30 {
			day := fmt.Sprintf("2026-01-%02d", i+1)
			if got := StageOutcome("pirate-2", "trader-1", day, c.w); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("%v day %s: got %v, want %v", c.w, day, got, c.want)
			}
		}
	}
}

func TestStageOutcomeSpread(t *testing.T) {
	counts := map[string]int{}
	for d := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); d.Year() == 2026; d = d.AddDate(0, 0, 1) {
		counts[fmt.Sprint(StageOutcome("pirate-2", "trader-1", d.Format("2006-01-02"), DefaultStageWeights()))]++
	}
	paid, refused, fired := counts["[toll_paid]"], counts["[toll_refused]"], counts["[toll_refused fired_on]"]
	if paid == 0 || refused == 0 || fired == 0 {
		t.Fatalf("an outcome never occurs: %v", counts)
	}
	if paid <= refused || paid <= fired {
		t.Errorf("toll_paid not most frequent: %v", counts)
	}
}
