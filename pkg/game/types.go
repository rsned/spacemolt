package game

import (
	"maps"
	"sync"
	"time"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// ServerAPIVersion is the game server API version this client was built against.
// See server_docs/api.md for full API documentation.
// This version should match the version documented at the top of server_docs/api.md
const ServerAPIVersion = "v0.112.0"

// StorageUpdateEvent is fired when a view_storage response is received.
// It contains the parsed storage data for use by callbacks.
type StorageUpdateEvent struct {
	BaseID  string
	Credits int
	Items   []serverapi.CargoItem
	Ships   []serverapi.StorageShip
}

// Player represents a player in the game.
// Server commands that return this struct:
//   - logged_in (in payload.player)
//   - state_update (in payload.player)
//   - get_status (in payload.player)
//
// EmpireStanding is one faction's standing block.
type EmpireStanding struct {
	Reputation        int    `json:"reputation"`
	Baseline          int    `json:"baseline"`
	OutstandingBounty int    `json:"outstanding_bounty"`
	JailedUntil       string `json:"jailed_until,omitempty"`
}

type Player struct {
	ID            string  `json:"id"`
	Username      string  `json:"username"`
	Empire        string  `json:"empire"`
	Credits       float64 `json:"credits"`
	CurrentSystem string  `json:"current_system"`
	CurrentPOI    string  `json:"current_poi"`
	CurrentShipID string  `json:"current_ship_id"`
	HomeBase      string  `json:"home_base"`
	DockedAtBase  string  `json:"docked_at_base"`
	// Standings is per-faction reputation, keyed by empire/faction id (e.g.
	// "pirates", "solarian"). reputation drifts back toward baseline when
	// idle, so BASELINE is the durable signal: chain-2's an_introduction
	// raises the pirate baseline from the -30 default to 10, and that is what
	// makes stronghold docking permanent.
	Standings         map[string]EmpireStanding `json:"standings,omitempty"`
	FactionID         string                    `json:"faction_id,omitempty"`
	FactionRank       string                    `json:"faction_rank,omitempty"`
	FactionTag        string                    `json:"faction_tag,omitempty"` // readable faction tag (e.g. "YSMT"); not in player payload, captured from faction_info
	StatusMessage     string                    `json:"status_message,omitempty"`
	ClanTag           string                    `json:"clan_tag,omitempty"`
	PrimaryColor      string                    `json:"primary_color,omitempty"`
	SecondaryColor    string                    `json:"secondary_color,omitempty"`
	Anonymous         bool                      `json:"anonymous"`
	IsCloaked         bool                      `json:"is_cloaked"`
	Skills            map[string]Skill          `json:"skills"`
	SkillXP           map[string]float64        `json:"skill_xp,omitempty"` // Current XP toward next level
	Stats             PlayerStats               `json:"stats"`
	TowingWreckID     string                    `json:"towing_wreck_id,omitempty"`
	Experience        int64                     `json:"experience,omitempty"`
	DiscoveredSystems map[string]any            `json:"discovered_systems,omitempty"`
	LastActiveAt      string                    `json:"last_active_at,omitempty"`
	LastLoginAt       string                    `json:"last_login_at,omitempty"`
	CreatedAt         string                    `json:"created_at,omitempty"`
}

// Skill represents a player's skill level and XP.
// Embedded in Player.Skills map in server responses.
// Server commands that include this:
//   - Any command returning Player (logged_in, state_update, get_status)
type Skill struct {
	Level int     `json:"level"`
	XP    float64 `json:"xp"`
}

// SkillDefinition holds static skill data (e.g. xp_per_level, max_level, bonuses).
// Server commands that return this struct:
//   - get_skills (in payload.skills map, keyed by skill_id)
type SkillDefinition struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Description   string             `json:"description,omitempty"`
	Category      string             `json:"category,omitempty"`
	MaxLevel      int                `json:"max_level"`
	XpPerLevel    []float64          `json:"xp_per_level"`              // XP required to reach level i+1 (index 0 = level 0->1)
	BonusPerLevel map[string]float64 `json:"bonus_per_level,omitempty"` // e.g. {"miningYield": 5}
}

// PlayerSkill represents a player's progress in a specific skill with XP tracking.
// Server commands that return this struct:
//   - get_skills (in payload.player_skills array)
type PlayerSkill struct {
	SkillID     string  `json:"skill_id"`
	Name        string  `json:"name"`
	Category    string  `json:"category"`
	Level       int     `json:"level"`
	MaxLevel    int     `json:"max_level"`
	CurrentXP   float64 `json:"current_xp"`
	NextLevelXP float64 `json:"next_level_xp"`
}

