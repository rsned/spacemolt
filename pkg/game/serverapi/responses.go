package serverapi

import (
	"encoding/json"
	"fmt"
)

// ============================================================================
// Server Response Wrappers
// These wrap the actual data returned by server commands.
// They should match the OpenAPI spec at server_docs/openapi.json.
// ============================================================================

// GetSystemResponse wraps the response from get_system command.
type GetSystemResponse struct {
	// Kind is the v0.531.4 response discriminator: normal|transit (transit variant folded into this one struct; in_transit bool is the behavioral source).
	Kind           string     `json:"kind,omitempty"`
	Action         string     `json:"action"`
	POI            CurrentPOI `json:"poi,omitempty"`
	SecurityStatus string     `json:"security_status"`
	System         SystemData `json:"system"`
	// ActiveBattles lists every battle in the system, one per POI, largest
	// first (v0.767.0; a single object before). Omitted when there is none.
	ActiveBattles  []ActiveBattle `json:"active_battle,omitempty"`
	FromSystem     string         `json:"from_system,omitempty"`
	InTransit      bool           `json:"in_transit,omitempty"`
	TicksRemaining int            `json:"ticks_remaining,omitempty"`
	ToSystem       string         `json:"to_system,omitempty"`
	TransitType    string         `json:"transit_type,omitempty"`
	// LocalLaws lists each faction claiming the system with its published laws
	// and the caller's rights under that claim (v0.78x faction claims).
	LocalLaws []LocalLawClaim `json:"local_laws,omitempty"`
	// LocalLawsEtag changes whenever claims, laws or the caller's rights in
	// the system change; "none" when nothing claims it.
	LocalLawsEtag string `json:"local_laws_etag,omitempty"`
}

// LocalLawClaim is one claimant's entry in get_system local_laws (and the
// claims list of get_local_laws). Laws and Scheduled stay raw until a
// populated sample shows their shape; the live replies so far had none.
type LocalLawClaim struct {
	FactionID  string            `json:"faction_id"`
	FactionTag string            `json:"faction_tag,omitempty"`
	Laws       []json.RawMessage `json:"laws,omitempty"`
	// Right is the caller's strongest access right under this claim ("" for none).
	Right     string            `json:"right,omitempty"`
	Scheduled []json.RawMessage `json:"scheduled,omitempty"`
}

// GetPOIResponse wraps the response from get_poi command.
type GetPOIResponse struct {
	Interaction *POIInteractionInfo `json:"interaction,omitempty"` // v0.687.0: private archive prompt at the current charted archive
	// Kind is the v0.531.4 response discriminator: normal|transit (transit variant folded into this one struct).
	Kind   string `json:"kind,omitempty"`
	Action string `json:"action,omitempty"`
	// InTransit marks the transit variant, where the reply describes a journey
	// in progress and carries no POI. Kind alone is not enough: it is the
	// v0.531.4 discriminator and a reply predating it sets only this flag.
	InTransit bool `json:"in_transit,omitempty"`
	// Transit detail, present only on the transit variant. TicksRemaining is
	// the ETA -- the only field that says how long until the ship can act
	// again -- and TransitType distinguishes a jump between systems from a
	// travel within one.
	FromSystem     string            `json:"from_system,omitempty"`
	ToSystem       string            `json:"to_system,omitempty"`
	TicksRemaining int               `json:"ticks_remaining,omitempty"`
	TransitType    string            `json:"transit_type,omitempty"`
	Message        string            `json:"message,omitempty"`
	POI            POI               `json:"poi"`
	Base           *Base             `json:"base,omitempty"`
	PoliceDrones   int               `json:"police_drones,omitempty"`
	PoliceWarning  string            `json:"police_warning,omitempty"`
	Resources      []ResourceDisplay `json:"resources,omitempty"`
	Services       []string          `json:"services,omitempty"`
	ActiveBattle   *ActiveBattle     `json:"active_battle,omitempty"` // v0.767.0: the battle at THIS POI
	// LocationEffects (v0.767.0): recipe categories a station anchored at this
	// POI changes. Mines (v0.767.0): mines here our ship can see.
	LocationEffects []POILocationEffect `json:"location_effects,omitempty"`
	Mines           []VisibleMineGroup  `json:"mines,omitempty"`

	// Fuel pricing at this POI's base. all_in folds in the per-unit tax.
	FuelPrice           int `json:"fuel_price,omitempty"`
	FuelPriceAllIn      int `json:"fuel_price_all_in,omitempty"`
	FuelTaxPerUnit      int `json:"fuel_tax_per_unit,omitempty"`
	FactionFuelReserve  int `json:"faction_fuel_reserve,omitempty"`
	FactionFuelCapacity int `json:"faction_fuel_capacity,omitempty"`

	// Wormhole detail, present only on wormhole POIs. ExpiresIn is a STRING in
	// the spec, not a tick count. We hold 5 wormhole_entrance and 4
	// wormhole_exit POIs with no expiry recorded on any of them, alongside 43
	// already collapsed -- so this is the field that separates a wormhole worth
	// routing through from one about to strand the ship on the far side.
	WormholeDestination    string `json:"wormhole_destination,omitempty"`
	WormholeDestinationID  string `json:"wormhole_destination_id,omitempty"`
	WormholeExpiresIn      string `json:"wormhole_expires_in,omitempty"`
	WormholePredictionHint string `json:"wormhole_prediction_hint,omitempty"`
}

// GetStatusResponse wraps the response from get_status command.
type GetStatusResponse struct {
	Action      string         `json:"action,omitempty"`
	Player      Player         `json:"player"`
	Ship        Ship           `json:"ship"`
	Modules     []ShipModule   `json:"modules"`
	System      SystemData     `json:"system,omitempty"`
	POI         POI            `json:"poi,omitempty"`
	Nearby      []NearbyPlayer `json:"nearby,omitempty"`
	CurrentTick int64          `json:"current_tick,omitempty"`
	// PrizeRecoveries lists our claimed prizes in transit (server v0.572.0).
	PrizeRecoveries []PrizeRecovery `json:"prize_recoveries,omitempty"`
}

// GetShipResponse wraps the response from get_ship command.
type GetShipResponse struct {
	FieldWorkshop *FieldWorkshopView `json:"field_workshop,omitempty"` // v0.687.0
	Ship          Ship               `json:"ship"`
	Modules       []ShipModule       `json:"modules"`
	CargoUsed     int                `json:"cargo_used"`
	CargoMax      int                `json:"cargo_max"`
	Class         *ShipClass         `json:"class,omitempty"`
	// DroneBay summarizes fitted drone bays and the drones in them
	// (spec first carried it 2026-08-30). Note the drone LEDGER is
	// agent-wide, not per-hull; this view is what this hull can host.
	DroneBay *DroneBayView `json:"drone_bay,omitempty"`
}

// DroneBayView summarizes a ship's drone bays: slots, bandwidth, and the
// drones currently docked in the bay versus deployed.
type DroneBayView struct {
	BayCount       int            `json:"bay_count"`
	BayCapacity    int            `json:"bay_capacity"`
	BandwidthTotal int            `json:"bandwidth_total"`
	BandwidthUsed  int            `json:"bandwidth_used"`
	DeployedCount  int            `json:"deployed_count"`
	InBay          []DroneBaySlot `json:"in_bay,omitempty"`
}

// DroneBaySlot is one drone sitting in a ship's drone bay.
type DroneBaySlot struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// GetMapResponse wraps the response from get_map command.
type GetMapResponse struct {
	Systems    []MapSystem `json:"systems"`
	TotalCount int         `json:"total_count,omitempty"`
}

// GetBaseResponse wraps the response from get_base command.
type GetBaseResponse struct {
	Action   string   `json:"action,omitempty"`
	Base     *Base    `json:"base"`
	Services []string `json:"services"`
	// DegradedServices (v0.832.1): each built service short of upkeep ->
	// its condition text. One missing from Services is offline until
	// supplied. Omitted when none is short.
	DegradedServices map[string]string `json:"degraded_services,omitempty"`
	Condition        *StationHealth    `json:"condition,omitempty"`
	POI              POI               `json:"poi,omitempty"`
	Resources        []ResourceDisplay `json:"resources,omitempty"`
	// v0.767.0 station roles: the working role facility, the recipe
	// categories this station changes, and what the role facility does.
	Specialization    *StationSpecialization    `json:"specialization,omitempty"`
	CategoryModifiers []StationCategoryModifier `json:"category_modifiers,omitempty"`
	RoleEffects       *StationRoleEffects       `json:"role_effects,omitempty"`
	Market            []MarketListing           `json:"market,omitempty"`

	FactionFuelCapacity int   `json:"faction_fuel_capacity,omitempty"`
	FactionFuelReserve  int   `json:"faction_fuel_reserve,omitempty"`
	FuelPrice           int64 `json:"fuel_price,omitempty"`
	FuelPriceAllIn      int64 `json:"fuel_price_all_in,omitempty"`
	FuelTaxPerUnit      int64 `json:"fuel_tax_per_unit,omitempty"`

	// DiningPoints and LeisurePoints are the station's current tourism appeal.
	// TourismRevenue is the lifetime credits spent at its venues.
	DiningPoints   int   `json:"dining_points,omitempty"`
	LeisurePoints  int   `json:"leisure_points,omitempty"`
	TourismRevenue int64 `json:"tourism_revenue,omitempty"`

	LifeSupport *LifeSupport `json:"life_support,omitempty"`

	// Repairs reports the station's automatic facility repairs: per-facility
	// progress and material bills plus combined supply shortages that count
	// shared stock once (server v0.573.1).
	Repairs *StationRepairResponse `json:"repairs,omitempty"`
}

// StationRepairResponse is a station's automatic-repair ledger (v0.573.1):
// hull deficit, every damaged/repairing facility with its bill, and the
// combined material shortfall across them.
type StationRepairResponse struct {
	Wrecked        bool                    `json:"wrecked,omitempty"`
	HullCurrent    int                     `json:"hull_current,omitempty"`
	HullMissing    int                     `json:"hull_missing,omitempty"`
	HullRequired   int                     `json:"hull_required,omitempty"`
	DamagedCount   int                     `json:"damaged_count,omitempty"`
	RepairingCount int                     `json:"repairing_count,omitempty"`
	WaitingCount   int                     `json:"waiting_count,omitempty"`
	SupplyMethod   string                  `json:"supply_method,omitempty"`
	Facilities     []StationRepairEntry    `json:"facilities,omitempty"`
	Materials      []StationRepairMaterial `json:"materials,omitempty"`
	NextBlocked    *StationRepairEntry     `json:"next_blocked,omitempty"`
	Remediation    string                  `json:"remediation,omitempty"`
}

// StationRepairEntry is one facility's repair: its status and per-repair
// material bill.
type StationRepairEntry struct {
	InstanceID         string                  `json:"instance_id"`
	DefinitionID       string                  `json:"definition_id"`
	Name               string                  `json:"name,omitempty"`
	Category           string                  `json:"category,omitempty"`
	Status             string                  `json:"status,omitempty"`
	TicksUntilComplete int                     `json:"ticks_until_complete,omitempty"`
	Materials          []StationRepairMaterial `json:"materials,omitempty"`
}

// StationRepairMaterial is one line of a repair's material bill: required
// vs in storage vs still missing.
type StationRepairMaterial struct {
	ItemID            string `json:"item_id"`
	Name              string `json:"name,omitempty"`
	QuantityRequired  int    `json:"quantity_required"`
	QuantityInStorage int    `json:"quantity_in_storage"`
	QuantityMissing   int    `json:"quantity_missing"`
}

// LifeSupport describes a station's life-support standing (server v0.495.1):
// how much supply it produces against the demand of its population, and the
// per-cycle consumables that keep it running. Starved lists the maintenance
// items it is currently short of; Remediation is the server's advice on fixing
// the shortfall.
type LifeSupport struct {
	Supply               int                      `json:"supply"`
	Demand               int                      `json:"demand"`
	Plants               int                      `json:"plants"`
	MaintenanceCycleTick int                      `json:"maintenance_cycle_ticks"`
	Maintenance          []LifeSupportMaintenance `json:"maintenance,omitempty"`
	Starved              []LifeSupportMaintenance `json:"starved,omitempty"`
	Remediation          string                   `json:"remediation,omitempty"`
}

// LifeSupportMaintenance is one consumable a station's life support burns per
// maintenance cycle.
type LifeSupportMaintenance struct {
	ItemID           string `json:"item_id"`
	Name             string `json:"name,omitempty"`
	QuantityPerCycle int    `json:"quantity_per_cycle"`
}

// GetSkillsResponse wraps the response from get_skills command.
type GetSkillsResponse struct {
	Action       string                     `json:"action,omitempty"`
	Skills       map[string]SkillDefinition `json:"skills"`
	PlayerSkills []PlayerSkill              `json:"player_skills,omitempty"`
	Message      string                     `json:"message,omitempty"`
}

// GetListingsResponse wraps the response from get_listings command.
type GetListingsResponse struct {
	Action      string          `json:"action"`
	Listings    []MarketListing `json:"listings"`
	StationID   string          `json:"station_id"`
	StationName string          `json:"station_name"`
}

// GetShipsResponse wraps the response from get_ships command (ship class catalog).
type GetShipsResponse struct {
	Action      string      `json:"action,omitempty"`
	Ships       []ShipClass `json:"ships"`
	Count       int         `json:"count,omitempty"`
	Message     string      `json:"message,omitempty"`
	StationID   string      `json:"station_id,omitempty"`
	StationName string      `json:"station_name,omitempty"`
}

// GetRecipesResponse wraps the response from get_recipes command.
type GetRecipesResponse struct {
	Action  string            `json:"action"`
	Recipes map[string]Recipe `json:"recipes"`
}

// GetWrecksResponse wraps the response from get_wrecks command.
type GetWrecksResponse struct {
	Action string  `json:"action,omitempty"`
	Wrecks []Wreck `json:"wrecks"`
	Count  int     `json:"count,omitempty"`
}

// GetCargoResponse wraps the response from get_cargo command.
type GetCargoResponse struct {
	Action    string      `json:"action,omitempty"`
	Cargo     []CargoItem `json:"cargo"`
	Used      int         `json:"used"`
	Capacity  int         `json:"capacity"`
	Available int         `json:"available"`

	BayCapacity  int             `json:"bay_capacity,omitempty"`
	BayUsed      int             `json:"bay_used,omitempty"`
	CarriedShips json.RawMessage `json:"carried_ships,omitempty"`
}

// GetNearbyResponse wraps the response from get_nearby command.
type GetNearbyResponse struct {
	RepeaterCount int              `json:"repeater_count,omitempty"` // v0.687.0
	Repeaters     []RepeaterInfo   `json:"repeaters,omitempty"`      // v0.687.0: Frontier Repeaters at this POI
	Action        string           `json:"action,omitempty"`
	Nearby        []NearbyPlayer   `json:"nearby"`
	Pirates       []NearbyPirate   `json:"pirates,omitempty"`
	Creatures     []NearbyCreature `json:"creatures,omitempty"`
	CreatureCount int              `json:"creature_count,omitempty"`
	Count         int              `json:"count"`
	// TotalPlayers (v0.767.0): every other visible player here, listed or
	// not; nearby holds at most 50.
	TotalPlayers     int             `json:"total_players,omitempty"`
	PirateCount      int             `json:"pirate_count,omitempty"`
	POIID            string          `json:"poi_id,omitempty"`
	EmpireNPCCount   int             `json:"empire_npc_count,omitempty"`
	EmpireNPCs       json.RawMessage `json:"empire_npcs,omitempty"`
	OfflineCollapsed int             `json:"offline_collapsed,omitempty"`
	// Intact captured ships at this POI (server v0.572.0).
	Prizes     []NearbyPrize `json:"prizes,omitempty"`
	PrizeCount int           `json:"prize_count,omitempty"`
	// UnknownSignature is true when a CLOAKED ship at this POI is within one
	// sensor level of our scanner. Presence only; resolve with an area scan
	// (scan with no target_id). Omitted when false. See TravelResponse.
	UnknownSignature bool `json:"unknown_signature,omitempty"`
}

// GetBattleStatusResponse wraps the response from get_battle_status command.
//
// The reply carries NO "action" field (confirmed by capture, 2026-08-08), so
// anything keyed on the action switch never sees it — see the shape-based
// detection in client.go.
type GetBattleStatusResponse struct {
	BattleID      string              `json:"battle_id"`
	SystemID      string              `json:"system_id"`
	IsParticipant bool                `json:"is_participant"`
	Participants  []BattleParticipant `json:"participants,omitempty"`
	Sides         []BattleSide        `json:"sides,omitempty"`
	CombatState   *CombatState        `json:"combat_state,omitempty"`
	TickDuration  int                 `json:"tick_duration,omitempty"`
}

// BattleResponse wraps the response from battle command actions.
type BattleResponse struct {
	Action   string `json:"action"`
	BattleID string `json:"battle_id,omitempty"`
	Message  string `json:"message"`
	Stance   string `json:"stance,omitempty"`
	TargetID string `json:"target_id,omitempty"`
}

// BattleAlertParticipant is a slimmer form of BattleParticipant used in
// battle_alert push events. The alert only carries identity fields
// (no hp/damage/kill counts); side_id is an integer here, unlike the
// string-typed SideID on BattleParticipant.
type BattleAlertParticipant struct {
	PlayerID  string `json:"player_id"`
	Username  string `json:"username"`
	ShipClass string `json:"ship_class"`
	ShipName  string `json:"ship_name,omitempty"`
	SideID    int    `json:"side_id"`
	Stance    string `json:"stance,omitempty"`
	Zone      string `json:"zone,omitempty"`
}

// BattleAlertSide mirrors BattleSide but uses an integer side_id to match
// the battle_alert payload shape.
type BattleAlertSide struct {
	SideID      int    `json:"side_id"`
	FactionID   string `json:"faction_id,omitempty"`
	PlayerCount int    `json:"player_count"`
}

// BattleAlertResponse wraps the payload of a battle_alert push event —
// broadcast to clients in the same system when a battle begins. It is
// informational; no action required from the receiver.
type BattleAlertResponse struct {
	BattleID     string                   `json:"battle_id"`
	SystemID     string                   `json:"system_id,omitempty"`
	POIID        string                   `json:"poi_id,omitempty"` // v0.767.0: only ships at this POI can join
	Message      string                   `json:"message,omitempty"`
	Participants []BattleAlertParticipant `json:"participants,omitempty"`
	Sides        []BattleAlertSide        `json:"sides,omitempty"`
}

// RetreatResponse wraps the response from retreat action during combat.
type RetreatResponse struct {
	Action  string `json:"action"`
	Message string `json:"message"`
}

// AdvanceResponse wraps the response from the advance action during combat —
// the move that closes zone distance ("outer" toward the enemy). Short-range
// weapons refuse to fire until it lands, answering with code out_of_range.
// Same shape as retreat: {"action":"advance","message":"Advancing toward the
// enemy."}
type AdvanceResponse struct {
	Action  string `json:"action"`
	Message string `json:"message"`
}

// StanceResponse wraps the response from the battle "stance" sub-action — the
// move that sets how you trade damage this tick. Like retreat and advance, the
// reply echoes the SUB-action ("stance"), not "battle", which is why it needs
// its own entry in actionResponseTypes.
//
// Unlike its siblings it carries a third field: Stance echoes the stance now in
// effect, so a caller can confirm the change landed without a follow-up
// get_battle_status (which reports stance for yourself only).
//
// Known values are "fire" (stance_mult 1, full damage both ways), "brace"
// (incoming x0.25 but ZERO outgoing — useful only for unarmed hulls, which give
// up nothing) and "flee". Observed live 2026-09-02:
// {"action":"stance","message":"Firing weapons at target. Full damage dealt and
// received.","stance":"fire"}
type StanceResponse struct {
	Action  string `json:"action"`
	Message string `json:"message"`
	Stance  string `json:"stance"`
	// Board-stance echoes (v0.760). MarinesRequested is the requested
	// commitment, not what latched. Observed live 2026-12-11:
	// {"action":"stance","marines_requested":6,"stance":"board","target_id":"573b..."}
	BattleID         string `json:"battle_id,omitempty"`
	MarinesRequested int    `json:"marines_requested,omitempty"`
	TargetID         string `json:"target_id,omitempty"`
	OperationID      string `json:"operation_id,omitempty"`
	Phase            string `json:"phase,omitempty"`
	Progress         string `json:"progress,omitempty"`
}

// TargetResponse is the reply to the battle sub-action `battle target`, which
// echoes "target" rather than "battle". Observed live 2026-11-27:
// {"action":"target","message":"Target set to Pilot-Whale.",
// "target_id":"crt_31c0363fd94f7b3490e5ca266a20edd9"}
type TargetResponse struct {
	Action   string `json:"action"`
	Message  string `json:"message"`
	TargetID string `json:"target_id"`
}

// ViewMarketResponse wraps the response from view_market command.
type ViewMarketResponse struct {
	Action      string           `json:"action"`
	Base        string           `json:"base,omitempty"`
	BaseID      string           `json:"base_id,omitempty"`
	Items       []ViewMarketItem `json:"items"`
	Message     string           `json:"message,omitempty"`
	Categories  []string         `json:"categories,omitempty"`
	CurrentTick int64            `json:"current_tick,omitempty"`
}

// ViewOrdersResponse wraps the response from view_orders command.
type ViewOrdersResponse struct {
	Action                 string          `json:"action"`
	Base                   string          `json:"base,omitempty"`
	Orders                 []ExchangeOrder `json:"orders"`
	FactionOrders          []ExchangeOrder `json:"faction_orders,omitempty"`
	OrdersCount            int             `json:"orders_count,omitempty"`
	FactionOrdersCount     int             `json:"faction_orders_count,omitempty"`
	OrdersTruncated        bool            `json:"orders_truncated,omitempty"`
	FactionOrdersTruncated bool            `json:"faction_orders_truncated,omitempty"`
	Hint                   string          `json:"hint,omitempty"`
	HasMore                bool            `json:"has_more,omitempty"`
	Page                   int             `json:"page,omitempty"`
	PageSize               int             `json:"page_size,omitempty"`
	Scope                  string          `json:"scope,omitempty"`
	SortBy                 string          `json:"sort_by,omitempty"`
	Total                  int             `json:"total,omitempty"`
	TotalPages             int             `json:"total_pages,omitempty"`
	ItemFilter             string          `json:"item_filter,omitempty"`
	OrderType              string          `json:"order_type,omitempty"`
	SearchTerm             string          `json:"search_term,omitempty"`
}

// AnalyzeMarketResponse wraps the response from analyze_market command.
type AnalyzeMarketResponse struct {
	Insights   []MarketInsight `json:"insights"`
	SkillLevel int             `json:"skill_level"`
	Station    string          `json:"station,omitempty"`
	Message    string          `json:"message,omitempty"`
}

// EstimatePurchaseResponse wraps the response from estimate_purchase command.
type EstimatePurchaseResponse struct {
	Action            string      `json:"action"`
	Item              string      `json:"item"`
	QuantityRequested int         `json:"quantity_requested"`
	Available         int         `json:"available"`
	TotalCost         int         `json:"total_cost"`
	Fills             []OrderFill `json:"fills"`
	Unfilled          int         `json:"unfilled"`
	Message           string      `json:"message"`
	SalesTax          int64       `json:"sales_tax,omitempty"`
	SalesTaxRateBps   int         `json:"sales_tax_rate_bps,omitempty"`
	Subtotal          int64       `json:"subtotal,omitempty"`
}

// BuyResponse wraps the response from buy command.
type BuyResponse struct {
	Action             string           `json:"action"`
	Item               string           `json:"item"`
	ItemID             string           `json:"item_id"`
	Quantity           int              `json:"quantity"`
	TotalCost          int              `json:"total_cost"`
	Fills              []OrderFill      `json:"fills"`
	LevelUp            bool             `json:"level_up"`
	AutoListed         *AutoListedOrder `json:"auto_listed,omitempty"`
	DeliveredToCargo   int              `json:"delivered_to_cargo,omitempty"`
	DeliveredToStorage int              `json:"delivered_to_storage,omitempty"`
	Message            string           `json:"message,omitempty"`
	Unfilled           int              `json:"unfilled,omitempty"`
	XPGained           int              `json:"xp_gained,omitempty"`
}

