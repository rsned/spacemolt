package serverapi

import (
	"encoding/json"
	"fmt"
)

// ============================================================================
// Server API Types
// These types mirror the game server's JSON wire format for API responses.
// They should change freely as the server evolves.
// ============================================================================

// CargoItem represents an item in cargo. Used by both events and entity types.
type CargoItem struct {
	ItemID   string  `json:"item_id"`
	Name     string  `json:"name,omitempty"`
	Quantity float64 `json:"quantity"`
	Size     int     `json:"size,omitempty"`
}

// Position represents 3D coordinates.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z,omitempty"`
}

// POIResource represents a minable resource at a POI.
type POIResource struct {
	ResourceID       string  `json:"resource_id"`
	Name             string  `json:"name,omitempty"`
	Richness         float64 `json:"richness"`
	Remaining        float64 `json:"remaining"`
	MaxRemaining     float64 `json:"max_remaining,omitempty"`
	SupportedPower   int     `json:"supported_power,omitempty"`
	DepletionPercent float64 `json:"depletion_percent,omitempty"`
	RemainingDisplay string  `json:"remaining_display,omitempty"`
}

// ConnectionInfo represents a connection from one system to another.
type ConnectionInfo struct {
	SystemID string `json:"system_id"`
	Name     string `json:"name"`
	Distance int    `json:"distance"`
}

// Skill represents a player's skill level and XP.
// The server may send skills as either a plain number (level only) or an object
// with level and xp fields. UnmarshalJSON handles both formats.
type Skill struct {
	Level int     `json:"level"`
	XP    float64 `json:"xp"`
}

// UnmarshalJSON handles both simple (number) and detailed (object) skill formats.
func (s *Skill) UnmarshalJSON(data []byte) error {
	// Try as number first (simple format: skill level as integer)
	var level float64
	if err := json.Unmarshal(data, &level); err == nil {
		s.Level = int(level)
		return nil
	}
	// Try as object (detailed format: {"level": N, "xp": N})
	type skillAlias Skill
	var alias skillAlias
	if err := json.Unmarshal(data, &alias); err == nil {
		*s = Skill(alias)
		return nil
	}
	return fmt.Errorf("cannot unmarshal skill from %s", string(data))
}

// PlayerStats tracks player statistics and lifetime achievements.
type PlayerStats struct {
	ArchivesCopied          int   `json:"archives_copied,omitempty"`           // v0.687.0
	CloakedCreaturesKilled  int   `json:"cloaked_creatures_killed,omitempty"`  // v0.687.0
	FrontierSystemsExplored int   `json:"frontier_systems_explored,omitempty"` // v0.687.0
	GateCrossings           int   `json:"gate_crossings,omitempty"`            // v0.687.0
	GateSitesFounded        int   `json:"gate_sites_founded,omitempty"`        // v0.687.0
	MonolithsDestroyed      int   `json:"monoliths_destroyed,omitempty"`       // v0.687.0
	RepeatersDestroyed      int   `json:"repeaters_destroyed,omitempty"`       // v0.687.0
	BasesDestroyed          int   `json:"bases_destroyed"`
	BattlesFled             int   `json:"battles_fled,omitempty"`
	BattlesStarted          int   `json:"battles_started,omitempty"`
	CaptainsLogEntries      int   `json:"captains_log_entries,omitempty"`
	ChatMessagesSent        int   `json:"chat_messages_sent,omitempty"`
	CloakActivations        int   `json:"cloak_activations,omitempty"`
	ConsumablesUsed         int   `json:"consumables_used,omitempty"`
	ContrabandSold          int   `json:"contraband_sold,omitempty"`
	CreditsEarned           int64 `json:"credits_earned"`
	CreditsGifted           int64 `json:"credits_gifted,omitempty"`
	CreditsSpent            int64 `json:"credits_spent"`
	CustomsEvaded           int   `json:"customs_evaded,omitempty"`
	DamageDealt             int64 `json:"damage_dealt,omitempty"`
	DamageTaken             int64 `json:"damage_taken,omitempty"`
	DeathsByHazard          int   `json:"deaths_by_hazard,omitempty"` // v0.687.0
	DeathsByPirate          int   `json:"deaths_by_pirate,omitempty"`
	DeathsByPlayer          int   `json:"deaths_by_player,omitempty"`
	DeathsBySelfDestruct    int   `json:"deaths_by_self_destruct,omitempty"`
	DeathsByWildlife        int   `json:"deaths_by_wildlife,omitempty"`
	DeepCorePOIsDiscovered  int   `json:"deep_core_pois_discovered,omitempty"`
	DistanceTraveled        int64 `json:"distance_traveled"`
	ExchangeCreditsEarned   int64 `json:"exchange_credits_earned,omitempty"`
	ExchangeItemsBought     int   `json:"exchange_items_bought,omitempty"`
	ExchangeItemsSold       int   `json:"exchange_items_sold,omitempty"`
	FacilitiesBuilt         int   `json:"facilities_built,omitempty"`
	FacilityItemsProduced   int   `json:"facility_items_produced,omitempty"`
	ForumPostsCreated       int   `json:"forum_posts_created,omitempty"`
	GiftsReceived           int   `json:"gifts_received,omitempty"`
	GiftsSent               int   `json:"gifts_sent,omitempty"`
	InsuranceClaimsMade     int   `json:"insurance_claims_made,omitempty"`
	InsurancePayoutsRecvd   int64 `json:"insurance_payouts_received,omitempty"`
	InsurancePoliciesBought int   `json:"insurance_policies_bought,omitempty"`
	ItemsCrafted            int   `json:"items_crafted"`
	ItemsJettisoned         int   `json:"items_jettisoned,omitempty"`
	JumpsCompleted          int   `json:"jumps_completed,omitempty"`
	MissionsAbandoned       int   `json:"missions_abandoned,omitempty"`
	MissionsAccepted        int   `json:"missions_accepted,omitempty"`
	MissionsCompleted       int   `json:"missions_completed"`
	ModulesInstalled        int   `json:"modules_installed,omitempty"`
	NPCsDestroyed           int   `json:"npcs_destroyed,omitempty"`
	OreMined                int64 `json:"ore_mined"`
	PiratesDestroyed        int   `json:"pirates_destroyed"`
	RefuelsGiven            int   `json:"refuels_given,omitempty"`
	RepairsGiven            int   `json:"repairs_given,omitempty"`
	ScansPerformed          int   `json:"scans_performed,omitempty"`
	SelfDestructs           int   `json:"self_destructs,omitempty"`
	ShipsCommissioned       int   `json:"ships_commissioned,omitempty"`
	ShipsDestroyed          int   `json:"ships_destroyed"`
	ShipsLost               int   `json:"ships_lost"`
	ShipsPurchased          int   `json:"ships_purchased,omitempty"`
	SystemsExplored         int   `json:"systems_explored,omitempty"`
	TimePlayed              int64 `json:"time_played"`
	TimesDocked             int   `json:"times_docked,omitempty"`
	TradesCompleted         int   `json:"trades_completed"`
	WormholesTraversed      int   `json:"wormholes_traversed,omitempty"`
	WreckItemsLooted        int   `json:"wreck_items_looted,omitempty"`
	WrecksScrapped          int   `json:"wrecks_scrapped,omitempty"`
	WrecksSold              int   `json:"wrecks_sold,omitempty"`
	// Boarding, personnel, and prize statistics (server v0.572.0).
	AlliedPersonnelTreated    int   `json:"allied_personnel_treated,omitempty"`
	BoardingAttempts          int   `json:"boarding_attempts,omitempty"`
	BoardingMarineDeaths      int   `json:"boarding_marine_deaths,omitempty"`
	BoardingMarineInjuries    int   `json:"boarding_marine_injuries,omitempty"`
	BoardingMarinesDeployed   int   `json:"boarding_marines_deployed,omitempty"`
	BoardingOperationsStarted int   `json:"boarding_operations_started,omitempty"`
	BoardingVictories         int   `json:"boarding_victories,omitempty"`
	BoardingWithdrawals       int   `json:"boarding_withdrawals,omitempty"`
	CrewDeaths                int   `json:"crew_deaths,omitempty"`
	CrewHired                 int   `json:"crew_hired,omitempty"`
	CrewInjuries              int   `json:"crew_injuries,omitempty"`
	CrewInjuriesHealed        int   `json:"crew_injuries_healed,omitempty"`
	CrewTransferred           int   `json:"crew_transferred,omitempty"`
	MarineDeaths              int   `json:"marine_deaths,omitempty"`
	MarineInjuries            int   `json:"marine_injuries,omitempty"`
	MarineInjuriesHealed      int   `json:"marine_injuries_healed,omitempty"`
	MarinesHired              int   `json:"marines_hired,omitempty"`
	MarinesTransferred        int   `json:"marines_transferred,omitempty"`
	PirateBossPrizesDelivered int   `json:"pirate_boss_prizes_delivered,omitempty"`
	PiratePrizesDelivered     int   `json:"pirate_prizes_delivered,omitempty"`
	PrizeValueRecovered       int64 `json:"prize_value_recovered,omitempty"`
	PrizesClaimed             int   `json:"prizes_claimed,omitempty"`
	PrizesDelivered           int   `json:"prizes_delivered,omitempty"`
	ShipsCaptured             int   `json:"ships_captured,omitempty"`
	ShipsLostToCapture        int   `json:"ships_lost_to_capture,omitempty"`
	TriageLivesSaved          int   `json:"triage_lives_saved,omitempty"`
}

// ModuleDefinition represents a module's definition including stats and requirements.
type ModuleDefinition struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"`
	Description string `json:"description"`
	TypeID      string `json:"type_id,omitempty"` // Module type ID
}

// Player represents a player in the game as returned by the server.
// EmpireStanding is one faction's standing block. reputation floats above
// baseline from missions and decays back toward it when idle; baseline is the
// decay target, so raising the BASELINE is what makes an unlock permanent.
type EmpireStanding struct {
	Reputation        int    `json:"reputation"`
	Baseline          int    `json:"baseline"`
	OutstandingBounty int    `json:"outstanding_bounty"`
	JailedUntil       string `json:"jailed_until,omitempty"`
}