// PlayerStats tracks player statistics and lifetime achievements.
// Embedded in Player.Stats in server responses.
// Server commands that include this:
//   - Any command returning Player (logged_in, state_update, get_status)
type PlayerStats struct {
	ArchivesCopied          int   `json:"archives_copied,omitempty"` // v0.687.0
	CloakedCreaturesKilled  int   `json:"cloaked_creatures_killed,omitempty"`
	FrontierSystemsExplored int   `json:"frontier_systems_explored,omitempty"`
	GateCrossings           int   `json:"gate_crossings,omitempty"`
	GateSitesFounded        int   `json:"gate_sites_founded,omitempty"`
	MonolithsDestroyed      int   `json:"monoliths_destroyed,omitempty"`
	RepeatersDestroyed      int   `json:"repeaters_destroyed,omitempty"`
	ShipsDestroyed          int   `json:"ships_destroyed"`
	OreMined                int64 `json:"ore_mined"`
	CreditsEarned           int64 `json:"credits_earned"`
	CreditsSpent            int64 `json:"credits_spent"`
	TradesCompleted         int   `json:"trades_completed"`
	SystemsExplored         int   `json:"systems_explored"`
	ItemsCrafted            int   `json:"items_crafted"`
	MissionsCompleted       int   `json:"missions_completed"`
	BasesDestroyed          int   `json:"bases_destroyed"`
	DistanceTraveled        int64 `json:"distance_traveled"`
	PiratesDestroyed        int   `json:"pirates_destroyed"`
	ShipsLost               int   `json:"ships_lost"`
	TimePlayed              int64 `json:"time_played"`

	// Deaths are counted per cause and are the only lifetime record of an agent
	// dying that exists anywhere: workers log no death, and the asset ledger
	// only ever shows the fleet an agent has right now.
	//
	// ShipsLost is NOT their sum, and neither derives from the other — observed
	// live on explorer-7: deaths_by_pirate 1 + deaths_by_player 1, ships_lost 1.
	// A death does not always cost a hull, so treat the two as separate facts.
	DeathsByPirate       int `json:"deaths_by_pirate,omitempty"`
	DeathsByPlayer       int `json:"deaths_by_player,omitempty"`
	DeathsBySelfDestruct int `json:"deaths_by_self_destruct,omitempty"`
	DeathsByWildlife     int `json:"deaths_by_wildlife,omitempty"`
	DeathsByHazard       int `json:"deaths_by_hazard,omitempty"` // v0.687.0 environmental hazards

	InsuranceClaimsMade   int   `json:"insurance_claims_made,omitempty"`
	InsurancePayoutsRecvd int64 `json:"insurance_payouts_received,omitempty"`
}

// Deaths totals the per-cause death counters. It is deliberately not compared
// against ShipsLost: the two disagree in live data because a death does not
// always destroy a hull.
func (s PlayerStats) Deaths() int {
	return s.DeathsByPirate + s.DeathsByPlayer + s.DeathsBySelfDestruct + s.DeathsByWildlife + s.DeathsByHazard
}

// Ship represents the player's ship with all stats, modules, and cargo.
// Server commands that return this struct:
//   - logged_in (in payload.ship)
//   - state_update (in payload.ship)
//   - get_ship (in payload.ship)
//   - get_status (in payload.ship)
type Ship struct {
	ID             string           `json:"id"`
	OwnerID        string           `json:"owner_id"`
	ClassID        string           `json:"class_id"`
	Name           string           `json:"name"`
	Hull           float64          `json:"hull"`
	MaxHull        float64          `json:"max_hull"`
	Shield         float64          `json:"shield"`
	MaxShield      float64          `json:"max_shield"`
	ShieldRecharge float64          `json:"shield_recharge"`
	Armor          float64          `json:"armor"`
	Speed          float64          `json:"speed"`
	Fuel           float64          `json:"fuel"`
	MaxFuel        float64          `json:"max_fuel"`
	CargoUsed      float64          `json:"cargo_used"`
	CargoCapacity  float64          `json:"cargo_capacity"`
	CPUUsed        float64          `json:"cpu_used"`
	CPUCapacity    float64          `json:"cpu_capacity"`
	PowerUsed      float64          `json:"power_used"`
	PowerCapacity  float64          `json:"power_capacity"`
	WeaponSlots    int              `json:"weapon_slots"`
	DefenseSlots   int              `json:"defense_slots"`
	UtilitySlots   int              `json:"utility_slots"`
	Modules        []string         `json:"modules"`
	Cargo          []CargoItem      `json:"cargo"`
	ActiveBuffs    []map[string]any `json:"active_buffs,omitempty"`
	DamagePenalty  float64          `json:"damage_penalty,omitempty"`
	// DefaultStance is the stance the ship opens at in a fight it did not start
	// (battle action=default_stance, v0.721.0). Empty means auto: fire with a
	// weapon or remote repairer, else flee.
	DefaultStance            string  `json:"default_stance,omitempty"`
	SpeedPenalty             float64 `json:"speed_penalty,omitempty"`
	DisruptionTicksRemaining int     `json:"disruption_ticks_remaining,omitempty"`
	DockedAtBase             string  `json:"docked_at_base,omitempty"`
	LastProcessTick          int64   `json:"last_process_tick,omitempty"`
	CreatedAt                string  `json:"created_at,omitempty"`

	// Personnel (server v0.572.0). Zero-valued when the server sent no
	// personnel block; CrewCapacity/MarineCapacity are berths after modules.
	CrewCapacity   int       `json:"crew_capacity,omitempty"`
	MarineCapacity int       `json:"marine_capacity,omitempty"`
	Personnel      Personnel `json:"personnel"`
}