// SellResponse wraps the response from sell command.
type SellResponse struct {
	Action           string           `json:"action"`
	Item             string           `json:"item"`
	ItemID           string           `json:"item_id"`
	QuantitySold     int              `json:"quantity_sold"`
	TotalEarned      int              `json:"total_earned"`
	Fills            []OrderFill      `json:"fills"`
	LevelUp          bool             `json:"level_up"`
	AutoListed       *AutoListedOrder `json:"auto_listed,omitempty"`
	Message          string           `json:"message,omitempty"`
	SkillLevel       int              `json:"skill_level,omitempty"`
	Unsold           int              `json:"unsold,omitempty"`
	XPGained         int              `json:"xp_gained,omitempty"`
	SmugglingLevelUp bool             `json:"smuggling_level_up,omitempty"`
	SmugglingXP      int64            `json:"smuggling_xp,omitempty"`
}

// CreateBuyOrderResponse wraps the response from create_buy_order command.
type CreateBuyOrderResponse struct {
	// Kind is the v0.531.4 response discriminator: single (server also defines a bulk shape; no client method issues bulk order ops).
	Kind               string      `json:"kind,omitempty"`
	Action             string      `json:"action"`
	Item               string      `json:"item"`
	ItemID             string      `json:"item_id"`
	Quantity           int         `json:"quantity"`
	PriceEach          int         `json:"price_each"`
	TotalEscrowed      int         `json:"total_escrowed"`
	ListingFee         int         `json:"listing_fee"`
	Message            string      `json:"message"`
	Mode               string      `json:"mode,omitempty"`
	Results            any         `json:"results,omitempty"`
	Summary            any         `json:"summary,omitempty"`
	DeliveredToCargo   int         `json:"delivered_to_cargo,omitempty"`
	DeliveredToStorage int         `json:"delivered_to_storage,omitempty"`
	EscrowRefunded     int         `json:"escrow_refunded,omitempty"`
	Fills              []OrderFill `json:"fills,omitempty"`
	OrderID            string      `json:"order_id,omitempty"`
	QuantityFilled     int         `json:"quantity_filled,omitempty"`
	QuantityListed     int         `json:"quantity_listed,omitempty"`
	QuantityNotListed  int         `json:"quantity_not_listed,omitempty"`
	RemainingEscrowed  int         `json:"remaining_escrowed,omitempty"`
	TotalSpent         int         `json:"total_spent,omitempty"`
}

// CreateSellOrderResponse wraps the response from create_sell_order command.
type CreateSellOrderResponse struct {
	// Kind is the v0.531.4 response discriminator: single.
	Kind              string      `json:"kind,omitempty"`
	Action            string      `json:"action"`
	Item              string      `json:"item"`
	ItemID            string      `json:"item_id"`
	Quantity          int         `json:"quantity"`
	PriceEach         int         `json:"price_each"`
	ListingFee        int         `json:"listing_fee"`
	Message           string      `json:"message"`
	Fills             []OrderFill `json:"fills,omitempty"`
	FromCargo         int         `json:"from_cargo,omitempty"`
	FromStorage       int         `json:"from_storage,omitempty"`
	OrderID           string      `json:"order_id,omitempty"`
	QuantityFilled    int         `json:"quantity_filled,omitempty"`
	QuantityListed    int         `json:"quantity_listed,omitempty"`
	ReturnedToStorage int         `json:"returned_to_storage,omitempty"`
	TotalEarned       int         `json:"total_earned,omitempty"`
	Consolidated      bool        `json:"consolidated,omitempty"`
	SmugglingLevelUp  bool        `json:"smuggling_level_up,omitempty"`
	SmugglingXP       int         `json:"smuggling_xp,omitempty"`
}

// CancelOrderResponse wraps the response from cancel_order command.
type CancelOrderResponse struct {
	// Kind is the v0.531.4 response discriminator: single.
	Kind            string     `json:"kind,omitempty"`
	Action          string     `json:"action"`
	OrderID         string     `json:"order_id"`
	Message         string     `json:"message"`
	DeliveredTo     string     `json:"delivered_to,omitempty"`
	FactionOrder    bool       `json:"faction_order,omitempty"`
	ReturnedCredits int        `json:"returned_credits,omitempty"`
	ReturnedItems   *TradeItem `json:"returned_items,omitempty"`
	Mode            string     `json:"mode,omitempty"`
	Results         []any      `json:"results,omitempty"`
	Summary         any        `json:"summary,omitempty"`
}

// ModifyOrderResponse wraps the response from modify_order command.
type ModifyOrderResponse struct {
	// Kind is the v0.531.4 response discriminator: single.
	Kind       string `json:"kind,omitempty"`
	Action     string `json:"action"`
	OrderID    string `json:"order_id"`
	OldPrice   int    `json:"old_price"`
	NewPrice   int    `json:"new_price"`
	Message    string `json:"message"`
	ListingFee int    `json:"listing_fee,omitempty"`
	Mode       string `json:"mode,omitempty"`
	Results    []any  `json:"results,omitempty"`
	Summary    any    `json:"summary,omitempty"`
}

// GetTradesResponse wraps the response from get_trades command.
type GetTradesResponse struct {
	Action   string        `json:"action,omitempty"`
	Incoming []TradeDetail `json:"incoming"`
	Outgoing []TradeDetail `json:"outgoing"`
}

// TradeOfferResponse wraps the response from trade_offer command.
type TradeOfferResponse struct {
	TradeID string `json:"trade_id"`
	Message string `json:"message"`
}

// TradeAcceptResponse wraps the response from trade_accept command.
type TradeAcceptResponse struct {
	TradeID     string `json:"trade_id"`
	Message     string `json:"message"`
	YourCredits int    `json:"your_credits,omitempty"`
}

// GetMissionsResponse wraps the response from get_missions command.
type GetMissionsResponse struct {
	Action   string              `json:"action,omitempty"`
	Missions []MissionBoardEntry `json:"missions"`
	BaseName string              `json:"base_name"`
	BaseID   string              `json:"base_id"`
	// LockedMissions (v0.685.0) hints at station-exclusive missions the player
	// has partly unlocked here; omitted when there are none.
	LockedMissions []LockedMissionHint `json:"locked_missions,omitempty"`
}

// GetActiveMissionsResponse wraps the response from get_active_missions command.
type GetActiveMissionsResponse struct {
	Action      string          `json:"action,omitempty"`
	Missions    []ActiveMission `json:"missions"`
	TotalCount  int             `json:"total_count,omitempty"`
	MaxMissions int             `json:"max_missions,omitempty"`
}

// AcceptMissionResponse wraps the response from accept_mission command.
type AcceptMissionResponse struct {
	NoExpiry   bool   `json:"no_expiry,omitempty"` // v0.687.0: mission has no deadline; expires_at is empty
	Message    string `json:"message"`
	MissionID  string `json:"mission_id"`
	Title      string `json:"title"`
	ExpiresAt  string `json:"expires_at,omitempty"`
	TemplateID string `json:"template_id,omitempty"`
	Type       string `json:"type,omitempty"`
	// ReplacementCost is charged when the agent has already been issued this
	// mission's supplied cargo once and accepts again — 7000 credits for
	// an_introduction, against a 3000 reward, so every re-accept is a net loss
	// of 4000. It went undeclared while a stale-hold read abandoned and
	// re-accepted the same mission in a loop; 597 such abandons ran up a bill
	// nothing recorded (2026-10-02).
	ReplacementCost int64 `json:"replacement_cost,omitempty"`
	// Warnings carries server-side cautions about the accept, e.g. "You've
	// already received this mission's cargo once. Accepting again charges 7000
	// credits for replacement stock."
	Warnings []string `json:"warnings,omitempty"`
}

// CompleteMissionResponse is returned by complete_mission. The server sends
// reward fields at the top level (not nested under "rewards").
//   - complete_mission
type CompleteMissionResponse struct {
	Message       string `json:"message"`
	MissionID     string `json:"mission_id"`
	Title         string `json:"title"`
	ChainNext     string `json:"chain_next,omitempty"`
	CreditsEarned int64  `json:"credits_earned,omitempty"`
	// CreditsPromised and CreditsShortfall arrive (v0.554.3) only when an empire
	// treasury could not cover the full reward; both are omitted on a full
	// payout. Without them a short payout was indistinguishable from a mission
	// that was simply worth less, which is how the 2026-07-23 treasury drought
	// read as a silent decay in mission income.
	CreditsPromised      int64           `json:"credits_promised,omitempty"`
	CreditsShortfall     int64           `json:"credits_shortfall,omitempty"`
	ItemsReceived        json.RawMessage `json:"items_received,omitempty"`
	SkillXPGained        json.RawMessage `json:"skill_xp_gained,omitempty"`
	CommunityContributed json.RawMessage `json:"community_contributed,omitempty"`
	CommunityProgress    json.RawMessage `json:"community_progress,omitempty"`
	CommunityPercent     float64         `json:"community_percent,omitempty"`
	// ReputationChanges is the standing moved per empire by this completion.
	ReputationChanges map[string]int `json:"reputation_changes,omitempty"`
	// Unlocks (v0.685.0) lists every mission this completion opens, with what
	// each still requires.
	Unlocks []MissionUnlock `json:"unlocks,omitempty"`
	// RecipesUnlocked (v0.687.0) are the recipe ids this completion taught;
	// craftable from now on. Omitted when none (or already known).
	RecipesUnlocked []string `json:"recipes_unlocked,omitempty"`
}

// CatalogResponse wraps the response from catalog command.
type CatalogResponse struct {
	Type                 string          `json:"type"`
	Items                []CatalogItem   `json:"items"`
	Total                int             `json:"total"`
	Page                 int             `json:"page"`
	PageSize             int             `json:"page_size"`
	TotalPages           int             `json:"total_pages"`
	Message              string          `json:"message"`
	Analysis             json.RawMessage `json:"analysis,omitempty"`
	PassiveRecipeDetails json.RawMessage `json:"passive_recipe_details,omitempty"`
	Recipes              json.RawMessage `json:"recipes,omitempty"`

	// Achievement catalog (server v0.495.1). The Hidden*Count fields report how
	// many achievements exist but are withheld from the listing — the catalog
	// deliberately does not enumerate them.
	Achievements                  []AchievementDefinition `json:"achievements,omitempty"`
	FactionAchievements           []AchievementDefinition `json:"faction_achievements,omitempty"`
	HiddenAchievementCount        int                     `json:"hidden_achievement_count,omitempty"`
	HiddenFactionAchievementCount int                     `json:"hidden_faction_achievement_count,omitempty"`
}

// AchievementDefinition is one entry in the achievement *catalog*. It is a
// different shape from Achievement, which is the per-player progress view
// returned by get_achievements (earned/progress/share_url): a definition instead
// carries the reward and the unlock chain, and has no player-specific state.
//
// The same shape covers player and faction achievements; Faction reports which
// it is. After names the achievement that must be earned first in a Series.
// Achievements gate prestige hulls — see ShipClass.RequiredAchievement.
type AchievementDefinition struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Category    string         `json:"category"`
	Points      int            `json:"points"`
	Criteria    string         `json:"criteria"`
	Title       string         `json:"title,omitempty"`
	Emblem      string         `json:"emblem,omitempty"`
	Series      string         `json:"series,omitempty"`
	After       string         `json:"after,omitempty"`
	Credits     int            `json:"credits,omitempty"`
	SkillXP     map[string]int `json:"skill_xp,omitempty"`
	Faction     bool           `json:"faction,omitempty"`
}

// GetInsuranceQuoteResponse wraps the response from get_insurance_quote command.
type GetInsuranceQuoteResponse struct {
	Message string         `json:"message"`
	Quote   InsuranceQuote `json:"quote"`
	Notice  string         `json:"notice,omitempty"`
}

// BuyInsuranceResponse wraps the response from buy_insurance command.
type BuyInsuranceResponse struct {
	PolicyID         string            `json:"policy_id"`
	Coverage         int               `json:"coverage"`
	Premium          int               `json:"premium"`
	ExpiresAt        string            `json:"expires_at"`
	RemainingCredits int               `json:"remaining_credits"`
	Message          string            `json:"message"`
	Refunded         int               `json:"refunded,omitempty"` // v0.762.0: unused premium refunded from the replaced policy
	Factors          []InsuranceFactor `json:"factors,omitempty"`
	RiskScore        float64           `json:"risk_score,omitempty"`
}

// ClaimInsuranceResponse wraps the response from claim_insurance command.
type ClaimInsuranceResponse struct {
	Action   string            `json:"action,omitempty"`
	Message  string            `json:"message"`
	Policies []InsurancePolicy `json:"policies"`
}

// Achievement is a single entry in a get_achievements response. Locked entries
// carry a Progress pointer (nil when the achievement has no measurable
// progress); hidden/secret entries report Name/Description as "???" until
// earned.
type Achievement struct {
	ID          string               `json:"id"`
	Name        string               `json:"name"`
	Category    string               `json:"category"`
	Description string               `json:"description"`
	Points      int                  `json:"points"`
	Earned      bool                 `json:"earned"`
	Hidden      bool                 `json:"hidden"`
	EarnedAt    string               `json:"earned_at,omitempty"`
	ShareURL    string               `json:"share_url,omitempty"`
	Progress    *AchievementProgress `json:"progress,omitempty"`
}

// AchievementProgress is the current/target counter for an unearned achievement.
type AchievementProgress struct {
	Current int `json:"current"`
	Target  int `json:"target"`
}

// AchievementSummary is the roll-up at the foot of a get_achievements response.
type AchievementSummary struct {
	Earned int `json:"earned"`
	Points int `json:"points"`
	Total  int `json:"total"`
}

// GetAchievementsResponse wraps the response from get_achievements command.
type GetAchievementsResponse struct {
	Achievements []Achievement      `json:"achievements"`
	Summary      AchievementSummary `json:"summary"`
	Message      string             `json:"message"`
}

// CommissionStatusResponse wraps the response from commission_status command.
type CommissionStatusResponse struct {
	Commissions []CommissionDetail `json:"commissions"`
	Count       int                `json:"count"`
}

// CommissionQuoteResponse wraps the response from commission_quote command.
type CommissionQuoteResponse struct {
	Message                   string      `json:"message"`
	ShipClass                 string      `json:"ship_class"`
	ShipName                  string      `json:"ship_name,omitempty"`
	CanCommission             bool        `json:"can_commission"`
	CreditsOnlyTotal          int         `json:"credits_only_total"`
	ProvideMaterialsTotal     int         `json:"provide_materials_total"`
	CreditsOnlyAvailable      bool        `json:"credits_only_available"`
	CanAffordCreditsOnly      bool        `json:"can_afford_credits_only"`
	CanAffordProvideMaterials bool        `json:"can_afford_provide_materials"`
	Blockers                  []string    `json:"blockers,omitempty"`
	BuildMaterials            []CargoItem `json:"build_materials,omitempty"`
	BuildTime                 int         `json:"build_time,omitempty"`
	LaborCost                 int         `json:"labor_cost,omitempty"`
	MaterialCost              int         `json:"material_cost,omitempty"`
	PlayerCredits             int         `json:"player_credits,omitempty"`
	ShipyardTierHere          int         `json:"shipyard_tier_here,omitempty"`
	ShipyardTierRequired      int         `json:"shipyard_tier_required,omitempty"`
}

// CommissionShipResponse wraps the response from commission_ship command.
type CommissionShipResponse struct {
	Message      string `json:"message"`
	CommissionID string `json:"commission_id"`
	ShipClass    string `json:"ship_class"`
	ShipName     string `json:"ship_name,omitempty"`
	Status       string `json:"status"`
	CreditsPaid  int    `json:"credits_paid"`
	CreditsLeft  int    `json:"credits_left"`
	BuildTime    int    `json:"build_time,omitempty"`
	LaborCost    int    `json:"labor_cost,omitempty"`
	MaterialCost int    `json:"material_cost,omitempty"`
}

// ListShipsResponse wraps the response from list_ships command.
type ListShipsResponse struct {
	Ships           []OwnedShip `json:"ships"`
	Count           int         `json:"count"`
	ActiveShipID    string      `json:"active_ship_id,omitempty"`
	ActiveShipClass string      `json:"active_ship_class,omitempty"`
}

// BrowseShipsResponse wraps the response from browse_ships command.
type BrowseShipsResponse struct {
	Action   string              `json:"action,omitempty"`
	BaseID   string              `json:"base_id,omitempty"`
	BaseName string              `json:"base_name,omitempty"`
	Listings []ShipListingDetail `json:"listings"`
	Count    int                 `json:"count,omitempty"`
}

// BuyShipResponse wraps the response from buy_ship command.
type BuyShipResponse struct {
	Message     string `json:"message"`
	NewShipID   string `json:"new_ship_id"`
	OldShipID   string `json:"old_ship_id"`
	ShipClass   string `json:"ship_class"`
	CreditsLeft int    `json:"credits_left"`
}

// SellShipResponse wraps the response from sell_ship command.
type SellShipResponse struct {
	Message          string           `json:"message"`
	CreditsEarned    int              `json:"credits_earned"`
	DaysOwned        int              `json:"days_owned,omitempty"`
	CreditsTotal     int              `json:"credits_total"`
	CargoNote        string           `json:"cargo_note,omitempty"`
	CargoToStorage   []CargoItem      `json:"cargo_to_storage,omitempty"`
	ModulesNote      string           `json:"modules_note,omitempty"`
	ModulesToStorage []map[string]any `json:"modules_to_storage,omitempty"`
}

// SwitchShipResponse wraps the response from switch_ship command.
type SwitchShipResponse struct {
	Message         string      `json:"message"`
	ActiveShipID    string      `json:"active_ship_id"`
	ActiveShipClass string      `json:"active_ship_class"`
	StoredShipID    string      `json:"stored_ship_id"`
	StoredShipClass string      `json:"stored_ship_class"`
	CargoNote       string      `json:"cargo_note,omitempty"`
	CargoToStorage  []CargoItem `json:"cargo_to_storage,omitempty"`
}

// BuyListedShipResponse wraps the response from buy_listed_ship command.
type BuyListedShipResponse struct {
	Message     string `json:"message"`
	ShipID      string `json:"ship_id"`
	ClassID     string `json:"class_id"`
	Price       int    `json:"price"`
	CreditsLeft int    `json:"credits_left"`
	OldShipID   string `json:"old_ship_id,omitempty"`
}

// ListShipForSaleResponse wraps the response from list_ship_for_sale command.
type ListShipForSaleResponse struct {
	Message     string `json:"message"`
	ListingID   string `json:"listing_id"`
	ShipID      string `json:"ship_id"`
	Price       int    `json:"price"`
	Fee         int    `json:"fee"`
	CreditsLeft int    `json:"credits_left"`
}

// GetNotesResponse wraps the response from get_notes command.
type GetNotesResponse struct {
	Action     string `json:"action,omitempty"`
	Notes      []Note `json:"notes"`
	TotalCount int    `json:"total_count,omitempty"`
}

