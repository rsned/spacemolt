package serverapi

// Response structs for commands the client has no dedicated method for. They are
// still reachable — play_as's raw passthrough will send any command the server
// accepts — so a response can and does arrive for every one of them.
//
// These were previously listed in pkg/game's ignoredCommands as "not
// implemented", which was misleading: the commands ARE implemented server-side
// and return fully-specified payloads. Without a struct here, the API monitor
// logs `Unhandled action "..."` on first use and, worse, we get no field-drift
// detection for them at all. That is exactly how get_faction_tax_estimate went
// unnoticed until 2026-07-14.
//
// Shapes are taken from openapi.json (v0.495.1). Only get_faction_tax_estimate
// has been confirmed against a live payload; the rest are spec-derived and
// unverified — see BuildBaseResponse for what that caveat can cost.

// FactionGaragesResponse is returned by faction_garages: ships the faction has
// stored, grouped by the station holding them.
//   - faction_garages
type FactionGaragesResponse struct {
	StationCount int             `json:"station_count"`
	TotalShips   int             `json:"total_ships"`
	Stations     []FactionGarage `json:"stations"`
}

// FactionGarage is one station's garage in a faction_garages response.
type FactionGarage struct {
	BaseID     string       `json:"base_id"`
	BaseName   string       `json:"base_name"`
	SystemName string       `json:"system_name"`
	Capacity   int          `json:"capacity"`
	Used       int          `json:"used"`
	Ships      []GarageShip `json:"ships,omitempty"`
}

// GarageShip is one stored hull (live reply 2026-11-21: objects, not ids).
type GarageShip struct {
	ShipID        string `json:"ship_id"`
	ClassID       string `json:"class_id"`
	ClassName     string `json:"class_name"`
	DepositorID   string `json:"depositor_id"`
	DepositorName string `json:"depositor_name"`
	DepositedTick int64  `json:"deposited_tick"`
}

// HuntResponse is returned by hunt. Hunting resolves on a later tick, so the
// immediate reply only acknowledges the command (Pending).
//   - hunt
type HuntResponse struct {
	Command string `json:"command"`
	Message string `json:"message"`
	Pending bool   `json:"pending"`
}

// ShipLicenseResponse is returned by buy_ship_license: the right to build an
// empire's hull, paid for out of faction credits, against a per-sale royalty.
//   - buy_ship_license
type ShipLicenseResponse struct {
	Empire             string `json:"empire"`
	ShipClass          string `json:"ship_class"`
	ShipName           string `json:"ship_name"`
	CostPaid           int    `json:"cost_paid"`
	RoyaltyPercent     int    `json:"royalty_percent"`
	FactionCreditsLeft int    `json:"faction_credits_left"`
	Hint               string `json:"hint,omitempty"`
}

// PlaceShipBuyOrderResponse is returned by place_ship_buy_order: a standing
// offer to buy a hull of ClassID at Price, with the sales tax held in escrow.
//   - place_ship_buy_order
type PlaceShipBuyOrderResponse struct {
	OrderID     string `json:"order_id"`
	ClassID     string `json:"class_id"`
	Price       int    `json:"price"`
	TaxEscrow   int    `json:"tax_escrow,omitempty"`
	CreditsLeft int    `json:"credits_left"`
	Message     string `json:"message"`
}

// CancelShipBuyOrderResponse is returned by cancel_ship_buy_order.
//   - cancel_ship_buy_order
type CancelShipBuyOrderResponse struct {
	OrderID     string `json:"order_id"`
	Refund      int    `json:"refund"`
	CreditsLeft int    `json:"credits_left"`
	Message     string `json:"message"`
}

// ViewShipBuyOrdersResponse is returned by view_ship_buy_orders.
//   - view_ship_buy_orders
type ViewShipBuyOrdersResponse struct {
	Count  int            `json:"count"`
	Orders []ShipBuyOrder `json:"orders"`
}