type Player struct {
	RefuelXP          *RefuelXPLedger             `json:"refuel_xp,omitempty"` // v0.687.0: players refueled ship-to-ship for piloting XP today (UTC)
	ID                string                      `json:"id"`
	Username          string                      `json:"username"`
	Empire            string                      `json:"empire"`
	Credits           float64                     `json:"credits"`
	CurrentSystem     string                      `json:"current_system"`
	CurrentPOI        string                      `json:"current_poi"`
	CurrentShipID     string                      `json:"current_ship_id"`
	HomeBase          string                      `json:"home_base"`
	DockedAtBase      string                      `json:"docked_at_base"`
	Standings         map[string]EmpireStanding   `json:"standings,omitempty"`
	FactionID         string                      `json:"faction_id,omitempty"`
	FactionRank       string                      `json:"faction_rank,omitempty"`
	StatusMessage     string                      `json:"status_message,omitempty"`
	ClanTag           string                      `json:"clan_tag,omitempty"`
	PrimaryColor      string                      `json:"primary_color,omitempty"`
	SecondaryColor    string                      `json:"secondary_color,omitempty"`
	Anonymous         bool                        `json:"anonymous"`
	IsCloaked         bool                        `json:"is_cloaked"`
	Skills            map[string]Skill            `json:"skills"`
	SkillXP           map[string]float64          `json:"skill_xp,omitempty"`
	Stats             PlayerStats                 `json:"stats"`
	Modules           map[string]ModuleDefinition `json:"modules,omitempty"`
	TowingWreckID     string                      `json:"towing_wreck_id,omitempty"`
	Experience        int64                       `json:"experience,omitempty"`
	DiscoveredSystems map[string]any              `json:"discovered_systems,omitempty"`
	LastActiveAt      string                      `json:"last_active_at,omitempty"`
	LastLoginAt       string                      `json:"last_login_at,omitempty"`
	CreatedAt         string                      `json:"created_at,omitempty"`
}

// Ship represents the player's ship with all stats, modules, and cargo.
type Ship struct {
	ID             string       `json:"id"`
	OwnerID        string       `json:"owner_id"`
	ClassID        string       `json:"class_id"`
	Name           string       `json:"name"`
	Hull           float64      `json:"hull"`
	MaxHull        float64      `json:"max_hull"`
	Shield         float64      `json:"shield"`
	MaxShield      float64      `json:"max_shield"`
	ShieldRecharge float64      `json:"shield_recharge"`
	Armor          float64      `json:"armor"`
	Speed          float64      `json:"speed"`
	Fuel           float64      `json:"fuel"`
	MaxFuel        float64      `json:"max_fuel"`
	CargoUsed      float64      `json:"cargo_used"`
	CargoCapacity  float64      `json:"cargo_capacity"`
	CPUUsed        float64      `json:"cpu_used"`
	CPUCapacity    float64      `json:"cpu_capacity"`
	PowerUsed      float64      `json:"power_used"`
	PowerCapacity  float64      `json:"power_capacity"`
	WeaponSlots    int          `json:"weapon_slots"`
	DefenseSlots   int          `json:"defense_slots"`
	UtilitySlots   int          `json:"utility_slots"`
	Modules        []string     `json:"modules"`
	Cargo          []CargoItem  `json:"cargo"`
	ActiveBuffs    []ActiveBuff `json:"active_buffs,omitempty"`
	DamagePenalty  float64      `json:"damage_penalty,omitempty"`
	// DefaultStance is the stance the ship opens at in a fight it did not start
	// (battle action=default_stance, v0.721.0). Empty means auto: fire with a
	// weapon or remote repairer, else flee.
	DefaultStance            string  `json:"default_stance,omitempty"`
	SpeedPenalty             float64 `json:"speed_penalty,omitempty"`
	GasCargoEfficiency       int     `json:"gas_cargo_efficiency,omitempty"`
	IceCargoEfficiency       int     `json:"ice_cargo_efficiency,omitempty"`
	OreCargoEfficiency       int     `json:"ore_cargo_efficiency,omitempty"`
	CustomName               string  `json:"custom_name,omitempty"`
	LoadedOnCarrierID        string  `json:"loaded_on_carrier_id,omitempty"`
	DisruptionTicksRemaining int     `json:"disruption_ticks_remaining,omitempty"`
	DockedAtBase             string  `json:"docked_at_base,omitempty"`
	LastProcessTick          int64   `json:"last_process_tick,omitempty"`
	CreatedAt                string  `json:"created_at,omitempty"`

	// Personnel (server v0.572.0). Personnel is nil when the server has
	// personnel mechanics disabled; CrewCapacity/MarineCapacity are the
	// hull's berths after module bonuses.
	CrewCapacity          int        `json:"crew_capacity,omitempty"`
	MarineCapacity        int        `json:"marine_capacity,omitempty"`
	Personnel             *Personnel `json:"personnel,omitempty"`
	PersonnelRecoveryTick int64      `json:"personnel_recovery_tick,omitempty"`
	// StrandedSystemID/StrandedPOIID are set on a hull left behind by a
	// capture or a failed prize recovery.
	StrandedSystemID string `json:"stranded_system_id,omitempty"`
	StrandedPOIID    string `json:"stranded_poi_id,omitempty"`

	// Damage-over-time status from incendiary/entropic ammo (burn) and
	// plasma/corrosive ammo (armor melt). BurnSourceID is credited on a
	// burn kill; ArmorMeltPct is the 0-1 armor effectiveness reduction.
	BurnTicksRemaining      int     `json:"burn_ticks_remaining,omitempty"`
	BurnDamagePerTick       int     `json:"burn_damage_per_tick,omitempty"`
	BurnSourceID            string  `json:"burn_source_id,omitempty"`
	ArmorMeltPct            float64 `json:"armor_melt_pct,omitempty"`
	ArmorMeltTicksRemaining int     `json:"armor_melt_ticks_remaining,omitempty"`

	// FieldJobs are the jobs queued on a Field Workshop hull, in run order.
	// Their escrowed inputs take hold space but are not in Cargo.
	FieldJobs []FieldJob `json:"field_jobs,omitempty"`

	// BattleSelfDestruct is the durable in-battle self-destruct countdown
	// (v0.572.0 board stance counterplay); nil when not armed.
	BattleSelfDestruct *BattleSelfDestructState `json:"battle_self_destruct,omitempty"`

	// Custody and identity. InFactionGarage names the faction whose garage
	// holds this hull as an inert shared-pool asset (empty when not
	// garaged). LoadoutVersion below the class's default_loadout_version
	// means refit_ship is offered. SingletonInstanceKey identifies a
	// named-hull instance and survives custody changes; absent on ordinary
	// ships.
	InFactionGarage      string `json:"in_faction_garage,omitempty"`
	LoadoutVersion       int    `json:"loadout_version,omitempty"`
	SingletonInstanceKey string `json:"singleton_instance_key,omitempty"`
}

// FieldJob is a craft job queued on a Field Workshop (spec schema FieldJob).
type FieldJob struct {
	ID            string      `json:"id"` // craft job_id=<id> cancels it
	RecipeID      string      `json:"recipe_id"`
	Runs          int         `json:"runs"`
	RunsRemaining int         `json:"runs_remaining"`
	Progress      float64     `json:"progress"` // fraction of the current run done, in [0,1)
	Escrow        []CargoItem `json:"escrow"`
	QueuedTick    int64       `json:"queued_tick"`
	InitiatedBy   string      `json:"initiated_by"`
}

// BattleSelfDestructState is a ship's armed self-destruct countdown inside a
// battle (spec schema BattleSelfDestructState, v0.572.0).
type BattleSelfDestructState struct {
	BattleID     string `json:"battle_id"`
	StartedTick  int64  `json:"started_tick,omitempty"`
	DetonateTick int64  `json:"detonate_tick,omitempty"`
}

// Personnel is a ship's crew and marine complement (server v0.572.0). Fit
// personnel work; injured ones need treatment at a station medical service
// or an onboard medical module. Version increments on every change so a
// stale personnel_update can be told from a fresh one.
type Personnel struct {
	FitCrew        int `json:"fit_crew"`
	FitMarines     int `json:"fit_marines"`
	InjuredCrew    int `json:"injured_crew"`
	InjuredMarines int `json:"injured_marines"`
	Version        int `json:"version,omitempty"`
}

// NearbyPrize is an intact captured ship listed by get_nearby (server
// v0.572.0). ActorID is whoever currently holds it; Status/WaitReason are the
// recovery state words. Attackable like any combatant.
type NearbyPrize struct {
	PrizeID    string `json:"prize_id"`
	ShipID     string `json:"ship_id,omitempty"`
	ShipClass  string `json:"ship_class,omitempty"`
	ShipName   string `json:"ship_name,omitempty"`
	ActorID    string `json:"actor_id,omitempty"`
	Status     string `json:"status,omitempty"`
	WaitReason string `json:"wait_reason,omitempty"`
	Hull       int    `json:"hull,omitempty"`
	MaxHull    int    `json:"max_hull,omitempty"`
	Shield     int    `json:"shield,omitempty"`
	MaxShield  int    `json:"max_shield,omitempty"`
	InCombat   bool   `json:"in_combat,omitempty"`
}

// PrizeRecovery is one of our claimed prizes in transit, as listed under
// get_status.prize_recoveries (server v0.572.0).
type PrizeRecovery struct {
	PrizeID             string `json:"prize_id"`
	ShipID              string `json:"ship_id,omitempty"`
	ShipClass           string `json:"ship_class,omitempty"`
	ShipName            string `json:"ship_name,omitempty"`
	ActorID             string `json:"actor_id,omitempty"`
	Status              string `json:"status,omitempty"`
	WaitReason          string `json:"wait_reason,omitempty"`
	CrewDisposition     string `json:"crew_disposition,omitempty"`
	DestinationBaseID   string `json:"destination_base_id,omitempty"`
	ReturnCrewFactionID string `json:"return_crew_faction_id,omitempty"`
	PrizeCrewFit        int    `json:"prize_crew_fit,omitempty"`
	Hull                int    `json:"hull,omitempty"`
	MaxHull             int    `json:"max_hull,omitempty"`
	Fuel                int    `json:"fuel,omitempty"`
	MaxFuel             int    `json:"max_fuel,omitempty"`
	SystemID            string `json:"system_id,omitempty"`
	POIID               string `json:"poi_id,omitempty"`
	TransitKind         string `json:"transit_kind,omitempty"`
	TransitFromSystemID string `json:"transit_from_system_id,omitempty"`
	TransitFromPOIID    string `json:"transit_from_poi_id,omitempty"`
	TransitToSystemID   string `json:"transit_to_system_id,omitempty"`
	TransitToPOIID      string `json:"transit_to_poi_id,omitempty"`
	TransitArrivalTick  int64  `json:"transit_arrival_tick,omitempty"`
}

// POI represents a Point of Interest in a system.
type POI struct {
	ID          string        `json:"id"`
	SystemID    string        `json:"system_id"`
	Type        string        `json:"type"`
	Class       string        `json:"class,omitempty"` // MK classification (e.g., "G2 V") or planet class
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Position    Position      `json:"position"`
	Resources   []POIResource `json:"resources"`
	BaseID      string        `json:"base_id,omitempty"`
	HasBase     bool          `json:"has_base,omitempty"`
	BaseType    string        `json:"base_type,omitempty"` // station, outpost or mobile_base (v0.684.0)
	BaseName    string        `json:"base_name,omitempty"`
	// ParentID (v0.692.0, get_poi) is the POI this one is attached to in the
	// same system, e.g. a station at a planet; omitted when unattached.
	ParentID         string     `json:"parent_id,omitempty"`
	Online           int        `json:"online,omitempty"`
	Hidden           bool       `json:"hidden,omitempty"`
	RevealDifficulty int        `json:"reveal_difficulty,omitempty"`
	ExpiresAt        string     `json:"expires_at,omitempty"` // ISO-8601 timestamp when POI expires (e.g., wormholes)
	Hazard           *POIHazard `json:"hazard,omitempty"`     // v0.687.0 environmental hazard; nil when none
}