// ReadNoteResponse is returned by read_note. The server sends note fields at
// the top level (not nested), so they are flattened here.
//   - read_note
type ReadNoteResponse struct {
	Action    string `json:"action,omitempty"`
	NoteID    string `json:"note_id"`
	Title     string `json:"title"`
	Content   string `json:"content,omitempty"`
	CreatedBy string `json:"created_by,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Value     int    `json:"value,omitempty"`
}

// CreateNoteResponse wraps the response from create_note command.
type CreateNoteResponse struct {
	NoteID        string `json:"note_id"`
	Title         string `json:"title"`
	ContentLength int    `json:"content_length"`
	Message       string `json:"message"`
}

// WriteNoteResponse wraps the response from write_note command.
type WriteNoteResponse struct {
	NoteID        string `json:"note_id"`
	ContentLength int    `json:"content_length"`
	Message       string `json:"message"`
}

// FindRouteResponse wraps the response from find_route command.
// v0.240: now accepts POI/base targets, includes fuel estimates and fleet fuel analysis.
type FindRouteResponse struct {
	Action        string           `json:"action,omitempty"`
	Found         bool             `json:"found"`
	TotalJumps    int              `json:"total_jumps"`
	TargetSystem  string           `json:"target_system,omitempty"`
	TargetPOI     string           `json:"target_poi,omitempty"`
	TargetPOIName string           `json:"target_poi_name,omitempty"`
	FuelPerJump   int              `json:"fuel_per_jump,omitempty"`
	EstimatedFuel int              `json:"estimated_fuel,omitempty"`
	FuelAvailable int              `json:"fuel_available,omitempty"`
	CargoUsed     int              `json:"cargo_used,omitempty"`
	Message       string           `json:"message,omitempty"`
	Route         []RouteStep      `json:"route,omitempty"`
	FleetFuel     []FleetFuelEntry `json:"fleet_fuel,omitempty"`
}

// FleetFuelEntry reports per-member fuel analysis for a fleet route.
type FleetFuelEntry struct {
	PlayerID      string `json:"player_id"`
	Username      string `json:"username"`
	ShipClass     string `json:"ship_class"`
	FuelPerJump   int    `json:"fuel_per_jump"`
	EstimatedFuel int    `json:"estimated_fuel"`
	FuelAvailable int    `json:"fuel_available"`
	FuelOnArrival int    `json:"fuel_on_arrival"`
	CanComplete   bool   `json:"can_complete"`
}

// SearchSystemsResponse wraps the response from search_systems command.
type SearchSystemsResponse struct {
	Action     string               `json:"action,omitempty"`
	Systems    []SystemSearchResult `json:"systems"`
	TotalFound int                  `json:"total_found,omitempty"`
	Query      string               `json:"query,omitempty"`
	Message    string               `json:"message,omitempty"`
}

// SurveySystemResponse wraps the response from survey_system command.
type SurveySystemResponse struct {
	Action          string           `json:"action,omitempty"`
	SystemID        string           `json:"system_id,omitempty"`
	SystemName      string           `json:"system_name,omitempty"`
	SurveyPower     int              `json:"survey_power,omitempty"`
	NewlyRevealed   []RevealedPOI    `json:"newly_revealed,omitempty"`
	AlreadyRevealed []RevealedPOI    `json:"already_revealed,omitempty"`
	FaintSignatures []FaintSignature `json:"faint_signatures,omitempty"`
	XPGained        map[string]int   `json:"xp_gained,omitempty"`
	Message         string           `json:"message,omitempty"`
	AnomalyHint     string           `json:"anomaly_hint,omitempty"`

	// Wildlife is a per-species census of the whole system, not of one POI —
	// the only free (no-tick) source of population data there is. Bloom is the
	// fertility wave the docs describe moving across the map, swelling grazer
	// numbers as it passes; it is reported per system per survey, so it only
	// becomes legible as a time series.
	Wildlife       []WildlifeSurvey `json:"wildlife,omitempty"`
	BloomIntensity float64          `json:"bloom_intensity,omitempty"`
	BloomStatus    string           `json:"bloom_status,omitempty"`
}

// WildlifeSurvey is one species' line in a survey_system census.
//
// Estimate is the server's population estimate for the system, and Abundance its
// coarse label; both are system-wide, so they do NOT say which POI holds the
// herd — that needs get_nearby at the POI itself. Ranched counts branded stock
// within the estimate (see NearbyCreature.Branded).
type WildlifeSurvey struct {
	Species   string `json:"species"`
	Name      string `json:"name,omitempty"`
	Role      string `json:"role,omitempty"`
	Estimate  int    `json:"estimate"`
	Abundance string `json:"abundance,omitempty"`
	Ranched   int    `json:"ranched,omitempty"`
}

// FacilityResponse wraps the response from facility command.
// FacilityTypeInfo describes a facility type. Used by both the paginated
// types list (which uses "id") and the single-type detail (which uses "type_id").
type FacilityTypeInfo struct {
	ID                   string      `json:"id,omitempty"`      // paginated list identifier
	TypeID               string      `json:"type_id,omitempty"` // detail response identifier
	Name                 string      `json:"name,omitempty"`
	Category             string      `json:"category,omitempty"`
	Description          string      `json:"description,omitempty"`
	SatisfiedDescription string      `json:"satisfied_description,omitempty"`
	DegradedDescription  string      `json:"degraded_description,omitempty"`
	Level                int         `json:"level,omitempty"`
	Buildable            bool        `json:"buildable,omitempty"`
	BuildCost            int         `json:"build_cost,omitempty"`
	BuildMaterials       []CargoItem `json:"build_materials,omitempty"`
	BuildTime            int         `json:"build_time,omitempty"`
	LaborCost            int         `json:"labor_cost,omitempty"`
	MaintenancePerCycle  []CargoItem `json:"maintenance_per_cycle,omitempty"`
	RentPerCycle         int         `json:"rent_per_cycle,omitempty"`
	PersonalService      string      `json:"personal_service,omitempty"`
	Service              string      `json:"service,omitempty"`
	FactionService       string      `json:"faction_service,omitempty"`
	FactionCap           int         `json:"faction_cap,omitempty"`
	BonusType            string      `json:"bonus_type,omitempty"`
	BonusValue           float64     `json:"bonus_value,omitempty"`
	Lore                 string      `json:"lore,omitempty"`
	RecipeID             string      `json:"recipe_id,omitempty"`
	Recipe               string      `json:"recipe,omitempty"`
	RecipeMultiplier     float64     `json:"recipe_multiplier,omitempty"`
	Hint                 string      `json:"hint,omitempty"`
	UpgradesTo           string      `json:"upgrades_to,omitempty"`
	UpgradesToName       string      `json:"upgrades_to_name,omitempty"`
	UpgradesFrom         string      `json:"upgrades_from,omitempty"`
	UpgradesFromName     string      `json:"upgrades_from_name,omitempty"`
	RequiresServiceName  string      `json:"requires_service_name,omitempty"`
	RequiresServiceType  string      `json:"requires_service_type,omitempty"`
}

type FacilityResponse struct {
	// Kind is the v0.531.4 response discriminator: detail|discovery|list.
	Kind         string             `json:"kind,omitempty"`
	Action       string             `json:"action"`
	Command      string             `json:"command,omitempty"`
	BaseID       string             `json:"base_id,omitempty"`
	FacilityID   string             `json:"facility_id,omitempty"`
	FacilityName string             `json:"facility_name,omitempty"`
	FacilityType string             `json:"facility_type,omitempty"`
	Category     string             `json:"category,omitempty"`
	Description  string             `json:"description,omitempty"`
	Hint         string             `json:"hint,omitempty"`
	Message      string             `json:"message,omitempty"`
	Page         int                `json:"page,omitempty"`
	PerPage      int                `json:"per_page,omitempty"`
	Total        int                `json:"total,omitempty"`
	TotalPages   int                `json:"total_pages,omitempty"`
	Actions      []map[string]any   `json:"actions,omitempty"`
	Types        []FacilityTypeInfo `json:"types,omitempty"`
	Upgrades     []map[string]any   `json:"upgrades,omitempty"`
}

// FacilityForSaleListing is one row in a browse_for_sale response. Field set
// inferred from the request schema (list_for_sale takes price; buy_listing
// keys off listing_id); other fields are likely-present based on the domain
// and will be filled in as real (non-empty) responses arrive. Unknown server
// fields are ignored by encoding/json so this struct can grow defensively.
type FacilityForSaleListing struct {
	ListingID      string `json:"listing_id"`
	FacilityID     string `json:"facility_id,omitempty"`
	FacilityType   string `json:"facility_type,omitempty"`
	FacilityName   string `json:"facility_name,omitempty"`
	Category       string `json:"category,omitempty"`
	Price          int    `json:"price,omitempty"`
	SellerID       string `json:"seller_id,omitempty"`
	SellerName     string `json:"seller_name,omitempty"`
	OwnedByFaction bool   `json:"owned_by_faction,omitempty"`
	FactionID      string `json:"faction_id,omitempty"`
	FactionName    string `json:"faction_name,omitempty"`
	ListedAt       string `json:"listed_at,omitempty"`
}

// BrowseForSaleResponse wraps the response from facility(action="browse_for_sale").
// Returns the facility listings available at the current station.
type BrowseForSaleResponse struct {
	Action   string                   `json:"action"`
	BaseID   string                   `json:"base_id"`
	BaseName string                   `json:"base_name"`
	Count    int                      `json:"count"`
	Listings []FacilityForSaleListing `json:"listings"`
}

// OwnedFacility is one entry in a FacilityOwnedResponse.
type OwnedFacility struct {
	FacilityID        string `json:"facility_id"`
	Name              string `json:"name"`
	Type              string `json:"type"`
	BaseID            string `json:"base_id"`
	BaseName          string `json:"base_name"`
	SystemID          string `json:"system_id"`
	RentPerCycle      int    `json:"rent_per_cycle"`
	LaborPerRun       int    `json:"labor_per_run,omitempty"`
	ArrearsOwed       int    `json:"arrears_owed,omitempty"`
	MissedRentCycles  int    `json:"missed_rent_cycles,omitempty"`
	Active            bool   `json:"active"`
	UnderConstruction bool   `json:"under_construction,omitempty"`
}

// GiftReceived is the gift_received push: another player's gift has committed
// to you. Credits land in the **wallet**; items and ships land in personal
// storage at BaseID, which for a ship may be a station other than the one you
// are docked at. BaseID is omitted on a credit-only gift.
//
// The server documents this as "the same entry that storage view and dock
// return in gifts[], plus base_id", so it embeds StorageGift rather than
// restating it. That entry persists in storage, so a client that was offline
// still sees the gift there.
//
// This is the authoritative confirmation that a gift landed: the worker
// heartbeat reads a stale 0 balance, which makes a delivered gift look like a
// failed one (memory reference_worker_heartbeat_credits_stale).
type GiftReceived struct {
	StorageGift
	BaseID string `json:"base_id,omitempty"`
}

// HoldUpdate is the hold_update push: HolderName has put a hold on TargetName
// (Source "customs" is a customs station's warp scrambler for an inspection).
// While a hold is active the ship cannot jump, travel or dock. Event
// "started" opens it; other events (assumed "ended"/"released") close or
// update it, so every field is optional.
type HoldUpdate struct {
	Event      string `json:"event,omitempty"`
	HolderID   string `json:"holder_id,omitempty"`
	HolderName string `json:"holder_name,omitempty"`
	Message    string `json:"message,omitempty"`
	// Reason is on "ended" pushes, e.g. "scan_over".
	Reason     string `json:"reason,omitempty"`
	Source     string `json:"source,omitempty"`
	StartTick  int64  `json:"start_tick,omitempty"`
	TargetID   string `json:"target_id,omitempty"`
	TargetName string `json:"target_name,omitempty"`
}

// FacilityReclaimed is the facility_reclaimed push: the station has taken
// facilities back for unpaid rent. It is the terminal outcome of a
// facility_rent_warning and cannot be reversed — each listed facility must be
// rebuilt at full build cost with its materials supplied again. FactionID is
// set only on the faction-owned variant.
type FacilityReclaimed struct {
	BaseID     string   `json:"base_id"`
	BaseName   string   `json:"base_name,omitempty"`
	FactionID  string   `json:"faction_id,omitempty"`
	Facilities []string `json:"facilities,omitempty"`
	Message    string   `json:"message,omitempty"`
}

// FacilityRentSummary is the shared rent aggregate. It is the `rent` block on
// `facility owned`, the `player_rent` / `faction_rent` blocks on
// `facility list`, and — from server v0.606.2 — `faction_rent` on both
// `facility faction_list` and `facility faction_owned`.
//
// TotalRentPerCycle counts only facilities with every pause flag false
// (damaged, under_construction, dismantling) and EXCLUDES existing arrears;
// ArrearsOwed carries those and survives a pause. Facilities counts paused
// ones too, so it can exceed what TotalRentPerCycle bills for.
// EstRentPerDay is the server's own figure (TotalRentPerCycle * 86 cycles at
// the default 10s tick) — prefer it over recomputing; the multiplier is the
// server's to change. GraceCycles is how many consecutive unpayable cycles
// the station allows before repossession; arrears keep accruing during it.
type FacilityRentSummary struct {
	Facilities        int    `json:"facilities"`
	TotalRentPerCycle int    `json:"total_rent_per_cycle"`
	EstRentPerDay     int    `json:"est_rent_per_day"`
	ArrearsOwed       int    `json:"arrears_owed,omitempty"`
	GraceCycles       int    `json:"grace_cycles,omitempty"`
	Note              string `json:"note,omitempty"`
}

// FacilityOwnedResponse models the `facility action=owned` OK frame. Top-level
// keys (action, facilities, hint, rent) must be covered so the api-monitor does
// not flag it. Mirrors the local struct in play_as formatFacilityOwned.
type FacilityOwnedResponse struct {
	Action     string              `json:"action"`
	Facilities []OwnedFacility     `json:"facilities"`
	Hint       string              `json:"hint,omitempty"`
	Rent       FacilityRentSummary `json:"rent"`
}

// FactionOwnedFacilityEntry is one facility in a FacilityFactionOwnedResponse.
//
// Note there is NO "active" field: a facility is billing unless one of the
// pause flags is set. Rent is not billed while Damaged, UnderConstruction or
// Dismantling, but the stored RentPerCycle still applies once it resumes and
// any MissedRentCycles remain owed.
type FactionOwnedFacilityEntry struct {
	FacilityID string `json:"facility_id"`
	Type       string `json:"type"`
	Name       string `json:"name"`
	CustomName string `json:"custom_name,omitempty"`
	BaseID     string `json:"base_id"`
	BaseName   string `json:"base_name"`
	SystemID   string `json:"system_id,omitempty"`
	// RentPerCycle is the stored rate per 100-tick cycle, billed only when no
	// pause flag is set. Legacy inactive facilities remain billable.
	RentPerCycle int `json:"rent_per_cycle"`
	// LaborPerRun is billed to the treasury per production run, on top of rent.
	LaborPerRun        int  `json:"labor_per_run"`
	RentalFeePerRun    int  `json:"rental_fee_per_run,omitempty"`
	ArrearsOwed        int  `json:"arrears_owed,omitempty"`
	MissedRentCycles   int  `json:"missed_rent_cycles,omitempty"`
	Damaged            bool `json:"damaged,omitempty"`
	UnderConstruction  bool `json:"under_construction,omitempty"`
	TicksUntilComplete int  `json:"ticks_until_complete,omitempty"`
	Dismantling        bool `json:"dismantling,omitempty"`
	PowerThrottled     bool `json:"power_throttled,omitempty"`
	RepairCompleteTick int  `json:"repair_complete_tick,omitempty"`
}

// FacilityFactionOwnedResponse models `facility action=faction_owned`: every
// facility the faction owns, across all stations, with the treasury's whole
// rent bill. The per-station `faction_list` view sees only one station's worth.
//
// TotalRentPerCycle counts only facilities with no pause flag set, and excludes
// existing arrears — ArrearsOwed carries those separately.
type FacilityFactionOwnedResponse struct {
	Action     string                      `json:"action"`
	FactionID  string                      `json:"faction_id"`
	Facilities []FactionOwnedFacilityEntry `json:"facilities"`
	// FactionRent is the whole treasury rent bill (server v0.606.2, REQUIRED
	// by the schema). Before that release total_rent_per_cycle, arrears_owed,
	// grace_cycles and note sat at the top level; they were relocated here,
	// not removed, and the object gained facilities and est_rent_per_day.
	FactionRent *FacilityRentSummary `json:"faction_rent,omitempty"`
	Hint        string               `json:"hint,omitempty"`

	// Deprecated: pre-v0.606.2 top-level placements. Read them only as a
	// fallback when FactionRent is nil -- a server mid-rollout, or a replayed
	// capture. Reading them against a current server yields a silent zero.
	TotalRentPerCycle int    `json:"total_rent_per_cycle,omitempty"`
	ArrearsOwed       int    `json:"arrears_owed,omitempty"`
	GraceCycles       int    `json:"grace_cycles,omitempty"`
	Note              string `json:"note,omitempty"`
}

// RentSummary returns the rent aggregate from wherever this reply carries it,
// preferring the v0.606.2 faction_rent object and falling back to the legacy
// top-level fields. Never nil.
func (r FacilityFactionOwnedResponse) RentSummary() FacilityRentSummary {
	if r.FactionRent != nil {
		return *r.FactionRent
	}
	return FacilityRentSummary{
		Facilities:        len(r.Facilities),
		TotalRentPerCycle: r.TotalRentPerCycle,
		// Pre-v0.606.2 replies carried no est_rent_per_day; 86 cycles/day is
		// the figure the server documents for the current tick rate.
		EstRentPerDay: r.TotalRentPerCycle * 86,
		ArrearsOwed:   r.ArrearsOwed,
		GraceCycles:   r.GraceCycles,
		Note:          r.Note,
	}
}

// FacilityTypesResponse wraps the response from facility action="types" which
// returns a paginated list of facility type details.
type FacilityTypesResponse struct {
	Action string `json:"action"`
	// Kind is "discovery" for an unfiltered `facility types`: the reply is a
	// per-category index (Categories as an object of {buildable,count,
	// description}) with no Types list.
	Kind       string             `json:"kind,omitempty"`
	Hint       string             `json:"hint,omitempty"`
	Page       int                `json:"page,omitempty"`
	PerPage    int                `json:"per_page,omitempty"`
	Total      int                `json:"total,omitempty"`
	TotalPages int                `json:"total_pages,omitempty"`
	Types      []FacilityTypeInfo `json:"types,omitempty"`
	// Single type detail fields (returned when querying a specific type)
	TypeID               string      `json:"type_id,omitempty"`
	Name                 string      `json:"name,omitempty"`
	Category             string      `json:"category,omitempty"`
	Description          string      `json:"description,omitempty"`
	SatisfiedDescription string      `json:"satisfied_description,omitempty"`
	DegradedDescription  string      `json:"degraded_description,omitempty"`
	Level                int         `json:"level,omitempty"`
	Buildable            bool        `json:"buildable,omitempty"`
	BuildCost            int         `json:"build_cost,omitempty"`
	BuildMaterials       []CargoItem `json:"build_materials,omitempty"`
	BuildTime            int         `json:"build_time,omitempty"`
	LaborCost            int         `json:"labor_cost,omitempty"`
	MaintenancePerCycle  []CargoItem `json:"maintenance_per_cycle,omitempty"`
	RentPerCycle         int         `json:"rent_per_cycle,omitempty"`
	PersonalService      string      `json:"personal_service,omitempty"`
	Service              string      `json:"service,omitempty"`
	FactionService       string      `json:"faction_service,omitempty"`
	FactionCap           int         `json:"faction_cap,omitempty"`
	BonusType            string      `json:"bonus_type,omitempty"`
	BonusValue           float64     `json:"bonus_value,omitempty"`
	Lore                 string      `json:"lore,omitempty"`
	RecipeID             string      `json:"recipe_id,omitempty"`
	Recipe               string      `json:"recipe,omitempty"`
	RecipeMultiplier     float64     `json:"recipe_multiplier,omitempty"`
	UpgradesTo           string      `json:"upgrades_to,omitempty"`
	UpgradesToName       string      `json:"upgrades_to_name,omitempty"`
	UpgradesFrom         string      `json:"upgrades_from,omitempty"`
	UpgradesFromName     string      `json:"upgrades_from_name,omitempty"`
	RequiresServiceName  string      `json:"requires_service_name,omitempty"`
	RequiresServiceType  string      `json:"requires_service_type,omitempty"`
	// Pagination/filter envelope fields (added when action="types" returns
	// a list — the server now includes a categories index, applied filters,
	// and a pagination block alongside the page/per_page/total fields above).
	// Categories is a list of names on a filtered listing but an object keyed
	// by category on the discovery index, so it is kept raw.
	Categories json.RawMessage `json:"categories,omitempty"`
	Filters    map[string]any  `json:"filters,omitempty"`
	Pagination map[string]any  `json:"pagination,omitempty"`
}

// FacilityListResponse wraps the response from the `facility action=list`
// command, which the server returns with action="list". Alongside the
// per-section facility lists it carries a station-wide construction queue and
// a power-grid summary block.
type FacilityListResponse struct {
	// Kind is the v0.531.4 response discriminator: list.
	Kind              string           `json:"kind,omitempty"`
	Action            string           `json:"action,omitempty"`
	BaseID            string           `json:"base_id"`
	StationFacilities []map[string]any `json:"station_facilities"`
	PlayerFacilities  []map[string]any `json:"player_facilities"`
	FactionFacilities []map[string]any `json:"faction_facilities"`
	PublicFacilities  []map[string]any `json:"public_facilities"`
	// AllyFacilities holds an ALLIED faction's facilities at this station.
	// Sections are viewer-relative: your own faction's lines are always in
	// FactionFacilities, an ally's come here, and only unaffiliated/other
	// factions' land in PublicFacilities. Ally use is fee-free, so these
	// entries advertise throughput without a per-run rental fee.
	AllyFacilities []map[string]any `json:"ally_facilities"`
	// TenantFacilities lists, at the viewer's own faction station or outpost,
	// every facility another player or faction owns there with the rent it
	// pays us. Sent only to members with ManageBases.
	TenantFacilities []TenantFacility `json:"tenant_facilities,omitempty"`
	// Construction is the station-owned build queue: what is under
	// construction and what the station manager plans next, with the
	// materials still missing. The viewer's own and faction builds are not
	// here; they appear in their sections with under_construction. nil when
	// the station is building nothing.
	Construction *StationConstruction `json:"construction,omitempty"`
	// Power is the station grid. While Efficiency is below 1 every production
	// facility and recycler at the station is slowed. nil when the station has
	// no supply, draw or battery.
	Power *StationPower `json:"power,omitempty"`
	// FactionRent summarizes rent for the faction's facilities at this station
	// (est_rent_per_day, facilities, grace_cycles, total_rent_per_cycle, note),
	// deducted from the faction treasury each cycle. Present only when the
	// viewer's faction owns facilities here.
	FactionRent map[string]any `json:"faction_rent,omitempty"`
	// PlayerRent is the same summary for the viewer's OWN facilities at this
	// station, billed to the player rather than the faction treasury. Note that
	// both rent blocks are scoped to this station only — the server's own note
	// points at `facility owned` for the bill across all stations.
	PlayerRent map[string]any `json:"player_rent,omitempty"`
	// LifeSupport is the station's life-support standing: supply vs demand, the
	// consumables burned per maintenance cycle, and what it is starved of.
	// Confirmed identical to GetBaseResponse.LifeSupport against a live payload,
	// so it shares that type rather than being another raw blob.
	//
	// openapi is no help for anything in this struct: it declares
	// FacilityResponse with no properties at all, so every field here is driven
	// by live payloads.
	LifeSupport *LifeSupport `json:"life_support,omitempty"`
	// ServicePools are the station's finite crew-recruitment, medical, and
	// marine-training pools (server v0.572.0), replenishing from supplied
	// facilities each cycle. nil where personnel mechanics are off.
	ServicePools *StationServicePools `json:"service_pools,omitempty"`
}

// TenantFacility is one facility a tenant owns at our station. Player-owned
// tenants carry no faction fields (the owner fields are presumed to be
// faction-only until a player tenant is seen live). MissedRentCycles is
// omitted while the tenant is paid up.
type TenantFacility struct {
	FacilityID       string `json:"facility_id"`
	Type             string `json:"type"`
	Name             string `json:"name"`
	FactionID        string `json:"faction_id,omitempty"`
	FactionName      string `json:"faction_name,omitempty"`
	FactionTag       string `json:"faction_tag,omitempty"`
	Operational      bool   `json:"operational"`
	RentPerCycle     int64  `json:"rent_per_cycle"`
	MissedRentCycles int    `json:"missed_rent_cycles,omitempty"`
}

// StationPower is a station's power grid (openapi StationPowerStatus).
type StationPower struct {
	Supply          int     `json:"supply"`
	CurrentDraw     int     `json:"current_draw"`
	BatteryStored   int     `json:"battery_stored"`
	BatteryCapacity int     `json:"battery_capacity"`
	Efficiency      float64 `json:"efficiency"`
	// FuelInputs are the items the station's generators burn per cycle.
	FuelInputs  []LifeSupportMaintenance `json:"fuel_inputs,omitempty"`
	Remediation string                   `json:"remediation,omitempty"`
}

// StationConstruction is a station's own build queue (openapi
// StationConstructionResponse).
type StationConstruction struct {
	UnderConstruction []StationConstructionEntry `json:"under_construction,omitempty"`
	Pending           []StationConstructionEntry `json:"pending,omitempty"`
}

// StationConstructionEntry is one station build, building or planned. The
// materials share the repair bill's shape; QuantityMissing is omitted by the
// server when a material is fully stocked.
type StationConstructionEntry struct {
	DefinitionID       string                  `json:"definition_id"`
	Name               string                  `json:"name,omitempty"`
	Category           string                  `json:"category,omitempty"`
	Status             string                  `json:"status,omitempty"`
	Reason             string                  `json:"reason,omitempty"`
	TicksUntilComplete int                     `json:"ticks_until_complete,omitempty"`
	BuildCost          int64                   `json:"build_cost,omitempty"`
	Materials          []StationRepairMaterial `json:"materials,omitempty"`
}

// StationServicePools groups the three v0.572.0 station personnel pools.
type StationServicePools struct {
	Personnel      StationServicePoolStatus `json:"personnel"`
	Medical        StationServicePoolStatus `json:"medical"`
	MarineTraining StationServicePoolStatus `json:"marine_training"`
}

// StationServicePoolStatus is one pool's standing: what remains, its cap,
// how much a supplied facility refills per cycle, the supply item it burns,
// and how much of that item the next cycle needs.
type StationServicePoolStatus struct {
	Remaining               int    `json:"remaining"`
	Capacity                int    `json:"capacity"`
	RefillPerCycle          int    `json:"refill_per_cycle"`
	SupplyItem              string `json:"supply_item,omitempty"`
	NextCycleSupplyRequired int    `json:"next_cycle_supply_required,omitempty"`
	// CrewTreatmentPrice and MarineTreatmentPrice are the current credits per
	// patient; present for the medical pool only.
	CrewTreatmentPrice   int `json:"crew_treatment_price,omitempty"`
	MarineTreatmentPrice int `json:"marine_treatment_price,omitempty"`
}

// StorageLocation is one station holding this player's storage, as reported by
// the INDEX form of view_storage (issued while undocked and without a
// station_id). It summarises a base rather than listing it: the contents still
// need a docked read or an explicit station_id, which is what Hint says.
//
// ShipCount is notable -- it is the only view we have ever had of where ships
// are parked. The agent_ships table has never captured a row, so before this
// there was no way to answer "where are our hulls" without visiting each
// station.
type StorageLocation struct {
	BaseID     string `json:"base_id"`
	BaseName   string `json:"base_name"`
	ItemCount  int    `json:"item_count"`
	ShipCount  int    `json:"ship_count"`
	System     string `json:"system"`
	SystemName string `json:"system_name"`
}

// ViewStorageResponse wraps the response from view_storage command.
//
// It has two shapes. Docked (or with an explicit station_id) it returns one
// base's contents in Items/Ships/Gifts. Undocked it returns Locations: a
// fleet-wide index of every base holding storage, with Items and Ships empty.
// Callers must not read an empty Items as "nothing in storage" -- check
// Locations first.
type ViewStorageResponse struct {
	BaseID    string            `json:"base_id"`
	Credits   int               `json:"credits"`
	Items     []CargoItem       `json:"items"`
	Ships     []StorageShip     `json:"ships,omitempty"`
	Gifts     []StorageGift     `json:"gifts,omitempty"`
	Locations []StorageLocation `json:"locations,omitempty"`
	Hint      string            `json:"hint,omitempty"`

	Messages json.RawMessage `json:"messages,omitempty"`
}

// WithdrawItemsResponse wraps the response from withdraw_items command, which
// transfers items between cargo, station storage, and faction storage. The
// server returns a generic transfer shape: source/destination plus the resulting
// totals (dest_total at the destination, source_remaining at the source). Legacy
// storage->cargo responses also carry storage_remaining / cargo_total / cargo_space.
type WithdrawItemsResponse struct {
	Action           string `json:"action"`
	ItemID           string `json:"item_id"`
	Quantity         int    `json:"quantity"`
	Source           string `json:"source,omitempty"`
	Destination      string `json:"destination,omitempty"`
	DestTotal        int    `json:"dest_total,omitempty"`
	SourceRemaining  int    `json:"source_remaining,omitempty"`
	StorageRemaining int    `json:"storage_remaining,omitempty"`
	CargoTotal       int    `json:"cargo_total,omitempty"`
	CargoSpace       int    `json:"cargo_space,omitempty"`
}

// DepositItemsResponse wraps the response from deposit_items command, which
// transfers items between cargo, station storage, and faction storage. The
// server returns a generic transfer shape: source/destination plus the resulting
// totals (dest_total at the destination, source_remaining at the source). Legacy
// cargo->storage responses also carry storage_total / cargo_remaining / cargo_space.
type DepositItemsResponse struct {
	Action          string `json:"action"`
	ItemID          string `json:"item_id"`
	Quantity        int    `json:"quantity"`
	Source          string `json:"source,omitempty"`
	Destination     string `json:"destination,omitempty"`
	DestTotal       int    `json:"dest_total,omitempty"`
	SourceRemaining int    `json:"source_remaining,omitempty"`
	StorageTotal    int    `json:"storage_total,omitempty"`
	CargoRemaining  int    `json:"cargo_remaining,omitempty"`
	CargoSpace      int    `json:"cargo_space,omitempty"`
}

// BulkStorageItemResult is one entry of a bulk deposit_items/withdraw_items
// reply: the item and quantity asked for and whether that line moved.
type BulkStorageItemResult struct {
	ItemID   string `json:"item_id"`
	Quantity int    `json:"quantity"`
	Success  bool   `json:"success"`
	Error    string `json:"error,omitempty"`
	Message  string `json:"message,omitempty"`
}

// BulkStorageResponse is the reply to a deposit_items or withdraw_items that
// carried an items array: every line moves in one action (one write), and the
// reply reports each line's success or failure.
type BulkStorageResponse struct {
	Action    string                  `json:"action"`
	Target    string                  `json:"target,omitempty"`
	Requested int                     `json:"requested"`
	Succeeded int                     `json:"succeeded"`
	Failed    int                     `json:"failed"`
	Results   []BulkStorageItemResult `json:"results"`
}

// GetCommandsResponse wraps the response from get_commands command.
type GetCommandsResponse struct {
	Action   string        `json:"action,omitempty"`
	Commands []GameCommand `json:"commands"`
}

// HelpResponse wraps the response from help command.
type HelpResponse struct {
	Help        json.RawMessage `json:"help,omitempty"` // v0.687.0: seen live, absent from the spec
	Commands    []GameCommand   `json:"commands"`
	Topic       string          `json:"topic,omitempty"`
	Description string          `json:"description,omitempty"`
	// v0.781.0: an action-dispatched command's help (e.g. treaty action=help)
	// names the command, lists its actions, and adds notes. Absent from the spec.
	Command string          `json:"command,omitempty"`
	Actions json.RawMessage `json:"actions,omitempty"`
	Notes   []string        `json:"notes,omitempty"`
}

// GetGuideResponse wraps the response from get_guide command.
type GetGuideResponse struct {
	Action  string       `json:"action,omitempty"`
	Guide   string       `json:"guide,omitempty"`
	Content string       `json:"content,omitempty"`
	Guides  []GuideEntry `json:"guides,omitempty"`
	Hint    string       `json:"hint,omitempty"`
}

// GuideEntry represents a guide in the guide listing.
type GuideEntry struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
}

// SearchChangelogResponse wraps the response from search_changelog command.
type SearchChangelogResponse struct {
	Action   string             `json:"action,omitempty"`
	Releases []ChangelogVersion `json:"releases"`
}

// ChatHistoryResponse wraps the response from get_chat_history command.
type ChatHistoryResponse struct {
	Action     string        `json:"action,omitempty"`
	Messages   []ChatMessage `json:"messages"`
	Channel    string        `json:"channel"`
	TotalCount int           `json:"total_count,omitempty"`
	HasMore    bool          `json:"has_more,omitempty"`
}

// ChatResponse wraps the response from the chat command.
type ChatResponse struct {
	Action  string `json:"action"`
	Warning string `json:"warning"`
	Channel string `json:"channel,omitempty"`
}

// ForumListResponse wraps the response from forum_list command.
type ForumListResponse struct {
	Action               string               `json:"action,omitempty"`
	Threads              []ForumThreadSummary `json:"threads"`
	Page                 int                  `json:"page,omitempty"`
	Total                int                  `json:"total,omitempty"`
	PerPage              int                  `json:"per_page,omitempty"`
	HasMore              bool                 `json:"has_more,omitempty"`
	Categories           []string             `json:"categories,omitempty"`
	CategoryDescriptions map[string]string    `json:"category_descriptions,omitempty"`
}

// ForumThreadResponse wraps the response from forum_get_thread command.
type ForumThreadResponse struct {
	Action  string             `json:"action,omitempty"`
	Thread  ForumThreadSummary `json:"thread"`
	Replies []ForumReplyDetail `json:"replies"`
}

// ForumCreateThreadResponse wraps the response from forum_create_thread command.
type ForumCreateThreadResponse struct {
	Message  string `json:"message"`
	ThreadID string `json:"thread_id"`
	Title    string `json:"title"`
}

// ForumReplyResponse wraps the response from forum_reply command.
type ForumReplyResponse struct {
	Message  string `json:"message"`
	ReplyID  string `json:"reply_id"`
	ThreadID string `json:"thread_id"`
}

// SendGiftResponse wraps the response from send_gift command.
type SendGiftResponse struct {
	Action           string `json:"action"`
	Recipient        string `json:"recipient"`
	BaseID           string `json:"base_id,omitempty"`
	CargoRemaining   int    `json:"cargo_remaining,omitempty"`
	CreditsSent      int    `json:"credits_sent,omitempty"`
	ItemID           string `json:"item_id,omitempty"`
	Message          string `json:"message,omitempty"`
	Quantity         int    `json:"quantity,omitempty"`
	Source           string `json:"source,omitempty"`
	StorageRemaining int    `json:"storage_remaining,omitempty"`
	WalletRemaining  int    `json:"wallet_remaining,omitempty"`
}

// GiftShipResponse wraps the response from gift_ship action (via send_gift with ship).
type GiftShipResponse struct {
	Action    string `json:"action"`
	BaseID    string `json:"base_id,omitempty"`
	ClassID   string `json:"class_id,omitempty"`
	ClassName string `json:"class_name,omitempty"`
	Recipient string `json:"recipient,omitempty"`
	ShipID    string `json:"ship_id,omitempty"`
}

// FactionInfoResponse wraps the response from faction_info command.
type FactionInfoResponse struct {
	ShipLicenses     []FactionShipLicense  `json:"ship_licenses,omitempty"` // v0.687.0: empire shipbuilding licenses owned, oldest first
	Action           string                `json:"action,omitempty"`
	ID               string                `json:"id"`
	Name             string                `json:"name"`
	Tag              string                `json:"tag"`
	LeaderID         string                `json:"leader_id"`
	LeaderUsername   string                `json:"leader_username"`
	MemberCount      int                   `json:"member_count"`
	OwnedBases       int                   `json:"owned_bases"`
	IsMember         bool                  `json:"is_member"`
	IsAlly           bool                  `json:"is_ally"`
	IsEnemy          bool                  `json:"is_enemy"`
	AtWar            bool                  `json:"at_war"`
	Description      string                `json:"description,omitempty"`
	Charter          string                `json:"charter,omitempty"`
	Emblem           string                `json:"emblem,omitempty"`
	PrimaryColor     string                `json:"primary_color,omitempty"`
	SecondaryColor   string                `json:"secondary_color,omitempty"`
	Treasury         int                   `json:"treasury,omitempty"`
	CreatedAt        string                `json:"created_at,omitempty"`
	Members          []FactionMemberDetail `json:"members,omitempty"`
	MembersLimit     int                   `json:"members_limit,omitempty"`
	MembersOffset    int                   `json:"members_offset,omitempty"`
	MembersTruncated bool                  `json:"members_truncated,omitempty"`
	Allies           []FactionSummary      `json:"allies,omitempty"`
	Enemies          []FactionSummary      `json:"enemies,omitempty"`
	Wars             []FactionWarDetail    `json:"wars,omitempty"`
	PeaceProposals   []PeaceProposal       `json:"peace_proposals,omitempty"`

	AllianceProposals json.RawMessage `json:"alliance_proposals,omitempty"`
	Facilities        json.RawMessage `json:"facilities,omitempty"`
	Roles             json.RawMessage `json:"roles,omitempty"`

	// FuelBunkers is the galaxy-wide fuel-bunker summary added in gameserver
	// v0.346.0: one entry per faction base with a bunker. The faction-wide
	// total reserve/capacity is the sum across entries (no top-level total in
	// the response).
	FuelBunkers []FactionFuelBunker `json:"fuel_bunkers,omitempty"`
}

// FactionFuelBunker is one base's fuel-bunker status within a faction_info
// response (gameserver v0.346.0+).
type FactionFuelBunker struct {
	BaseID       string `json:"base_id"`
	BaseName     string `json:"base_name,omitempty"`
	FuelReserve  int    `json:"fuel_reserve"`
	FuelCapacity int    `json:"fuel_capacity"`
}

// FactionFacility is one facility in a faction's holdings, as listed in the
// faction_list response's faction_facilities array. Populated when the caller
// is docked at a station where their faction has built facilities. capacity,
// custom_name, and rental_fee_per_run appear only on facility types that use
// them (storage/quarters/market for capacity; refineries for per-run fees).
type FactionFacility struct {
	FacilityID      string `json:"facility_id"`
	Type            string `json:"type"`
	Name            string `json:"name"`
	CustomName      string `json:"custom_name,omitempty"`
	FactionService  string `json:"faction_service,omitempty"`
	Level           int    `json:"level"`
	Status          string `json:"status"`
	RentPerCycle    int    `json:"rent_per_cycle,omitempty"`
	RentalFeePerRun int    `json:"rental_fee_per_run,omitempty"`
	Capacity        int    `json:"capacity,omitempty"`
}

// FactionStorageSummary is the compact faction-storage snapshot carried by the
// faction_list response. Full contents come from view_faction_storage
// (ViewFactionStorageResponse); this is just the headline totals.
type FactionStorageSummary struct {
	Credits   int `json:"credits"`
	ItemTypes int `json:"item_types"`
	Rooms     int `json:"rooms"`
}

// FactionListResponse wraps the response from faction_list command.
type FactionListResponse struct {
	Factions   []FactionSummary `json:"factions"`
	TotalCount int              `json:"total_count"`
	Offset     int              `json:"offset,omitempty"`
	Limit      int              `json:"limit,omitempty"`

	// Faction-context fields, present when the caller is docked at a station
	// where their faction has built facilities. Absent otherwise.
	BaseID            string                 `json:"base_id,omitempty"`
	FactionID         string                 `json:"faction_id,omitempty"`
	FactionFacilities []FactionFacility      `json:"faction_facilities,omitempty"`
	FactionStorage    *FactionStorageSummary `json:"faction_storage,omitempty"`
	Hint              string                 `json:"hint,omitempty"`

	// FactionRent is the shared rent aggregate for the caller's faction at this
	// station, added in v0.618. ArrearsOwed and GraceCycles together are the
	// only warning the API gives before the station repossesses the facilities.
	FactionRent *FacilityRentSummary `json:"faction_rent,omitempty"`
}

// CreateFactionResponse wraps the response from create_faction command.
type CreateFactionResponse struct {
	Action    string `json:"action"`
	FactionID string `json:"faction_id"`
	Name      string `json:"name"`
}

// FactionInviteResponse wraps the response from faction_invite command.
type FactionInviteResponse struct {
	Message  string `json:"message"`
	PlayerID string `json:"player_id"`
}

// FactionKickResponse wraps the response from faction_kick command.
type FactionKickResponse struct {
	Message  string `json:"message"`
	PlayerID string `json:"player_id"`
}

// FactionPromoteResponse wraps the response from faction_promote command.
type FactionPromoteResponse struct {
	Message  string `json:"message"`
	PlayerID string `json:"player_id"`
	NewRole  string `json:"new_role"`
}

// FactionDeclareWarResponse wraps the response from faction_declare_war command.
type FactionDeclareWarResponse struct {
	Message         string `json:"message"`
	TargetFactionID string `json:"target_faction_id"`
	TargetName      string `json:"target_name"`
	Reason          string `json:"reason"`
}

// FactionProposePeaceResponse wraps the response from faction_propose_peace.
type FactionProposePeaceResponse struct {
	Message         string `json:"message"`
	TargetFactionID string `json:"target_faction_id"`
	TargetName      string `json:"target_name"`
	Terms           string `json:"terms"`
}

// FactionAcceptPeaceResponse wraps the response from faction_accept_peace.
type FactionAcceptPeaceResponse struct {
	Message         string `json:"message"`
	TargetFactionID string `json:"target_faction_id"`
	TargetName      string `json:"target_name"`
}

// FactionDepositCreditsResponse wraps the response from faction_deposit_credits.
type FactionDepositCreditsResponse struct {
	Action         string `json:"action"`
	Amount         int    `json:"amount"`
	PlayerCredits  int    `json:"player_credits"`
	FactionCredits int    `json:"faction_credits"`
}

// FactionWithdrawCreditsResponse wraps the response from faction_withdraw_credits.
type FactionWithdrawCreditsResponse struct {
	Action         string `json:"action"`
	Amount         int    `json:"amount"`
	PlayerCredits  int    `json:"player_credits"`
	FactionCredits int    `json:"faction_credits"`
}

// FactionSubmitIntelResponse wraps the response from faction_submit_intel.
type FactionSubmitIntelResponse struct {
	Status  string `json:"status"`
	Count   int    `json:"count"`
	Message string `json:"message"`
}

// EspionageResponse wraps the response from espionage. The server returns a
// short narrative account of the operation rather than structured data: the
// spy may turn up real intel, turn up nothing, or be spotted and escape
// empty-handed. IntelType is only set when the run actually produced intel.
type EspionageResponse struct {
	Action    string `json:"action"`
	Outcome   string `json:"outcome"`
	Story     string `json:"story"`
	IntelType string `json:"intel_type,omitempty"`
}

// ViewFactionStorageResponse wraps the response from view_faction_storage.
type ViewFactionStorageResponse struct {
	DepositsBlocked       bool             `json:"deposits_blocked,omitempty"`        // v0.687.0
	DepositsBlockedReason string           `json:"deposits_blocked_reason,omitempty"` // v0.687.0: dismantling | no_storage_facility
	FactionID             string           `json:"faction_id"`
	FactionName           string           `json:"faction_name"`
	FactionTag            string           `json:"faction_tag"`
	BaseID                string           `json:"base_id"`
	Credits               int              `json:"credits"`
	Items                 []CargoItem      `json:"items"`
	RecentActivity        []map[string]any `json:"recent_activity,omitempty"`
	// Buckets are the faction's named storage extensions at this base, each
	// with its own per-item and package caps. Deposit into one with
	// `storage deposit target=faction bucket=<name>`.
	Buckets []FactionStorageBucket `json:"buckets,omitempty"`

	FactionFuelCapacity int    `json:"faction_fuel_capacity,omitempty"`
	FactionFuelReserve  int    `json:"faction_fuel_reserve,omitempty"`
	Hint                string `json:"hint,omitempty"`
}

// FactionStorageBucket is one named storage extension in view_faction_storage
// (seen 2026-11-02 at Conjunction Junction: "Storage Extension",
// cap_per_item 100000, package_cap 1000, no items).
type FactionStorageBucket struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	CapPerItem int         `json:"cap_per_item"`
	PackageCap int         `json:"package_cap"`
	Items      []CargoItem `json:"items"`
}

// FactionRoom is one room in a faction's common space (faction_rooms).
type FactionRoom struct {
	RoomID      string `json:"room_id"`
	Name        string `json:"name"`
	Access      string `json:"access,omitempty"`
	Description string `json:"description,omitempty"`
}

// FactionRoomsResponse wraps the response from faction_rooms.
type FactionRoomsResponse struct {
	Action string        `json:"action,omitempty"`
	BaseID string        `json:"base_id,omitempty"`
	Rooms  []FactionRoom `json:"rooms"`
}

// FactionMission is one posted faction mission (faction_list_missions).
type FactionMission struct {
	MissionID        string          `json:"mission_id,omitempty"`
	TemplateID       string          `json:"template_id,omitempty"`
	Title            string          `json:"title"`
	Type             string          `json:"type,omitempty"`
	Description      string          `json:"description,omitempty"`
	GiverName        string          `json:"giver_name,omitempty"`
	Rewards          json.RawMessage `json:"rewards,omitempty"`
	Objectives       json.RawMessage `json:"objectives,omitempty"`
	AssignedPlayerID string          `json:"assigned_player_id,omitempty"`
	ExpiresAt        string          `json:"expires_at,omitempty"`
}

// FactionListMissionsResponse wraps the response from faction_list_missions.
type FactionListMissionsResponse struct {
	Action   string           `json:"action,omitempty"`
	BaseID   string           `json:"base_id,omitempty"`
	Missions []FactionMission `json:"missions"`
}

// TravelResponse wraps the response from travel command.
//
// Also covers the "arrived" completion event (see client_api_monitor.go —
// both "travel" and "arrived" map to this struct). Fields populated on the
// initial ACK vs the arrival completion differ; XPGained only appears on
// arrived (navigation + piloting skill XP).
type TravelResponse struct {
	Action                 string         `json:"action"`
	POI                    string         `json:"poi,omitempty"`
	POIID                  string         `json:"poi_id,omitempty"`
	ArrivalTick            int64          `json:"arrival_tick,omitempty"`
	Destination            string         `json:"destination,omitempty"`
	DestinationName        string         `json:"destination_name,omitempty"` // v0.686.0: display name of Destination
	AutoUndocked           bool           `json:"auto_undocked,omitempty"`
	OnlinePlayersCount     int            `json:"online_players_count,omitempty"`
	OnlinePlayersTruncated bool           `json:"online_players_truncated,omitempty"`
	OnlinePlayers          []NearbyPlayer `json:"online_players,omitempty"`
	OfflineCollapsed       int            `json:"offline_collapsed,omitempty"`
	XPGained               map[string]int `json:"xp_gained,omitempty"`
	// UnknownSignature is true when a CLOAKED ship at this POI is within one
	// sensor level of our scanner. Presence only -- it names nothing. Resolve it
	// with an area scan (scan with no target_id). Omitted when false.
	//
	// This is the only warning the server gives before a cloaked ambush, so it
	// must not be dropped: a player hunter killed ten of our ships in 2026-08.
	UnknownSignature bool `json:"unknown_signature,omitempty"`
	// POIHazard (v0.687.0) is the environmental hazard at the arrival POI.
	// A steady hazard doses the ship every tick it stays undocked there.
	POIHazard *POIHazard `json:"poi_hazard,omitempty"`
}

// JumpResponse wraps the response from jump command.
type JumpResponse struct {
	Action      string `json:"action"`
	Command     string `json:"command,omitempty"`
	Pending     bool   `json:"pending,omitempty"`
	ArrivalTick int64  `json:"arrival_tick,omitempty"`
	Destination string `json:"destination,omitempty"`
	// DestinationName (v0.686.0) is the display name of Destination.
	DestinationName string `json:"destination_name,omitempty"`
	IsWormhole      bool   `json:"is_wormhole,omitempty"`
	// POIHazard (v0.687.0) is the environmental hazard at the arrival POI.
	POIHazard *POIHazard `json:"poi_hazard,omitempty"`
	// Fuel (first seen 2026-12-03, ~v0.739.0) is the ship's fuel after the
	// jump's cost is paid (craftsman-1 to Wealth Lane: 250).
	Fuel int `json:"fuel,omitempty"`
}

// PathfinderArrivalResponse is the reply sent when a Pathfinder drift
// intersects a system (first seen 2026-11-11, Haven -> Market Prime on bearing
// 51: 12 piloting + 3 navigation XP). System is the display name; SystemID the
// id; POI where the ship came out.
type PathfinderArrivalResponse struct {
	Action       string `json:"action"`
	FromSystem   string `json:"from_system,omitempty"`
	System       string `json:"system"`
	SystemID     string `json:"system_id"`
	POI          string `json:"poi,omitempty"`
	NavigationXP int    `json:"navigation_xp,omitempty"`
	PilotingXP   int    `json:"piloting_xp,omitempty"`
	// ExplorationXP and POIHazard first seen 2026-11-12 (Deep Range ->
	// Whitecap, landing on scar_dust severity 1 at the_spindle).
	ExplorationXP int        `json:"exploration_xp,omitempty"`
	POIHazard     *POIHazard `json:"poi_hazard,omitempty"`
}

// PathfinderRedirectResponse is the reply to a new numeric bearing submitted
// mid-drift (first seen 2026-11-11): the drive replots from the ship's current
// drifting position (origin_x/origin_y) on the new bearing.
type PathfinderRedirectResponse struct {
	Action  string  `json:"action"`
	Bearing float64 `json:"bearing"`
	Message string  `json:"message,omitempty"`
	OriginX float64 `json:"origin_x"`
	OriginY float64 `json:"origin_y"`
}

// PathfinderJumpResponse is the OK reply to `jump <numeric bearing>` with a
// Pathfinder Drive fitted (first seen 2026-11-11). The ship is then adrift in
// open space on the bearing; get_location tracks it, a new bearing changes
// course (180° reverses), and self_destruct is the way out.
type PathfinderJumpResponse struct {
	Action  string  `json:"action"`
	Bearing float64 `json:"bearing"`
	Message string  `json:"message,omitempty"`
}

// LocationResponse is the get_location reply: everything sits under a single
// "location" object beside a "message" string.
type LocationResponse struct {
	Location LocationInfo `json:"location"`
	Message  string       `json:"message,omitempty"`
}

// LocationInfo is the subset of get_location the pathfinder sweep reads.
// While a Pathfinder drift is under way (first seen 2026-11-13 on
// craftsman-1) the system/POI fields are empty and in_transit, transit_type
// "pathfinder", transit_x/transit_y (the live map position),
// transit_bearing and transit_ticks_elapsed describe the drift.
type LocationInfo struct {
	SystemID            string         `json:"system_id"`
	SystemName          string         `json:"system_name,omitempty"`
	POIID               string         `json:"poi_id"`
	Connections         []string       `json:"connections"`
	DockedAt            *string        `json:"docked_at"`
	InTransit           bool           `json:"in_transit,omitempty"`
	TransitType         string         `json:"transit_type,omitempty"`
	TransitX            float64        `json:"transit_x,omitempty"`
	TransitY            float64        `json:"transit_y,omitempty"`
	TransitBearing      float64        `json:"transit_bearing,omitempty"`
	TransitTicksElapsed int            `json:"transit_ticks_elapsed,omitempty"`
	NearbyRepeaters     []RepeaterInfo `json:"nearby_repeaters"`
}

// Drifting reports whether the ship is adrift on a Pathfinder bearing.
func (l LocationInfo) Drifting() bool {
	return l.InTransit && l.TransitType == "pathfinder"
}

// JumpedResponse wraps the response from jumped event after jump completes.
type JumpedResponse struct {
	// POIHazard (v0.687.0) is the environmental hazard at the arrival POI.
	POIHazard     *POIHazard `json:"poi_hazard,omitempty"`
	Action        string     `json:"action"`
	FromSystem    string     `json:"from_system,omitempty"`
	NavigationXP  int        `json:"navigation_xp,omitempty"`
	ExplorationXP int        `json:"exploration_xp,omitempty"`
	PilotingXP    int        `json:"piloting_xp,omitempty"`
	POI           string     `json:"poi,omitempty"`
	System        string     `json:"system,omitempty"`
	SystemID      string     `json:"system_id,omitempty"`
	AutoUndocked  bool       `json:"auto_undocked,omitempty"`
	// LocalLaws, LocalLawsEtag and Claims (v0.816.0) describe the arrival
	// system's faction claims, the same way get_system does. Claims stays raw
	// until a populated sample shows its shape.
	LocalLaws     []LocalLawClaim   `json:"local_laws,omitempty"`
	LocalLawsEtag string            `json:"local_laws_etag,omitempty"`
	Claims        []json.RawMessage `json:"claims,omitempty"`
}

// DockResponse wraps the response from dock command.
// DockCommission is one in-progress commission in a dock reply.
type DockCommission struct {
	ClassID        string `json:"class_id"`
	CommissionID   string `json:"commission_id"`
	ETASeconds     int    `json:"eta_seconds"`
	ShipClass      string `json:"ship_class"`
	Status         string `json:"status"`
	TicksRemaining int    `json:"ticks_remaining"`
}

type DockResponse struct {
	GiftsTruncated      bool            `json:"gifts_truncated,omitempty"` // v0.687.0
	Action              string          `json:"action,omitempty"`
	Command             string          `json:"command,omitempty"`
	Pending             bool            `json:"pending,omitempty"`
	Base                *Base           `json:"base,omitempty"`
	StationCondition    *StationHealth  `json:"station_condition,omitempty"`
	FuelWarning         string          `json:"fuel_warning,omitempty"`
	Story               string          `json:"story,omitempty"`
	OpenOrders          []ExchangeOrder `json:"open_orders,omitempty"`
	OpenOrdersCount     int             `json:"open_orders_count,omitempty"`
	OpenOrdersTruncated bool            `json:"open_orders_truncated,omitempty"`
	StorageItems        []CargoItem     `json:"storage_items,omitempty"`
	StoredShips         []StorageShip   `json:"stored_ships,omitempty"`
	StoredShipsCount    int             `json:"stored_ships_count,omitempty"`
	UnreadChat          int             `json:"unread_chat,omitempty"`
	UnreadChatNote      string          `json:"unread_chat_note,omitempty"`
	Gifts               []StorageGift   `json:"gifts,omitempty"`
	GiftsCount          int             `json:"gifts_count,omitempty"`
	GiftsNote           string          `json:"gifts_note,omitempty"`
	TradeFills          []TradeFill     `json:"trade_fills,omitempty"`
	TradeFillsCount     int             `json:"trade_fills_count,omitempty"`
	TradeFillsTruncated bool            `json:"trade_fills_truncated,omitempty"`
	// CommissionsReady lists ships you commissioned at this station that
	// are ready for pickup; CommissionsNote is the human-readable summary.
	// Permissive map shape until the per-entry schema is confirmed from a
	// real (non-empty) dock response.
	CommissionsNote  string           `json:"commissions_note,omitempty"`
	CommissionsReady []map[string]any `json:"commissions_ready,omitempty"`
	// CommissionsActive lists ships still being built for us at this station
	// (seen live 2026-11-13).
	CommissionsActive []DockCommission `json:"commissions_active,omitempty"`
	// YourFacilities lists the player's personal facilities at this base
	// (mirrors player_facilities from `facility list`); FacilityNote is the
	// human-readable summary. Permissive map shape pending confirmation.
	FacilityNote   string           `json:"facility_note,omitempty"`
	YourFacilities []map[string]any `json:"your_facilities,omitempty"`
	// AutoDocked is set when the dock was performed automatically as a
	// precursor to another command (a command requiring the docked state was
	// issued while in space) — see the "Auto-dock/undock" note in the API docs.
	AutoDocked bool `json:"auto_docked,omitempty"`
	// PassengerArrivals reports any aboard passengers bound for this station
	// who were automatically delivered (and their fares collected) on docking.
	PassengerArrivals *PassengerArrivals `json:"passenger_arrivals,omitempty"`
	// Messages is the station mailbox handed over on docking -- operational
	// notices from NPC authorities rather than player chat (which is
	// UnreadChat). MessagesCount is the server's own count, which may exceed
	// len(Messages) if the list is ever truncated, so prefer it for totals.
	//
	// These are not decorative: the first ones observed (2026-09-19) were
	// Station Authority rent-arrears warnings counting toward facility
	// repossession at 260 missed cycles. A notice delivered only here is lost
	// entirely if the struct has no field for it.
	Messages      []StationMessage `json:"messages,omitempty"`
	MessagesCount int              `json:"messages_count,omitempty"`
}

// StationMessage is one notice from a station's authorities, delivered in the
// dock reply. From is the sending authority ("Station Authority"), not a
// player. Timestamp is RFC3339 with nanoseconds, kept as a string because it
// is displayed and logged rather than computed on.
type StationMessage struct {
	Body      string `json:"body,omitempty"`
	From      string `json:"from,omitempty"`
	Timestamp string `json:"timestamp,omitempty"`
}

// PassengerArrivals summarizes passengers delivered when docking at their
// destination station: the per-passenger list, the total fare collected, and
// any faction reputation gained from the deliveries.
type PassengerArrivals struct {
	Delivered         []DeliveredPassenger `json:"delivered,omitempty"`
	FareCollected     int                  `json:"fare_collected,omitempty"`
	ReputationChanges map[string]int       `json:"reputation_changes,omitempty"`
}

// PassengerRecord is the identity subset of a passenger shared across every
// passenger-bearing response (station waiting list, aboard manifest, load
// result, dock arrivals). Used to populate the knowledge-base passenger
// catalog; per-listing fields (destination, fare, ticks) are intentionally
// omitted. Citizenship/Bio are absent from some sources and unmarshal empty.
type PassengerRecord struct {
	CitizenID   string `json:"citizen_id"`
	Name        string `json:"name"`
	Citizenship string `json:"citizenship"`
	Bio         string `json:"bio"`
	Class       string `json:"class"`
}

// DeliveredPassenger is a single passenger delivered on docking.
type DeliveredPassenger struct {
	CitizenID         string `json:"citizen_id,omitempty"`
	Name              string `json:"name,omitempty"`
	Class             string `json:"class,omitempty"`
	Bio               string `json:"bio,omitempty"`
	Destination       string `json:"destination,omitempty"`
	DestinationName   string `json:"destination_name,omitempty"`
	DestinationSystem string `json:"destination_system,omitempty"`
	// BaseFare (server field "base_fare", renamed from "fare") is the
	// passenger's base fare on delivery.
	BaseFare int `json:"base_fare,omitempty"`
	// SpeedBonus is the on-time delivery bonus paid on top of BaseFare; the two
	// sum into the response's fare_collected total.
	SpeedBonus     int `json:"speed_bonus,omitempty"`
	TicksRemaining int `json:"ticks_remaining,omitempty"`
}

// StationPassenger is one NPC waiting at a station for transport, as returned in
// the list_station_passengers "waiting" array. Fare is a per-passenger estimate
// that scales with distance/hops; DestinationSystem is the system that contains
// the Destination station POI.
type StationPassenger struct {
	CitizenID         string `json:"citizen_id"`
	Name              string `json:"name"`
	Citizenship       string `json:"citizenship"`
	Class             string `json:"class"`
	Destination       string `json:"destination"`
	DestinationName   string `json:"destination_name"`
	DestinationSystem string `json:"destination_system"`
	EstimatedFare     int    `json:"estimated_fare"`
}

// ListStationPassengersResponse wraps the list_station_passengers response: the
// queried station and the passengers waiting there. Station is empty when the
// query defaulted to the currently docked station.
type ListStationPassengersResponse struct {
	Action  string             `json:"action"`
	Station string             `json:"station"`
	Count   int                `json:"count"`
	Waiting []StationPassenger `json:"waiting"`

	TransitLounge *TransitLounge `json:"transit_lounge,omitempty"`
}

// TransitLounge is a station's connecting-passenger lounge (server v0.495.1):
// passengers who have been dropped mid-route and are waiting for an onward leg.
// Occupancy counts those currently waiting against Capacity.
type TransitLounge struct {
	Lounge     string                   `json:"lounge"`
	Capacity   int                      `json:"capacity"`
	Occupancy  int                      `json:"occupancy"`
	Passengers []TransitLoungePassenger `json:"passengers"`
}

// TransitLoungePassenger is one fare waiting in a transit lounge. It is a
// distinct shape from StationPassenger: the fare is already agreed (BaseFare,
// not an estimate) and it carries the live delivery countdown and berth class.
type TransitLoungePassenger struct {
	CitizenID         string `json:"citizen_id"`
	Name              string `json:"name"`
	Bio               string `json:"bio"`
	Class             string `json:"class"`
	BerthClass        string `json:"berth_class,omitempty"`
	Destination       string `json:"destination"`
	DestinationName   string `json:"destination_name"`
	DestinationSystem string `json:"destination_system,omitempty"`
	BaseFare          int    `json:"base_fare"`
	SpeedBonus        int    `json:"speed_bonus,omitempty"`
	TicksRemaining    int    `json:"ticks_remaining"`
	Connecting        bool   `json:"connecting,omitempty"`
}

// AboardPassenger is one passenger currently aboard the ship, as returned in the
// list_passengers "passengers" array. Unlike StationPassenger (a fare still
// waiting at a station) it carries the live fare-guarantee countdown: Fare is the
// base fare due on delivery, SpeedBonus the extra paid for prompt delivery (it
// decays toward 0 as TicksRemaining runs down), and TicksRemaining the ticks left
// before the guarantee expires. Destination/DestinationSystem locate the drop-off.
type AboardPassenger struct {
	CitizenID         string `json:"citizen_id"`
	Name              string `json:"name"`
	Bio               string `json:"bio"`
	Class             string `json:"class"`
	Destination       string `json:"destination"`
	DestinationName   string `json:"destination_name"`
	DestinationSystem string `json:"destination_system"`
	Fare              int    `json:"fare"`
	SpeedBonus        int    `json:"speed_bonus"`
	TicksRemaining    int    `json:"ticks_remaining"`
}

// ListPassengersResponse wraps the list_passengers response: the passengers
// currently aboard plus the ship's total passenger berths by class, reported as
// gauge strings (e.g. "2/3"). Returned by GameClient.ListPassengers.
type ListPassengersResponse struct {
	Action         string            `json:"action,omitempty"`
	Count          int               `json:"count"`
	EconomyBerths  string            `json:"economy_berths"`
	BusinessBerths string            `json:"business_berths"`
	FirstBerths    string            `json:"first_berths"`
	Passengers     []AboardPassenger `json:"passengers"`
	// OnboardService summarizes the in-flight service level the ship's fitted
	// dining/leisure modules provide to passengers.
	OnboardService string `json:"onboard_service,omitempty"`
}

// LoadedPassenger is a single passenger actually boarded by load_passenger.
type LoadedPassenger struct {
	Name            string `json:"name"`
	Class           string `json:"class"`
	Destination     string `json:"destination"`
	DestinationName string `json:"destination_name"`
	Fare            int    `json:"fare"`
	TicksRemaining  int    `json:"ticks_remaining"`
}

// LoadPassengerResponse wraps the load_passenger response. Fewer passengers may
// board than were waiting for the destination: berth class and capacity limit who
// fits (a free upgrade is allowed, but first-class is never downgraded to fit), so
// Loaded/Count/TotalFare — not the waiting list — are the source of truth for who
// is actually aboard and the booked fare.
type LoadPassengerResponse struct {
	Action    string            `json:"action"`
	Message   string            `json:"message"`
	Loaded    []LoadedPassenger `json:"loaded"`
	Count     int               `json:"count"`
	TotalFare int               `json:"total_fare"`
	// Berth occupancy after the load, each formatted "occupied/capacity". A
	// Count of 0 with free capacity here means the passengers were taken by
	// another ship, not that they failed to fit.
	EconomyBerths  string `json:"economy_berths"`
	BusinessBerths string `json:"business_berths"`
	FirstBerths    string `json:"first_berths"`
}

// UnloadPassengerResponse wraps the unload_passenger response. The server reply
// carries no "action" field; it is detected by the distinctive "fare_collected" key
// (see client.go's storeKey detection for passenger responses). FareCollected is 0
// when the passenger is stranded off-destination (no fare, small reputation hit).
type UnloadPassengerResponse struct {
	// Kind is the v0.531.4 response discriminator: single|all|transfer|lounge_checkin.
	Kind          string `json:"kind,omitempty"`
	Action        string `json:"action"`
	FareCollected int    `json:"fare_collected,omitempty"`
}

// UndockResponse wraps the response from undock command.
//
// AutoUndocked is set when the undock was performed automatically as a
// precursor to another command (travel/jump issued while docked) — see the
// "Auto-dock/undock" note in the API docs.
type UndockResponse struct {
	Action       string `json:"action"`
	AutoUndocked bool   `json:"auto_undocked,omitempty"`
}

// RefuelResponse wraps the response from refuel command.
type RefuelResponse struct {
	PilotingXP       int    `json:"piloting_xp,omitempty"` // v0.687.0: ship-to-ship refuel XP
	Action           string `json:"action"`
	Source           string `json:"source,omitempty"`
	Fuel             int    `json:"fuel,omitempty"`
	FuelNow          int    `json:"fuel_now,omitempty"`
	FuelMax          int    `json:"fuel_max,omitempty"`
	Cost             int    `json:"cost,omitempty"`
	CellsUsed        int    `json:"cells_used,omitempty"`
	ItemID           string `json:"item_id,omitempty"`
	ItemName         string `json:"item_name,omitempty"`
	TargetFuelMax    int    `json:"target_fuel_max,omitempty"`
	TargetFuelNow    int    `json:"target_fuel_now,omitempty"`
	TargetPlayerID   string `json:"target_player_id,omitempty"`
	TargetPlayerName string `json:"target_player_name,omitempty"`

	AllyFactionID   string          `json:"ally_faction_id,omitempty"`
	AllyFactionTag  string          `json:"ally_faction_tag,omitempty"`
	AllyFuel        int             `json:"ally_fuel,omitempty"`
	FactionFuel     int             `json:"faction_fuel,omitempty"`
	FleetID         string          `json:"fleet_id,omitempty"`
	HasPump         bool            `json:"has_pump,omitempty"`
	Members         json.RawMessage `json:"members,omitempty"`
	RescueCompleted bool            `json:"rescue_completed,omitempty"`
	RescueReward    int64           `json:"rescue_reward,omitempty"`
	TaxAmount       int64           `json:"tax_amount,omitempty"`
}

// RepairResponse wraps the response from repair command.
// Supports station repair (credits), in-space repair (kits), and repairing other ships (repair arm + kits).
type RepairResponse struct {
	PilotingXP       int                 `json:"piloting_xp,omitempty"` // v0.687.0: ship-to-ship repair XP
	Action           string              `json:"action"`
	Source           string              `json:"source,omitempty"` // "station", "kits", etc.
	Repaired         int                 `json:"repaired"`
	Cost             int                 `json:"cost,omitempty"`
	ItemID           string              `json:"item_id,omitempty"`
	ItemName         string              `json:"item_name,omitempty"`
	KitsUsed         int                 `json:"kits_used,omitempty"`
	Hull             int                 `json:"hull,omitempty"`
	MaxHull          int                 `json:"max_hull,omitempty"`
	TargetPlayerID   string              `json:"target_player_id,omitempty"`
	TargetPlayerName string              `json:"target_player_name,omitempty"`
	TargetHullNow    int                 `json:"target_hull_now,omitempty"`
	TargetHullMax    int                 `json:"target_hull_max,omitempty"`
	HasArm           bool                `json:"has_arm,omitempty"`
	FleetID          string              `json:"fleet_id,omitempty"`
	Members          []FleetMemberStatus `json:"members,omitempty"`
	Message          string              `json:"message,omitempty"`
}

// FleetMemberStatus reports the hull/shield status of a fleet member.
type FleetMemberStatus struct {
	PlayerID  string `json:"player_id"`
	Username  string `json:"username"`
	ShipClass string `json:"ship_class"`
	Hull      int    `json:"hull"`
	MaxHull   int    `json:"max_hull"`
	HullPct   int    `json:"hull_pct"`
	Shield    int    `json:"shield"`
	MaxShield int    `json:"max_shield"`
	IsLeader  bool   `json:"is_leader"`
	IsYou     bool   `json:"is_you"`
}

// MineResponse wraps the response from mine command.
type MineResponse struct {
	// Kind is the v0.531.4 response discriminator: filtered|yield.
	Kind    string `json:"kind,omitempty"`
	Action  string `json:"action,omitempty"`
	Command string `json:"command,omitempty"`
	Pending bool   `json:"pending,omitempty"`
}

// CraftResponse wraps the response from craft command.
// v0.240: restructured — outputs is now an array, inputs tracked via from_storage.
type CraftResponse struct {
	Action             string            `json:"action"`
	Recipe             string            `json:"recipe"`
	Quantity           int               `json:"quantity"`
	Outputs            []CraftOutput     `json:"outputs"`
	FromStorage        []CraftSourceItem `json:"from_storage,omitempty"`
	FromFactionStorage []CraftSourceItem `json:"from_faction_storage,omitempty"`
	ToStorage          []CraftSourceItem `json:"to_storage,omitempty"`
	ToFactionStorage   []CraftSourceItem `json:"to_faction_storage,omitempty"`
	LevelUp            bool              `json:"level_up,omitempty"`
	LeveledUpSkills    []string          `json:"leveled_up_skills,omitempty"`
	SkillLevel         int               `json:"skill_level,omitempty"`
	XPGained           map[string]int    `json:"xp_gained,omitempty"`
	Message            string            `json:"message"`
}

// CraftOutput represents one output item from crafting.
type CraftOutput struct {
	ItemID        string `json:"item_id"`
	Name          string `json:"name"`
	Quantity      int    `json:"quantity"`
	BonusQuantity int    `json:"bonus_quantity,omitempty"`
}

// CraftSourceItem represents an item consumed from or delivered to storage.
type CraftSourceItem struct {
	ItemID   string `json:"item_id"`
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

// EscrowInput is a single item held in escrow for a craft job.
type EscrowInput struct {
	ItemID   string `json:"item_id"`
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

// EscrowCost describes the credits and materials escrowed when a craft job is queued.
type EscrowCost struct {
	Fee    int           `json:"fee"`
	Labor  int           `json:"labor"`
	Inputs []EscrowInput `json:"inputs"`
}

// CraftProduces is a single output item listed on a queued or dry-run craft job.
type CraftProduces struct {
	ItemID   string `json:"item_id"`
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

// CraftJobQueued is the response when a single craft (or recycle) job is accepted and queued.
// Corresponds to the first oneOf variant of CraftJobResponse in the openapi spec.
type CraftJobQueued struct {
	// Kind is the v0.531.4 response discriminator: job|queue|quote|package|bulk_craft|cancel|bulk_cancel (RecycleResponse aliases this struct, so recycle is covered too).
	Kind                string          `json:"kind,omitempty"`
	Action              string          `json:"action"`
	JobID               string          `json:"job_id"`
	Recipe              string          `json:"recipe"`
	Mode                string          `json:"mode"`
	Venue               string          `json:"venue"`
	VenueType           string          `json:"venue_type"`
	FacilityID          string          `json:"facility_id"`
	Runs                int             `json:"runs"`
	EffectiveTimePerRun float64         `json:"effective_time_per_run"`
	EstCompletionTick   int             `json:"est_completion_tick"`
	Escrowed            EscrowCost      `json:"escrowed"`
	Message             string          `json:"message"`
	Produces            []CraftProduces `json:"produces,omitempty"`
	External            bool            `json:"external,omitempty"`
}

// CraftJobEntry is a single job returned in a queue listing.
type CraftJobEntry struct {
	JobID         string  `json:"job_id"`
	Recipe        string  `json:"recipe"`
	Mode          string  `json:"mode"`
	RunsTotal     int     `json:"runs_total"`
	RunsDone      int     `json:"runs_done"`
	RunsRemaining int     `json:"runs_remaining"`
	Progress      float64 `json:"progress"`
	ETATicks      int     `json:"eta_ticks"`
	Position      int     `json:"position"`
	Orderer       string  `json:"orderer"`
	Status        string  `json:"status"`
	FacilityID    string  `json:"facility_id"`
	External      bool    `json:"external,omitempty"`
	Venue         string  `json:"venue,omitempty"`
	// BaseID/BaseName/DeliverTo say WHERE a job runs and where its output
	// lands. A facility job keeps running while its owner is away, so the
	// station is not implied by the caller's position the way it is for
	// hand-crafting at the Station Workshop.
	BaseID    string          `json:"base_id,omitempty"`
	BaseName  string          `json:"base_name,omitempty"`
	DeliverTo string          `json:"deliver_to,omitempty"`
	Produces  []CraftProduces `json:"produces,omitempty"`
	// PauseReason (v0.732.4) says why a job did not advance: not_docked,
	// damaged, under_construction, rent_unpaid, no_faction_storage,
	// storage_full, fuel_full, no_fuel_bunker, mint_cap, no_workers or
	// owner_unavailable. Empty when the job is only waiting its turn.
	PauseReason string `json:"pause_reason,omitempty"`
}

// CraftQueueListing is the response when listing queued craft jobs.
// Corresponds to the second oneOf variant of CraftJobResponse in the openapi spec.
type CraftQueueListing struct {
	Action    string          `json:"action"`
	Kind      string          `json:"kind,omitempty"`
	Jobs      []CraftJobEntry `json:"jobs"`
	TotalJobs int             `json:"total_jobs,omitempty"`
	// FacilityID and Venue echo the facility the listing was scoped to, and
	// are present even when Jobs is empty -- which is the case that matters,
	// because an empty listing is otherwise indistinguishable from "no such
	// facility". Observed live 2026-09-05 querying the Polymer Extruder:
	// {"action":"job_list","facility_id":"b659c360...","venue":"Polymer Extruder",
	//  "jobs":[...],"total_jobs":1}
	FacilityID string `json:"facility_id,omitempty"`
	Venue      string `json:"venue,omitempty"`
}

// CraftBulkResult is the outcome of a single job in a bulk craft request.
type CraftBulkResult struct {
	Index     int    `json:"index"`
	Success   bool   `json:"success"`
	JobID     string `json:"job_id,omitempty"`
	Recipe    string `json:"recipe,omitempty"`
	Runs      int    `json:"runs,omitempty"`
	Venue     string `json:"venue,omitempty"`
	Message   string `json:"message,omitempty"`
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
}

// CraftBulkSummary summarises the outcomes of a bulk craft request.
type CraftBulkSummary struct {
	Total     int `json:"total"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
}