// Personnel is a ship's crew and marine complement. See serverapi.Personnel.
type Personnel struct {
	FitCrew        int `json:"fit_crew"`
	FitMarines     int `json:"fit_marines"`
	InjuredCrew    int `json:"injured_crew"`
	InjuredMarines int `json:"injured_marines"`
	Version        int `json:"version,omitempty"`
}

// PersonnelFromAPI converts a serverapi personnel block; nil yields the zero
// value (personnel mechanics disabled or not reported).
func PersonnelFromAPI(p *serverapi.Personnel) Personnel {
	if p == nil {
		return Personnel{}
	}
	return Personnel{
		FitCrew: p.FitCrew, FitMarines: p.FitMarines,
		InjuredCrew: p.InjuredCrew, InjuredMarines: p.InjuredMarines,
		Version: p.Version,
	}
}

// ConnectionInfo represents a connection from one system to another with details.
// Embedded in Ship.Cargo array in server responses.
// Server commands that include this:
//   - Any command returning Ship (logged_in, state_update, get_ship, get_status)
type CargoItem struct {
	ItemID   string  `json:"item_id"`
	Quantity float64 `json:"quantity"`
}

// ConnectionInfo represents a connection from one system to another with details.
//   - logged_in (in payload.system.connections)
type ConnectionInfo struct {
	SystemID string `json:"system_id"`
	Name     string `json:"name"`
	Distance int    `json:"distance"`
}

// Values of POI.BaseType (server v0.684.0). The field is empty when HasBase is
// false.
const (
	// BaseTypeStation is a full station (empire or player-built).
	BaseTypeStation = "station"
	// BaseTypeOutpost is a faction outpost: members-only storage and fuel.
	BaseTypeOutpost = "outpost"
	// BaseTypeMobileBase is a faction mobile base or the Frontier mobile capital.
	BaseTypeMobileBase = "mobile_base"
)

// POI represents a Point of Interest in a system (planets, stations, asteroid belts, etc).
// Server commands that return this struct:
//   - get_poi (single POI in payload.poi)
//   - get_system (array in payload.pois)
//   - logged_in (in payload.poi and payload.system.pois)
//
// v0.87.1+ Enriched format includes has_base, base_name, and online fields.
type POI struct {
	ID               string        `json:"id"`
	SystemID         string        `json:"system_id"`
	Type             string        `json:"type"`
	Class            string        `json:"class,omitempty"` // MK classification (e.g., "G2 V") or planet class
	Name             string        `json:"name"`
	Description      string        `json:"description"`
	Position         Position      `json:"position"`
	Resources        []POIResource `json:"resources"`
	BaseID           string        `json:"base_id,omitempty"`
	HasBase          bool          `json:"has_base,omitempty"`
	BaseType         string        `json:"base_type,omitempty"` // BaseType* constant; omitted when HasBase is false (v0.684.0)
	BaseName         string        `json:"base_name,omitempty"`
	Online           int           `json:"online,omitempty"`
	Hidden           bool          `json:"hidden,omitempty"`
	RevealDifficulty int           `json:"reveal_difficulty,omitempty"`
	ExpiresAt        string        `json:"expires_at,omitempty"` // ISO-8601 timestamp when POI expires (e.g., wormholes)
	// WormholePredictionNeeded is the prediction power a wormhole demands
	// before it will reveal its destination; WormholeDestination is that
	// destination once known. Both come from get_poi and are zero elsewhere.
	WormholePredictionNeeded int    `json:"wormhole_prediction_needed,omitempty"`
	WormholeDestination      string `json:"wormhole_destination,omitempty"`
	// Hazard (v0.687.0) is the POI's environmental hazard; nil when none.
	Hazard *serverapi.POIHazard `json:"hazard,omitempty"`
	// ParentID (v0.692.0) is the POI this one is attached to in the same
	// system (a station at a planet); seen in Deep Range's get_system list.
	ParentID string `json:"parent_id,omitempty"`
	// LocationEffects (v0.767.0) are the recipe-category modifiers a station
	// anchored here gets; only get_poi carries them.
	LocationEffects []serverapi.POILocationEffect `json:"location_effects,omitempty"`
}