// ShipBuyOrder is one standing ship buy order. BeingBuilt is true once a seller
// has committed to filling it.
type ShipBuyOrder struct {
	OrderID    string `json:"order_id"`
	ClassID    string `json:"class_id"`
	ClassName  string `json:"class_name"`
	Buyer      string `json:"buyer"`
	BaseID     string `json:"base_id"`
	BaseName   string `json:"base_name"`
	Price      int    `json:"price"`
	TaxEscrow  int    `json:"tax_escrow,omitempty"`
	BeingBuilt bool   `json:"being_built,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
}

// SellShipToOrderResponse is returned by sell_ship_to_order.
//   - sell_ship_to_order
type SellShipToOrderResponse struct {
	ShipID      string `json:"ship_id"`
	ClassID     string `json:"class_id"`
	Price       int    `json:"price"`
	CreditsLeft int    `json:"credits_left"`
	Message     string `json:"message"`
}

// PrepayTaxResponse is returned by prepay_tax: credits paid ahead of the next
// personal assessment, offsetting what will be owed.
//   - prepay_tax
type PrepayTaxResponse struct {
	Action            string `json:"action"`
	AmountPrepaid     int64  `json:"amount_prepaid"`
	TaxPrepaidBalance int64  `json:"tax_prepaid_balance"`
	Credits           int64  `json:"credits"`
	Message           string `json:"message"`
}

// FactionPrepayTaxResponse is returned by faction_prepay_tax. Same as
// PrepayTaxResponse but drawn from (and reporting) faction credits.
//   - faction_prepay_tax
type FactionPrepayTaxResponse struct {
	Action            string `json:"action"`
	AmountPrepaid     int64  `json:"amount_prepaid"`
	TaxPrepaidBalance int64  `json:"tax_prepaid_balance"`
	FactionCredits    int64  `json:"faction_credits"`
	Message           string `json:"message"`
}

// FactionScanPOIResponse is returned by faction_scan_poi: a remote scan of a POI
// run through a faction facility, so it reaches Hops systems away rather than
// only the current one.
//   - faction_scan_poi
type FactionScanPOIResponse struct {
	POIID             string        `json:"poi_id"`
	POIName           string        `json:"poi_name,omitempty"`
	SystemID          string        `json:"system_id,omitempty"`
	Hops              int           `json:"hops"`
	ScanPower         int           `json:"scan_power"`
	FacilityLevel     int           `json:"facility_level"`
	FacilityStation   string        `json:"facility_station,omitempty"`
	SignatureDetected bool          `json:"signature_detected,omitempty"`
	Contacts          []ScanContact `json:"contacts,omitempty"`
	NPCs              []ScanNPC     `json:"npcs,omitempty"`
	Pirates           []ScanNPC     `json:"pirates,omitempty"`
	// Leviathans at the POI (v0.618). Omitted when none are there. An
	// aggressive one attacks ships at its POI, so this is a go/no-go for
	// sending anything smaller than a warship.
	Leviathans []LeviathanContact `json:"leviathans,omitempty"`
	// Repeaters at the POI (openapi 2026-11-13). Omitted when none are here.
	Repeaters []RepeaterInfo `json:"repeaters,omitempty"`
	Message   string         `json:"message"`
}

// LeviathanContact is a leviathan turned up by a POI scan (v0.618). Hull damage
// carries over between fights and heals slowly out of battle, so Hull/MaxHull
// describe a persistent creature rather than a fresh spawn. LeviathanID is
// stable for its whole life and is the creature_id to attack while at its POI.
type LeviathanContact struct {
	LeviathanID string `json:"leviathan_id"`
	Species     string `json:"species"`
	Name        string `json:"name"`
	Stage       string `json:"stage"`
	Hull        int    `json:"hull"`
	MaxHull     int    `json:"max_hull"`
	// Aggressive stages attack ships at their POI but never join a fight
	// already in progress.
	Aggressive bool `json:"aggressive"`
	InCombat   bool `json:"in_combat"`
}

// ScanContact is a player ship turned up by faction_scan_poi. RevealedInfo
// reports how much the scan actually resolved — a cloaked target yields less.
type ScanContact struct {
	TargetID     string `json:"target_id"`
	Username     string `json:"username"`
	ShipName     string `json:"ship_name,omitempty"`
	ShipClass    string `json:"ship_class,omitempty"`
	FactionID    string `json:"faction_id,omitempty"`
	Hull         int    `json:"hull,omitempty"`
	Shield       int    `json:"shield,omitempty"`
	Cloaked      bool   `json:"cloaked,omitempty"`
	RevealedInfo string `json:"revealed_info,omitempty"`
}

// ScanNPC is an NPC or pirate turned up by faction_scan_poi. Pirates carry no
// empire.
type ScanNPC struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role,omitempty"`
	ShipClass string `json:"ship_class,omitempty"`
	Empire    string `json:"empire,omitempty"`
}

// GetFactionAchievementsResponse is returned by get_faction_achievements. It is
// shape-identical to GetAchievementsResponse — the same per-player progress view
// (earned/progress/share_url), scoped to the faction's achievements.
//   - get_faction_achievements
type GetFactionAchievementsResponse struct {
	Achievements []Achievement      `json:"achievements"`
	Summary      AchievementSummary `json:"summary"`
	Message      string             `json:"message,omitempty"`
}

// NotificationSettingsResponse is returned by get_notification_settings and by
// the mute_notifications / unmute_notifications mutations, which each echo back
// the full resulting settings.
//   - get_notification_settings
//   - mute_notifications
//   - unmute_notifications
type NotificationSettingsResponse struct {
	Action   string                `json:"action"`
	Channels []NotificationChannel `json:"channels"`
	Muted    []string              `json:"muted"`
	Message  string                `json:"message"`
}

// NotificationChannel is one mutable notification channel.
type NotificationChannel struct {
	Channel      string   `json:"channel"`
	Description  string   `json:"description,omitempty"`
	MessageTypes []string `json:"message_types,omitempty"`
	Muted        bool     `json:"muted"`
}