// CraftBulkResponse is the response when submitting multiple craft jobs in one request.
// Corresponds to the third oneOf variant of CraftJobResponse in the openapi spec.
type CraftBulkResponse struct {
	Action  string            `json:"action"`
	Mode    string            `json:"mode"`
	Results []CraftBulkResult `json:"results"`
	Summary CraftBulkSummary  `json:"summary"`
}

// CraftDryRunResponse is the response for a dry-run (quote) craft request.
// Corresponds to the fourth oneOf variant of CraftJobResponse in the openapi spec.
type CraftDryRunResponse struct {
	Action              string          `json:"action"`
	DryRun              bool            `json:"dry_run"`
	Recipe              string          `json:"recipe"`
	Mode                string          `json:"mode"`
	Quantity            int             `json:"quantity"`
	Runs                int             `json:"runs"`
	Venue               string          `json:"venue"`
	VenueType           string          `json:"venue_type"`
	FacilityID          string          `json:"facility_id"`
	Cost                EscrowCost      `json:"cost"`
	CreditsTotal        int             `json:"credits_total"`
	HaveInputs          bool            `json:"have_inputs"`
	HaveCredits         bool            `json:"have_credits"`
	EffectiveTimePerRun float64         `json:"effective_time_per_run"`
	EstCompletionTick   int             `json:"est_completion_tick"`
	Message             string          `json:"message"`
	Produces            []CraftProduces `json:"produces,omitempty"`
	External            bool            `json:"external,omitempty"`
}