// Position represents 3D coordinates (Z is reserved for future use).
// Embedded in POI and SystemData in server responses.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z,omitempty"` // Reserved for future 3D positioning
}

// POIResource represents a minable resource at a POI.
// Embedded in POI.Resources array in server responses.
type POIResource struct {
	ResourceID string  `json:"resource_id"`
	Richness   float64 `json:"richness"`
	Remaining  float64 `json:"remaining"`
	// MaxRemaining is the deposit's capacity, reported only by get_poi.
	// Without it Remaining is a bare number: 8,046 units reads the same whether
	// the deposit is nearly full (cap 9,000) or nearly stripped (cap 50,000).
	// It also fixes the resource's highest possible mining ceiling, since
	// supported_power is floor(remaining/20) -- see the mining gate. Zero means
	// "not reported", which is every capture sourced from get_location.
	MaxRemaining float64 `json:"max_remaining,omitempty"`
}

// SystemData holds complete system information including POIs, connections, and security status.
// Server commands that return this struct:
//   - get_system (in payload.system)
//   - logged_in (in payload.system)
//   - get_map (array of systems when called without system_id parameter)
//
// v0.87.1+ Enriched format:
//   - POIs are objects with has_base/base_name/online instead of bare IDs
//   - Connections are ConnectionInfo objects instead of bare system IDs
type SystemData struct {
	FrontierTier    int              `json:"frontier_tier,omitempty"` // v0.687.0
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Description     string           `json:"description"`
	Empire          string           `json:"empire"`
	PoliceLevel     int              `json:"police_level"`
	SecurityStatus  string           `json:"security_status,omitempty"` // Human-readable: "High Security", "Lawless", etc.
	IsStronghold    bool             `json:"is_stronghold,omitempty"`   // True for pirate stronghold systems
	Online          int              `json:"online,omitempty"`          // Number of online players (from get_map)
	POIs            []POI            `json:"pois"`                      // v0.87.1+: Enriched POI objects
	Connections     []ConnectionInfo `json:"connections"`               // v0.87.1+: ConnectionInfo objects instead of system IDs
	Discovered      bool             `json:"discovered"`
	Position        Position         `json:"position"`
	DiscoveredBy    string           `json:"discovered_by,omitempty"`
	ShipPOI         string           // ID of the POI where the ship is located (internal field, not from JSON)
	LastVisitedTick int64            `json:"last_visited_tick,omitempty"` // Game tick when we last had live data for this system (0 = never visited)
}

// NearbyPlayer represents another player or pirate NPC at the same POI.
// Server commands that return this struct:
//   - state_update (in payload.nearby array)
//   - get_nearby (in payload.nearby array)
//
// Note: As of v0.93.0, the server only sends player_id, username, ship_class,
// primary_color, secondary_color, anonymous, and in_combat. Other fields
// (faction_id, faction_tag, status_message, clan_tag) are present in the
// documentation but not sent by the current server.
type NearbyPlayer struct {
	PlayerID       string `json:"player_id"`
	Username       string `json:"username"`
	ShipClass      string `json:"ship_class"`
	PrimaryColor   string `json:"primary_color,omitempty"`
	SecondaryColor string `json:"secondary_color,omitempty"`
	Anonymous      bool   `json:"anonymous"`
	InCombat       bool   `json:"in_combat"`
	// Deprecated: Server no longer sends these fields as of v0.93.0
	FactionID     string `json:"faction_id,omitempty"`
	FactionTag    string `json:"faction_tag,omitempty"`
	StatusMessage string `json:"status_message,omitempty"`
	ClanTag       string `json:"clan_tag,omitempty"`
}

