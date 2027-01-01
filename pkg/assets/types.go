package assets

import "time"

// Identity is the three-way agent identity map. None of the three is derivable
// from the others:
//   - PlayerID is the server's stable hex id (Player.ID). Never changes.
//   - Username is the in-game display name. CAN change.
//   - AgentID is our local label (engineer-3) from data/agents and the fleet
//     YAMLs. Not a game concept at all.
//
// PlayerID is the primary key everywhere in this package.
type Identity struct {
	PlayerID string
	AgentID  string
	Username string
}

// Profile is the scalar half of get_status: one row per agent.
type Profile struct {
	PlayerID      string
	Username      string
	Empire        string
	Credits       float64
	HomeBase      string
	DockedAtBase  string
	CurrentSystem string
	CurrentPOI    string
	ActiveShipID  string
	FactionID     string
	FactionRank   string
	Experience    int64
	CapturedAt    time.Time
}

// Stats is one capture of an agent's lifetime death and loss counters.
//
// ShipsLost is NOT the sum of the death counters and must not be derived from
// them: explorer-7 reports deaths_by_pirate 1 and deaths_by_player 1 against
// ships_lost 1, so a death does not always cost a hull. Both are recorded as the
// server states them.
type Stats struct {
	CapturedAt               string
	ShipsLost                int
	ShipsDestroyed           int
	DeathsByPirate           int
	DeathsByPlayer           int
	DeathsBySelfDestruct     int
	DeathsByWildlife         int
	InsuranceClaimsMade      int
	InsurancePayoutsReceived int64
}

// Deaths totals the per-cause counters.
func (s Stats) Deaths() int {
	return s.DeathsByPirate + s.DeathsByPlayer + s.DeathsBySelfDestruct + s.DeathsByWildlife
}

// sameCounters reports whether every counter matches, ignoring CapturedAt. This
// is what makes the table append-on-change: an hourly capture that finds nothing
// moved writes nothing.
func (s Stats) sameCounters(o Stats) bool {
	return s.ShipsLost == o.ShipsLost &&
		s.ShipsDestroyed == o.ShipsDestroyed &&
		s.DeathsByPirate == o.DeathsByPirate &&
		s.DeathsByPlayer == o.DeathsByPlayer &&
		s.DeathsBySelfDestruct == o.DeathsBySelfDestruct &&
		s.DeathsByWildlife == o.DeathsByWildlife &&
		s.InsuranceClaimsMade == o.InsuranceClaimsMade &&
		s.InsurancePayoutsReceived == o.InsurancePayoutsReceived
}

// AgentStats pairs a stats capture with the agent it belongs to.
type AgentStats struct {
	AgentID  string
	Username string
	PlayerID string
	Stats    Stats
}

// SkillRow is one entry of Player.Skills.
type SkillRow struct {
	Skill string
	Level int
	XP    float64
}

// StandingRow is one entry of Player.Standings. Baseline is the decay target
// and therefore the durable signal; Reputation floats above it.
type StandingRow struct {
	Faction           string
	Reputation        int
	Baseline          int
	OutstandingBounty int
	JailedUntil       string
}

// Hull is one owned ship from list_ships. ListShips reports EVERY owned ship
// and its location, and serverapi.OwnedShip is a strict superset of
// StorageShip, so one free call replaces a per-base ship sweep.
//
// HullRaw/FuelRaw retain the server's "current/max" strings so a format change
// shows up as a mismatch rather than as silent zeros.
type Hull struct {
	ShipID         string
	ClassID        string
	ClassName      string
	IsActive       bool
	HullCurrent    int
	HullMax        int
	HullRaw        string
	FuelCurrent    int
	FuelMax        int
	FuelRaw        string
	CargoUsed      int
	Location       string
	LocationBaseID string
	Modules        int
	ListingID      string
	ListingPrice   int64
	ListingBaseID  string
}

// Carrier is the freight carrier standing: CarrierProfile, CarrierCapacity and
// CarrierTierProgress flattened. Remaining* is progress toward the next tier.
type Carrier struct {
	Tier                          string
	SuccessfulDeliveries          int
	DeliveredValue                int64
	PriorityDeliveries            int
	Returns                       int
	Breaches                      int
	Defaults                      int
	ActiveContracts               int
	ActiveLiability               int64
	OutstandingDebt               int64
	DebtBlocksAcceptance          bool
	NextTier                      string
	AtMaximumTier                 bool
	RequiredSuccessfulDeliveries  int
	RemainingSuccessfulDeliveries int
	RequiredDeliveredValue        int64
	RemainingDeliveredValue       int64
	ActiveContractLimit           int
	ActiveContractsUnlimited      bool
	AggregateLiabilityLimit       int64
	RemainingAggregateLiability   int64
	SinglePackageLiabilityLimit   int64
	LiabilityUnlimited            bool
}

// StorageItem is one line of a base's storage manifest. Quantity is float64
// because CargoItem.Quantity is float64 on the wire.
type StorageItem struct {
	ItemID   string
	Name     string
	Quantity float64
	Size     int
}

// StorageBase is one agent's holdings at one base. Credits is often absent from
// the payload (omitted when zero), which decodes to 0 -- correct either way.
type StorageBase struct {
	BaseID  string
	Credits int
	Items   []StorageItem
}

// FactionProfile is the scalar half of faction_info: one row per faction.
type FactionProfile struct {
	FactionID   string
	Name        string
	Tag         string
	LeaderID    string
	Treasury    int
	MemberCount int
	OwnedBases  int
}

// FactionStorageBase is one faction's shared holdings at one base, including
// its fuel bunker there.
type FactionStorageBase struct {
	BaseID       string
	Credits      int
	FuelReserve  int
	FuelCapacity int
	Items        []StorageItem
	// Buckets are the base's named storage extensions that hold anything. A
	// station's upkeep can be pointed at one, and then burns only that.
	Buckets []FactionBucket
}

// FactionBucket is one named storage extension and what it holds.
type FactionBucket struct {
	ID    string
	Name  string
	Items []StorageItem
}