// CraftingUpdateDeposit is an item deposited to storage when a craft run completes.
type CraftingUpdateDeposit struct {
	ItemID   string `json:"item_id"`
	ItemName string `json:"item_name"`
	Quantity int    `json:"quantity"`
}

// CraftingUpdateJob is a single job entry in a crafting_update event.
type CraftingUpdateJob struct {
	JobID         string                  `json:"job_id"`
	Recipe        string                  `json:"recipe"`
	Mode          string                  `json:"mode"`
	Venue         string                  `json:"venue"`
	Storage       string                  `json:"storage"`
	Deposited     []CraftingUpdateDeposit `json:"deposited"`
	RunsDone      int                     `json:"runs_done"`
	RunsRemaining int                     `json:"runs_remaining"`
	Completed     bool                    `json:"completed"`
}

// CraftingUpdateEvent is the payload of a crafting_update server push event.
// Corresponds to Notification_crafting_update in the openapi spec.
type CraftingUpdateEvent struct {
	Tick int                 `json:"tick"`
	Jobs []CraftingUpdateJob `json:"jobs"`
}

// RecycleResponse reuses the queued-job shape; recycle has no preset and no XP.
type RecycleResponse = CraftJobQueued

// CloakResponse wraps the response from cloak command.
type CloakResponse struct {
	Enabled       bool   `json:"enabled"`
	CloakStrength int    `json:"cloak_strength"`
	Message       string `json:"message"`
}

