package protocol

// Message types sent to/from the Spacemolt server
const (
	// Connection and Authentication
	TypeWelcome    = "welcome"
	TypeRegistered = "registered"
	TypeLoggedIn   = "logged_in"

	// Action responses
	TypeOK           = "ok"
	TypeError        = "error"
	TypeActionError  = "action_error"
	TypeActionResult = "action_result"
	TypeDocked       = "docked"
	TypeUndocked     = "undocked"
	TypeStateUpdate  = "state_update"
	TypeTick         = "tick"
	TypeListings     = "listings"

	// Game events
	TypeChatMessage   = "chat_message"
	TypeCombatUpdate  = "combat_update"
	TypeBattleAlert   = "battle_alert"
	TypeBattleStarted = "battle_started"
	// TypeBattleJoined is pushed when another player enters a battle already in
	// progress. It names only the arrival (player_id, side_id, username) and
	// carries NO battle_id — see serverapi.BattleJoined.
	TypeBattleJoined = "battle_joined"

	// TypeBattleLeft is pushed when a combatant leaves a battle -- fled,
	// destroyed, or otherwise gone. It names only who left and why, carrying NO
	// battle_id, and the departing combatant may be a CREATURE (crt_ prefix)
	// with an empty username. One participant leaving is NOT the battle ending;
	// that is TypeBattleEnded.
	TypeBattleLeft   = "battle_left"
	TypeBattleUpdate = "battle_update"
	TypeBattleDamage = "battle_damage"
	TypeBattleEnded  = "battle_ended"
	TypePlayerDied   = "player_died"
	TypePlayerKill   = "player_kill" // we destroyed another player; carries the wreck id
	// v0.572.0 boarding pushes. ship_captured is the terminal boarding event
	// (sent to captor, former owner, and remaining participants);
	// prize_update is the private claimant update as a prize is recovered;
	// personnel_update is sent to an ally whose ship received remote
	// treatment or a personnel transfer.
	TypeShipCaptured       = "ship_captured"
	TypePrizeUpdate        = "prize_update"
	TypePersonnelUpdate    = "personnel_update"
	TypeMining             = "mining"
	TypeMiningYield        = "mining_yield"
	TypeScanResult         = "scan_result"
	TypeScanDetected       = "scan_detected"
	TypeTradeOfferReceived = "trade_offer_received"

	// Travel and location events
	TypePOIArrival   = "poi_arrival"
	TypePOIDeparture = "poi_departure"

	// Combat and ship events
	TypePilotlessShip = "pilotless_ship"
	TypeReconnected   = "reconnected"

	// Ship commissioning events
	TypeShipCommissionComplete = "ship_commission_complete"

	// Police system events
	TypePoliceWarning  = "police_warning"
	TypePoliceSpawn    = "police_spawn"
	TypePoliceCombat   = "police_combat"
	TypePoliceResponse = "police_response"

	// Pirate system events
	TypePirateWarning   = "pirate_warning"
	TypePirateCombat    = "pirate_combat"
	TypePirateDestroyed = "pirate_destroyed"
	TypePirateSpawn     = "pirate_spawn"

	// Drone system events
	TypeDroneUpdate    = "drone_update"
	TypeDroneDestroyed = "drone_destroyed"
	TypeDroneAdrift    = "drone_adrift"

	// TypeFleet is a fleet push from another player, e.g. action "fleet_invite"
	// (observed 2026-11-28). Replies to our own fleet command arrive as "ok".
	TypeFleet = "fleet"

	// Base building and raiding events
	TypeBaseRaidUpdate = "base_raid_update"
	TypeBaseDestroyed  = "base_destroyed"
	// TypeStationRepaired is sent when a wrecked base finishes its repairs and
	// comes back online (observed 2026-11-28, a gate site outpost).
	TypeStationRepaired = "station_repaired"
	// TypeRefueledBy is sent to a ship another player has just refuelled
	// (observed 2026-12-05, an assist tanker rescuing a fuel-dead ship).
	TypeRefueledBy = "refueled_by"
	// TypeLocationUpdate (v0.767.0) is the server moving the ship without a
	// command of ours, such as fleeing a battle to another POI in the system.
	TypeLocationUpdate = "location_update"

	// Facility events
	TypeFacilityRentWarning = "facility_rent_warning"
	// TypeHazardWarning (v0.687.0) is an environmental hazard at the ship's
	// POI dosing the hull. Steady hazards repeat every tick the ship stays
	// undocked there; an emptied hull is a lost ship.
	TypeHazardWarning = "hazard_warning"
	// TypeHoldUpdate is a hold on the ship (seen 2026-11-14: a customs
	// station's warp scrambler for an inspection). While held the ship cannot
	// jump, travel or dock. Event "started" opens it; an end/release event
	// closes it.
	TypeHoldUpdate = "hold_update"
	// TypeFacilityReclaimed is the station taking a facility back for unpaid
	// rent. It is the terminal outcome of TypeFacilityRentWarning and cannot be
	// undone: the facility must be rebuilt and paid for from scratch.
	TypeFacilityReclaimed = "facility_reclaimed"

	// TypeGiftReceived is another player's gift committing to you — credits
	// land in the wallet, items and ships in personal storage at base_id. The
	// same entry persists in storage's gifts[], so an offline client still sees
	// it.
	TypeGiftReceived = "gift_received"

	// Crafting events
	TypeCraftingUpdate = "crafting_update"

	// Skill progression events
	TypeSkillLevelUp = "skill_level_up"

	// Mission events
	TypeCompleteMission = "complete_mission"

	// Gameplay tips and notifications
	TypeGameplayTip = "gameplay_tip"

	// Faction events
	TypeFactionPromote          = "faction_promote"
	TypeFactionInvite           = "faction_invite"
	TypeFactionAllianceProposal = "faction_alliance_proposal"
	TypeFactionAllianceFormed   = "faction_alliance_formed"
	TypeFactionAllianceBroken   = "faction_alliance_broken"
	TypeFactionWarDeclared      = "faction_war_declared"
	TypeFactionPeaceProposal    = "faction_peace_proposal"
	TypeFactionPeaceAccepted    = "faction_peace_accepted"
	// v0.687.0 faction membership and mobile-base notifications.
	TypeFactionKick           = "faction_kick"
	TypeFactionWithdrawInvite = "faction_withdraw_invite"
	// TypeFactionMobileBaseUpdate is a status snapshot after a mobile base
	// jump starts, is cancelled, or arrives.
	TypeFactionMobileBaseUpdate = "faction_mobile_base_update"
	// TypePathfinderStorm is a storm buffeting (or deflecting) a pathfinder
	// drift.
	TypePathfinderStorm = "pathfinder_storm"

	// Achievement events
	TypeAchievementUnlocked = "achievement_unlocked"

	// Server lifecycle events
	TypeServerRestartWarning = "server_restart_warning"
)

// Message represents a message sent to the server
type Message struct {
	Type      string         `json:"type"`
	Payload   map[string]any `json:"payload,omitempty"`
	Timestamp int64          `json:"timestamp,omitempty"`
	// RequestID is set by Client.Submit to correlate responses (server
	// v0.296.1+). Echoed by the server on the pending:true ack, terminal
	// action_result, and any error/action_error tied to this request.
	RequestID string `json:"request_id,omitempty"`
}

// Response represents a message received from the server
type Response struct {
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload,omitempty"`
	// RequestID, when non-empty, identifies the client request this
	// response correlates to. Empty on server-initiated pushes
	// (welcome, tick, chat_message, pirate_warning, ...).
	RequestID string `json:"request_id,omitempty"`
}