// StationConfigResponse is returned by station: the owner-facing admin view of a
// player/faction station. ServiceAccess maps a service name to its access policy.
//   - station
type StationConfigResponse struct {
	// Gate (v0.687.0): this base's jump-gate end, when it is one. Full status.
	Gate *GateStatus `json:"gate,omitempty"`
	// BuildAccess (v0.724.0): who may build their own facilities here —
	// public, allies or faction.
	BuildAccess             string   `json:"build_access,omitempty"`
	Action                  string   `json:"action"`
	BaseID                  string   `json:"base_id"`
	Name                    string   `json:"name"`
	Description             string   `json:"description,omitempty"`
	PublicAccess            bool     `json:"public_access"`
	AllowOutsiderFacilities bool     `json:"allow_outsider_facilities"`
	AutoBuyFuel             bool     `json:"auto_buy_fuel"`
	AllowedFactions         []string `json:"allowed_factions,omitempty"`
	AllowedPlayers          []string `json:"allowed_players,omitempty"`
	BannedPlayers           []string `json:"banned_players,omitempty"`
	// PlayerUsernames (v0.686.0) maps allowed/banned player ids to usernames;
	// an id with no key belongs to a deleted account.
	PlayerUsernames    map[string]string `json:"player_usernames,omitempty"`
	ServiceAccess      map[string]string `json:"service_access,omitempty"`
	MarketFeeBps       int               `json:"market_fee_bps,omitempty"`
	RefuelPriceEach    int               `json:"refuel_price_each,omitempty"`
	RepairPricePerHull int               `json:"repair_price_per_hull,omitempty"`
	RentPerDayByLevel  []int             `json:"rent_per_day_by_level,omitempty"` // owner-set daily rent per tenant facility by level (index 0 = level 1)
	// ContrabandMode is "default" (the general contraband rules apply) or
	// "custom" (ContrabandItems replaces them at this player-owned station or
	// mobile base). Empire customs are unaffected either way.
	ContrabandMode string `json:"contraband_mode,omitempty"`
	// ContrabandItems is the BANNED item ids, sorted -- a deny list for this
	// station, not a list of what it will buy.
	//
	// Nil and empty mean DIFFERENT things, so this must not be given
	// omitempty and must not be normalised: nil means the default rules apply,
	// while an empty array in custom mode permits ALL items. A decoder that
	// conflates them inverts the policy on a station that bans nothing.
	ContrabandItems []string `json:"contraband_items"`
	Message         string   `json:"message,omitempty"`
	// UpkeepBucketID / UpkeepBucketName (v0.739.0) name the Storage Extension
	// bucket that facility upkeep and turret reloads draw from exclusively
	// (set with action=set_upkeep_bucket). Empty means main storage.
	UpkeepBucketID   string `json:"upkeep_bucket_id,omitempty"`
	UpkeepBucketName string `json:"upkeep_bucket_name,omitempty"`
}

// DismantleOutpostResponse is returned by dismantle_outpost: a faction outpost
// packed back into a single Outpost Kit dropped into the ship's cargo. The
// founding fee is not refunded, so FeeRefunded is expected to be 0 — it is
// modelled because openapi declares it, not because the server pays it.
// Dismantling sets the ship adrift at the outpost's POI, which is what the
// auto_docked / auto_undocked flags report.
//   - dismantle_outpost
type DismantleOutpostResponse struct {
	BaseID      string `json:"base_id"`
	Name        string `json:"name"`
	KitItem     string `json:"kit_item"`
	KitRefunded bool   `json:"kit_refunded"`
	FeeRefunded int    `json:"fee_refunded"`
	// ItemsReturned is what the dismantle put in cargo, item id -> quantity:
	// one outpost_kit for an outpost, or one lane_anchor per fully built end
	// of a jump gate (empty when a gate had no built end).
	ItemsReturned map[string]int `json:"items_returned,omitempty"`
	Hint          string         `json:"hint"`
	AutoDocked    bool           `json:"auto_docked,omitempty"`
	AutoUndocked  bool           `json:"auto_undocked,omitempty"`
}

// LoginLinkResponse is returned by login_link, which starts a browser-based
// device login for hosts that cannot supply a password. The client authenticates
// with stored credentials (pkg/credentials) and never opens this flow itself,
// but play_as's raw passthrough can, so the shape is typed for drift detection.
// Show VerificationURIComplete to a human, then poll login_link_poll with
// DeviceCode every Interval seconds until ExpiresIn runs out.
//   - login_link
type LoginLinkResponse struct {
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	UserCode                string `json:"user_code"`
	DeviceCode              string `json:"device_code"`
	Interval                int    `json:"interval"`
	ExpiresIn               int    `json:"expires_in"`
	Instructions            string `json:"instructions"`
}

// LoginLinkPollResponse is the PENDING reply to login_link_poll. openapi types
// the command as a oneOf: this shape while the human has not finished, or a full
// LoginResponse once they approve. Only the pending arm is modelled here — the
// approved arm is an ordinary login reply the client already handles. Status is
// authorization_pending (keep polling), access_denied (declined) or
// expired_token (start over with a fresh login_link).
//   - login_link_poll
type LoginLinkPollResponse struct {
	Status   string `json:"status"`
	Interval int    `json:"interval,omitempty"`
}