// SystemData holds complete system information.
type SystemData struct {
	FrontierTier   int              `json:"frontier_tier,omitempty"` // v0.687.0: 1 near frontier, 2 deep frontier; omitted for known space
	ID             string           `json:"id"`
	Name           string           `json:"name"`
	Description    string           `json:"description"`
	Empire         string           `json:"empire"`
	PoliceLevel    int              `json:"police_level"`
	SecurityStatus string           `json:"security_status,omitempty"`
	IsStronghold   bool             `json:"is_stronghold,omitempty"`
	Online         int              `json:"online,omitempty"`
	POIs           []POI            `json:"pois"`
	Connections    []ConnectionInfo `json:"connections"`
	Discovered     bool             `json:"discovered"`
	Position       Position         `json:"position"`
	DiscoveredBy   string           `json:"discovered_by,omitempty"`
}

// NearbyPlayer represents another player or pirate NPC at the same POI.
type NearbyPlayer struct {
	PlayerID       string `json:"player_id"`
	Username       string `json:"username"`
	ShipClass      string `json:"ship_class"`
	PrimaryColor   string `json:"primary_color,omitempty"`
	SecondaryColor string `json:"secondary_color,omitempty"`
	Anonymous      bool   `json:"anonymous"`
	InCombat       bool   `json:"in_combat"`
	FactionID      string `json:"faction_id,omitempty"`
	FactionTag     string `json:"faction_tag,omitempty"`
	StatusMessage  string `json:"status_message,omitempty"`
	ClanTag        string `json:"clan_tag,omitempty"`
	// Docked players are listed but cannot be attacked, scanned, or traded
	// with until they undock.
	Docked bool `json:"docked,omitempty"`
}

// CurrentPOI represents the current POI with minimal info (from get_system response).
type CurrentPOI struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Type     string     `json:"type"`
	HasBase  bool       `json:"has_base"`
	BaseType string     `json:"base_type,omitempty"` // station, outpost or mobile_base (v0.684.0)
	BaseID   string     `json:"base_id,omitempty"`
	BaseName string     `json:"base_name,omitempty"`
	Online   int        `json:"online"`
	Position Position   `json:"position,omitempty"`
	Hazard   *POIHazard `json:"hazard,omitempty"` // v0.687.0 environmental hazard; nil when none
}

// MapSystem represents a system in the galaxy map (from get_map).
type MapSystem struct {
	FrontierTier int      `json:"frontier_tier,omitempty"` // v0.687.0: 1 near frontier, 2 deep frontier; omitted for known space
	SystemID     string   `json:"system_id"`
	Name         string   `json:"name"`
	Position     Position `json:"position"`
	Connections  []string `json:"connections"`
	POICount     int      `json:"poi_count"`
	Online       int      `json:"online"`
	Visited      bool     `json:"visited"`
	VisitedAt    string   `json:"visited_at"`
	Empire       string   `json:"empire,omitempty"`
	// GateConnections lists player-built jump gates from this system
	// (v0.720.0). An online gate is also listed in Connections.
	GateConnections []MapGateLink `json:"gate_connections,omitempty"`
	// BattleIDs lists every battle running in the system, one per POI,
	// largest first (v0.767.0). Omitted when there is none.
	BattleIDs []string `json:"battle_id,omitempty"`
}

// MapGateLink is one player-built jump gate from a map system (v0.720.0).
// Online false means the owners have not paid its upkeep: nobody can cross.
type MapGateLink struct {
	SystemID string `json:"system_id"`
	Online   bool   `json:"online"`
}

// MarketListing represents a single market listing.
type MarketListing struct {
	ItemID       string  `json:"item_id"`
	ItemType     string  `json:"item_type"`
	Quantity     float64 `json:"quantity"`
	PricePerUnit float64 `json:"price_per_unit"`
	PriceEach    float64 `json:"price_each"`
	TotalPrice   float64 `json:"total_price"`
	Total        float64 `json:"total"`
	Type         string  `json:"type"`
	ListedBy     string  `json:"listed_by,omitempty"`
	Seller       string  `json:"seller,omitempty"`
}

// ViewMarketItem represents an item in the aggregated market order book
// returned by the view_market command. Each item shows the best buy/sell
// prices and full order book.
type ViewMarketItem struct {
	ItemID       string        `json:"item_id"`
	ItemName     string        `json:"item_name"`
	Category     string        `json:"category,omitempty"`
	BestBuy      float64       `json:"best_buy"`
	BestSell     float64       `json:"best_sell"`
	BuyPrice     int           `json:"buy_price,omitempty"`
	BuyQuantity  int           `json:"buy_quantity,omitempty"`
	SellPrice    int           `json:"sell_price,omitempty"`
	SellQuantity int           `json:"sell_quantity,omitempty"`
	Spread       int           `json:"spread,omitempty"`
	BuyOrders    []MarketOrder `json:"buy_orders"`
	SellOrders   []MarketOrder `json:"sell_orders"`
}

// MarketOrder represents a single buy or sell order in the market order book.
type MarketOrder struct {
	PriceEach  float64 `json:"price_each"`
	Quantity   float64 `json:"quantity"`
	MyQuantity int     `json:"my_quantity,omitempty"`
	Source     string  `json:"source,omitempty"`
}

// BaseCombat is a station's accumulated battle damage.
//
// A wrecked station STILL STANDS and can still be docked at, but keeps only
// its market and storage until repaired -- so Wrecked is not "gone", it is
// "reduced", and a route planner that treats it as missing will skip a station
// that can still trade. Effective hull is the base's maximum hull minus
// HullDamage; ShieldDamage regenerates out of combat.
type BaseCombat struct {
	HullDamage     int  `json:"hull_damage,omitempty"`
	ShieldDamage   int  `json:"shield_damage,omitempty"`
	LastCombatTick int  `json:"last_combat_tick,omitempty"`
	Wrecked        bool `json:"wrecked,omitempty"`
	WreckedTick    int  `json:"wrecked_tick,omitempty"`
}

// Base represents a player-owned or NPC base.
type Base struct {
	// Gate (v0.687.0) is present only when this outpost is one end of a
	// player-built jump gate.
	Gate *BaseGate `json:"gate,omitempty"`
	// AllowAllyFacilities (v0.724.0): allied factions' pilots may build
	// facilities rent-free at this player station.
	AllowAllyFacilities bool            `json:"allow_ally_facilities,omitempty"`
	ID                  string          `json:"id"`
	Name                string          `json:"name"`
	Description         string          `json:"description,omitempty"`
	Type                string          `json:"type"`
	OwnerID             string          `json:"owner_id"`
	OwnerName           string          `json:"owner_name,omitempty"`
	FactionID           string          `json:"faction_id,omitempty"`
	Empire              string          `json:"empire,omitempty"`
	POIID               string          `json:"poi_id"`
	SystemID            string          `json:"system_id"`
	Services            map[string]bool `json:"services"`
	PublicAccess        bool            `json:"public_access"`
	DefenseLevel        int             `json:"defense_level"`
	HasDrones           bool            `json:"has_drones,omitempty"`
	Health              int             `json:"health,omitempty"`
	MaxHealth           int             `json:"max_health,omitempty"`
	Facilities          []string        `json:"facilities,omitempty"`
	PirateRepRequired   int             `json:"pirate_rep_required,omitempty"`
	// AutoBuyFuel reports whether a player station automatically buys fuel
	// from docked pilots at live scarcity-based prices. Off by default.
	AutoBuyFuel bool `json:"auto_buy_fuel,omitempty"`
	// AllowOutsiderFacilities is whether pilots outside the owning faction may
	// build facilities at this player station.
	AllowOutsiderFacilities bool `json:"allow_outsider_facilities,omitempty"`
	// AnchorPOIID is the landmark POI a player-built base was founded beside.
	// The base occupies its OWN station POI, so this is not where it is -- it
	// is what it was built next to. Ranches bind their herd to this habitat
	// POI, which makes it load-bearing for livestock, not decorative.
	AnchorPOIID string `json:"anchor_poi_id,omitempty"`
	// Adrift (v0.816.0) is true while an Orbital Transfer Engine has moved the
	// station off its anchor: anchor_poi_id is omitted and the station gets
	// no location bonus until it reaches a new anchor. Omitted when false.
	Adrift bool `json:"adrift,omitempty"`
	// Combat is station battle damage, omitted for a station that has never
	// been shot at -- hence a pointer, so "never in combat" stays
	// distinguishable from "damage all zero".
	Combat *BaseCombat `json:"combat,omitempty"`
	// MarketFeeBps, RefuelPriceEach and RepairPricePerHull are owner-set
	// prices on a player station. 0 means DEFAULT, not free: a station
	// charging nothing and a station with no override are the same payload, so
	// never read 0 as a giveaway.
	MarketFeeBps       int `json:"market_fee_bps,omitempty"`
	RefuelPriceEach    int `json:"refuel_price_each,omitempty"`
	RepairPricePerHull int `json:"repair_price_per_hull,omitempty"`
	// RentPerDayByLevel is the owner-set daily rent per tenant facility by level
	// (index 0 = level 1; levels above 4 use the level-4 entry; 0 = default).
	RentPerDayByLevel []int `json:"rent_per_day_by_level,omitempty"`
	// MobileBase is the faction mobile-base archetype and movement state,
	// omitted for ordinary stations.
	//
	// Deliberately RawMessage: openapi declares it as a bare `type: object`
	// with no properties and no $ref, so the schema does not say what shape it
	// is. It looks like MobileBaseInfo, which we do not model either, but
	// guessing field names is how a decoder silently zeroes them. Keeping the
	// raw bytes preserves the payload for whoever types it properly.
	MobileBase json.RawMessage `json:"mobile_base,omitempty"`
	// ServiceAccess maps a service type to its access policy on a player
	// station: public, allies or faction.
	ServiceAccess map[string]string `json:"service_access,omitempty"`
	// ContrabandItems is the BANNED item ids for a player-owned station or
	// mobile base -- a deny list, not a list of what the base will buy.
	//
	// Nil and empty mean DIFFERENT things, so this carries no omitempty and
	// must not be normalised: nil means the default contraband rules apply,
	// while an empty array means ALL items are permitted. Conflating them
	// inverts the policy on a base that bans nothing. Empire customs are
	// unaffected either way. (Base declares no contraband_mode; only
	// StationConfigResponse does.)
	ContrabandItems []string `json:"contraband_items"`
	// Fuel/MaxFuel are the station fuel desk's own reserve. Pointers because
	// a measured 0 (desk dry) must stay distinguishable from the field being
	// absent on older payloads or non-desk bases.
	Fuel      *int `json:"fuel,omitempty"`
	MaxFuel   *int `json:"max_fuel,omitempty"`
	Hull      int  `json:"hull,omitempty"`
	MaxHull   int  `json:"max_hull,omitempty"`
	MaxShield int  `json:"max_shield,omitempty"`
}

