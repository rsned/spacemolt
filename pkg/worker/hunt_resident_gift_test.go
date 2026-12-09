package worker

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Docked where one of our marketbots lives, a hunter gifts its banked parts
// to that marketbot, so they reach the haul network from any station.
func TestHuntBankSurplusGiftsToTheLocalMarketbot(t *testing.T) {
	t.Parallel()
	f := &bankFake{
		state:   bankDockedAt("elsewhere", map[string]float64{"drifter_hide": 20}),
		storage: map[string]int{"grazer_horn": 30, "iron_ore": 500},
	}
	deps := bankDeps(t, f)
	deps.ResidentAt = func(poi string) string {
		if poi == "elsewhere" {
			return "marketbot_x"
		}
		return ""
	}
	if err := huntBankSurplus(context.Background(), deps, nil, nil); err != nil {
		t.Fatalf("huntBankSurplus: %v", err)
	}
	if len(f.gifts) != 2 {
		t.Fatalf("gifts = %v, want drifter_hide and grazer_horn", f.gifts)
	}
	for _, g := range f.gifts {
		if g["recipient"] != "user:marketbot_x" || g["source"] != "storage" {
			t.Errorf("gift = %v, want to user:marketbot_x from storage", g)
		}
	}
	if f.storage["iron_ore"] != 500 {
		t.Errorf("iron_ore = %d, want 500 left alone", f.storage["iron_ore"])
	}
}

// The local marketbot wins over the base collector; Conjunction Junction
// keeps its own recipient.
func TestHuntBankSurplusMarketbotPrecedence(t *testing.T) {
	t.Parallel()
	resident := func(string) string { return "marketbot_x" }

	f := &bankFake{state: bankDockedAt("home_poi", map[string]float64{"drifter_hide": 60})}
	deps := bankDeps(t, f)
	deps.ResidentAt = resident
	if err := huntBankSurplus(context.Background(), deps, nil, nil); err != nil {
		t.Fatalf("huntBankSurplus: %v", err)
	}
	if len(f.gifts) != 1 || f.gifts[0]["recipient"] != "user:marketbot_x" {
		t.Errorf("at the base: gifts = %v, want one to user:marketbot_x", f.gifts)
	}

	f = &bankFake{state: bankDockedAt(haulDumpPOI, map[string]float64{"drifter_hide": 60})}
	deps = bankDeps(t, f)
	deps.ResidentAt = resident
	if err := huntBankSurplus(context.Background(), deps, nil, nil); err != nil {
		t.Fatalf("huntBankSurplus: %v", err)
	}
	if len(f.gifts) != 1 || f.gifts[0]["recipient"] != "user:"+haulDumpRecipient {
		t.Errorf("at CJ: gifts = %v, want one to user:%s", f.gifts, haulDumpRecipient)
	}
}

func TestResidentAtFromStatusFile(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "mb-status.json")
	body := `{"workers":[
	 {"agent_id":"marketbot_b","role":"resident","poi":"st_a","docked":true,"seen":true,"last_seen":"2026-12-05T20:59:00Z"},
	 {"agent_id":"marketbot_a","role":"resident_gas","poi":"st_a","docked":true,"seen":true,"last_seen":"2026-12-05T20:59:00Z"},
	 {"agent_id":"marketbot_c","role":"resident","poi":"st_c","docked":false,"seen":true,"last_seen":"2026-12-05T20:59:00Z"},
	 {"agent_id":"marketbot_d","role":"resident","poi":"st_d","docked":true,"seen":true,"last_seen":"2026-12-05T18:00:00Z"},
	 {"agent_id":"trader-1","role":"haul","poi":"st_e","docked":true,"seen":true,"last_seen":"2026-12-05T20:59:00Z"}]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	at := ResidentAtFromStatus(path, func() time.Time { return now })
	for poi, want := range map[string]string{
		"st_a": "marketbot_a", // two residents: lowest id
		"st_c": "",            // not docked
		"st_d": "",            // stale
		"st_e": "",            // not a resident
		"":     "",
	} {
		if got := at(poi); got != want {
			t.Errorf("ResidentAt(%q) = %q, want %q", poi, got, want)
		}
	}
	if got := ResidentAtFromStatus(filepath.Join(t.TempDir(), "missing.json"), time.Now)("st_a"); got != "" {
		t.Errorf("missing file: got %q, want none", got)
	}
}
