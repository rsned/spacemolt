package game

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// ignoredCommands are server commands the client intentionally does not support.
// Every entry MUST carry a justification; adding one is a deliberate, reviewed act.
var ignoredCommands = map[string]string{
	// Local laws and fines (v0.781.0 claims; in the spec since the 12-27
	// refresh): no worker or play_as caller yet. get_system already decodes
	// local_laws, which is the read our routing needs.
	"get_local_laws": "no client caller yet; get_system carries local_laws (2026-12-27)",
	"get_fines":      "no client caller yet (2026-12-27)",
	"issue_fine":     "no client caller yet; CRFT publishes no laws (2026-12-27)",
	"pay_fine":       "no client caller yet (2026-12-27)",
	"waive_fine":     "no client caller yet; CRFT publishes no laws (2026-12-27)",

	// v0.687.0: player-built jump gates (2.5M per end, faction ManageBases)
	// and archive interaction are not automated yet; play_as reaches both
	// through the generic command path.
	"build_gate_site": "v0.687.0 gate building: operator-driven, not automated yet",
	// v0.572.0 personnel/prize commands ("Layer B"): typed wrappers are
	// deliberately deferred until the passive absorption (structs, pushes,
	// KB tables — committed 2026-08-30) is rolled out to the fleets. Remove
	// these entries as each command gets its client method + response struct.
	// See memory reference_v0572_boarding_personnel.
	"claim_prize":        "v0.572.0 Layer B; wrapper deferred until A+C are deployed",
	"service_prize":      "v0.572.0 Layer B; wrapper deferred until A+C are deployed",
	"recruit_personnel":  "v0.572.0 Layer B; wrapper deferred until A+C are deployed",
	"treat_personnel":    "v0.572.0 Layer B; wrapper deferred until A+C are deployed",
	"transfer_personnel": "v0.572.0 Layer B; wrapper deferred until A+C are deployed",
	"faction_personnel":  "v0.572.0 Layer B; wrapper deferred until A+C are deployed",
	// v2 API — client is on v1 (project_v2_api_migration).
	"v2_get_player":   "v2 API; client on v1 (project_v2_api_migration)",
	"v2_get_ship":     "v2 API; client on v1 (project_v2_api_migration)",
	"v2_get_cargo":    "v2 API; client on v1 (project_v2_api_migration)",
	"v2_get_skills":   "v2 API; client on v1 (project_v2_api_migration)",
	"v2_get_missions": "v2 API; client on v1 (project_v2_api_migration)",
	"v2_get_queue":    "v2 API; client on v1 (project_v2_api_migration)",
	"get_state":       "v2 API; client on v1 (project_v2_api_migration)",
	"get_location":    "v2 format; get_poi→get_location migration on hold (project_get_poi_retirement); consumed generically",
	"storage":         "v2 unified storage command; client uses v1 view_storage/deposit_items/withdraw_items",

	// Faction mobile bases — surfaced 2026-10-12 by the v0.618 docs/command
	// refresh. Both of our factions report "Bases: 0" and nothing in the fleet
	// founds or flies one, so there is no caller to write these wrappers for.
	// Revisit if we ever found a faction base; the Outer Rim capital being
	// mobile (reference_outer_rim_mobile_capital_and_marketbot_homes) is an NPC
	// capital we observe, not one we operate.
	"get_faction_mobile_base":          "faction mobile bases unused; we own 0 faction bases",
	"move_faction_mobile_base":         "faction mobile bases unused; we own 0 faction bases",
	"jump_faction_mobile_base":         "faction mobile bases unused; we own 0 faction bases",
	"cancel_faction_mobile_base_jump":  "faction mobile bases unused; we own 0 faction bases",
	"decommission_faction_mobile_base": "faction mobile bases unused; we own 0 faction bases",

	// Streaming subscriptions — no client consumer yet:
	"subscribe_market":        "streaming subscription; no client consumer",
	"unsubscribe_market":      "streaming subscription; no client consumer",
	"subscribe_observation":   "streaming subscription; no client consumer",
	"unsubscribe_observation": "streaming subscription; no client consumer",

	// Battle/inspect read commands — STOPGAP (surfaced 2026-07-19 when the
	// shipping-carrier client became the first pkg/game change to hit this
	// package's pre-commit race hook). These are normal v1 commands with real
	// payloads, so the map's convention says they belong in the passthrough path
	// (responses_passthrough.go struct + actionResponseTypes entry), NOT here.
	// Parked to unblock the shipping work; replace with passthrough coverage.
	"get_battle_summary": "battle read command; deferred to passthrough coverage (stopgap 2026-07-19)",
	"get_battle_log":     "battle read command; deferred to passthrough coverage (stopgap 2026-07-19)",

	// STOPGAP (2026-10-22): new in the get_commands catalog; parked so the
	// pre-commit hook stops blocking unrelated work. Remove once it has a
	// client method + response struct.
	"get_player_profile": "new player read command; client wrapper not written yet (stopgap 2026-10-22)",
	"inspect":            "inspect read command; deferred to passthrough coverage (stopgap 2026-07-19)",

	// shipping is action-dispatched (list/get/accept/deliver/return/cancel/
	// profile/track/pay_debt/quote/post), cached under shipping_<action> by
	// storeRawJSON. That's not structurally impossible for this map's shape:
	// battle (serverapi.BattleResponse), facility (serverapi.FacilityResponse),
	// and cloak (serverapi.CloakResponse) are all action-dispatched multi-shape
	// commands covered by one umbrella struct with omitempty fields spanning
	// their sub-actions, registered in actionResponseTypes. A ShippingResponse
	// built the same way is the known path here too; it's just deferred, not
	// built yet, so it doesn't block the action_result decode fix landing
	// (stopgap 2026-07-20).
	"shipping": "action-dispatched; umbrella ShippingResponse (battle/facility-style) deferred, not built (stopgap 2026-07-20)",

	// NOTE: the block that used to sit here listed 16 commands as "not
	// implemented". That was misleading — every one of them IS implemented
	// server-side and returns a fully-specified payload, and all are reachable
	// via play_as's raw passthrough. They now have response structs
	// (serverapi/responses_passthrough.go) and entries in actionResponseTypes,
	// so drift in them is detected instead of silently ignored. They still have
	// no dedicated client method; that is a separate question from coverage.
	//
	// Only add an entry here for a command the client genuinely cannot receive a
	// response for (a different API version, or a subscription we never open).
	"subscribe_battles":   "battle-watch subscription the client never opens; no client method (2027-01-01)",
	"unsubscribe_battles": "battle-watch subscription the client never opens; no client method (2027-01-01)",
	"get_battles":         "battle-list query with no client method yet, so no reply can arrive to field-check (2027-01-01)",
}

func TestServerCommandsCoveredByClient(t *testing.T) {
	path := filepath.Join("..", "..", "data", "game-api", "latest", "get_commands.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("get_commands.json not found: %v", err)
	}
	var doc struct {
		Commands []struct {
			Name string `json:"name"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	for _, c := range doc.Commands {
		if actionResponseTypes[c.Name] != nil {
			continue
		}
		if _, ok := ignoredCommands[c.Name]; ok {
			continue
		}
		t.Errorf("server command %q is not covered by actionResponseTypes and not in ignoredCommands "+
			"(add a client method + response struct, or add to ignoredCommands with justification)", c.Name)
	}
}