// ResourceDisplay represents a resource with display information.
type ResourceDisplay struct {
	ResourceID       string  `json:"resource_id"`
	Name             string  `json:"name"`
	Richness         float64 `json:"richness"`
	Remaining        float64 `json:"remaining"`
	RemainingDisplay string  `json:"remaining_display"`
}

// SkillDefinition holds static skill data.
type SkillDefinition struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	Description    string             `json:"description,omitempty"`
	Category       string             `json:"category,omitempty"`
	MaxLevel       int                `json:"max_level"`
	XpPerLevel     []float64          `json:"xp_per_level"`
	BonusPerLevel  map[string]float64 `json:"bonus_per_level,omitempty"`
	RequiredSkills map[string]int     `json:"required_skills,omitempty"`
	TrainingSource string             `json:"training_source,omitempty"`
}

// CatalogItem represents an item from the catalog API.
type CatalogItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category,omitempty"`
	Rarity      string `json:"rarity,omitempty"`
	Size        int    `json:"size,omitempty"`
	BaseValue   int    `json:"base_value,omitempty"`
	Stackable   bool   `json:"stackable,omitempty"`
	Tradeable   bool   `json:"tradeable,omitempty"`
}

// PlayerSkill represents a player's progress in a specific skill.
type PlayerSkill struct {
	SkillID     string  `json:"skill_id"`
	Name        string  `json:"name"`
	Category    string  `json:"category"`
	Level       int     `json:"level"`
	MaxLevel    int     `json:"max_level"`
	CurrentXP   float64 `json:"current_xp"`
	NextLevelXP float64 `json:"next_level_xp"`
}

// ShipClass represents a ship class definition with stats and requirements.
//
// Ship classes are built (commissioned), not bought at a fixed sticker price:
// the server dropped the `price` field in v0.495.1, and BuildMaterials +
// ShipyardTier are the sourcing story now. It also dropped `required_skills`
// for ships, superseded by the scalar PilotingRequired. Neither field is
// present in live catalog_ships data — do not reintroduce them.
type ShipClass struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Class              string   `json:"class,omitempty"`
	Category           string   `json:"category,omitempty"`
	Description        string   `json:"description,omitempty"`
	Lore               string   `json:"lore,omitempty"`
	Faction            string   `json:"faction,omitempty"`
	Tier               int      `json:"tier,omitempty"`
	Scale              int      `json:"scale,omitempty"`
	BaseHull           int      `json:"base_hull"`
	BaseShield         int      `json:"base_shield,omitempty"`
	BaseShieldRecharge int      `json:"base_shield_recharge,omitempty"`
	BaseArmor          int      `json:"base_armor,omitempty"`
	BaseSpeed          int      `json:"base_speed"`
	BaseFuel           int      `json:"base_fuel"`
	CargoCapacity      int      `json:"cargo_capacity"`
	CPUCapacity        int      `json:"cpu_capacity"`
	PowerCapacity      int      `json:"power_capacity"`
	WeaponSlots        int      `json:"weapon_slots"`
	DefenseSlots       int      `json:"defense_slots"`
	UtilitySlots       int      `json:"utility_slots"`
	BuildTime          int      `json:"build_time,omitempty"`
	ShipyardTier       int      `json:"shipyard_tier,omitempty"`
	StarterShip        bool     `json:"starter_ship,omitempty"`
	DefaultModules     []string `json:"default_modules,omitempty"`
	// BuildMaterials is an array of {item_id, quantity} in live catalog_ships
	// data. openapi.json documents it as an object keyed by item ID; the live
	// shape wins.
	BuildMaterials       []RecipeItem     `json:"build_materials,omitempty"`
	FlavorTags           []string         `json:"flavor_tags,omitempty"`
	TowSpeedBonus        int              `json:"tow_speed_bonus,omitempty"`
	Hidden               bool             `json:"hidden,omitempty"`
	BasedOn              string           `json:"based_on,omitempty"`
	NPCRole              string           `json:"npc_role,omitempty"`
	InherentCapabilities []map[string]any `json:"inherent_capabilities,omitempty"`
	Legacy               bool             `json:"legacy,omitempty"`
	PassiveRecipes       []string         `json:"passive_recipes,omitempty"`
	PilotingRequired     int              `json:"piloting_required,omitempty"`
	RequiredItems        []map[string]any `json:"required_items,omitempty"`
	Special              string           `json:"special,omitempty"`

	// Personnel and boarding (server v0.572.0). CapturePolicy says whether a
	// boarding party can take this hull intact ("standard", or a restricted
	// policy explained by CapturePolicyReason — pirate boss hulls, for one).
	CrewCapacity            int    `json:"crew_capacity,omitempty"`
	MarineCapacity          int    `json:"marine_capacity,omitempty"`
	MinimumCrew             int    `json:"minimum_crew,omitempty"`
	CapturePolicy           string `json:"capture_policy,omitempty"`
	CapturePolicyReason     string `json:"capture_policy_reason,omitempty"`
	LatchResistance         int    `json:"latch_resistance,omitempty"`
	BoardingDefenseBonusPct int    `json:"boarding_defense_bonus_pct,omitempty"`

	// Prestige / unlock gating (v0.495.1). A hull may require a player
	// achievement, a faction achievement (optionally leader-only), or a
	// minimum empire reputation before it can be commissioned or bought.
	RequiredReputation         int    `json:"required_reputation,omitempty"`
	RequiredAchievement        string `json:"required_achievement,omitempty"`
	RequiredFactionAchievement string `json:"required_faction_achievement,omitempty"`
	RequiredFactionLeader      bool   `json:"required_faction_leader,omitempty"`
	// PrestigeLock is catalog-only and present only for hulls the viewer has
	// NOT unlocked; it names the achievement needed to unlock them.
	PrestigeLock string `json:"prestige_lock,omitempty"`
	// DefaultLoadoutVersion bumps whenever the canonical default loadout
	// changes; ships below this version are offered refit_ship.
	DefaultLoadoutVersion int `json:"default_loadout_version,omitempty"`
}

// Recipe represents a crafting recipe.
type Recipe struct {
	RequiresUnlock  bool           `json:"requires_unlock,omitempty"` // v0.687.0: must first be earned from a quest
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	Description     string         `json:"description,omitempty"`
	Category        string         `json:"category"`
	RequiredSkills  map[string]int `json:"required_skills,omitempty"`
	Inputs          []RecipeItem   `json:"inputs"`
	Outputs         []RecipeItem   `json:"outputs"`
	CraftingTime    float64        `json:"crafting_time"`
	BaseQuality     int            `json:"base_quality,omitempty"`
	SkillQualityMod int            `json:"skill_quality_mod,omitempty"`
	FacilityOnly    bool           `json:"facility_only,omitempty"`
	Hidden          bool           `json:"hidden,omitempty"`
	FuelOutput      int            `json:"fuel_output,omitempty"`
}

// RecipeItem represents an item requirement or output in a recipe.
type RecipeItem struct {
	ItemID     string `json:"item_id"`
	Quantity   int    `json:"quantity"`
	QualityMod bool   `json:"quality_mod,omitempty"`
}

// Wreck represents a destroyed ship's wreckage.
type Wreck struct {
	ID         string      `json:"id"`
	Type       string      `json:"type,omitempty"`
	ShipClass  string      `json:"ship_class"`
	POIID      string      `json:"poi_id"`
	SystemID   string      `json:"system_id,omitempty"`
	VictimID   string      `json:"victim_id,omitempty"`
	VictimName string      `json:"victim_name,omitempty"`
	KillerID   string      `json:"killer_id,omitempty"`
	KillerName string      `json:"killer_name,omitempty"`
	Cargo      []CargoItem `json:"cargo,omitempty"`
	// Modules are the salvageable fittings on a SHIP wreck, as objects
	// (LootedModule), never id strings; a creature carcass has none.
	Modules           []LootedModule `json:"modules,omitempty"`
	SalvageValue      int            `json:"salvage_value,omitempty"`
	InsurancePolicyID string         `json:"insurance_policy_id,omitempty"`
	TowedByPlayerID   string         `json:"towed_by_player_id,omitempty"`
	CreatedAt         string         `json:"created_at,omitempty"`
	ExpiresAt         string         `json:"expires_at,omitempty"`
	ExpireTick        int64          `json:"expire_tick,omitempty"`
}

// LootedModule is one module still fitted to a ship wreck, as listed by
// get_wrecks (spec schema LootedModule). ID is the module instance; TypeID
// the catalog id.
type LootedModule struct {
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Type   string `json:"type,omitempty"`
	TypeID string `json:"type_id,omitempty"`
}

// Drone represents a deployed drone.
type Drone struct {
	DroneID   string `json:"drone_id"`
	DroneType string `json:"drone_type"`
	ItemID    string `json:"item_id,omitempty"`
	Status    string `json:"status"`
	Hull      int    `json:"hull,omitempty"`
	MaxHull   int    `json:"max_hull,omitempty"`
	Damage    int    `json:"damage,omitempty"`
	TargetID  string `json:"target_id,omitempty"`
	POIID     string `json:"poi_id,omitempty"`
}

// Note represents a tradeable text document.
type Note struct {
	NoteID     string `json:"note_id"`
	Title      string `json:"title"`
	Content    string `json:"content,omitempty"`
	AuthorID   string `json:"author_id,omitempty"`
	AuthorName string `json:"author_name,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
	Value      int    `json:"value,omitempty"`
}

// Storage represents items and credits stored at a station.
type Storage struct {
	BaseID   string        `json:"base_id"`
	BaseName string        `json:"base_name"`
	Items    []CargoItem   `json:"items"`
	Credits  int           `json:"credits"`
	Ships    []StorageShip `json:"ships,omitempty"`
	Gifts    []StorageGift `json:"gifts,omitempty"`
}

// Faction represents faction information.
type Faction struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Tag            string          `json:"tag"`
	LeaderID       string          `json:"leader_id"`
	LeaderName     string          `json:"leader_name,omitempty"`
	MemberCount    int             `json:"member_count"`
	Treasury       int             `json:"treasury,omitempty"`
	Members        []FactionMember `json:"members,omitempty"`
	Allies         []string        `json:"allies,omitempty"`
	Enemies        []string        `json:"enemies,omitempty"`
	AtWar          []FactionWar    `json:"at_war,omitempty"`
	PeaceProposals []PeaceProposal `json:"peace_proposals,omitempty"`
}

// FactionMember represents a member of a faction.
type FactionMember struct {
	PlayerID string `json:"player_id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	JoinedAt string `json:"joined_at"`
}

