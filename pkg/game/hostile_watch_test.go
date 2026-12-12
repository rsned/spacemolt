package game

import (
	"strings"
	"testing"
	"time"
)

func TestHostileWatch_AlertsOnceThenOnNewPilot(t *testing.T) {
	w := newHostileWatch([]string{"scrg"})
	now := time.Now()
	seen := []ObservedPlayer{
		{PlayerID: "p1", Username: "Late Fee", ShipClass: "shard", FactionTag: "SCRG", InCombat: true},
		{PlayerID: "x", Username: "Bystander", FactionTag: "CRFT"},
	}
	line := w.observe("mebsuta", false, seen, now)
	if !strings.Contains(line, "SCRG in mebsuta") || !strings.Contains(line, "Late Fee (shard, IN COMBAT)") || strings.Contains(line, "Bystander") {
		t.Fatalf("line = %q", line)
	}
	if got := w.observe("mebsuta", false, seen, now.Add(time.Minute)); got != "" {
		t.Fatalf("repeat alerted: %q", got)
	}
	more := append(seen, ObservedPlayer{PlayerID: "p2", Username: "Overdraft", FactionTag: "SCRG"})
	if got := w.observe("mebsuta", false, more, now.Add(2*time.Minute)); !strings.Contains(got, "Overdraft") {
		t.Fatalf("new pilot not alerted: %q", got)
	}
	if got := w.observe("mebsuta", false, seen, now.Add(hostileRealert+3*time.Minute)); got == "" {
		t.Fatal("no re-alert after the quiet period")
	}
}

func TestHostileWatch_DockedQuietButLearnsMembers(t *testing.T) {
	w := newHostileWatch(DefaultWatchedFactions)
	now := time.Now()
	if got := w.observe("mebsuta", true, []ObservedPlayer{{PlayerID: "p1", Username: "Late Fee", FactionTag: "SCRG"}}, now); got != "" {
		t.Fatalf("docked alerted: %q", got)
	}
	// A battle sighting carries no tag: the id learned above still matches.
	got := w.observe("antares", false, []ObservedPlayer{{PlayerID: "p1", Username: "Late Fee", InCombat: true}}, now)
	if !strings.Contains(got, "SCRG in antares") || !strings.Contains(got, "1 in combat") {
		t.Fatalf("battle sighting: %q", got)
	}
}

func TestHostileWatch_Disabled(t *testing.T) {
	w := newHostileWatch(nil)
	if got := w.observe("s", false, []ObservedPlayer{{PlayerID: "p", FactionTag: "SCRG"}}, time.Now()); got != "" {
		t.Fatalf("disabled watch alerted: %q", got)
	}
}
