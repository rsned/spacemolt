package pnl

import "strings"

// The faction-wide action log (assets.faction_log_events) records what the
// treasury itself paid and earned: facility rent and labor, rent and fees
// from other players, gate sites, licences. None of that is in any member's
// own log. Events a member did cause (a credit deposit, a facility build)
// are in both logs under the same event id; the roll books those from the
// member's log and reads the faction log only for ids no member log holds.
//
// Samples (2026-12-28, CRFT):
//
//	faction.rent_paid          {"base_id":"confederacy_central_command","cost":2,"cycles":1,"facility":"Faction Lockbox"}
//	faction.rent_received      {"base_id":"c976...","credits":5,"facility":"Recruitment Desk"}
//	faction.maintenance_paid   {"base_id":"c976...","facility":"Atmospheric Recycler","items":"","labor_cost":40}
//	faction.production_cycle   {"facility":"H2 Fuel Combustor","labor_cost":8,...}
//	faction.facility_rented    {"fee_earned":"9","renter_id":"b376...","recipe_id":"refine_steel",...}
//	faction.gate_site_founded  {"base_id":"fdcd...","fee":2500000,"treasury_paid":2500000}
//	faction.station_revenue    {"amount":54,"payer_id":"fcd4...","reason":"refuel"}
//
// rent_received names no payer, so rent between two of our own factions
// books as an external cost on one side and external income on the other;
// the all-factions view then shows both, netting to zero.

// FactionPlayerPrefix marks the ledger rows booked from a faction log: their
// player id is the prefix plus the faction id.
const FactionPlayerPrefix = "faction:"

// factionAgent is the agent name on those rows.
const factionAgent = "treasury"

type factionRule func(e Event, w World) (bucket string, amount float64, internal bool)

func factionAmount(bucket, field string) factionRule {
	sign := 1.0
	if field[0] == '-' {
		sign, field = -1, field[1:]
	}
	return func(e Event, _ World) (string, float64, bool) { return bucket, sign * num(e, field), false }
}

// factionCredits books a credit deposit (sign +1) or withdrawal (-1) whose
// member side is in no captured log: the treasury leg of an internal transfer.
func factionCredits(sign float64) factionRule {
	return func(e Event, _ World) (string, float64, bool) { return BucketTransfer, sign * num(e, "credits"), true }
}

func factionJob(field string, sign float64) factionRule {
	return func(e Event, _ World) (string, float64, bool) {
		if e.Data["storage"] != "faction" {
			return "", 0, false
		}
		return BucketJobFees, sign * num(e, field), false
	}
}

var factionRules = map[string]factionRule{
	"faction.rent_paid":              factionAmount(BucketRent, "-cost"),
	"faction.rent_received":          factionAmount(BucketStationIncome, "credits"),
	"faction.facility_rented":        factionAmount(BucketStationIncome, "fee_earned"),
	"faction.maintenance_paid":       factionAmount(BucketFacilityLabor, "-labor_cost"),
	"faction.production_cycle":       factionAmount(BucketFacilityLabor, "-labor_cost"),
	"faction.gate_site_founded":      factionAmount(BucketCapexFacilities, "-treasury_paid"),
	"faction.facility_built":         factionAmount(BucketCapexFacilities, "-cost"),
	"faction.facility_upgraded":      factionAmount(BucketCapexFacilities, "-cost"),
	"faction.ship_license_purchased": factionAmount(BucketCapexShips, "-cost"),
	"faction.mission_escrowed":       factionAmount(BucketOtherCost, "-credits"),
	"trading.sell_order_created":     factionAmount(BucketServiceFees, "-listing_fee"),
	"faction.deposit":                factionCredits(1),
	"faction.withdraw":               factionCredits(-1),
	"crafting.queued":                factionJob("escrow_credits", -1),
	"crafting.completed":             factionJob("refunded_credits", 1),
	// A payment by one of our own agents is booked from the payer's log,
	// treasury income included (stationPayment).
	"faction.station_revenue": func(e Event, w World) (string, float64, bool) {
		if _, ours := w.Actors[e.Data["payer_id"]]; ours {
			return "", 0, false
		}
		return BucketStationIncome, num(e, "amount"), false
	},
}

// FactionLogTypes lists the event types ClassifyFaction books.
func FactionLogTypes() []string {
	out := make([]string, 0, len(factionRules))
	for t := range factionRules {
		out = append(out, t)
	}
	return out
}

// ClassifyFaction turns one faction-log event of factionID into its treasury
// entry; ok is false when the event moves no treasury cash. ev.PlayerID is
// not used. ClassifyFaction is pure.
func ClassifyFaction(ev Event, factionID string, w World) (Entry, bool) {
	r, found := factionRules[ev.Type]
	if !found {
		return Entry{}, false
	}
	bucket, amount, internal := r(ev, w)
	if amount == 0 || bucket == "" {
		return Entry{}, false
	}
	en := Entry{Account: AccountTreasury, Bucket: bucket, Counterparty: CounterpartyExternal, FactionID: factionID, Amount: amount}
	if internal {
		en.Counterparty, en.CounterpartyFaction = CounterpartyInternal, factionID
	}
	return en, true
}

// IsFactionPlayer reports whether a ledger player id is a faction log's.
func IsFactionPlayer(pid string) bool { return strings.HasPrefix(pid, FactionPlayerPrefix) }