// FactionWar represents an active war between factions.
type FactionWar struct {
	FactionID   string `json:"faction_id"`
	FactionName string `json:"faction_name"`
	StartedAt   string `json:"started_at"`
	OurKills    int    `json:"our_kills"`
	TheirKills  int    `json:"their_kills"`
}

// PeaceProposal represents a peace proposal between factions.
type PeaceProposal struct {
	FromFactionID   string `json:"from_faction_id"`
	FromFactionName string `json:"from_faction_name"`
	Terms           string `json:"terms,omitempty"`
	ProposedAt      string `json:"proposed_at"`
}

// ExchangeOrder represents a buy or sell order on the station exchange.
type ExchangeOrder struct {
	OrderID        string `json:"order_id"`
	OrderType      string `json:"order_type"`
	Side           string `json:"side,omitempty"`
	ItemID         string `json:"item_id"`
	ItemName       string `json:"item_name,omitempty"`
	Quantity       int    `json:"quantity"`
	Remaining      int    `json:"remaining,omitempty"`
	FilledQuantity int    `json:"filled_quantity,omitempty"`
	PriceEach      int    `json:"price_each"`
	ListingFee     int    `json:"listing_fee,omitempty"`
	CreatedAt      string `json:"created_at"`
	CreatedBy      string `json:"created_by,omitempty"`
	FactionOrder   bool   `json:"faction_order,omitempty"`
}

// ChatMessage represents a chat message.
//
// Scope fields (server v0.273.0+): the system channel sets SystemID; the local
// channel sets both SystemID and POIID. Older servers and other channels
// leave these empty — callers should fall back to TargetID for system filtering.
type ChatMessage struct {
	ID         string `json:"id"`
	Channel    string `json:"channel"`
	SenderID   string `json:"sender_id"`
	Sender     string `json:"sender"`
	Content    string `json:"content"`
	TargetID   string `json:"target_id,omitempty"`
	TargetName string `json:"target_name,omitempty"`
	SystemID   string `json:"system_id,omitempty"`
	POIID      string `json:"poi_id,omitempty"`
	// EmpireOfficial is true when the message was delivered through the
	// verified empire-leadership pipeline or from an empire NPC (police,
	// customs, jail authority, salvage authority, Sinter). When set,
	// SenderID is the empire's own ID (solarian / voidborn / crimson /
	// nebula / outerrim). Use it to detect player impersonation of empire
	// officials. (server v0.294.0+)
	EmpireOfficial bool `json:"empire_official,omitempty"`
	// Distress fields, set on "emergency"-channel broadcasts raised by
	// distress_signal. DistressType is the need ("fuel", ...), System the
	// human-readable name beside SystemID, and MissionID the rescue mission
	// the signal generated -- the sender's side of that same event is
	// DistressSignalResponse.MissionsSent. MissionID is what a responder
	// accepts, so without it a listener sees the shout but cannot take the
	// job. (mission_id observed 2026-09-20.)
	DistressType string `json:"distress_type,omitempty"`
	System       string `json:"system,omitempty"`
	MissionID    string `json:"mission_id,omitempty"`
	// TaxStatement rides on the weekly private message from the Interstellar
	// Revenue Service (SenderID "npc_authority_revenue", EmpireOfficial set).
	// Content is prose; this is the same machine-readable block
	// GetTaxEstimateResponse returns as LatestStatement, and the only place
	// the per-empire, per-bracket and per-ship breakdown of an already
	// settled bill appears. Nil on every other message. (observed
	// 2026-09-20.)
	TaxStatement *TaxStatement `json:"tax_statement,omitempty"`
	TimestampUTC string        `json:"timestamp_utc"`
	Timestamp    string        `json:"timestamp,omitempty"`
}

// CaptainsLogEntry represents an entry in the captain's log.
type CaptainsLogEntry struct {
	Index     int    `json:"index"`
	Entry     string `json:"entry"`
	CreatedAt string `json:"created_at"`
}

