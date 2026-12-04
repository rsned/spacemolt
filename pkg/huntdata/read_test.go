package huntdata

import (
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/huntdecide"
)

func TestReadSortiesGroupsAcrossDayFiles(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 1, 23, 50, 0, 0, pst)
	prov := decision(huntdecide.KindProvision, "s1", 1, start, "reloads_2", "reloads_2", provisionOpts()...)
	tgt := decision(huntdecide.KindTarget, "s1", 2, start.Add(15*time.Minute), "crt_a", "crt_a", targetOpts()...)
	old := decision(huntdecide.KindProvision, "s0", 1, time.Date(2026, 11, 20, 0, 0, 0, 0, pst), "reloads_2", "reloads_2", provisionOpts()...)
	writeRecords(t, dir, "pirate-5", "2026-12-01.jsonl", []Record{
		{Type: "sortie_start", At: start, SortieID: "s1", State: stateWith(0)},
		prov, outcome("s1", 1, start, "provision", map[string]any{"armed": true}), old,
	}, []string{"{not json"})
	writeRecords(t, dir, "pirate-5", "2026-12-02.jsonl", []Record{
		tgt, killOutcome("s1", 2, start.Add(16*time.Minute)),
		{Type: "sortie_end", At: start.Add(20 * time.Minute), SortieID: "s1", Result: "no_quarry", State: stateWith(1)},
	}, nil)

	got, stats, err := ReadSorties(dir, Cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("sorties = %d, want 1", len(got))
	}
	s := got[0]
	if s.ID != "s1" || s.AgentID != "pirate-5" || !s.Ended || s.Result != "no_quarry" || !s.Start.Equal(start) {
		t.Errorf("sortie = %+v", s)
	}
	if len(s.Decisions) != 2 || s.Outcomes[1].Phase != "provision" || s.Outcomes[2].Phase != "target" {
		t.Errorf("decisions %d outcomes %v", len(s.Decisions), s.Outcomes)
	}
	if s.EndState == nil || s.EndState.Sortie.Kills != 1 {
		t.Errorf("end state = %+v", s.EndState)
	}
	if stats.Malformed != 1 || stats.BeforeCutoff != 1 || stats.Files != 2 {
		t.Errorf("stats = %+v", stats)
	}
}

func TestReadSortiesUnendedSortie(t *testing.T) {
	dir := t.TempDir()
	writeRecords(t, dir, "pirate-6", "2026-12-01.jsonl", []Record{
		{Type: "sortie_start", At: day(9, 0), SortieID: "s2", State: stateWith(0)},
		decision(huntdecide.KindProvision, "s2", 1, day(9, 0), "reloads_2", "reloads_2", provisionOpts()...),
	}, nil)
	got, _, err := ReadSorties(dir, Cutoff)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if got[0].Ended || got[0].Result != "" || !got[0].End.IsZero() {
		t.Errorf("sortie = %+v", got[0])
	}
}

func TestReadSortiesOrder(t *testing.T) {
	dir := t.TempDir()
	writeSortie(t, dir, "2026-12-01.jsonl", endedSortie("late", "pirate-5", day(10, 0)))
	writeSortie(t, dir, "2026-12-01.jsonl", endedSortie("early", "pirate-9", day(9, 0)))
	got, _, err := ReadSorties(dir, Cutoff)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if got[0].ID != "early" || got[1].ID != "late" {
		t.Errorf("order = %s, %s", got[0].ID, got[1].ID)
	}
}

func TestReadSortiesKeepsPursuitOutcomesApart(t *testing.T) {
	dir := t.TempDir()
	s := endedSortie("s1", "pirate-5", day(9, 0))
	writeSortie(t, dir, "2026-12-01.jsonl", s)
	writeRecords(t, dir, "pirate-5", "2026-12-01.jsonl", []Record{
		outcome("s1", 0, day(9, 5), "target", map[string]any{"creature_id": "crt_a", "pursuit": true, "killed": true}),
		outcome("s1", 0, day(9, 6), "target", map[string]any{"creature_id": "crt_b", "pursuit": true, "killed": false}),
	}, nil)
	got, _, err := ReadSorties(dir, Cutoff)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if len(got[0].Pursuits) != 2 || len(got[0].Outcomes) != 2 {
		t.Errorf("pursuits %d outcomes %d", len(got[0].Pursuits), len(got[0].Outcomes))
	}
}