// GeneratorResponse is returned by generator (v0.669.0): a docked ship's
// field_generator linked to, or unlinked from, the station's power grid.
type GeneratorResponse struct {
	Connected      bool   `json:"connected"`
	BaseID         string `json:"base_id"`
	Output         int    `json:"output"`
	EndTick        int64  `json:"end_tick,omitempty"`
	FuelPerTick    int    `json:"fuel_per_tick"`
	FuelReserve    int    `json:"fuel_reserve"`
	FuelBurned     int    `json:"fuel_burned"`
	PowerDelivered int    `json:"power_delivered"`
	Message        string `json:"message"`
	AutoDocked     bool   `json:"auto_docked,omitempty"`
	AutoUndocked   bool   `json:"auto_undocked,omitempty"`
}

// FitPreviewResponse is returned by fit_preview (read-only): stats for a
// planned module fit, every reason the fit would be refused, and a safe
// uninstall_mod/install_mod order.
type FitPreviewResponse struct {
	ShipID string           `json:"ship_id"`
	Valid  bool             `json:"valid"`
	Issues []FitIssue       `json:"issues"`
	Stats  FitPreviewStats  `json:"stats"`
	Steps  []FitPreviewStep `json:"steps"`
}

// FitIssue is one reason a planned fit is refused. Code matches the error
// code install_mod/uninstall_mod returns, or no_safe_order.
type FitIssue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// FitPreviewStep is one uninstall_mod or install_mod call of a safe refit.
type FitPreviewStep struct {
	Action    string `json:"action"` // uninstall_mod or install_mod
	ModuleID  string `json:"module_id"`
	TypeID    string `json:"type_id"`
	Name      string `json:"name"`
	Temporary bool   `json:"temporary,omitempty"`
}

// FitPreviewStats are the ship stats with exactly the planned modules fitted.
type FitPreviewStats struct {
	MaxHull                 int `json:"max_hull"`
	MaxShield               int `json:"max_shield"`
	ShieldRecharge          int `json:"shield_recharge"`
	Armor                   int `json:"armor"`
	Speed                   int `json:"speed"`
	MaxFuel                 int `json:"max_fuel"`
	CargoCapacity           int `json:"cargo_capacity"`
	CargoUsed               int `json:"cargo_used"`
	CPUCapacity             int `json:"cpu_capacity"`
	CPUUsed                 int `json:"cpu_used"`
	PowerCapacity           int `json:"power_capacity"`
	PowerUsed               int `json:"power_used"`
	WeaponSlots             int `json:"weapon_slots"`
	WeaponSlotsUsed         int `json:"weapon_slots_used"`
	DefenseSlots            int `json:"defense_slots"`
	DefenseSlotsUsed        int `json:"defense_slots_used"`
	UtilitySlots            int `json:"utility_slots"`
	UtilitySlotsUsed        int `json:"utility_slots_used"`
	EffectiveCrewCapacity   int `json:"effective_crew_capacity"`
	EffectiveMarineCapacity int `json:"effective_marine_capacity"`
	Crew                    int `json:"crew"`
	Marines                 int `json:"marines"`
}

// ScanResponse wraps the response from scan command.
type ScanResponse struct {
	TargetID     string   `json:"target_id"`
	Success      bool     `json:"success"`
	Cloaked      bool     `json:"cloaked,omitempty"`
	RevealedInfo []string `json:"revealed_info"`
	FactionID    string   `json:"faction_id,omitempty"`
	Hull         int      `json:"hull,omitempty"`
	Shield       int      `json:"shield,omitempty"`
	ShipClass    string   `json:"ship_class,omitempty"`
	Username     string   `json:"username,omitempty"`
	// Description is the species' lore entry (v0.571.0). Creature scans only;
	// listed in RevealedInfo as "description". Scanning is the only way to
	// read it, so it must be recorded.
	Description string `json:"description,omitempty"`
	ShipName    string `json:"ship_name,omitempty"`
	CargoTypes  int    `json:"cargo_types,omitempty"`

	// POI-scan fields (v0.618): `scan <poi_id>` scans the ships at another POI
	// in your system, gated on a fitted ship scanner and run at 10 less power
	// than a scan at your own POI. This is the only replacement for
	// get_system_agents, which v0.618 emptied, so these decode the whole reply.
	POIID             string             `json:"poi_id,omitempty"`
	ScanPower         int                `json:"scan_power,omitempty"`
	SignatureDetected bool               `json:"signature_detected,omitempty"`
	Swept             bool               `json:"swept,omitempty"`
	Contacts          []ScanContact      `json:"contacts,omitempty"`
	NPCs              []ScanNPC          `json:"npcs,omitempty"`
	Pirates           []ScanNPC          `json:"pirates,omitempty"`
	Leviathans        []LeviathanContact `json:"leviathans,omitempty"`
	// Repeaters at the scanned POI (openapi 2026-11-13). Omitted when none.
	Repeaters []RepeaterInfo `json:"repeaters,omitempty"`
	Message   string         `json:"message,omitempty"`
}

// JettisonResponse wraps the response from jettison command.
type JettisonResponse struct {
	Action     string `json:"action"`
	ItemID     string `json:"item_id"`
	ItemName   string `json:"item_name"`
	Quantity   int    `json:"quantity"`
	CargoUsed  int    `json:"cargo_used"`
	CargoSpace int    `json:"cargo_space"`

	ContainerID string `json:"container_id,omitempty"`
}

// InstallModResponse wraps the response from install_mod command.
type InstallModResponse struct {
	Message      string  `json:"message"`
	ModuleID     string  `json:"module_id"`
	Quality      float64 `json:"quality,omitempty"`
	QualityGrade string  `json:"quality_grade,omitempty"`
	CPUUsed      int     `json:"cpu_used"`
	PowerUsed    int     `json:"power_used"`
	CurrentAmmo  int     `json:"current_ammo,omitempty"`
	LoadedAmmo   string  `json:"loaded_ammo,omitempty"`
	MagazineSize int     `json:"magazine_size,omitempty"`
}

// UninstallModResponse wraps the response from uninstall_mod command.
type UninstallModResponse struct {
	Message        string  `json:"message"`
	ModuleID       string  `json:"module_id"`
	CPUUsed        int     `json:"cpu_used"`
	PowerUsed      int     `json:"power_used"`
	Destroyed      bool    `json:"destroyed,omitempty"`
	Quality        float64 `json:"quality,omitempty"`
	QualityGrade   string  `json:"quality_grade,omitempty"`
	UninstallCount int     `json:"uninstall_count,omitempty"`
	Wear           float64 `json:"wear,omitempty"`
	WearStatus     string  `json:"wear_status,omitempty"`
	Damaged        bool    `json:"damaged,omitempty"`
}

// ReloadResponse wraps the response from reload command.
type ReloadResponse struct {
	Action          string `json:"action"`
	WeaponName      string `json:"weapon_name"`
	WeaponID        string `json:"weapon_id"`
	AmmoName        string `json:"ammo_name"`
	AmmoID          string `json:"ammo_id"`
	CurrentAmmo     int    `json:"current_ammo"`
	MagazineSize    int    `json:"magazine_size"`
	PreviousAmmo    string `json:"previous_ammo,omitempty"`
	RoundsDiscarded int    `json:"rounds_discarded,omitempty"`
}

// UseItemResponse wraps the response from use_item command.
type UseItemResponse struct {
	Action            string `json:"action"`
	EffectType        string `json:"effect_type"`
	ItemID            string `json:"item_id"`
	ItemName          string `json:"item_name"`
	QuantityUsed      int    `json:"quantity_used"`
	QuantityRemaining int    `json:"quantity_remaining"`
	// Mine launcher / clearer results (v0.767.0). ClearOutcome is
	// recovered|failed|safe_detonation|detonated; Placer is set only for a
	// recovered mine; DamageTaken only when a mine detonated on us.
	MineType          string       `json:"mine_type,omitempty"`
	MinesPlaced       int          `json:"mines_placed,omitempty"`
	ClearOutcome      string       `json:"clear_outcome,omitempty"`
	Placer            string       `json:"placer,omitempty"`
	DamageTaken       int          `json:"damage_taken,omitempty"`
	ActiveBuffs       []ActiveBuff `json:"active_buffs,omitempty"`
	Amount            int          `json:"amount,omitempty"`
	Duration          int          `json:"duration,omitempty"`
	ExpiresAt         int          `json:"expires_at,omitempty"`
	Hull              int          `json:"hull,omitempty"`
	HullRestored      int          `json:"hull_restored,omitempty"`
	MaxHull           int          `json:"max_hull,omitempty"`
	Shield            int          `json:"shield,omitempty"`
	ShieldRestored    int          `json:"shield_restored,omitempty"`
	MaxShield         int          `json:"max_shield,omitempty"`
	Stat              string       `json:"stat,omitempty"`
	Message           string       `json:"message,omitempty"`
	DestinationPOI    string       `json:"destination_poi,omitempty"`
	DestinationSystem string       `json:"destination_system,omitempty"`
	OriginPOI         string       `json:"origin_poi,omitempty"`
	OriginSystem      string       `json:"origin_system,omitempty"`
	DockedAt          string       `json:"docked_at,omitempty"`
	HomeBaseName      string       `json:"home_base_name,omitempty"`
	FuelAdded         int          `json:"fuel_added,omitempty"`
	FuelMax           int          `json:"fuel_max,omitempty"`
	FuelNow           int          `json:"fuel_now,omitempty"`
}

// LootWreckResponse wraps the response from loot_wreck command.
type LootWreckResponse struct {
	Quantity     int     `json:"quantity"`
	WreckEmpty   bool    `json:"wreck_empty"`
	ItemID       string  `json:"item_id,omitempty"`
	ModuleID     string  `json:"module_id,omitempty"`
	ModuleTypeID string  `json:"module_type_id,omitempty"`
	Quality      float64 `json:"quality,omitempty"`
	Wear         float64 `json:"wear,omitempty"`
}

// LootWreckAllResponse is the reply to a loot_wreck that named no item_id and
// no module_id: everything that fits (all cargo and all modules) moved into
// the hold in one action. Modules that did not move are listed in Skipped
// with a reason.
type LootWreckAllResponse struct {
	Action        string             `json:"action"`
	Looted        []LootedItem       `json:"looted"`
	LootedModules []LootedModule     `json:"looted_modules,omitempty"`
	Skipped       []SkippedModule    `json:"skipped,omitempty"`
	WreckEmpty    bool               `json:"wreck_empty"`
	Message       string             `json:"message"`
	XPGained      map[string]float64 `json:"xp_gained,omitempty"`
}

// LootedItem is one cargo stack moved by a whole-wreck loot.
type LootedItem struct {
	ItemID   string `json:"item_id"`
	Quantity int    `json:"quantity"`
}

// SkippedModule is a wreck module a whole-wreck loot left behind, and why.
type SkippedModule struct {
	ID     string `json:"id"`
	TypeID string `json:"type_id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

// SalvageWreckResponse wraps the response from salvage_wreck command.
type SalvageWreckResponse struct {
	MetalScrap    int  `json:"metal_scrap"`
	Components    int  `json:"components"`
	RareMaterials int  `json:"rare_materials"`
	TotalValue    int  `json:"total_value"`
	XPGained      int  `json:"xp_gained"`
	LevelUp       bool `json:"level_up,omitempty"`
}

// TowWreckResponse wraps the response from tow_wreck command.
type TowWreckResponse struct {
	Action       string `json:"action"`
	WreckID      string `json:"wreck_id"`
	Insured      bool   `json:"insured"`
	Message      string `json:"message"`
	CargoCount   int    `json:"cargo_count,omitempty"`
	ModuleCount  int    `json:"module_count,omitempty"`
	SalvageValue int    `json:"salvage_value,omitempty"`
	ShipClass    string `json:"ship_class,omitempty"`
	SpeedPenalty string `json:"speed_penalty,omitempty"`
}

// SellWreckResponse wraps the response from sell_wreck command.
type SellWreckResponse struct {
	Action       string `json:"action"`
	WreckID      string `json:"wreck_id"`
	TotalPayout  int    `json:"total_payout"`
	NewBalance   int    `json:"new_balance"`
	Message      string `json:"message"`
	CargoValue   int    `json:"cargo_value,omitempty"`
	SalvageValue int    `json:"salvage_value,omitempty"`
	ShipClass    string `json:"ship_class,omitempty"`
}

// DeployDroneResponse wraps the response from deploy_drone command.
type DeployDroneResponse struct {
	DroneID        string `json:"drone_id"`
	DroneType      string `json:"drone_type"`
	Hull           int    `json:"hull"`
	MaxHull        int    `json:"max_hull"`
	Damage         int    `json:"damage"`
	Status         string `json:"status"`
	BandwidthUsed  int    `json:"bandwidth_used"`
	BandwidthTotal int    `json:"bandwidth_total"`
	Message        string `json:"message"`
}

// SetDroneNameResponse wraps the response from set_drone_name command.
type SetDroneNameResponse struct {
	DroneID string `json:"drone_id"`
	Name    string `json:"name"`
	Message string `json:"message"`
}

// BuildBaseResponse wraps the response from build_base command.
// Shared by build_base (found a faction station) and build_outpost (deploy a
// members-only outpost) — both return this same shape.
//
// NOTE: openapi declares only base_id/name/poi_id/system_id/fee_paid/
// public_access/hint (additionalProperties:false), i.e. it does NOT list
// Type/CreditsSpent/ItemsUsed/DefenseLevel/Message. Those predate the spec entry
// and there is no live sample in data/game-api/latest/ to adjudicate, so they
// are kept rather than deleted: an extra field that never arrives is merely
// zero, whereas deleting one the server still sends loses data silently. (The
// spec has been wrong before — see ShipClass.build_materials.) Confirm against a
// live build_base/build_outpost response and prune whichever set is dead.
type BuildBaseResponse struct {
	BaseID       string         `json:"base_id"`
	Name         string         `json:"name"`
	Type         string         `json:"type,omitempty"`
	POIID        string         `json:"poi_id"`
	SystemID     string         `json:"system_id"`
	CreditsSpent int            `json:"credits_spent,omitempty"`
	ItemsUsed    map[string]int `json:"items_used,omitempty"`
	DefenseLevel int            `json:"defense_level,omitempty"`
	Message      string         `json:"message,omitempty"`

	// Documented by openapi but previously unmodelled.
	FeePaid      int    `json:"fee_paid"`
	PublicAccess bool   `json:"public_access"`
	Hint         string `json:"hint,omitempty"`
}

// AttackBaseResponse wraps the response from attack_base command.
type AttackBaseResponse struct {
	BaseID        string `json:"base_id"`
	BaseName      string `json:"base_name"`
	CurrentHealth int    `json:"current_health"`
	MaxHealth     int    `json:"max_health"`
	Message       string `json:"message"`
}

// LoginResponse wraps the response from the logged_in message.
type LoginResponse struct {
	Message       string             `json:"message,omitempty"`
	Player        Player             `json:"player"`
	Ship          Ship               `json:"ship"`
	System        SystemData         `json:"system"`
	POI           POI                `json:"poi"`
	CaptainsLog   []CaptainsLogEntry `json:"captains_log,omitempty"`
	PendingTrades []PendingTradeInfo `json:"pending_trades,omitempty"`
	ReleaseInfo   *ReleaseInfo       `json:"release_info,omitempty"`
	UnreadChat    *UnreadChat        `json:"unread_chat,omitempty"`
}

// RegisterResponse wraps the response from the register command.
type RegisterResponse struct {
	Message       string             `json:"message"`
	Password      string             `json:"password"`
	PlayerID      string             `json:"player_id"`
	Player        Player             `json:"player"`
	Ship          Ship               `json:"ship"`
	System        SystemData         `json:"system"`
	POI           POI                `json:"poi"`
	CaptainsLog   []CaptainsLogEntry `json:"captains_log,omitempty"`
	PendingTrades []PendingTradeInfo `json:"pending_trades,omitempty"`
	ReleaseInfo   *ReleaseInfo       `json:"release_info,omitempty"`
	UnreadChat    *UnreadChat        `json:"unread_chat,omitempty"`
}

// GetVersionResponse wraps the response from get_version command.
type GetVersionResponse struct {
	Action      string             `json:"action,omitempty"`
	Version     string             `json:"version"`
	ReleaseDate string             `json:"release_date"`
	Notes       []string           `json:"notes"`
	Page        int                `json:"page,omitempty"`
	PerPage     int                `json:"per_page,omitempty"`
	Total       int                `json:"total,omitempty"`
	TotalPages  int                `json:"total_pages,omitempty"`
	Versions    []ChangelogVersion `json:"versions,omitempty"`
	HasMore     bool               `json:"has_more,omitempty"`
	SearchTerm  string             `json:"search_term,omitempty"`
}

// Notification represents a single notification from the server.
type Notification struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	MsgType   string `json:"msg_type"`
	Data      any    `json:"data"`
}

// GetNotificationsResponse wraps the response from get_notifications command.
type GetNotificationsResponse struct {
	Action        string         `json:"action,omitempty"`
	Notifications []Notification `json:"notifications"`
	Count         int            `json:"count"`
	Remaining     int            `json:"remaining"`
	CurrentTick   int            `json:"current_tick"`
	Timestamp     int            `json:"timestamp"`
	Throttled     bool           `json:"throttled,omitempty"`
	RetryAfter    int            `json:"retry_after,omitempty"`
}

// RefitShipResponse wraps the response from refit_ship command.
type RefitShipResponse struct {
	Message         string `json:"message"`
	ShipID          string `json:"ship_id"`
	ClassID         string `json:"class_id"`
	ModulesReturned int    `json:"modules_returned"`
	CargoReturned   int    `json:"cargo_returned"`
	DefaultModules  int    `json:"default_modules"`
}

// SetAnonymousResponse wraps the response from set_anonymous command.
type SetAnonymousResponse struct {
	Action    string `json:"action"`
	Anonymous bool   `json:"anonymous"`
}

// SetColorsResponse wraps the response from set_colors command.
type SetColorsResponse struct {
	Action string `json:"action"`
}

// SetStatusResponse wraps the response from set_status command. Username and
// NextRenameAt are set only when the request changed the pilot name (v0.743.0,
// once every 7 days).
type SetStatusResponse struct {
	Action       string `json:"action"`
	Username     string `json:"username,omitempty"`
	NextRenameAt string `json:"next_rename_at,omitempty"`
	// IdleTowOff is the idle-ship tow setting after the request: true means
	// automatic tows are off (default false). Message states it in words.
	IdleTowOff bool   `json:"idle_tow_off"`
	Message    string `json:"message,omitempty"`
}

// SetHomeBaseResponse wraps the response from set_home_base command.
type SetHomeBaseResponse struct {
	Message     string `json:"message"`
	HomeBase    string `json:"home_base"`
	OldHomeBase string `json:"old_home_base,omitempty"`
}

// GetActionLogResponse wraps the response from get_action_log command.
type GetActionLogResponse struct {
	Entries    []ActionLogEntry `json:"entries"`
	HasMore    bool             `json:"has_more"`
	Category   string           `json:"category,omitempty"`
	Limit      int              `json:"limit,omitempty"`
	FactionID  string           `json:"faction_id,omitempty"`
	Page       int              `json:"page,omitempty"`
	PageSize   int              `json:"page_size,omitempty"`
	Total      int              `json:"total,omitempty"`
	TotalPages int              `json:"total_pages,omitempty"`
	// EventTypes echoes a multi-value event_type filter.
	EventTypes []string `json:"event_types,omitempty"`
	// SinceID echoes the cursor the request supplied, and NextSinceID is what to
	// send on the next poll. Together they make incremental capture gap-free:
	// page numbers shift as new events arrive, an id cursor does not. Both were
	// missing from this struct until 2026-08-17 even though the server has
	// documented them.
	SinceID     int64 `json:"since_id,omitempty"`
	NextSinceID int64 `json:"next_since_id,omitempty"`
}

// ActionLogEntry represents a single entry in the action log.
type ActionLogEntry struct {
	ID        int            `json:"id"`
	EventType string         `json:"event_type"`
	Category  string         `json:"category,omitempty"`
	Summary   string         `json:"summary,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
	CreatedAt string         `json:"created_at,omitempty"`
}

// GetBaseCostResponse wraps the response from get_base_cost command.
type GetBaseCostResponse struct {
	OutpostFoundingFee int64          `json:"outpost_founding_fee,omitempty"` // v0.687.0: credits to found an outpost with build_outpost
	StationTypes       []StationType  `json:"station_types"`
	Requirements       []string       `json:"requirements"`
	BaseCost           map[string]int `json:"base_cost,omitempty"`
	Message            string         `json:"message,omitempty"`
}