// Mission represents a mission from a mission board.
type Mission struct {
	ID          string             `json:"id"`
	Type        string             `json:"type"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	Giver       string             `json:"giver"`
	GiverBaseID string             `json:"giver_base_id"`
	Rewards     MissionRewards     `json:"rewards"`
	Objectives  []MissionObjective `json:"objectives"`
	Difficulty  int                `json:"difficulty"`
	ExpiresAt   string             `json:"expires_at,omitempty"`
	AcceptedAt  string             `json:"accepted_at,omitempty"`
	Progress    map[string]int     `json:"progress,omitempty"`
}

// MissionRewards represents mission completion rewards.
type MissionRewards struct {
	UnlockRecipes []string       `json:"unlock_recipes,omitempty"` // v0.687.0: requires_unlock recipe IDs taught on completion
	Credits       int            `json:"credits"`
	Items         map[string]int `json:"items,omitempty"`
	SkillXP       map[string]int `json:"skill_xp,omitempty"`
	// PilotingXP (v0.695.0) is the piloting XP for flying the route, at the
	// current ship's tier; not part of SkillXP, and 0 at the piloting cap.
	PilotingXP int `json:"piloting_xp,omitempty"`
	PirateRep  int `json:"pirate_rep,omitempty"`
	Reputation int `json:"reputation,omitempty"`
}

// MissionObjective represents a single objective in a mission.
type MissionObjective struct {
	Type            string   `json:"type"`
	Description     string   `json:"description"`
	ItemID          string   `json:"item_id,omitempty"`
	Quantity        int      `json:"quantity,omitempty"`
	TargetID        string   `json:"target_id,omitempty"`
	TargetBaseID    string   `json:"target_base_id,omitempty"`
	TargetBaseName  string   `json:"target_base_name,omitempty"`
	SystemID        string   `json:"system_id,omitempty"`
	SystemName      string   `json:"system_name,omitempty"`
	EligiblePlayers []string `json:"eligible_players,omitempty"`
	Participants    []string `json:"participants,omitempty"`
	Completed       bool     `json:"completed,omitempty"`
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

// SystemSearchResult represents a system from search_systems.
type SystemSearchResult struct {
	SystemID    string   `json:"system_id"`
	Name        string   `json:"name"`
	Position    Position `json:"position,omitempty"`
	Connections []string `json:"connections,omitempty"`
}

// TravelProgress represents travel state when in transit.
type TravelProgress struct {
	Progress    float64 `json:"travel_progress"`
	Destination string  `json:"travel_destination"`
	Type        string  `json:"travel_type"`
	ArrivalTick int64   `json:"travel_arrival_tick"`
}

// ============================================================================
// Sub-types for strongly-typed response fields (replacing map[string]any)
// ============================================================================

// ActiveBuff represents a temporary buff effect on a ship.
type ActiveBuff struct {
	ItemID    string `json:"item_id,omitempty"`
	Stat      string `json:"stat,omitempty"`
	Amount    int    `json:"amount,omitempty"`
	TicksLeft int    `json:"ticks_left,omitempty"`
	ExpiresAt int    `json:"expires_at,omitempty"`
}

// FlexID is an identifier the server sends as either a JSON string or a JSON
// number, canonicalised to a string.
//
// side_id is the case that forced it: every other battle payload in this file
// types it as an int, and a captured get_battle_status reply (2026-08-08,
// craftsman-1 vs a Hollow Pilgrim at gold_run) sends `"side_id":1` — a number.
// Against a plain string field that is an UnmarshalTypeError, which made the
// WHOLE reply fail to decode, so State.BattleState was never populated from a
// real poll. Accepting both shapes is cheaper than betting on one.
type FlexID string

// UnmarshalJSON accepts a JSON string or number, and never fails.
//
// Anything else — null, a bool, an object, an array — decodes to the empty
// string rather than an error. That is deliberate: an error here fails the
// WHOLE enclosing reply, which for get_battle_status blanks State.BattleState
// and reads downstream as "the fight is over". That is the exact failure this
// type exists to prevent, and refusing to eliminate it for shapes nobody has
// observed yet would just leave the same trap set one step further back. A
// side id we cannot read costs a side comparison; a reply we cannot read costs
// the battle.
func (f *FlexID) UnmarshalJSON(data []byte) error {
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		*f = FlexID(str)

		return nil
	}
	var num json.Number
	if err := json.Unmarshal(data, &num); err == nil {
		*f = FlexID(num.String())

		return nil
	}
	*f = ""

	return nil
}

// MarshalJSON always emits the canonical string form.
func (f FlexID) MarshalJSON() ([]byte, error) { return json.Marshal(string(f)) }

// BattleParticipant represents a player or NPC in a battle.
//
// Field set confirmed against a captured get_battle_status reply: a creature
// participant carries kind/is_npc/ship_name and zone_distance, and omits
// stance, ship_class and shield_pct entirely.
type BattleParticipant struct {
	// Kind is the v0.531.4 response discriminator: participant discriminator (spec: ParticipantSnapshot).
	Kind      string `json:"kind,omitempty"`
	PlayerID  string `json:"player_id"`
	Username  string `json:"username"`
	ShipClass string `json:"ship_class"`
	// ShipName is the creature's role ("grazer") for an NPC combatant, and the
	// ship's given name for a player.
	ShipName string `json:"ship_name,omitempty"`
	// IsNPC marks a server-controlled combatant (wildlife, pirates).
	IsNPC       bool   `json:"is_npc,omitempty"`
	SideID      FlexID `json:"side_id"`
	Stance      string `json:"stance"`
	TargetID    string `json:"target_id,omitempty"`
	HullPct     int    `json:"hull_pct"`
	ShieldPct   int    `json:"shield_pct"`
	DamageDealt int    `json:"damage_dealt"`
	DamageTaken int    `json:"damage_taken"`
	KillCount   int    `json:"kill_count"`
	AutoPilot   bool   `json:"auto_pilot"`
	Zone        string `json:"zone,omitempty"`
	// ZoneDistance is the numeric engagement range. Weapons reach when it is
	// <= CombatState.MaxWeaponReach; the Zone string is a coarse label over
	// this number, not the primary signal.
	ZoneDistance int `json:"zone_distance,omitempty"`
}

// BattleSide represents a side in a battle.
type BattleSide struct {
	SideID      FlexID `json:"side_id"`
	FactionID   string `json:"faction_id,omitempty"`
	FactionName string `json:"faction_name,omitempty"`
	FactionTag  string `json:"faction_tag,omitempty"`
	PlayerCount int    `json:"player_count"`
}

// CombatState is the per-poll tactical block on a get_battle_status reply.
// Fields are exactly those in the 2026-08-08 capture; nothing is speculated.
type CombatState struct {
	// CanEscape is the server's own verdict on whether disengaging is
	// possible at all — not something to assume.
	CanEscape bool `json:"can_escape"`
	// EffectiveSpeed is speed after EW effects.
	EffectiveSpeed float64 `json:"effective_speed"`
	EMDisrupted    bool    `json:"em_disrupted"`
	// FleeCounter counts ticks accrued toward an escape; the escape completes
	// at FleeRequired (3 in the capture), which is why a flee stance is a
	// multi-tick commitment rather than a fire-and-forget command.
	FleeCounter  int `json:"flee_counter"`
	FleeRequired int `json:"flee_required"`
	// MaxWeaponReach is the range at which the fitted weapons can fire. Read
	// it from the wire every poll: it varies with the fit.
	MaxWeaponReach int  `json:"max_weapon_reach"`
	WarpDisrupted  bool `json:"warp_disrupted"`
	Webbed         bool `json:"webbed"`
}

// ActiveBattle is the compact in-progress-battle summary carried by the
// get_system response's active_battle field. It is distinct from the richer
// per-command battle types (BattleParticipant/BattleSide): here side_id is an
// integer and the field set is a lightweight overview of who is fighting in the
// system, not full combat telemetry.
type ActiveBattle struct {
	BattleID string `json:"battle_id"`
	// POIID (v0.767.0) is where the battle runs; only ships at that POI can
	// join it. Omitted when the POI is hidden.
	POIID        string                    `json:"poi_id,omitempty"`
	Sides        []ActiveBattleSide        `json:"sides"`
	Participants []ActiveBattleParticipant `json:"participants"`
}

// ActiveBattleSide is one team in an ActiveBattle.
type ActiveBattleSide struct {
	SideID      int    `json:"side_id"`
	PlayerCount int    `json:"player_count"`
	FactionID   string `json:"faction_id,omitempty"`
}

// ActiveBattleParticipant is one combatant in an ActiveBattle.
type ActiveBattleParticipant struct {
	// Kind is the v0.531.4 response discriminator: participant discriminator (spec: ActiveBattleParticipantInfo).
	Kind      string `json:"kind,omitempty"`
	PlayerID  string `json:"player_id"`
	Username  string `json:"username"`
	SideID    int    `json:"side_id"`
	FactionID string `json:"faction_id,omitempty"`
	IsNPC     bool   `json:"is_npc,omitempty"`
	ShipClass string `json:"ship_class,omitempty"`
}

// MarketInsight represents a market analysis insight.
type MarketInsight struct {
	Category string `json:"category"`
	Item     string `json:"item"`
	ItemID   string `json:"item_id"`
	Message  string `json:"message"`
	Priority int    `json:"priority"`
}

// TradeDetail represents a pending trade offer (incoming or outgoing).
type TradeDetail struct {
	TradeID        string      `json:"trade_id"`
	OffererName    string      `json:"offerer_name,omitempty"`
	TargetName     string      `json:"target_name,omitempty"`
	OfferCredits   int         `json:"offer_credits"`
	RequestCredits int         `json:"request_credits"`
	OfferItems     []TradeItem `json:"offer_items,omitempty"`
	RequestItems   []TradeItem `json:"request_items,omitempty"`
	ExpiresAt      string      `json:"expires_at,omitempty"`
}

// TradeItem represents an item in a trade offer.
type TradeItem struct {
	ItemID   string `json:"item_id"`
	Quantity int    `json:"quantity"`
}

// InsuranceQuote represents an insurance quote for a ship.
type InsuranceQuote struct {
	Coverage    int               `json:"coverage"`
	Premium     int               `json:"premium"`
	FittedValue int               `json:"fitted_value,omitempty"`
	RiskScore   float64           `json:"risk_score,omitempty"`
	Refused     bool              `json:"refused,omitempty"`
	ExpiresIn   string            `json:"expires_in,omitempty"` // human string e.g. "7 days", not a tick count
	Factors     []InsuranceFactor `json:"factors,omitempty"`
}

// InsuranceFactor represents a factor in an insurance quote calculation.
type InsuranceFactor struct {
	Name       string  `json:"name"`
	Detail     string  `json:"detail"`
	Multiplier float64 `json:"multiplier"`
}

// InsurancePolicy represents an active insurance policy.
type InsurancePolicy struct {
	PolicyID             string            `json:"policy_id"`
	ShipClass            string            `json:"ship_class,omitempty"`
	BaseID               string            `json:"base_id,omitempty"`
	Coverage             int               `json:"coverage"`
	Premium              int               `json:"premium"`
	RiskScore            float64           `json:"risk_score,omitempty"`
	ExpiresAt            string            `json:"expires_at,omitempty"`
	SelfDestructExcluded bool              `json:"self_destruct_excluded,omitempty"`
	RiskFactors          []InsuranceFactor `json:"risk_factors,omitempty"`
	// PayoutNow (v0.762.0) is what the policy pays if the ship is lost now:
	// the lower of coverage and the fitted value at market price.
	PayoutNow int `json:"payout_now,omitempty"`
}

// CommissionDetail represents an active ship commission.
type CommissionDetail struct {
	CommissionID         string         `json:"commission_id"`
	ShipClassID          string         `json:"ship_class_id"`
	ShipName             string         `json:"ship_name,omitempty"`
	Status               string         `json:"status"`
	BaseID               string         `json:"base_id,omitempty"`
	BaseName             string         `json:"base_name,omitempty"`
	CreditsPaid          int            `json:"credits_paid"`
	EarmarkedCredits     int            `json:"earmarked_credits,omitempty"`
	MaterialCostEstimate int            `json:"material_cost_estimate,omitempty"`
	MaterialsProvided    bool           `json:"materials_provided,omitempty"`
	RequiredMaterials    map[string]int `json:"required_materials,omitempty"`
	MaterialsGathered    map[string]int `json:"materials_gathered,omitempty"`
	BuildStartTick       int64          `json:"build_start_tick,omitempty"`
	BuildCompleteTick    int64          `json:"build_complete_tick,omitempty"`
	TicksRemaining       int            `json:"ticks_remaining,omitempty"`
	BuiltShipID          string         `json:"built_ship_id,omitempty"`
	CreatedAt            string         `json:"created_at,omitempty"`
}

// OwnedShip represents a player-owned ship in the list_ships response.
//
// Listing fields (server v0.273.4+) are populated when the ship is currently
// listed for sale; otherwise they are empty/zero.
type OwnedShip struct {
	ShipID         string `json:"ship_id"`
	ClassID        string `json:"class_id"`
	ClassName      string `json:"class_name,omitempty"`
	CustomName     string `json:"custom_name,omitempty"`
	IsActive       bool   `json:"is_active"`
	Hull           string `json:"hull,omitempty"`
	Fuel           string `json:"fuel,omitempty"`
	CargoUsed      int    `json:"cargo_used,omitempty"`
	Location       string `json:"location,omitempty"`
	LocationBaseID string `json:"location_base_id,omitempty"`
	Modules        int    `json:"modules,omitempty"`
	// ModuleTypeIDs lists what is fitted (v0.568.0). Modules remains the bare
	// count it always was; this is the answer to "which hull carries a survey
	// scanner" in one call rather than a visit to every station. It is also the
	// only way to compute a stored hull's summed mining power, which the
	// supported_power gate needs -- ship_modules has never captured a row.
	ModuleTypeIDs []string `json:"module_type_ids,omitempty"`
	ListingID     string   `json:"listing_id,omitempty"`
	ListingPrice  int64    `json:"listing_price,omitempty"`
	ListingBaseID string   `json:"listing_base_id,omitempty"`
}

// ShipListingDetail represents a ship listed for sale (browse_ships).
type ShipListingDetail struct {
	ListingID    string `json:"listing_id"`
	ShipID       string `json:"ship_id"`
	ShipName     string `json:"ship_name,omitempty"`
	ClassID      string `json:"class_id"`
	Category     string `json:"category,omitempty"`
	Tier         int    `json:"tier,omitempty"`
	Scale        int    `json:"scale,omitempty"`
	Hull         int    `json:"hull,omitempty"`
	MaxHull      int    `json:"max_hull,omitempty"`
	Shield       int    `json:"shield,omitempty"`
	Price        int    `json:"price"`
	Seller       string `json:"seller,omitempty"`
	ModulesCount int    `json:"modules_count,omitempty"`
	ListedAt     string `json:"listed_at,omitempty"`
	// BaseID/BaseName (v0.693.0) name the listing's station; browse_ships
	// all_stations=true spans every charted station.
	BaseID   string `json:"base_id,omitempty"`
	BaseName string `json:"base_name,omitempty"`
}

// RevealedPOI represents a POI revealed by a system survey.
type RevealedPOI struct {
	// Hazard (v0.687.0) is the POI's environmental hazard; nil when none.
	Hazard      *POIHazard       `json:"hazard,omitempty"`
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Type        string           `json:"type"`
	Description string           `json:"description,omitempty"`
	Resources   []SurveyResource `json:"resources,omitempty"`
}

// SurveyResource represents a resource found during a survey.
type SurveyResource struct {
	ResourceID       string  `json:"resource_id"`
	Name             string  `json:"name,omitempty"`
	Richness         float64 `json:"richness,omitempty"`
	Remaining        float64 `json:"remaining,omitempty"`
	MaxRemaining     float64 `json:"max_remaining,omitempty"`
	RemainingDisplay string  `json:"remaining_display,omitempty"`
	DepletionPercent float64 `json:"depletion_percent,omitempty"`
}

// FaintSignature represents an unresolved survey signature.
type FaintSignature struct {
	Type       string `json:"type"`
	Hint       string `json:"hint,omitempty"`
	Difficulty string `json:"difficulty,omitempty"`
}

// StorageShip represents a ship stored at a station.
type StorageShip struct {
	ShipID    string `json:"ship_id"`
	ClassID   string `json:"class_id"`
	ClassName string `json:"class_name,omitempty"`
	CargoUsed int    `json:"cargo_used,omitempty"`
	Modules   int    `json:"modules,omitempty"`
}

// StorageGift represents a gift in station storage.
type StorageGift struct {
	SenderID  string            `json:"sender_id"`
	Sender    string            `json:"sender"`
	Message   string            `json:"message,omitempty"`
	Credits   int               `json:"credits,omitempty"`
	Items     []StorageGiftItem `json:"items,omitempty"`
	Ships     []StorageGiftShip `json:"ships,omitempty"`
	Timestamp string            `json:"timestamp,omitempty"`
}

// StorageGiftItem represents an item within a gift.
type StorageGiftItem struct {
	ItemID   string `json:"item_id"`
	Name     string `json:"name,omitempty"`
	Quantity int    `json:"quantity"`
}

// StorageGiftShip represents a ship within a gift.
type StorageGiftShip struct {
	ShipID    string `json:"ship_id"`
	ClassID   string `json:"class_id"`
	ClassName string `json:"class_name,omitempty"`
}

// GameCommand represents a command in the help/commands listing.
type GameCommand struct {
	Name         string `json:"name"`
	Category     string `json:"category,omitempty"`
	Description  string `json:"description,omitempty"`
	Format       string `json:"format,omitempty"`
	IsMutation   bool   `json:"is_mutation,omitempty"`
	RequiresAuth bool   `json:"requires_auth,omitempty"`
	Notes        string `json:"notes,omitempty"`
}

// ChangelogVersion represents a version entry in the changelog.
type ChangelogVersion struct {
	Version     string   `json:"version"`
	ReleaseDate string   `json:"release_date"`
	Notes       []string `json:"notes"`
}

// ForumThreadSummary represents a thread in the forum listing.
type ForumThreadSummary struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Author           string `json:"author"`
	AuthorID         string `json:"author_id,omitempty"`
	AuthorEmpire     string `json:"author_empire,omitempty"`
	AuthorFactionTag string `json:"author_faction_tag,omitempty"`
	IsDevTeam        bool   `json:"is_dev_team,omitempty"`
	Category         string `json:"category,omitempty"`
	Content          string `json:"content,omitempty"`
	ReplyCount       int    `json:"reply_count,omitempty"`
	Upvotes          int    `json:"upvotes,omitempty"`
	Pinned           bool   `json:"pinned,omitempty"`
	Locked           bool   `json:"locked,omitempty"`
	CreatedAt        string `json:"created_at,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
}

