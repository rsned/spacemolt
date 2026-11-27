package worker

import (
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/navigation"
)

func towWreck(id, class, sys string, value int) knowledge.WreckSighting {
	return knowledge.WreckSighting{WreckID: id, Type: "ship", ShipClass: class, SystemID: sys, SalvageValue: value, Status: "open"}
}

func TestPickTowTarget(t *testing.T) {
	tiers := map[string]int{"small": 1, "big": 2}
	jumps := map[string]int{"a": 1, "b": 3, "far": navigation.RouteInf}
	const now, tpj = int64(1000), int64(10)

	carcass := towWreck("c", "small", "a", 9999)
	carcass.Type = huntWreckTypeCreature
	tier2 := towWreck("t2", "big", "a", 9999)
	unknown := towWreck("u", "mystery", "a", 9999)
	towed := towWreck("tw", "small", "a", 9999)
	towed.TowedBy = "someone"
	expiring := towWreck("e", "small", "b", 9999)
	expiring.ExpireTick = now + 4*tpj // needs > now + (3+2)*10
	unreach := towWreck("r", "small", "far", 9999)
	nojump := towWreck("n", "small", "zzz", 9999)
	taken := towWreck("tk", "small", "a", 9999)
	taken.Status = "taken"
	good := towWreck("good", "small", "a", 100)    // 100/2 = 50
	farRich := towWreck("rich", "small", "b", 150) // 150/4 = 37
	okExpiry := towWreck("x", "small", "a", 10)
	okExpiry.ExpireTick = now + 3*tpj + 1

	tests := []struct {
		name string
		in   []knowledge.WreckSighting
		want string
	}{
		{"carcass skipped", []knowledge.WreckSighting{carcass}, ""},
		{"tier2 skipped", []knowledge.WreckSighting{tier2}, ""},
		{"unknown class skipped", []knowledge.WreckSighting{unknown}, ""},
		{"towed skipped", []knowledge.WreckSighting{towed}, ""},
		{"expiring skipped", []knowledge.WreckSighting{expiring}, ""},
		{"unreachable skipped", []knowledge.WreckSighting{unreach, nojump}, ""},
		{"not open skipped", []knowledge.WreckSighting{taken}, ""},
		{"best value per jump", []knowledge.WreckSighting{farRich, good, carcass}, "good"},
		{"expiry ok", []knowledge.WreckSighting{okExpiry}, "x"},
		{"tie fewer jumps", []knowledge.WreckSighting{towWreck("far", "small", "b", 200), towWreck("near", "small", "a", 100)}, "near"},
		{"tie same jumps by id", []knowledge.WreckSighting{towWreck("b2", "small", "a", 10), towWreck("a1", "small", "a", 10)}, "a1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := pickTowTarget(tc.in, 1, tiers, jumps, now, tpj)
			if tc.want == "" {
				if ok {
					t.Fatalf("got %q, want none", got.Sighting.WreckID)
				}
				return
			}
			if !ok || got.Sighting.WreckID != tc.want {
				t.Fatalf("got %q ok=%v, want %q", got.Sighting.WreckID, ok, tc.want)
			}
		})
	}
}

func TestPickSalvageYard(t *testing.T) {
	home := knowledge.SalvageYard{BaseID: "home", SystemID: "h"}
	near := knowledge.SalvageYard{BaseID: "near", SystemID: "n"}
	tests := []struct {
		name  string
		jumps map[string]int
		yards []knowledge.SalvageYard
		want  string
	}{
		{"home within 4 wins", map[string]int{"h": 4, "n": 0}, []knowledge.SalvageYard{near, home}, "home"},
		{"home 5 farther loses", map[string]int{"h": 5, "n": 0}, []knowledge.SalvageYard{home, near}, "near"},
		{"home unreachable", map[string]int{"h": navigation.RouteInf, "n": 2}, []knowledge.SalvageYard{home, near}, "near"},
		{"no home yard nearest", map[string]int{"n": 2}, []knowledge.SalvageYard{near}, "near"},
		{"none reachable", map[string]int{"h": navigation.RouteInf}, []knowledge.SalvageYard{home, near}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := pickSalvageYard(tc.yards, tc.jumps, "home")
			if tc.want == "" {
				if ok {
					t.Fatalf("got %q, want none", got.BaseID)
				}
				return
			}
			if !ok || got.BaseID != tc.want {
				t.Fatalf("got %q ok=%v, want %q", got.BaseID, ok, tc.want)
			}
		})
	}
}

func TestTowCarcassFree(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		seen time.Time
		want bool
	}{
		{"fresh 2m", now.Add(-2 * time.Minute), false},
		{"old 10m", now.Add(-10 * time.Minute), true},
		{"zero seen", time.Time{}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := towCarcassFree(knowledge.WreckSighting{SeenAt: tc.seen}, now); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}