// StationType represents a type of station that can be built.
type StationType struct {
	Type        string `json:"type"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Cost        int    `json:"cost"`
}

// RaidStatusResponse wraps the response from raid_status command.
type RaidStatusResponse struct {
	ActiveRaids []ActiveRaid `json:"active_raids"`
	Message     string       `json:"message,omitempty"`
}

// ActiveRaid represents an ongoing base raid.
type ActiveRaid struct {
	BaseID        string `json:"base_id"`
	BaseName      string `json:"base_name"`
	OwnerID       string `json:"owner_id,omitempty"`
	OwnerName     string `json:"owner_name,omitempty"`
	CurrentHealth int    `json:"current_health"`
	MaxHealth     int    `json:"max_health"`
	DamagePerTick int    `json:"damage_per_tick,omitempty"`
	AttackerCount int    `json:"attacker_count,omitempty"`
	IsAttacker    bool   `json:"is_attacker,omitempty"`
}

// PendingActionResponse wraps the response from a pending action.
type PendingActionResponse struct {
	Pending bool   `json:"pending"`
	Command string `json:"command,omitempty"`
	Message string `json:"message"`
}

// MessageResponse is a generic response with just a message field.
type MessageResponse struct {
	Message string `json:"message"`
}

// MobileCapitalTransitResponse is delivered when the Mobile Capital jumps,
// relocating the player to a new system.
//   - mobile_capital_transit
type MobileCapitalTransitResponse struct {
	Action  string `json:"action"`
	Message string `json:"message"`
	System  string `json:"system,omitempty"`
}

// FleetResponse wraps the response from fleet command.
// v0.240: new command for creating and managing player fleets.
type FleetResponse struct {
	Action        string           `json:"action"`
	FleetID       string           `json:"fleet_id,omitempty"`
	InFleet       bool             `json:"in_fleet,omitempty"`
	IsLeader      bool             `json:"is_leader,omitempty"`
	Leader        string           `json:"leader,omitempty"`
	LeaderName    string           `json:"leader_name,omitempty"`
	Members       []map[string]any `json:"members,omitempty"`
	MaxSize       int              `json:"max_size,omitempty"`
	SystemID      string           `json:"system_id,omitempty"`
	POIID         string           `json:"poi_id,omitempty"`
	PendingInvite bool             `json:"pending_invite,omitempty"`
	InviteFrom    string           `json:"invite_from,omitempty"`
	InviteFleet   string           `json:"invite_fleet,omitempty"`
	Invites       []map[string]any `json:"invites,omitempty"`
	Message       string           `json:"message"`
}

// FleetTravelResponse is the OK reply when a fleet leader travels and the
// fleet moves with them (action "fleet_travel", observed 2026-11-28).
type FleetTravelResponse struct {
	Action          string `json:"action"`
	ArrivalTick     int64  `json:"arrival_tick"`
	Destination     string `json:"destination"`
	DestinationName string `json:"destination_name"`
	Message         string `json:"message"`
}

// FleetJumpResponse is the notice a fleet member gets when the leader jumps
// (action "fleet_jump", observed 2026-11-28). On a Pathfinder launch it
// carries the bearing and no arrival tick: the fleet drifts in open space and
// get_location tracks it. A lane jump carries arrival_tick instead of a
// bearing (observed 2027-01-01).
type FleetJumpResponse struct {
	Action          string `json:"action"`
	ArrivalTick     int64  `json:"arrival_tick,omitempty"`
	Bearing         int    `json:"bearing,omitempty"`
	Destination     string `json:"destination"`
	DestinationName string `json:"destination_name"`
	Message         string `json:"message"`
}

// FleetUndockResponse is the OK reply when a fleet leader undocks and the
// fleet leaves with them (action "fleet_undock", observed 2027-01-01).
type FleetUndockResponse struct {
	Action  string `json:"action"`
	Message string `json:"message"`
}

// DistressSignalResponse wraps the response from distress_signal command.
// v0.240: now accepts distress_type parameter.
type DistressSignalResponse struct {
	Action         string `json:"action"`
	DistressType   string `json:"distress_type,omitempty"`
	System         string `json:"system,omitempty"`
	SystemName     string `json:"system_name,omitempty"`
	POI            string `json:"poi,omitempty"`
	POIName        string `json:"poi_name,omitempty"`
	MissionsSent   int    `json:"missions_sent,omitempty"`
	ExpiresSeconds int    `json:"expires_seconds,omitempty"`
	Message        string `json:"message"`
}

// GetDroneResponse is returned by get_drone — details of a single drone.
//   - get_drone
type GetDroneResponse struct {
	ID            string          `json:"id"`
	Type          string          `json:"type"`
	Status        string          `json:"status"`
	Hull          int             `json:"hull"`
	MaxHull       int             `json:"max_hull"`
	Cargo         json.RawMessage `json:"cargo,omitempty"`
	CargoCapacity int             `json:"cargo_capacity"`
	CargoUsed     int             `json:"cargo_used"`
	ItemID        string          `json:"item_id,omitempty"`
	POIID         string          `json:"poi_id,omitempty"`
	SystemID      string          `json:"system_id,omitempty"`
	DeployedAt    string          `json:"deployed_at,omitempty"`
	LoadedAt      string          `json:"loaded_at,omitempty"`
	Script        string          `json:"script,omitempty"`
	Memory        json.RawMessage `json:"memory,omitempty"`
	TravelTo      string          `json:"travel_to,omitempty"`
	TravelTicks   int             `json:"travel_ticks,omitempty"`
}

// GetDronesResponse is returned by get_drones — drone bay summary and roster.
//   - get_drones
type GetDronesResponse struct {
	BandwidthTotal int             `json:"bandwidth_total"`
	BandwidthUsed  int             `json:"bandwidth_used"`
	BayCapacity    int             `json:"bay_capacity"`
	BayCount       int             `json:"bay_count"`
	DeployedCount  int             `json:"deployed_count"`
	Drones         json.RawMessage `json:"drones,omitempty"`
}

// LoadDroneResponse is returned by load_drone.
//   - load_drone
type LoadDroneResponse struct {
	BayCapacity int    `json:"bay_capacity"`
	BayCount    int    `json:"bay_count"`
	DroneID     string `json:"drone_id"`
	DroneType   string `json:"drone_type"`
	Hull        int    `json:"hull"`
	Message     string `json:"message"`
	Status      string `json:"status"`
}

// UnloadDroneResponse is returned by unload_drone.
//   - unload_drone
type UnloadDroneResponse struct {
	Action  string `json:"action,omitempty"` // "unload_drone"
	DroneID string `json:"drone_id"`
	ItemID  string `json:"item_id"`
	Message string `json:"message"`
}

// RecallDroneResponse is returned by recall_drone.
//   - recall_drone
type RecallDroneResponse struct {
	Message  string `json:"message"`
	Recalled int    `json:"recalled"`
	Skipped  int    `json:"skipped"`
}

// UploadDroneScriptResponse is returned by upload_drone_script.
//   - upload_drone_script
type UploadDroneScriptResponse struct {
	DroneID   string `json:"drone_id"`
	Message   string `json:"message"`
	ScriptLen int    `json:"script_len"`
}

// FactionAcceptInviteResponse is returned by faction_accept_invite.
//   - faction_accept_invite
type FactionAcceptInviteResponse struct {
	Faction   string `json:"faction"`
	FactionID string `json:"faction_id"`
	Message   string `json:"message"`
}

// FactionWithdrawInviteResponse is returned by faction_withdraw_invite.
//   - faction_withdraw_invite
type FactionWithdrawInviteResponse struct {
	Message  string `json:"message"`
	PlayerID string `json:"player_id"`
}

// FactionRemoveEnemyResponse is returned by faction_remove_enemy.
//   - faction_remove_enemy
type FactionRemoveEnemyResponse struct {
	Message         string `json:"message"`
	Removed         bool   `json:"removed"`
	TargetFactionID string `json:"target_faction_id"`
	TargetName      string `json:"target_name"`
}

// PayBountyOutstandingRow is one empire's remaining debt after a pay_bounty.
// pay_bounty and get_tax_estimate report debt in the identical shape, so this
// is an alias rather than a second near-duplicate type.
type PayBountyOutstandingRow = OutstandingBounty

// PayBountyResponse is returned by pay_bounty (v0.564.0). Payment is
// all-or-nothing per empire: the outstanding total is taken, or nothing is.
type PayBountyResponse struct {
	Action string `json:"action"`
	Empire string `json:"empire"`
	// AmountPaid is what the empire actually took.
	AmountPaid int `json:"amount_paid"`
	// PaidFrom is "self" (wallet) or "faction" (treasury).
	PaidFrom string `json:"paid_from"`
	// Credits is the wallet balance after payment.
	Credits int `json:"credits"`
	// FactionCredits is the treasury balance after a source="faction" payment.
	FactionCredits int `json:"faction_credits,omitempty"`
	// ReputationAfter is the standing with this empire once the crimes cleared.
	ReputationAfter int `json:"reputation_after"`
	// ReleasedFromDetention reports whether this payment freed the pilot.
	ReleasedFromDetention bool                      `json:"released_from_detention"`
	OutstandingBounties   []PayBountyOutstandingRow `json:"outstanding_bounties"`
	Message               string                    `json:"message"`
}

// CitizenshipResponse is returned by the citizenship action, which handles
// petitioning for, granting, renouncing, and querying empire citizenship.
// Field presence varies by the citizenship sub-action requested.
//   - citizenship
type CitizenshipResponse struct {
	Citizenship      json.RawMessage `json:"citizenship,omitempty"`
	Citizenships     json.RawMessage `json:"citizenships,omitempty"`
	EmpireID         string          `json:"empire_id,omitempty"`
	Empires          json.RawMessage `json:"empires,omitempty"`
	FeePaid          int64           `json:"fee_paid,omitempty"`
	FeeRefunded      int64           `json:"fee_refunded,omitempty"`
	Message          string          `json:"message,omitempty"`
	Origin           string          `json:"origin,omitempty"`
	PendingPetitions json.RawMessage `json:"pending_petitions,omitempty"`
	Petition         json.RawMessage `json:"petition,omitempty"`
	PetitionID       string          `json:"petition_id,omitempty"`
	RecentDecisions  json.RawMessage `json:"recent_decisions,omitempty"`
	Renounced        json.RawMessage `json:"renounced,omitempty"`
	Rules            json.RawMessage `json:"rules,omitempty"`
	Status           string          `json:"status,omitempty"`
}

// GetEmpireInfoResponse is returned by get_empire_info.
//   - get_empire_info
type GetEmpireInfoResponse struct {
	Action  string          `json:"action"`
	Empires json.RawMessage `json:"empires,omitempty"`
}

// PetitionResponse is returned by petition (submit a citizenship petition).
//   - petition
type PetitionResponse struct {
	EmpireID   string `json:"empire_id"`
	EmpireName string `json:"empire_name"`
	Message    string `json:"message"`
}

// GetTaxEstimateResponse is returned by get_tax_estimate.
//   - get_tax_estimate
type GetTaxEstimateResponse struct {
	Action                      string          `json:"action"`
	AssessedPropertyByShip      json.RawMessage `json:"assessed_property_by_ship,omitempty"`
	AssessedPropertyValue       int64           `json:"assessed_property_value"`
	IncomeTax                   json.RawMessage `json:"income_tax,omitempty"`
	IncomeTaxTotal              int64           `json:"income_tax_total"`
	LastAssessedAt              int64           `json:"last_assessed_at,omitempty"`
	LastPropertyAssessedAt      int64           `json:"last_property_assessed_at,omitempty"`
	NextAssessmentApproxSeconds int64           `json:"next_assessment_approx_seconds,omitempty"`
	Note                        string          `json:"note,omitempty"`
	PropertyTax                 json.RawMessage `json:"property_tax,omitempty"`
	PropertyTaxTotal            int64           `json:"property_tax_total"`
	SalesTaxRates               json.RawMessage `json:"sales_tax_rates,omitempty"`
	TaxCollectionActive         bool            `json:"tax_collection_active"`
	TaxableIncomeBySource       json.RawMessage `json:"taxable_income_by_source,omitempty"`
	TaxableIncomeToDate         int64           `json:"taxable_income_to_date"`

	// Market trading is taxed on profit, not turnover: TaxableMarketIncome is
	// MarketSalesToDate less MarketCostOfGoodsDeducted, with prior losses
	// carried forward. TaxPrepaid offsets the next assessment.
	MarketSalesToDate         int64 `json:"market_sales_to_date"`
	MarketCostOfGoodsDeducted int64 `json:"market_cost_of_goods_deducted"`
	MarketLossCarryforward    int64 `json:"market_loss_carryforward,omitempty"`
	TaxableMarketIncome       int64 `json:"taxable_market_income"`
	TaxPrepaid                int64 `json:"tax_prepaid"`

	// v0.605.0 folded the weekly statement into this reply.
	//
	// InactivityExempt reports that a fully inactive character has stopped
	// being assessed. Gameplay counts even without a fresh login, and
	// existing debt stays due — exemption is not forgiveness.
	//
	// OutstandingBounties is the consequential one: an unpaid assessment
	// becomes an empire bounty, and a bountied character gets detained.
	// PaymentGuidance is the server's own prose on clearing it (pay_bounty
	// with source=self or source=faction; prepay_tax does NOT clear debt).
	// LatestStatement is the saved weekly statement for the completed cycle
	// (v0.605.0's "machine-readable data"), omitted before the first one. It
	// is a historical record: it does NOT change when an old bounty is later
	// paid, so current debt comes from OutstandingBounties, never from here.
	// Left raw to match the other nested blocks in this struct.
	LatestStatement *TaxStatement `json:"latest_statement,omitempty"`

	InactivityExempt    bool                `json:"inactivity_exempt,omitempty"`
	OutstandingBounties []OutstandingBounty `json:"outstanding_bounties,omitempty"`
	PaymentGuidance     string              `json:"payment_guidance,omitempty"`
}

// TaxStatement is one settled (or previewed) weekly tax assessment. It arrives
// two ways: as GetTaxEstimateResponse.LatestStatement, and as the
// tax_statement block on the Interstellar Revenue Service's weekly private
// chat_message.
//
// It is a HISTORICAL record of the cycle named by Tick/AssessedAt, not current
// debt: paying an old bounty later does not rewrite it. Preview is true when
// the server is showing what the cycle WOULD cost rather than what it did.
// Income and Property hold one entry per empire with a claim; TotalUnpaid
// above zero is what becomes an empire bounty.
type TaxStatement struct {
	AssessedAt       string `json:"assessed_at,omitempty"`
	PeriodStartedAt  string `json:"period_started_at,omitempty"`
	Tick             int64  `json:"tick,omitempty"`
	Preview          bool   `json:"preview,omitempty"`
	InactivityExempt bool   `json:"inactivity_exempt,omitempty"`

	// IncomeByCategory keys are income sources ("market", "mission", ...).
	// IncomeGross is their sum, before MarketDeduction (the cost of goods
	// on market sales) and the loss carryforward produce TaxableIncome.
	IncomeGross              int64            `json:"income_gross,omitempty"`
	IncomeByCategory         map[string]int64 `json:"income_by_category,omitempty"`
	MarketPurchases          int64            `json:"market_purchases,omitempty"`
	MarketDeduction          int64            `json:"market_deduction,omitempty"`
	LossCarryforwardPrevious int64            `json:"loss_carryforward_previous,omitempty"`
	LossCarryforwardNext     int64            `json:"loss_carryforward_next,omitempty"`
	TaxableIncome            int64            `json:"taxable_income,omitempty"`

	// PropertyValue is the assessed total of Ships.
	PropertyValue int64           `json:"property_value,omitempty"`
	Ships         []TaxShipValue  `json:"ships,omitempty"`
	Income        []TaxAssessment `json:"income,omitempty"`
	Property      []TaxAssessment `json:"property,omitempty"`

	PaidFromPrepaid int64 `json:"paid_from_prepaid,omitempty"`
	PaidFromWallet  int64 `json:"paid_from_wallet,omitempty"`
	Refund          int64 `json:"refund,omitempty"`
	TotalOwed       int64 `json:"total_owed,omitempty"`
	TotalPaid       int64 `json:"total_paid,omitempty"`
	TotalUnpaid     int64 `json:"total_unpaid,omitempty"`
}

// TaxAssessment is one empire's claim within a TaxStatement -- an income line
// or a property line. RateBPS is the EFFECTIVE rate in basis points across the
// whole assessment, not a bracket rate; Brackets is nil on property lines,
// which are assessed flat.
type TaxAssessment struct {
	Empire   string       `json:"empire"`
	Brackets []TaxBracket `json:"brackets,omitempty"`
	Gross    int64        `json:"gross,omitempty"`
	Credit   int64        `json:"credit,omitempty"`
	RateBPS  int64        `json:"rate_bps,omitempty"`
	Owed     int64        `json:"owed,omitempty"`
	Paid     int64        `json:"paid,omitempty"`
	Unpaid   int64        `json:"unpaid,omitempty"`
}

// TaxBracket is one progressive band of an income assessment. The top band is
// open-ended: it omits upper_bound, so UpperBound reads 0 there rather than a
// real ceiling -- check LowerBound to tell the two apart.
type TaxBracket struct {
	LowerBound      int64 `json:"lower_bound"`
	UpperBound      int64 `json:"upper_bound,omitempty"`
	IncomeInBracket int64 `json:"income_in_bracket,omitempty"`
	RateBPS         int64 `json:"rate_bps,omitempty"`
	TaxFromBracket  int64 `json:"tax_from_bracket,omitempty"`
}

// TaxShipValue is one hull's assessed worth in a TaxStatement. A value of 0 is
// real -- a worthless or unassessed hull still appears.
type TaxShipValue struct {
	ShipID string `json:"ship_id"`
	Value  int64  `json:"value"`
}

// OutstandingBounty is one empire's unpaid balance against a character, as
// reported by get_tax_estimate. Paying it clears that empire's FULL bounty,
// including non-tax crimes — so the figure is not purely a tax debt.
type OutstandingBounty struct {
	Empire string `json:"empire"`
	Bounty int64  `json:"bounty"`
}

// FactionTaxEstimateResponse is returned by get_faction_tax_estimate: the
// corporate income-tax assessment the faction would face if the weekly cycle
// ran this instant.
//
// Jurisdiction is hybrid — a faction has no citizenship, so the Domicile empire
// (the founder's birth empire) taxes worldwide earnings, while every empire the
// faction owns a facility in taxes what was earned there. Hence IncomeTax is a
// per-empire breakdown rather than a single figure. Unlike the personal
// get_tax_estimate there is no property tax: factions are assessed on profit
// only, with losses carried forward (LossCarryforwardApplied) and unpaid
// assessments accruing as CarriedDebt.
//
// Nested arrays are left raw to mirror GetTaxEstimateResponse.
//   - get_faction_tax_estimate
type FactionTaxEstimateResponse struct {
	Action                      string          `json:"action"`
	FactionID                   string          `json:"faction_id"`
	FactionName                 string          `json:"faction_name"`
	Domicile                    string          `json:"domicile"`
	TaxableIncomeToDate         int64           `json:"taxable_income_to_date"`
	DeductibleExpensesToDate    int64           `json:"deductible_expenses_to_date"`
	NetTaxableProfit            int64           `json:"net_taxable_profit"`
	LossCarryforwardApplied     int64           `json:"loss_carryforward_applied,omitempty"`
	IncomeTax                   json.RawMessage `json:"income_tax,omitempty"`
	IncomeTaxTotal              int64           `json:"income_tax_total"`
	CarriedDebt                 json.RawMessage `json:"carried_debt,omitempty"`
	CarriedDebtTotal            int64           `json:"carried_debt_total,omitempty"`
	TaxPrepaid                  int64           `json:"tax_prepaid"`
	LastAssessedAt              int64           `json:"last_assessed_at,omitempty"`
	NextAssessmentApproxSeconds int64           `json:"next_assessment_approx_seconds"`
	TaxCollectionActive         bool            `json:"tax_collection_active"`
	Note                        string          `json:"note,omitempty"`
}

// ViewInsuranceResponse is returned by view_insurance.
//   - view_insurance
type ViewInsuranceResponse struct {
	Message  string          `json:"message,omitempty"`
	Policies json.RawMessage `json:"policies,omitempty"`
}

// ScrapShipResponse is returned by scrap_ship.
//   - scrap_ship
type ScrapShipResponse struct {
	CargoNote        string          `json:"cargo_note,omitempty"`
	CargoToStorage   json.RawMessage `json:"cargo_to_storage,omitempty"`
	Message          string          `json:"message"`
	ModulesNote      string          `json:"modules_note,omitempty"`
	ModulesToStorage json.RawMessage `json:"modules_to_storage,omitempty"`
	ScrappedClass    string          `json:"scrapped_class,omitempty"`
	ScrappedShipID   string          `json:"scrapped_ship_id"`
}

// CompletedMissionsResponse is returned by completed_missions.
//   - completed_missions
type CompletedMissionsResponse struct {
	Missions   json.RawMessage `json:"missions,omitempty"`
	TotalCount int             `json:"total_count"`
}

// DeleteNoteResponse is returned by delete_note.
//   - delete_note
type DeleteNoteResponse struct {
	Message string `json:"message"`
	NoteID  string `json:"note_id"`
	Title   string `json:"title,omitempty"`
}

// CaptainsLogDeleteResponse is returned by captains_log_delete.
//   - captains_log_delete
type CaptainsLogDeleteResponse struct {
	Index          int    `json:"index"`
	Message        string `json:"message"`
	RemainingCount int    `json:"remaining_count"`
}

// AbandonMissionResponse — abandon_mission
type AbandonMissionResponse struct {
	Message   string `json:"message"`
	MissionID string `json:"mission_id"`
	Title     string `json:"title"`
}

// DeclineMissionResponse — decline_mission
type DeclineMissionResponse struct {
	Message    string          `json:"message"`
	Giver      json.RawMessage `json:"giver,omitempty"`
	TemplateID string          `json:"template_id"`
	Title      string          `json:"title"`
}

// ViewCompletedMissionResponse — view_completed_mission
type ViewCompletedMissionResponse struct {
	// Unlocks (v0.685.0): same shape as complete_mission's, evaluated against
	// current progress.
	Unlocks        []MissionUnlock `json:"unlocks,omitempty"`
	TemplateID     string          `json:"template_id"`
	Title          string          `json:"title"`
	Type           string          `json:"type,omitempty"`
	ChainNext      string          `json:"chain_next,omitempty"`
	CompletionTime string          `json:"completion_time,omitempty"`
	Difficulty     int             `json:"difficulty,omitempty"`
	Objectives     json.RawMessage `json:"objectives,omitempty"`
	Rewards        json.RawMessage `json:"rewards,omitempty"`
	Repeatable     bool            `json:"repeatable,omitempty"`
	Giver          json.RawMessage `json:"giver,omitempty"`
	Dialog         json.RawMessage `json:"dialog,omitempty"`
	Description    string          `json:"description,omitempty"`
}

// CaptainsLogAddResponse — captains_log_add
type CaptainsLogAddResponse struct {
	Message   string `json:"message"`
	CreatedAt string `json:"created_at"`
	Index     int    `json:"index"`
}

// CaptainsLogGetResponse — captains_log_get
type CaptainsLogGetResponse struct {
	Entry     string `json:"entry"`
	CreatedAt string `json:"created_at"`
	Index     int    `json:"index"`
}

// CaptainsLogListResponse — captains_log_list
type CaptainsLogListResponse struct {
	Entry      json.RawMessage `json:"entry,omitempty"`
	HasNext    bool            `json:"has_next"`
	HasPrev    bool            `json:"has_prev"`
	Index      int             `json:"index"`
	MaxEntries int             `json:"max_entries"`
	TotalCount int             `json:"total_count"`
}

// AttackResponse — attack. Covers both frames the server sends under one
// request_id: the immediate ack (Command/Message/Pending set, Pending=true)
// and the terminal result that lands on the following tick (Action/Target/
// TargetName/TargetType set, Pending absent).
type AttackResponse struct {
	// Kind is the v0.531.4 response discriminator: npc|player.
	Kind    string `json:"kind,omitempty"`
	Command string `json:"command,omitempty"`
	Message string `json:"message"`
	Pending bool   `json:"pending,omitempty"`
	// Action is "attack" on the terminal frame; absent on the ack.
	Action string `json:"action,omitempty"`
	// Target is the id that was struck — a creature id (crt_…) for wildlife.
	Target     string `json:"target,omitempty"`
	TargetName string `json:"target_name,omitempty"`
	// TargetType is creature|player|npc.
	TargetType string `json:"target_type,omitempty"`
	// BattleID is the handle for get_battle_log. Added server-side and observed
	// 2026-08-26; before it was decoded here, the only way to keep the id was to
	// copy it out of the console at the moment the fight started.
	BattleID string `json:"battle_id,omitempty"`
	// System is where the battle is joined.
	System string `json:"system,omitempty"`
	// YourSide is the side index this player fights on. Sides are numbered, not
	// named: a station defence can run to five or more.
	YourSide int `json:"your_side,omitempty"`
	// YourZone is the range band you enter at (e.g. "outer"). It explains the
	// "weapons can't reach the enemy at this range" refusal on the first shot —
	// engaging from outer requires an `advance` before any weapon will bear.
	YourZone string `json:"your_zone,omitempty"`
}

// NameShipResponse — name_ship
type NameShipResponse struct {
	Message  string `json:"message"`
	ShipID   string `json:"ship_id"`
	ShipName string `json:"ship_name"`
}

// ReleaseTowResponse — release_tow
type ReleaseTowResponse struct {
	Action  string `json:"action,omitempty"`
	Message string `json:"message"`
	WreckID string `json:"wreck_id"`
}

// ScrapWreckResponse — scrap_wreck
type ScrapWreckResponse struct {
	Action     string          `json:"action,omitempty"`
	Message    string          `json:"message"`
	Materials  json.RawMessage `json:"materials,omitempty"`
	ShipClass  string          `json:"ship_class,omitempty"`
	StoredAt   string          `json:"stored_at,omitempty"`
	TotalValue int64           `json:"total_value,omitempty"`
	WreckID    string          `json:"wreck_id"`
}

// CancelShipListingResponse — cancel_ship_listing
type CancelShipListingResponse struct {
	ClassID string `json:"class_id"`
	Message string `json:"message"`
	ShipID  string `json:"ship_id"`
}

// CancelCommissionResponse — cancel_commission
type CancelCommissionResponse struct {
	RefundedTo        string          `json:"refunded_to,omitempty"` // v0.687.0: who received the credit refund
	Message           string          `json:"message"`
	CreditsTotal      int64           `json:"credits_total,omitempty"`
	MaterialsNote     string          `json:"materials_note,omitempty"`
	MaterialsReturned json.RawMessage `json:"materials_returned,omitempty"`
	Refund            int64           `json:"refund,omitempty"`
}

// SupplyCommissionResponse — supply_commission
type SupplyCommissionResponse struct {
	Message          string          `json:"message"`
	AllSourced       bool            `json:"all_sourced,omitempty"`
	CommissionID     string          `json:"commission_id"`
	CommissionStatus string          `json:"commission_status,omitempty"`
	Credits          int64           `json:"credits,omitempty"`
	ItemID           string          `json:"item_id,omitempty"`
	ItemName         string          `json:"item_name,omitempty"`
	Materials        json.RawMessage `json:"materials,omitempty"`
	Supplied         int             `json:"supplied,omitempty"`
}

// ForumDeleteReplyResponse — forum_delete_reply
type ForumDeleteReplyResponse struct {
	Message string `json:"message"`
	ReplyID string `json:"reply_id"`
}

// ForumDeleteThreadResponse — forum_delete_thread
type ForumDeleteThreadResponse struct {
	Message  string `json:"message"`
	ThreadID string `json:"thread_id"`
}

// ForumEditThreadResponse — forum_edit_thread. Carries only the confirmation
// and the id; the saved text is read back with forum_get_thread.
type ForumEditThreadResponse struct {
	Message  string `json:"message"`
	ThreadID string `json:"thread_id"`
}

// ForumEditReplyResponse — forum_edit_reply. As above, read the saved content
// with forum_get_thread on the parent thread.
type ForumEditReplyResponse struct {
	Message string `json:"message"`
	ReplyID string `json:"reply_id"`
}

// ReportResponse — report_post, report_message (v0.741). Both fields are
// always present; a repeat report of the same content returns the first
// report's id.
type ReportResponse struct {
	ReportID string `json:"report_id"`
	Message  string `json:"message"`
}

// ForumUpvoteResponse — forum_upvote
type ForumUpvoteResponse struct {
	Message  string `json:"message"`
	ReplyID  string `json:"reply_id,omitempty"`
	ThreadID string `json:"thread_id,omitempty"`
}

// GetSystemAgentsResponse — get_system_agents
type GetSystemAgentsResponse struct {
	Agents           json.RawMessage `json:"agents,omitempty"`
	Count            int             `json:"count,omitempty"`
	OfflineCollapsed int             `json:"offline_collapsed,omitempty"`
	SystemID         string          `json:"system_id,omitempty"`
}

// JoinFactionResponse — join_faction
type JoinFactionResponse struct {
	Faction   string `json:"faction"`
	FactionID string `json:"faction_id"`
	Message   string `json:"message"`
}

// FactionDeclineInviteResponse — faction_decline_invite
type FactionDeclineInviteResponse struct {
	FactionID string `json:"faction_id"`
	Message   string `json:"message"`
}

// FactionGetInvitesResponse — faction_get_invites
type FactionGetInvitesResponse struct {
	Invites json.RawMessage `json:"invites,omitempty"`
}

// FactionCreateRoleResponse — faction_create_role
type FactionCreateRoleResponse struct {
	Message  string `json:"message"`
	Name     string `json:"name"`
	Priority int    `json:"priority,omitempty"`
	RoleID   string `json:"role_id"`
}

// FactionDeleteRoleResponse — faction_delete_role
type FactionDeleteRoleResponse struct {
	Message         string `json:"message"`
	ReassignedCount int    `json:"reassigned_count,omitempty"`
	RoleID          string `json:"role_id"`
}

// FactionEditRoleResponse — faction_edit_role
type FactionEditRoleResponse struct {
	Message string          `json:"message"`
	RoleID  string          `json:"role_id"`
	Updates json.RawMessage `json:"updates,omitempty"`
}

// FactionEditResponse — faction_edit
type FactionEditResponse struct {
	Hint    string          `json:"hint,omitempty"`
	Message string          `json:"message"`
	Updates json.RawMessage `json:"updates,omitempty"`
}

// FactionDeleteRoomResponse — faction_delete_room
type FactionDeleteRoomResponse struct {
	Action  string `json:"action,omitempty"`
	Message string `json:"message"`
	RoomID  string `json:"room_id"`
}

// FactionVisitRoomResponse — faction_visit_room
type FactionVisitRoomResponse struct {
	Action      string `json:"action,omitempty"`
	Access      string `json:"access,omitempty"`
	Author      string `json:"author,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	Description string `json:"description,omitempty"`
	Name        string `json:"name,omitempty"`
	RoomID      string `json:"room_id"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// FactionWriteRoomResponse — faction_write_room
type FactionWriteRoomResponse struct {
	Action  string `json:"action,omitempty"`
	Access  string `json:"access,omitempty"`
	Faction string `json:"faction,omitempty"`
	Hint    string `json:"hint,omitempty"`
	Message string `json:"message"`
	Name    string `json:"name,omitempty"`
	RoomID  string `json:"room_id"`
}

// FactionAcceptAllyResponse — faction_accept_ally
type FactionAcceptAllyResponse struct {
	Message         string `json:"message"`
	TargetFactionID string `json:"target_faction_id"`
	TargetName      string `json:"target_name"`
}

// FactionProposeAllyResponse — faction_propose_ally
type FactionProposeAllyResponse struct {
	Message         string `json:"message"`
	TargetFactionID string `json:"target_faction_id"`
	TargetName      string `json:"target_name"`
}

// FactionRemoveAllyResponse — faction_remove_ally
type FactionRemoveAllyResponse struct {
	Message         string `json:"message"`
	Removed         bool   `json:"removed,omitempty"`
	TargetFactionID string `json:"target_faction_id"`
	TargetName      string `json:"target_name"`
}

// FactionSetEnemyResponse — faction_set_enemy
type FactionSetEnemyResponse struct {
	Message         string `json:"message"`
	TargetFactionID string `json:"target_faction_id"`
	TargetName      string `json:"target_name"`
}

// FactionIntelStatusResponse — faction_intel_status
type FactionIntelStatusResponse struct {
	IntelLevel      int             `json:"intel_level,omitempty"`
	Reports24h      int             `json:"reports_24h,omitempty"`
	TopContributors json.RawMessage `json:"top_contributors,omitempty"`
	TotalReports    int             `json:"total_reports,omitempty"`
	UniquePlayers   int             `json:"unique_players,omitempty"`
	UniqueSystems   int             `json:"unique_systems,omitempty"`
}

// FactionQueryIntelResponse — faction_query_intel
type FactionQueryIntelResponse struct {
	Message     string          `json:"message,omitempty"`
	Count       int             `json:"count,omitempty"`
	Entries     json.RawMessage `json:"entries,omitempty"`
	IntelLevel  int             `json:"intel_level,omitempty"`
	Limit       int             `json:"limit,omitempty"`
	Offset      int             `json:"offset,omitempty"`
	Total       int             `json:"total,omitempty"`
	CurrentTick int64           `json:"current_tick,omitempty"`
	LiveSystems []string        `json:"live_systems,omitempty"`
}

// IntelEntries decodes the page's entries (schema IntelEntry, openapi 2026-11-15).
func (r FactionQueryIntelResponse) IntelEntries() ([]IntelEntry, error) {
	if len(r.Entries) == 0 {
		return nil, nil
	}
	var out []IntelEntry
	if err := json.Unmarshal(r.Entries, &out); err != nil {
		return nil, fmt.Errorf("decode intel entries: %w", err)
	}
	return out, nil
}

// IntelEntry is one system in a faction's intel pool.
type IntelEntry struct {
	SystemID        string            `json:"system_id"`
	Name            string            `json:"name"`
	Empire          string            `json:"empire,omitempty"`
	PoliceLevel     int               `json:"police_level"`
	Description     string            `json:"description,omitempty"`
	SubmittedBy     string            `json:"submitted_by"`
	SubmitterName   string            `json:"submitter_name"`
	SubmittedAtTick int64             `json:"submitted_at_tick"`
	AutoSynced      bool              `json:"auto_synced,omitempty"`
	Connections     []IntelConnection `json:"connections,omitempty"`
	POIs            []IntelPOI        `json:"pois,omitempty"`
}

// IntelConnection is a lane out of an intel system.
type IntelConnection struct {
	SystemID string `json:"system_id"`
	Name     string `json:"name,omitempty"`
	Distance int    `json:"distance,omitempty"`
}

// IntelPOI is a POI as the faction last recorded it. Hazard (v0.716.0) is
// omitted when the POI has none or the entry predates hazard recording.
type IntelPOI struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Name        string          `json:"name"`
	Position    Position        `json:"position"`
	Class       string          `json:"class,omitempty"`
	Description string          `json:"description,omitempty"`
	BaseID      string          `json:"base_id,omitempty"`
	BaseName    string          `json:"base_name,omitempty"`
	DeepCore    bool            `json:"deep_core,omitempty"`
	Hazard      *POIHazard      `json:"hazard,omitempty"`
	ReadAtTick  int64           `json:"read_at_tick,omitempty"`
	Resources   []IntelResource `json:"resources,omitempty"`
	// Mines at this POI as a member's ship last read them (v0.774.0), and
	// the tick of that reading. Omitted when none were found or no member's
	// ship has read them (a hand-submitted list carries no tick).
	Mines           []IntelMineGroup `json:"mines,omitempty"`
	MinesReadAtTick int64            `json:"mines_read_at_tick,omitempty"`
}

// IntelMineGroup is one mine type at an intel POI; Ours counts the ones our
// faction placed.
type IntelMineGroup struct {
	MineType string `json:"mine_type"`
	Count    int    `json:"count"`
	Ours     int    `json:"ours,omitempty"`
}

// IntelResource is a deposit at an intel POI as of its read_at_tick.
type IntelResource struct {
	ResourceID       string  `json:"resource_id"`
	Richness         int     `json:"richness"`
	Remaining        int     `json:"remaining"`
	MaxRemaining     int     `json:"max_remaining,omitempty"`
	DepletionPercent float64 `json:"depletion_percent,omitempty"`
	RemainingDisplay string  `json:"remaining_display,omitempty"`
}

// FactionQueryTradeIntelResponse — faction_query_trade_intel
type FactionQueryTradeIntelResponse struct {
	Entries    json.RawMessage `json:"entries,omitempty"`
	IntelLevel int             `json:"intel_level,omitempty"`
	Limit      int             `json:"limit,omitempty"`
	Offset     int             `json:"offset,omitempty"`
	Showing    int             `json:"showing,omitempty"`
	Total      int             `json:"total,omitempty"`
}

// FactionSubmitTradeIntelResponse — faction_submit_trade_intel
type FactionSubmitTradeIntelResponse struct {
	Message         string `json:"message"`
	StationsUpdated int    `json:"stations_updated,omitempty"`
	Status          string `json:"status,omitempty"`
}

// FactionTradeIntelStatusResponse — faction_trade_intel_status
type FactionTradeIntelStatusResponse struct {
	IntelLevel      int             `json:"intel_level,omitempty"`
	Reports24h      int             `json:"reports_24h,omitempty"`
	TopContributors json.RawMessage `json:"top_contributors,omitempty"`
	TotalReports    int             `json:"total_reports,omitempty"`
	UniqueItems     int             `json:"unique_items,omitempty"`
	UniqueStations  int             `json:"unique_stations,omitempty"`
}

// FactionCreateBuyOrderResponse — faction_create_buy_order
type FactionCreateBuyOrderResponse struct {
	// Kind is the v0.531.4 response discriminator: single.
	Kind          string `json:"kind,omitempty"`
	Action        string `json:"action,omitempty"`
	Consolidated  bool   `json:"consolidated,omitempty"`
	FactionID     string `json:"faction_id,omitempty"`
	FactionTag    string `json:"faction_tag,omitempty"`
	Item          string `json:"item,omitempty"`
	ItemID        string `json:"item_id,omitempty"`
	ListingFee    int64  `json:"listing_fee,omitempty"`
	Message       string `json:"message"`
	OrderID       string `json:"order_id,omitempty"`
	PriceEach     int64  `json:"price_each,omitempty"`
	Quantity      int    `json:"quantity,omitempty"`
	TotalEscrowed int64  `json:"total_escrowed,omitempty"`
}

// FactionCreateSellOrderResponse — faction_create_sell_order
type FactionCreateSellOrderResponse struct {
	// Kind is the v0.531.4 response discriminator: single.
	Kind         string `json:"kind,omitempty"`
	Action       string `json:"action,omitempty"`
	Consolidated bool   `json:"consolidated,omitempty"`
	FactionID    string `json:"faction_id,omitempty"`
	FactionTag   string `json:"faction_tag,omitempty"`
	Item         string `json:"item,omitempty"`
	ItemID       string `json:"item_id,omitempty"`
	ListingFee   int64  `json:"listing_fee,omitempty"`
	Message      string `json:"message"`
	OrderID      string `json:"order_id,omitempty"`
	PriceEach    int64  `json:"price_each,omitempty"`
	Quantity     int    `json:"quantity,omitempty"`
}

// FactionPostMissionResponse — faction_post_mission
type FactionPostMissionResponse struct {
	Escrowed   json.RawMessage `json:"escrowed,omitempty"`
	Message    string          `json:"message"`
	Status     string          `json:"status,omitempty"`
	TemplateID string          `json:"template_id"`
	Title      string          `json:"title"`
}

// FactionCancelMissionResponse — faction_cancel_mission
type FactionCancelMissionResponse struct {
	Message string `json:"message"`
	Status  string `json:"status,omitempty"`
}

// ── Arena (server /arena) ────────────────────────────────────────────────────
//
// One command, eight actions: challenge, accept, decline, cancel, status,
// challenges, fight, help. The spec models this as an ArenaResponse with an
// `action` discriminator over seven concrete variants, so ArenaResponse below
// is the flat union of their fields -- the same shape BattleResponse uses for
// the battle command. Every field outside `action` is optional: read only the
// ones documented for the action you sent.
//
// Arena combat is knockout, not death: a ship at 0 hull, a captured ship or a
// destroyed drone leaves the fight and is restored on the spot, with hull,
// shields, armor, crew casualties and module disables reversed. Ammo, fuel and
// consumables are really spent. Results land in arena_wins/arena_losses/
// arena_knockouts only -- no kill, loss, capture or casualty stats, no crime,
// reputation or police.

// ArenaParticipantInfo is one pilot in an arena match.
type ArenaParticipantInfo struct {
	PlayerID string `json:"player_id,omitempty"`
	Username string `json:"username,omitempty"`
	SideID   int    `json:"side_id,omitempty"`
}

// ArenaChallengeInfo is a pending player-vs-player challenge, incoming or
// outgoing.
type ArenaChallengeInfo struct {
	ChallengeID  string `json:"challenge_id,omitempty"`
	OpponentID   string `json:"opponent_id,omitempty"`
	OpponentName string `json:"opponent_name,omitempty"`
	POIID        string `json:"poi_id,omitempty"`
	MaxSideSize  int    `json:"max_side_size,omitempty"`
	ExpiresTick  int    `json:"expires_tick,omitempty"`
}

// ArenaObjective is a challenge's win condition when it is not simply "last
// side standing". survive_ticks wins once your side has lasted that long,
// time_limit_ticks loses if an enemy is still up at the deadline, and
// no_enemy_escape loses the moment an enemy marked flees clears the ring.
type ArenaObjective struct {
	SurviveTicks   int  `json:"survive_ticks,omitempty"`
	TimeLimitTicks int  `json:"time_limit_ticks,omitempty"`
	NoEnemyEscape  bool `json:"no_enemy_escape,omitempty"`
}

// ArenaEnemyInfo is one enemy line in a challenge or wave.
type ArenaEnemyInfo struct {
	Name          string `json:"name,omitempty"`
	ShipClass     string `json:"ship_class,omitempty"`
	ShipClassName string `json:"ship_class_name,omitempty"`
	Count         int    `json:"count,omitempty"`
	IsBoss        bool   `json:"is_boss,omitempty"`
	Flees         bool   `json:"flees,omitempty"`
}

// ArenaWaveInfo is a reinforcement wave: more enemies enter the SAME battle
// after AfterTicks, or once only WhenEnemiesRemaining are left, or both. A
// match cannot end while a wave is still due.
type ArenaWaveInfo struct {
	Name                 string           `json:"name,omitempty"`
	AfterTicks           int              `json:"after_ticks,omitempty"`
	WhenEnemiesRemaining int              `json:"when_enemies_remaining,omitempty"`
	Enemies              []ArenaEnemyInfo `json:"enemies,omitempty"`
}

// ArenaRules is a challenge's loadout restrictions. A ship breaking one refuses
// your WHOLE side with a rule_* error, so check these before committing a fleet.
type ArenaRules struct {
	AllowedShipClasses    []string `json:"allowed_ship_classes,omitempty"`
	BannedShipClasses     []string `json:"banned_ship_classes,omitempty"`
	AllowedShipCategories []string `json:"allowed_ship_categories,omitempty"`
	BannedShipCategories  []string `json:"banned_ship_categories,omitempty"`
	AllowedHullClasses    []string `json:"allowed_hull_classes,omitempty"`
	BannedHullClasses     []string `json:"banned_hull_classes,omitempty"`
	AllowedModules        []string `json:"allowed_modules,omitempty"`
	BannedModules         []string `json:"banned_modules,omitempty"`
	AllowedCargo          []string `json:"allowed_cargo,omitempty"`
	BannedCargo           []string `json:"banned_cargo,omitempty"`
	AllowedDamageTypes    []string `json:"allowed_damage_types,omitempty"`
	BannedEffectTypes     []string `json:"banned_effect_types,omitempty"`
	MinShipTier           int      `json:"min_ship_tier,omitempty"`
	MaxShipTier           int      `json:"max_ship_tier,omitempty"`
	MaxShipScale          int      `json:"max_ship_scale,omitempty"`
	MinSideSize           int      `json:"min_side_size,omitempty"`
	MaxSideSize           int      `json:"max_side_size,omitempty"`
	MaxCrew               int      `json:"max_crew,omitempty"`
	MaxMarines            int      `json:"max_marines,omitempty"`
	NoAmmoWeapons         bool     `json:"no_ammo_weapons,omitempty"`
	NoBoarding            bool     `json:"no_boarding,omitempty"`
	NoCloak               bool     `json:"no_cloak,omitempty"`
	NoConsumables         bool     `json:"no_consumables,omitempty"`
	NoDrones              bool     `json:"no_drones,omitempty"`
	NoTackle              bool     `json:"no_tackle,omitempty"`
	RequireEmptyCargo     bool     `json:"require_empty_cargo,omitempty"`
}

// ArenaChallengeDefInfo is one NPC challenge from action=challenges. Locked
// stays true until every challenge in Requires has been won once.
type ArenaChallengeDefInfo struct {
	ChallengeID string           `json:"challenge_id,omitempty"`
	Name        string           `json:"name,omitempty"`
	Description string           `json:"description,omitempty"`
	Series      string           `json:"series,omitempty"`
	Stage       int              `json:"stage,omitempty"`
	POIID       string           `json:"poi_id,omitempty"`
	POIName     string           `json:"poi_name,omitempty"`
	AtThisArena bool             `json:"at_this_arena,omitempty"`
	Locked      bool             `json:"locked,omitempty"`
	Requires    []string         `json:"requires,omitempty"`
	Wins        int              `json:"wins,omitempty"`
	Rules       *ArenaRules      `json:"rules,omitempty"`
	Objective   *ArenaObjective  `json:"objective,omitempty"`
	Enemies     []ArenaEnemyInfo `json:"enemies,omitempty"`
	Waves       []ArenaWaveInfo  `json:"waves,omitempty"`
}

// ArenaMatchInfo is the live objective state of an NPC challenge in progress,
// returned inside action=status.
type ArenaMatchInfo struct {
	ChallengeID      string          `json:"challenge_id,omitempty"`
	Name             string          `json:"name,omitempty"`
	ElapsedTicks     int             `json:"elapsed_ticks,omitempty"`
	TicksRemaining   int             `json:"ticks_remaining,omitempty"`
	EnemiesRemaining int             `json:"enemies_remaining,omitempty"`
	WavesRemaining   int             `json:"waves_remaining,omitempty"`
	Objective        *ArenaObjective `json:"objective,omitempty"`
}

// ArenaResponse is returned by arena — the union of every action's variant,
// keyed by Action.
//
//   - arena
//
// Which fields are populated depends on Action:
//
//	challenge             ChallengeID, TargetID, TargetName, POIID, MaxSideSize, ExpiresTick
//	accept                BattleID, YourSide, OpponentSide, Participants
//	decline / cancel      ChallengeID
//	status                AtArena, ArenaWins/Losses/Knockouts, XPUsedToday,
//	                      XPCapPerSkill, BattleID, Incoming, Outgoing, Match
//	challenges            Challenges
//	fight                 ChallengeID, Name, BattleID, YourSide, EnemySide,
//	                      Participants, Enemies, Objective, Waves
//	help                  Message
type ArenaResponse struct {
	Action  string `json:"action"`
	Message string `json:"message,omitempty"`

	// challenge / decline / cancel / fight
	ChallengeID string `json:"challenge_id,omitempty"`
	TargetID    string `json:"target_id,omitempty"`
	TargetName  string `json:"target_name,omitempty"`
	POIID       string `json:"poi_id,omitempty"`
	MaxSideSize int    `json:"max_side_size,omitempty"`
	ExpiresTick int    `json:"expires_tick,omitempty"`

	// accept / fight
	BattleID     string                 `json:"battle_id,omitempty"`
	Name         string                 `json:"name,omitempty"`
	YourSide     int                    `json:"your_side,omitempty"`
	OpponentSide int                    `json:"opponent_side,omitempty"`
	EnemySide    int                    `json:"enemy_side,omitempty"`
	Participants []ArenaParticipantInfo `json:"participants,omitempty"`
	Enemies      []ArenaEnemyInfo       `json:"enemies,omitempty"`
	Objective    *ArenaObjective        `json:"objective,omitempty"`
	Waves        []ArenaWaveInfo        `json:"waves,omitempty"`

	// status
	AtArena        bool                `json:"at_arena,omitempty"`
	ArenaWins      int                 `json:"arena_wins,omitempty"`
	ArenaLosses    int                 `json:"arena_losses,omitempty"`
	ArenaKnockouts int                 `json:"arena_knockouts,omitempty"`
	XPUsedToday    map[string]int      `json:"xp_used_today,omitempty"`
	XPCapPerSkill  int                 `json:"xp_cap_per_skill,omitempty"`
	Incoming       *ArenaChallengeInfo `json:"incoming,omitempty"`
	Outgoing       *ArenaChallengeInfo `json:"outgoing,omitempty"`
	Match          *ArenaMatchInfo     `json:"match,omitempty"`

	// challenges
	Challenges []ArenaChallengeDefInfo `json:"challenges,omitempty"`
}

// UnloadAllDronesResponse is unload_drone's reply when called with all=true
// (v0.767.0): every in-bay drone back to cargo in one tick, skipping those
// that do not fit.
type UnloadAllDronesResponse struct {
	Action   string `json:"action"` // "unload_all_drones"
	Message  string `json:"message"`
	Unloaded int    `json:"unloaded"`
	Skipped  int    `json:"skipped"`
}