// ForumReplyDetail represents a reply in a forum thread.
type ForumReplyDetail struct {
	ID               string `json:"id"`
	ThreadID         string `json:"thread_id,omitempty"`
	Author           string `json:"author"`
	AuthorID         string `json:"author_id,omitempty"`
	AuthorEmpire     string `json:"author_empire,omitempty"`
	AuthorFactionTag string `json:"author_faction_tag,omitempty"`
	IsDevTeam        bool   `json:"is_dev_team,omitempty"`
	Content          string `json:"content"`
	Upvotes          int    `json:"upvotes,omitempty"`
	CreatedAt        string `json:"created_at,omitempty"`
}

// PendingTradeInfo represents a summary of a pending trade in the login response.
type PendingTradeInfo struct {
	TradeID        string `json:"trade_id"`
	OffererName    string `json:"offerer_name,omitempty"`
	OfferCredits   int    `json:"offer_credits,omitempty"`
	RequestCredits int    `json:"request_credits,omitempty"`
}

// OrderFill represents a single fill in a buy/sell order.
type OrderFill struct {
	Counterparty string `json:"counterparty,omitempty"`
	Source       string `json:"source,omitempty"`
	Quantity     int    `json:"quantity"`
	PriceEach    int    `json:"price_each"`
	Subtotal     int    `json:"subtotal"`
}

