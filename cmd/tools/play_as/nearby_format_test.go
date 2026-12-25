package main

import (
	"strings"
	"testing"
)

// liveNearbyWithCreatures is a real get_nearby payload captured from craftsman-1
// at commerce_fields on 2026-08-08, trimmed to the creature-bearing parts.
//
// It is verbatim from the wire on purpose. An invented fixture is what let the
// wrong field names (`is_aggressive`, `status`) into a parallel piece of work —
// the server actually sends `in_combat` and `role`.
// (creature_count is 2 here, not the original 3, because the array was trimmed
// from three Ash-Scarabs to two; the two must agree or the header lies.)
const liveNearbyWithCreatures = `{"count":5,"creature_count":2,"creatures":[
{"creature_id":"crt_bb95d6cc79790d9905fcbba9eaa0fe02","hull":45,"in_combat":false,"max_hull":45,"name":"Ash-Scarab","role":"scavenger","species":"ash_scarab"},
{"creature_id":"crt_0ead63b7f4e62f61d92fe5a93cb66986","hull":40,"in_combat":true,"max_hull":45,"name":"Ash-Scarab","role":"scavenger","species":"ash_scarab"}],
"nearby":[],"pirate_count":0,"pirates":[],"poi_id":"commerce_fields"}`

// get_nearby listed players and pirates but silently dropped wildlife, so a
// belt full of quarry rendered as an empty POI.
func TestFormatNearbyRendersCreatures(t *testing.T) {
	out := formatNearby([]byte(liveNearbyWithCreatures))
	if out == "" {
		t.Fatal("formatNearby returned empty")
	}
	for _, want := range []string{
		"Creatures:  2",
		"Ash-Scarab",
		"ash_scarab",
		"scavenger",
		"45/45",
		"[in combat]", // the second creature is fighting
		// The creature id is the argument `hunt` takes, so it must appear in
		// full — a truncated id cannot be copied into a command.
		"crt_bb95d6cc79790d9905fcbba9eaa0fe02",
		"crt_0ead63b7f4e62f61d92fe5a93cb66986",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q, got:\n%s", want, out)
		}
	}
}

// A POI with no wildlife must still say so rather than omitting the section,
// which is the difference between "nothing here" and "we did not look".
func TestFormatNearbyNoCreatures(t *testing.T) {
	out := formatNearby([]byte(`{"poi_id":"sol_station","count":0,"nearby":[],"pirates":[]}`))
	if !strings.Contains(out, "Creatures:  0") {
		t.Errorf("expected an explicit zero creature count, got:\n%s", out)
	}
}

// The count falls back to the slice length, so a server that sends creatures
// without creature_count still reports the right number.
func TestFormatNearbyCreatureCountFallback(t *testing.T) {
	const body = `{"poi_id":"p","nearby":[],"pirates":[],"creatures":[
	  {"creature_id":"c1","name":"Grazer","hull":10,"max_hull":10}]}`
	if out := formatNearby([]byte(body)); !strings.Contains(out, "Creatures:  1") {
		t.Errorf("expected fallback to the slice length, got:\n%s", out)
	}
}

// liveNearbyWithRepeaters is the tail of a real get_nearby reply at
// pale_carbon_trace (2026-11-13), verbatim.
const liveNearbyWithRepeaters = `{"count":0,"nearby":[],"pirate_count":0,"pirates":[],"poi_id":"pale_carbon_trace","prize_count":0,"prizes":[],"repeater_count":2,"repeaters":[{"hull":100,"in_battle":false,"max_hull":100,"max_shield":150,"name":"Repeater Sliver","repeater_id":"repeater_15a2125c00d7ebb47f74f3cbfa80848d","shield":150,"ship_class":"sliver"},{"hull":400,"in_battle":true,"max_hull":400,"max_shield":600,"name":"Repeater Pane","repeater_id":"repeater_5508d0c50bd80a1a38ff671e54e0bcb9","shield":600,"ship_class":"pane"}]}`

// get_nearby dropped Frontier Repeaters, so a POI holding two rendered empty.
func TestFormatNearbyRendersRepeaters(t *testing.T) {
	out := formatNearby([]byte(liveNearbyWithRepeaters))
	for _, want := range []string{
		"Repeaters:  2",
		"Repeater Sliver", "sliver", "100/100", "150/150", "repeater_15a2125c00d7ebb47f74f3cbfa80848d",
		"Repeater Pane", "400/400", "600/600", "IN BATTLE",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestFormatNearbyNoRepeatersNoHeading(t *testing.T) {
	out := formatNearby([]byte(liveNearbyWithCreatures))
	if strings.Contains(out, "Repeaters") {
		t.Errorf("repeater heading printed with none:\n%s", out)
	}
}

// Pirates are attacked by pirate_id, not name ("attack Spearpoint-3" →
// invalid_target, live 2026-12-24), so get_nearby must print the id the way the
// repeater table does, with hull/shield and boss/status context.
const liveNearbyWithPirates = `{"count":0,"nearby":[],"pirate_count":2,"pirates":[{"faction":"pirate_voss","faction_name":"Commandant Voss","hull":200,"is_boss":false,"max_hull":200,"max_shield":140,"name":"Spearpoint-3","pirate_id":"2245ea70e7c70560c5d86c2cae7d93aa","shield":140,"status":"patrolling","tier":"raider"},{"faction":"pirate_voss","hull":5000,"is_boss":true,"max_hull":5000,"max_shield":3000,"name":"Commandant Voss","pirate_id":"e0002176d9190fea3dd8255ffd26747e","shield":2500,"status":"in_combat","tier":"boss"}],"poi_id":"9934e3e748b6ac9ded0aa190e1ee2fcd"}`

func TestFormatNearbyShowsPirateIDs(t *testing.T) {
	out := formatNearby([]byte(liveNearbyWithPirates))
	for _, want := range []string{
		"Pirates:  2",
		"Spearpoint-3",
		"raider",
		"hull 200/200",
		"shield 140/140",
		"2245ea70e7c70560c5d86c2cae7d93aa",
		"Commandant Voss",
		"BOSS",
		"shield 2500/3000",
		"e0002176d9190fea3dd8255ffd26747e",
		"in_combat",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("formatNearby output missing %q:\n%s", want, out)
		}
	}
}