// TravelProgress represents travel state when in transit (travel or jump).
// Server commands that return this struct:
//   - state_update (when traveling, as separate fields in payload)
//
// Fields: travel_progress, travel_destination, travel_type, travel_arrival_tick
type TravelProgress struct {
	Progress    float64 `json:"travel_progress"`
	Destination string  `json:"travel_destination"`
	Type        string  `json:"travel_type"` // "travel" or "jump"
	ArrivalTick int64   `json:"travel_arrival_tick"`
}

// TravelResult contains the outcome of a completed Travel() call.
type TravelResult struct {
	POI         string // Final POI ID arrived at
	POIName     string // Human-readable POI name (if available)
	Canceled    bool   // True if travel was interrupted (e.g., combat)
	ArrivalTick int64  // Server-reported arrival tick from the initial ACK (0 if unknown)
	StartTick   int64  // client.state.CurrentTick captured at the moment the server ACKed the travel
}

// JumpResult contains the outcome of a completed Jump() call.
type JumpResult struct {
	SystemID   string // ID of the system jumped to
	SystemName string // Human-readable system name
	POI        string // POI arrived at in the new system
	Canceled   bool   // True if jump was interrupted
	Drifting   bool   // True if a Pathfinder bearing started an open-ended drift
}

// BattleParticipant represents a participant in a tactical battle.
type BattleParticipant struct {
	PlayerID  string  `json:"player_id"`
	Username  string  `json:"username"`
	ShipClass string  `json:"ship_class"`
	SideID    string  `json:"side_id"`
	Zone      string  `json:"zone"`
	Stance    string  `json:"stance"`
	Hull      float64 `json:"hull"`
	MaxHull   float64 `json:"max_hull"`
	Shield    float64 `json:"shield"`
	MaxShield float64 `json:"max_shield"`
	// Percentage + tactical fields as reported by get_battle_status / battle_update.
	HullPct   int    `json:"hull_pct"`
	ShieldPct int    `json:"shield_pct"`
	TargetID  string `json:"target_id,omitempty"`
	AutoPilot bool   `json:"auto_pilot,omitempty"`
	// Kind / IsNPC / ShipName discriminate a server-controlled combatant from
	// a player. For wildlife, ShipName carries the creature's role ("grazer").
	Kind     string `json:"kind,omitempty"`
	IsNPC    bool   `json:"is_npc,omitempty"`
	ShipName string `json:"ship_name,omitempty"`
	// ZoneDistance is the numeric engagement range; weapons reach when it is
	// <= BattleState.CombatState.MaxWeaponReach.
	ZoneDistance int `json:"zone_distance,omitempty"`
}

// CombatState mirrors serverapi.CombatState: the tactical block a
// get_battle_status poll carries, holding the real range and escape mechanics.
type CombatState struct {
	CanEscape      bool    `json:"can_escape"`
	EffectiveSpeed float64 `json:"effective_speed"`
	EMDisrupted    bool    `json:"em_disrupted"`
	FleeCounter    int     `json:"flee_counter"`
	FleeRequired   int     `json:"flee_required"`
	MaxWeaponReach int     `json:"max_weapon_reach"`
	WarpDisrupted  bool    `json:"warp_disrupted"`
	Webbed         bool    `json:"webbed"`
}

// BattleState represents the current state of a tactical battle.
type BattleState struct {
	BattleID      string              `json:"battle_id"`
	SystemID      string              `json:"system_id"`
	IsParticipant bool                `json:"is_participant"`
	Participants  []BattleParticipant `json:"participants"`
	CombatState   *CombatState        `json:"combat_state,omitempty"`
	TickDuration  int                 `json:"tick_duration"`
}

// OwnedShip represents a ship in the player's fleet (from list_ships).
type OwnedShip struct {
	ID       string `json:"id"`
	ClassID  string `json:"class_id"`
	Name     string `json:"name"`
	Location string `json:"location,omitempty"`
	BaseID   string `json:"base_id,omitempty"`
	BaseName string `json:"base_name,omitempty"`
	IsActive bool   `json:"is_active"`
}

// WreckSite is where a destroyed ship left its cargo, plus where the pilot
// came back. Reported by the player_died event.
type WreckSite struct {
	SystemID    string
	SystemName  string
	POIID       string
	POIName     string
	RespawnBase string
}