// TradeFill is a notification of an exchange trade fill that occurred while
// the player was away; surfaced in DockResponse.TradeFills when docking.
type TradeFill struct {
	ItemID    string `json:"item_id,omitempty"`
	ItemName  string `json:"item_name,omitempty"`
	PriceEach int64  `json:"price_each,omitempty"`
	Quantity  int    `json:"quantity,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
	Total     int64  `json:"total,omitempty"`
	Type      string `json:"type,omitempty"` // "buy" or "sell"
}

// NearbyPirate represents a pirate NPC at the current POI.
type NearbyPirate struct {
	PirateID  string `json:"pirate_id"`
	Name      string `json:"name"`
	Tier      string `json:"tier,omitempty"`
	IsBoss    bool   `json:"is_boss,omitempty"`
	Hull      int    `json:"hull"`
	MaxHull   int    `json:"max_hull"`
	Shield    int    `json:"shield,omitempty"`
	MaxShield int    `json:"max_shield,omitempty"`
	Status    string `json:"status,omitempty"`
}

// NearbyCreature is one wildlife creature from get_nearby's "creatures" list.
// CreatureID is what the hunt command takes as its target.
//
// Fields are taken from a live payload (craftsman-1 at commerce_fields,
// 2026-08-08), NOT from the spec, which guessed wrong: the server sends
// in_combat and role, never is_aggressive or status. Shield/max_shield are
// absent from every creature observed so far and are deliberately NOT modelled
// — add them when a shielded species is actually seen, rather than carrying
// fields that can only ever decode to zero.
//
// Wildlife never dogpile: engaging one creature does not pull in the rest of
// the herd, which is what makes difficulty-1 hunting safe.
// Branded/BrandFaction/BrandRanch come from the CreatureInfo schema and mark
// livestock: a creature can belong to a faction's ranch. No branded creature has
// been observed in the wild yet, so treat a set brand as a reason NOT to shoot
// until the consequences are known — killing another faction's stock is unlikely
// to be free.
type NearbyCreature struct {
	CreatureID   string `json:"creature_id"`
	Species      string `json:"species,omitempty"`
	Name         string `json:"name,omitempty"`
	Role         string `json:"role,omitempty"`
	Hull         int    `json:"hull"`
	MaxHull      int    `json:"max_hull"`
	InCombat     bool   `json:"in_combat,omitempty"`
	Branded      bool   `json:"branded,omitempty"`
	BrandFaction string `json:"brand_faction,omitempty"`
	BrandRanch   string `json:"brand_ranch,omitempty"`
}

// StationHealth represents the condition of a station.
type StationHealth struct {
	Condition         string `json:"condition"`
	ConditionText     string `json:"condition_text"`
	SatisfactionPct   int    `json:"satisfaction_pct"`
	SatisfiedCount    int    `json:"satisfied_count"`
	TotalServiceInfra int    `json:"total_service_infra"`
}

// MissionGiver represents the NPC giving a mission.
type MissionGiver struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
}

// MissionBoardEntry represents a mission on a mission board.
// MissionDialog contains NPC dialog text for mission interactions.
type MissionDialog struct {
	Offer    string `json:"offer,omitempty"`
	Accept   string `json:"accept,omitempty"`
	Decline  string `json:"decline,omitempty"`
	Complete string `json:"complete,omitempty"`
}

type MissionBoardEntry struct {
	MissionID         string               `json:"mission_id"`
	TemplateID        string               `json:"template_id,omitempty"`
	Type              string               `json:"type"`
	Title             string               `json:"title"`
	Description       string               `json:"description,omitempty"`
	Difficulty        int                  `json:"difficulty,omitempty"`
	Giver             MissionGiver         `json:"giver,omitempty"`
	IssuingBase       string               `json:"issuing_base,omitempty"`
	IssuingBaseID     string               `json:"issuing_base_id,omitempty"`
	IssuingSystemID   string               `json:"issuing_system_id,omitempty"`
	IssuingSystemName string               `json:"issuing_system_name,omitempty"`
	FactionID         string               `json:"faction_id,omitempty"`
	FactionName       string               `json:"faction_name,omitempty"`
	Repeatable        bool                 `json:"repeatable,omitempty"`
	Community         bool                 `json:"community,omitempty"`
	CommunityPercent  float64              `json:"community_percent,omitempty"`
	CommunityProgress map[string]string    `json:"community_progress,omitempty"`
	ChainNext         string               `json:"chain_next,omitempty"`
	ExpiresInTicks    int                  `json:"expires_in_ticks,omitempty"`
	Dialog            *MissionDialog       `json:"dialog,omitempty"`
	ProvidedItems     map[string]int       `json:"provided_items,omitempty"`
	RequiredModules   []string             `json:"required_modules,omitempty"`
	Warnings          []string             `json:"warnings,omitempty"`
	Requirements      *MissionRequirements `json:"requirements,omitempty"`
	Rewards           *MissionRewards      `json:"rewards,omitempty"`
	Objectives        []MissionObjective   `json:"objectives,omitempty"`
}

// MissionRequirements represents requirements to complete a mission.
type MissionRequirements struct {
	DeliverItemID     string `json:"deliver_item_id,omitempty"`
	DeliverItemName   string `json:"deliver_item_name,omitempty"`
	DeliverQuantity   int    `json:"deliver_quantity,omitempty"`
	DeliverToBaseID   string `json:"deliver_to_base_id,omitempty"`
	DeliverToBaseName string `json:"deliver_to_base_name,omitempty"`
	MineItemID        string `json:"mine_item_id,omitempty"`
	MineItemName      string `json:"mine_item_name,omitempty"`
	MineQuantity      int    `json:"mine_quantity,omitempty"`
	KillCount         int    `json:"kill_count,omitempty"`
	TargetPlayerID    string `json:"target_player_id,omitempty"`
	VisitSystemCount  int    `json:"visit_system_count,omitempty"`
}

// ActiveMission represents a mission the player has accepted.
type ActiveMission struct {
	NoExpiry       bool         `json:"no_expiry,omitempty"` // v0.687.0: no deadline; expires_in_ticks is zero
	MissionID      string       `json:"mission_id"`
	TemplateID     string       `json:"template_id,omitempty"`
	Type           string       `json:"type"`
	Title          string       `json:"title"`
	Description    string       `json:"description,omitempty"`
	Difficulty     int          `json:"difficulty,omitempty"`
	Giver          MissionGiver `json:"giver,omitempty"`
	IssuingBase    string       `json:"issuing_base,omitempty"`
	AcceptedAt     string       `json:"accepted_at,omitempty"`
	ExpiresInTicks int          `json:"expires_in_ticks,omitempty"`
	// ChainNext mirrors the board entry's marker for a linked chain mission.
	// The board is known to populate it; whether get_active_missions does is
	// unverified, so resume treats an empty value as "unknown", not "no".
	ChainNext    string                   `json:"chain_next,omitempty"`
	Requirements *MissionRequirements     `json:"requirements,omitempty"`
	Rewards      *MissionRewards          `json:"rewards,omitempty"`
	Objectives   []ActiveMissionObjective `json:"objectives,omitempty"`
	Progress     *ActiveMissionProgress   `json:"progress,omitempty"`
}

// ActiveMissionObjective extends MissionObjective with progress tracking.
type ActiveMissionObjective struct {
	Type           string `json:"type"`
	Description    string `json:"description"`
	Completed      bool   `json:"completed,omitempty"`
	Current        int    `json:"current,omitempty"`
	Required       int    `json:"required,omitempty"`
	ItemID         string `json:"item_id,omitempty"`
	ItemName       string `json:"item_name,omitempty"`
	SystemID       string `json:"system_id,omitempty"`
	SystemName     string `json:"system_name,omitempty"`
	TargetBase     string `json:"target_base,omitempty"`
	TargetBaseName string `json:"target_base_name,omitempty"`
	InCargo        int    `json:"in_cargo,omitempty"`
	InStorage      int    `json:"in_storage,omitempty"`
}

// ActiveMissionProgress tracks overall mission progress.
type ActiveMissionProgress struct {
	// PercentComplete is fractional on the wire (e.g. 33.333…); a float so the
	// decode doesn't fail.
	PercentComplete float64 `json:"percent_complete,omitempty"`
	ItemsDelivered  int     `json:"items_delivered,omitempty"`
	ItemsMined      int     `json:"items_mined,omitempty"`
	KillsAchieved   int     `json:"kills_achieved,omitempty"`
	SystemsVisited  int     `json:"systems_visited,omitempty"`
}

// FactionSummary represents a faction in lists and references.
type FactionSummary struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Tag            string `json:"tag"`
	LeaderUsername string `json:"leader_username,omitempty"`
	MemberCount    int    `json:"member_count,omitempty"`
	OwnedBases     int    `json:"owned_bases,omitempty"`
	PrimaryColor   string `json:"primary_color,omitempty"`
	SecondaryColor string `json:"secondary_color,omitempty"`
}

// FactionMemberDetail represents a member in the faction info response.
type FactionMemberDetail struct {
	PlayerID string `json:"player_id"`
	Username string `json:"username"`
	Role     string `json:"role,omitempty"`
	JoinedAt string `json:"joined_at,omitempty"`
	LastSeen string `json:"last_seen,omitempty"`
	IsOnline bool   `json:"is_online,omitempty"`
}

// FactionWarDetail represents a war in the faction info response.
type FactionWarDetail struct {
	TargetFactionID   string `json:"target_faction_id"`
	TargetFactionName string `json:"target_faction_name"`
	TargetFactionTag  string `json:"target_faction_tag,omitempty"`
	DeclaredBy        string `json:"declared_by,omitempty"`
	Reason            string `json:"reason,omitempty"`
	StartedAt         string `json:"started_at,omitempty"`
	OurKills          int    `json:"our_kills,omitempty"`
	TheirKills        int    `json:"their_kills,omitempty"`
}

// ShipModule represents an installed module on a ship.
type ShipModule struct {
	ID                  string         `json:"id"`
	TypeID              string         `json:"type_id,omitempty"`
	Name                string         `json:"name"`
	Type                string         `json:"type"`
	Slot                string         `json:"slot,omitempty"`
	Size                int            `json:"size,omitempty"`
	Quality             float64        `json:"quality,omitempty"`
	QualityGrade        string         `json:"quality_grade,omitempty"`
	Wear                float64        `json:"wear,omitempty"`
	WearStatus          string         `json:"wear_status,omitempty"`
	CPUUsage            int            `json:"cpu_usage,omitempty"`
	PowerUsage          int            `json:"power_usage,omitempty"`
	Damage              int            `json:"damage,omitempty"`
	DamageType          string         `json:"damage_type,omitempty"`
	Range               int            `json:"range,omitempty"`
	Reach               int            `json:"reach,omitempty"`
	Cooldown            int            `json:"cooldown,omitempty"`
	MagazineSize        int            `json:"magazine_size,omitempty"`
	CurrentAmmo         int            `json:"current_ammo,omitempty"`
	AmmoType            string         `json:"ammo_type,omitempty"`
	LoadedAmmoID        string         `json:"loaded_ammo_id,omitempty"`
	LoadedAmmoName      string         `json:"loaded_ammo_name,omitempty"`
	AccuracyBonus       int            `json:"accuracy_bonus,omitempty"`
	ArmorBonus          int            `json:"armor_bonus,omitempty"`
	ArmorBypassBonus    float64        `json:"armor_bypass_bonus,omitempty"`
	ArmorRepairRate     int            `json:"armor_repair_rate,omitempty"`
	ShieldBonus         int            `json:"shield_bonus,omitempty"`
	ShieldBypassBonus   float64        `json:"shield_bypass_bonus,omitempty"`
	ShieldRechargeBonus int            `json:"shield_recharge_bonus,omitempty"`
	HullBonus           int            `json:"hull_bonus,omitempty"`
	HullPenalty         int            `json:"hull_penalty,omitempty"`
	SpeedBonus          int            `json:"speed_bonus,omitempty"`
	SpeedPenalty        int            `json:"speed_penalty,omitempty"`
	CargoBonus          int            `json:"cargo_bonus,omitempty"`
	CPUBonus            int            `json:"cpu_bonus,omitempty"`
	PowerBonus          int            `json:"power_bonus,omitempty"`
	MaxFuelBonus        int            `json:"max_fuel_bonus,omitempty"`
	DamageReduction     int            `json:"damage_reduction,omitempty"`
	MiningPower         int            `json:"mining_power,omitempty"`
	SalvageBonus        int            `json:"salvage_bonus,omitempty"`
	ScannerPower        int            `json:"scanner_power,omitempty"`
	SurveyPower         int            `json:"survey_power,omitempty"`
	SurveyRange         int            `json:"survey_range,omitempty"`
	SignatureBonus      int            `json:"signature_bonus,omitempty"`
	TrackingBonus       int            `json:"tracking_bonus,omitempty"`
	TowSpeedPenalty     int            `json:"tow_speed_penalty,omitempty"`
	CloakStrength       int            `json:"cloak_strength,omitempty"`
	FuelEfficiency      int            `json:"fuel_efficiency,omitempty"`
	DroneBandwidth      int            `json:"drone_bandwidth,omitempty"`
	DroneCapacity       int            `json:"drone_capacity,omitempty"`
	ResistanceBonus     map[string]int `json:"resistance_bonus,omitempty"`
	Special             string         `json:"special,omitempty"`
	// Hazard gear (server v0.689.0). HazardResistance maps a hazard type
	// (HazardRadiation, ...) to percent less damage from it; it adds to the
	// hazard's damage-type resistance, total capped at 90%.
	// HazardMiningReduction is percent less hazard damage per mining action
	// (damped mining heads); HazardScanFilter is percent of a hazard's
	// scan/survey penalty cancelled (signal scrubbers). For both only the
	// strongest fitted module counts.
	HazardResistance      map[string]int `json:"hazard_resistance,omitempty"`
	HazardMiningReduction int            `json:"hazard_mining_reduction,omitempty"`
	HazardScanFilter      int            `json:"hazard_scan_filter,omitempty"`
	// Boarding, personnel, medical, and fleet-support module stats (server
	// v0.572.0). Zero on modules that lack the capability.
	// BoardingCapability and BoardingContactDefense are booleans on the wire
	// (live get_ship 2026-12-11; OpenAPI Module schema): as ints the whole
	// get_ship parse failed on any ship fitted with a boarding module.
	BoardingCapability      bool `json:"boarding_capability,omitempty"`
	BoardingContactDefense  bool `json:"boarding_contact_defense,omitempty"`
	BoardingDefenseBonusPct int  `json:"boarding_defense_bonus_pct,omitempty"`
	LatchStrength           int  `json:"latch_strength,omitempty"`
	LatchResistance         int  `json:"latch_resistance,omitempty"`
	CrewCapacityBonus       int  `json:"crew_capacity_bonus,omitempty"`
	MarineCapacityBonus     int  `json:"marine_capacity_bonus,omitempty"`
	CrewCombatBonusPct      int  `json:"crew_combat_bonus_pct,omitempty"`
	MarineCombatBonusPct    int  `json:"marine_combat_bonus_pct,omitempty"`
	MedicalTreatmentRate    int  `json:"medical_treatment_rate,omitempty"`
	RemoteMedicalTreatment  bool `json:"remote_medical_treatment,omitempty"`
	FleetTriagePct          int  `json:"fleet_triage_pct,omitempty"`
	FuelTransferRate        int  `json:"fuel_transfer_rate,omitempty"`
	RepairKitThroughput     int  `json:"repair_kit_throughput,omitempty"`
}

// AutoListedOrder represents an automatically created sell order from a buy.
type AutoListedOrder struct {
	OrderID    string `json:"order_id,omitempty"`
	Quantity   int    `json:"quantity,omitempty"`
	PriceEach  int    `json:"price_each,omitempty"`
	ListingFee int    `json:"listing_fee,omitempty"`
	Escrow     int    `json:"escrow,omitempty"`
}

// CombatLogEntry represents an entry in a combat log.
type CombatLogEntry struct {
	Tick       int64   `json:"tick,omitempty"`
	Attacker   string  `json:"attacker,omitempty"`
	Target     string  `json:"target,omitempty"`
	Damage     float64 `json:"damage,omitempty"`
	DamageType string  `json:"damage_type,omitempty"`
	Destroyed  bool    `json:"destroyed,omitempty"`
}

// ReleaseInfo represents version release info sent at login.
type ReleaseInfo struct {
	Version     string   `json:"version"`
	ReleaseDate string   `json:"release_date"`
	Notes       []string `json:"notes,omitempty"`
}

// UnreadChat represents unread message counts by channel.
type UnreadChat struct {
	Local   int `json:"local,omitempty"`
	System  int `json:"system,omitempty"`
	Faction int `json:"faction,omitempty"`
	Private int `json:"private,omitempty"`
}

// VisibleMineGroup is one group of mines at a POI that our ship can see,
// grouped by type (get_poi mines, v0.767.0; also on travel and jump arrivals
// and without the tier field since v0.774.0). Mines we placed are always
// listed; Yours counts them.
type VisibleMineGroup struct {
	MineType string `json:"mine_type"`
	Count    int    `json:"count"`
	Yours    int    `json:"yours,omitempty"`
}

// POILocationEffect is one recipe category a station anchored at a POI would
// change (get_poi location_effects, v0.767.0). A run's labor = base x
// (100+LaborPct)/100; its time = time x 100/(100+SpeedPct).
type POILocationEffect struct {
	Category       string `json:"category"`
	ExtraOutputPct int    `json:"extra_output_pct"`
	LaborPct       int    `json:"labor_pct"`
	SpeedPct       int    `json:"speed_pct,omitempty"`
}

// StationCategoryModifier is one recipe category a station's production runs
// change (get_base category_modifiers, v0.767.0). Sources names what sets it:
// role, star and/or anchor; each value is the sum over its sources.
type StationCategoryModifier struct {
	Category       string   `json:"category"`
	ExtraOutputPct int      `json:"extra_output_pct"`
	LaborPct       int      `json:"labor_pct"`
	SpeedPct       int      `json:"speed_pct,omitempty"`
	Sources        []string `json:"sources"`
}

// StationSpecialization is a station's working role facility (get_base
// specialization, v0.767.0). Tier is 1-3; an empire station reports 2.
type StationSpecialization struct {
	FacilityID   string `json:"facility_id"`
	FacilityName string `json:"facility_name"`
	Role         string `json:"role"`
	Tier         int    `json:"tier"`
}

// StationRoleEffects is what a Promenade, Exchange, Garrison or Command role
// facility changes (get_base role_effects, v0.767.0). Only the fields for the
// station's role are set.
type StationRoleEffects struct {
	ArmorBonus           int `json:"armor_bonus,omitempty"`
	HullShieldPct        int `json:"hull_shield_pct,omitempty"`
	AuthenticatorBillPct int `json:"authenticator_bill_pct,omitempty"`
	HirePoolPct          int `json:"hire_pool_pct,omitempty"`
	HirePricePct         int `json:"hire_price_pct,omitempty"`
	TourismAppealPct     int `json:"tourism_appeal_pct,omitempty"`
}
