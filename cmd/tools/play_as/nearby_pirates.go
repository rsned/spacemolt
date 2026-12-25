package main

import (
	"fmt"
	"strings"
)

// writePirateTable lists the pirates at the POI in the same shape as the
// repeater table: name, tier, hull/shield, then the full pirate_id, which is
// the only thing attack accepts.
func writePirateTable(b *strings.Builder, count int, pirates []nearbyPirate) {
	if count < len(pirates) {
		count = len(pirates)
	}
	fmt.Fprintf(b, "\nPirates:  %d\n", count)
	for _, p := range pirates {
		tier := p.Tier
		if tier == "" {
			tier = "normal"
		}
		tags := ""
		if p.IsBoss {
			tags += "  BOSS"
		}
		if p.Status != "" && p.Status != "patrolling" {
			tags += "  " + p.Status
		}
		fmt.Fprintf(b, "  %-18s %-13s hull %d/%d  shield %d/%d  %s%s\n",
			p.Name, tier, p.Hull, p.MaxHull, p.Shield, p.MaxShield, p.PirateID, tags)
	}
}