// State represents the current game state
type State struct {
	Mu             sync.Mutex
	Username       string
	Password       string // Permanent password from registration (64-char hex string)
	Doc            bool
	CurrentSystem  string
	CurrentPOI     string
	Traveling      bool
	TravelProgress *TravelProgress // nil when not traveling
	ServerVersion  string          // Server API version

	// Died is set when the server reports this character destroyed and stays
	// set until the caller clears it. Automation must be able to tell a death
	// from an ordinary command error: auto-explore treated them alike and so
	// kept touring a system it was no longer in after explorer-8 was killed at
	// Fuyue on 2026-09-14.
	Died bool
	// LastWreck is where the destroyed ship's cargo went. The server began
	// reporting it with player_died (wreck_system_id / wreck_poi_id and their
	// names), and it is the only record of the loss location — without it the
	// cargo is simply gone.
	LastWreck WreckSite

	// Player data
	Player  Player
	Credits float64
	SkillXP map[string]float64 `json:"skill_xp"` // Current XP toward next level for each skill

	// From get_skills response: XP required for next level per skill; nil if not yet loaded.
	SkillNextLevelXP map[string]float64
	// From get_skills response: skill definitions (xp_per_level, max_level, name); nil if not loaded.
	SkillDefinitions map[string]SkillDefinition

	// Ship data
	Ship     Ship
	Fuel     float64
	MaxFuel  float64
	Hull     float64
	MaxHull  float64
	Cargo    []map[string]any // Legacy format, use Ship.Cargo
	MaxCargo int

	// Module definitions (maps module ID to name/type)
	ModuleDefinitions map[string]ModuleDefinition `json:"modules,omitempty"`

	// System data
	System      SystemData
	CurrentTick int64
	// LastKill is the most recent player_kill push: the wreck we are
	// entitled to loot. Zero value until we destroy someone.
	LastKill serverapi.PlayerKill
	// LastCapture is the most recent ship_captured push we received — as
	// captor, as the former owner, or as a bystander in the same battle.
	// LastPrizeUpdate is the most recent recovery update for a prize we
	// claimed. Both zero until boarding touches us.
	LastCapture     serverapi.ShipCaptured
	LastPrizeUpdate serverapi.PrizeUpdate
	ServerTimestamp int64 // Server UNIX timestamp from get_notifications
	LastMapUpdate   time.Time

	// Nearby players (from state_update)
	Nearby   []NearbyPlayer
	InCombat bool

	// Pirate combat information
	PirateName string
	PirateTier string
	PirateID   string
	LastDamage float64

	// LastHazardDose is the most recent hazard_warning push (v0.687.0): an
	// environmental hazard at our POI took a dose of hull. Zero until one
	// lands. Workers compare its At against "now" to decide whether to leave.
	LastHazardDose HazardDose

	// MinesSeen maps POI id -> the hostile mines a get_poi read last showed
	// there (v0.767.0). MinesCheckedPOI is the POI of the latest get_poi read,
	// so a worker can tell whether the POI it just arrived at was looked at.
	MinesSeen       map[string]MineSighting
	MinesCheckedPOI string

	// ActiveHold is the hold on the ship from the latest hold_update push
	// (e.g. a customs warp scrambler): the ship cannot jump, travel or dock
	// while it is set. Nil when no hold is active.
	ActiveHold *ActiveHold

	// ServerRestart is the restart announced by the latest
	// server_restart_warning push, nil when none is pending (a reconnect
	// clears it). LastRestartAt keeps its time after the clear.
	ServerRestart *ServerRestart
	LastRestartAt time.Time

	// Battle system (from get_battle_status / battle responses)
	InBattle    bool
	BattleState *BattleState

	// LastBattleID is the most recent battle this client was told about,
	// retained AFTER the battle ends and after BattleState is cleared.
	//
	// It is the handle for everything that can only be learned afterwards: the
	// full log — positions, damage pipeline, per-shot damage types — is
	// available from get_battle_log for any battle whose id you kept, and there
	// is no way to enumerate your own past battles. A death clears the battle
	// state, so without this the one battle most worth reading is the one whose
	// id is already gone.
	LastBattleID string

	// Chat history (from get_chat_history response)
	LastChatHistory []ChatMessage

	// Last dock story (narrative description from dock response)
	LastDockStory string

	// Pending trades (from logged_in response)
	PendingTrades []map[string]any
}

// ChatMessage represents a chat message stored in game state.
type ChatMessage struct {
	ID        string
	Channel   string
	SenderID  string
	Sender    string
	Content   string
	TargetID  string
	Timestamp string
}

// ModuleDefinition represents a module's definition including stats and requirements.
// Server commands that return this struct:
//   - get_ship (in payload.modules array with full stats)
//   - logged_in (embedded in player.modules map)
type ModuleDefinition struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"` // "weapon", "defense", "utility", etc.
	Description string `json:"description"`
	TypeID      string `json:"type_id,omitempty"` // Module type ID (e.g., "survey_scanner_i")
}

// copyStringFloatMap returns a shallow copy of m; returns nil if m is nil.
func copyStringFloatMap(m map[string]float64) map[string]float64 {
	if m == nil {
		return nil
	}
	out := make(map[string]float64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// copySkillDefsMap returns a shallow copy of m; returns nil if m is nil.
func copySkillDefsMap(m map[string]SkillDefinition) map[string]SkillDefinition {
	if m == nil {
		return nil
	}
	out := make(map[string]SkillDefinition, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// copyModuleDefsMap returns a shallow copy of m; returns nil if m is nil.
func copyModuleDefsMap(m map[string]ModuleDefinition) map[string]ModuleDefinition {
	if m == nil {
		return nil
	}
	out := make(map[string]ModuleDefinition, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Clone creates a deep copy of the state for safe concurrent access
func (s *State) Clone() *State {
	s.Mu.Lock()
	defer s.Mu.Unlock()

	cargoCopy := make([]map[string]any, len(s.Cargo))
	for i, item := range s.Cargo {
		cargoCopy[i] = make(map[string]any, len(item))
		for k, v := range item {
			cargoCopy[i][k] = v
		}
	}

	poisCopy := make([]POI, len(s.System.POIs))
	copy(poisCopy, s.System.POIs)

	connectionsCopy := make([]ConnectionInfo, len(s.System.Connections))
	copy(connectionsCopy, s.System.Connections)

	nearbyCopy := make([]NearbyPlayer, len(s.Nearby))
	copy(nearbyCopy, s.Nearby)

	// Ship is copied by value below, which duplicates its scalar fields but
	// leaves its slices aliased to the live state — and the client mutates the
	// hold IN PLACE (removeShipCargo compacts with `Cargo[:0]`), so a caller
	// iterating a "snapshot" would watch its own contents shift left underneath
	// it. That is exactly what made deposit_all visit items 0, 2, 4 of a 5-item
	// hold and then read stale tail entries. Copy them out explicitly.
	//
	// Both preserve nil-ness: a nil hold must clone as nil, not as an empty
	// slice, or reflect.DeepEqual comparisons against a fresh Ship stop matching.
	shipCopy := s.Ship
	if s.Ship.Cargo != nil {
		shipCopy.Cargo = make([]CargoItem, len(s.Ship.Cargo))
		copy(shipCopy.Cargo, s.Ship.Cargo)
	}
	if s.Ship.Modules != nil {
		shipCopy.Modules = make([]string, len(s.Ship.Modules))
		copy(shipCopy.Modules, s.Ship.Modules)
	}

	cloned := &State{
		Username:        s.Username,
		Password:        s.Password,
		Doc:             s.Doc,
		CurrentSystem:   s.CurrentSystem,
		CurrentPOI:      s.CurrentPOI,
		Traveling:       s.Traveling,
		Died:            s.Died,
		LastWreck:       s.LastWreck,
		ServerVersion:   s.ServerVersion,
		Credits:         s.Credits,
		Fuel:            s.Fuel,
		MaxFuel:         s.MaxFuel,
		Hull:            s.Hull,
		MaxHull:         s.MaxHull,
		Cargo:           cargoCopy,
		MaxCargo:        s.MaxCargo,
		CurrentTick:     s.CurrentTick,
		LastKill:        s.LastKill,
		LastCapture:     s.LastCapture,
		LastPrizeUpdate: s.LastPrizeUpdate,
		ServerTimestamp: s.ServerTimestamp,
		Player:          s.Player,
		Ship:            shipCopy,
		System: SystemData{
			ID:              s.System.ID,
			Name:            s.System.Name,
			Description:     s.System.Description,
			Empire:          s.System.Empire,
			PoliceLevel:     s.System.PoliceLevel,
			FrontierTier:    s.System.FrontierTier,
			SecurityStatus:  s.System.SecurityStatus,
			IsStronghold:    s.System.IsStronghold,
			Online:          s.System.Online,
			POIs:            poisCopy,
			Connections:     connectionsCopy,
			Discovered:      s.System.Discovered,
			Position:        s.System.Position,
			DiscoveredBy:    s.System.DiscoveredBy,
			ShipPOI:         s.System.ShipPOI,
			LastVisitedTick: s.System.LastVisitedTick,
		},
		ModuleDefinitions: copyModuleDefsMap(s.ModuleDefinitions),
		LastMapUpdate:     s.LastMapUpdate,
		Nearby:            nearbyCopy,
		InCombat:          s.InCombat,
		PirateName:        s.PirateName,
		PirateTier:        s.PirateTier,
		PirateID:          s.PirateID,
		LastDamage:        s.LastDamage,
		LastHazardDose:    s.LastHazardDose.clone(),
		MinesSeen:         copyMineSightings(s.MinesSeen),
		MinesCheckedPOI:   s.MinesCheckedPOI,
		ActiveHold:        s.ActiveHold.clone(),
		ServerRestart:     s.ServerRestart.clone(),
		LastRestartAt:     s.LastRestartAt,
		LastBattleID:      s.LastBattleID,
		SkillXP:           copyStringFloatMap(s.SkillXP),
		SkillNextLevelXP:  copyStringFloatMap(s.SkillNextLevelXP),
		SkillDefinitions:  copySkillDefsMap(s.SkillDefinitions),
		InBattle:          s.InBattle,
		LastDockStory:     s.LastDockStory,
	}

	// Clone battle state if present
	if s.BattleState != nil {
		bs := *s.BattleState
		if len(s.BattleState.Participants) > 0 {
			bs.Participants = make([]BattleParticipant, len(s.BattleState.Participants))
			copy(bs.Participants, s.BattleState.Participants)
		}
		if s.BattleState.CombatState != nil {
			cs := *s.BattleState.CombatState
			bs.CombatState = &cs
		}
		cloned.BattleState = &bs
	}

	// Clone pending trades if present
	if len(s.PendingTrades) > 0 {
		cloned.PendingTrades = make([]map[string]any, len(s.PendingTrades))
		for i, trade := range s.PendingTrades {
			cloned.PendingTrades[i] = make(map[string]any, len(trade))
			maps.Copy(cloned.PendingTrades[i], trade)
		}
	}

	// Clone chat history if present
	if len(s.LastChatHistory) > 0 {
		cloned.LastChatHistory = make([]ChatMessage, len(s.LastChatHistory))
		copy(cloned.LastChatHistory, s.LastChatHistory)
	}

	// Clone travel progress if present
	if s.TravelProgress != nil {
		cloned.TravelProgress = &TravelProgress{
			Progress:    s.TravelProgress.Progress,
			Destination: s.TravelProgress.Destination,
			Type:        s.TravelProgress.Type,
			ArrivalTick: s.TravelProgress.ArrivalTick,
		}
	}

	return cloned
}

// IsDocked returns whether the ship is currently docked
func (s *State) IsDocked() bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.Doc
}

// GetCurrentSystem returns the current system name
func (s *State) GetCurrentSystem() string {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.CurrentSystem
}

// GetCredits returns the current credits
func (s *State) GetCredits() float64 {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.Credits
}

// GetFuel returns current and max fuel
func (s *State) GetFuel() (float64, float64) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.Fuel, s.MaxFuel
}

// GetSystem returns the current system data
func (s *State) GetSystem() SystemData {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.System
}

// GetTick returns the current game tick
func (s *State) GetTick() int64 {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.CurrentTick
}

// GetNearbyPlayers returns the list of nearby players
func (s *State) GetNearbyPlayers() []NearbyPlayer {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.Nearby
}

// RouteStep represents a step in a route from find_route.
type RouteStep struct {
	SystemID string `json:"system_id"`
	Name     string `json:"name"`
	Jumps    int    `json:"jumps"`
	// ViaGate is true when the hop INTO this step crosses a player-built jump
	// gate (v0.720.0); it is flown with a normal jump. GateToll is the credits
	// the gate charges for that hop (omitted when free).
	ViaGate  bool `json:"via_gate,omitempty"`
	GateToll int  `json:"gate_toll,omitempty"`
}

// MarketListing represents a single market listing (NPC or player exchange order).
// Server commands that return this struct:
//   - get_listings (in payload.listings array)
type MarketListing struct {
	ItemID       string  `json:"item_id"`
	ItemType     string  `json:"item_type"`
	Quantity     float64 `json:"quantity"`
	PricePerUnit float64 `json:"price_per_unit"`
	TotalPrice   float64 `json:"total_price"`
	Type         string  `json:"type"` // 'buy' or 'sell'
	ListedBy     string  `json:"listed_by,omitempty"`
}

// MarketSnapshot represents a captured market state.
// This is an internal client-side structure for data collection, NOT a server response.
type MarketSnapshot struct {
	SystemID    string          `json:"system_id"`
	SystemName  string          `json:"system_name"`
	StationID   string          `json:"station_id"`
	StationName string          `json:"station_name"`
	GameTick    int64           `json:"game_tick"`
	Listings    []MarketListing `json:"listings"`
	CapturedAt  time.Time       `json:"captured_at"`
}
