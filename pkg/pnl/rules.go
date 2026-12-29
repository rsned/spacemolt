package pnl

// Event rules: Classify turns one action-log event into signed cash entries
// and production outputs.
//
// Facts verified against data/assets.db on 2026-12-28. The method:
// for an agent, take the change between two consecutive session.daily_balance
// readings and compare it with the sum of the money events logged between
// them. From 2026-12-25 on, dozens of agent-days reconcile to the credit.
//
//  1. A buyer's trading.exchange_fill total does NOT include sales_tax
//     (total = price x quantity; the tax is charged on top). Agent-days that
//     reconcile exactly only when the tax is added: 3a31bb2f 2026-12-27
//     (-1,002,966 with 7,548 tax), 0f0feb88 2026-12-26 (922 tax), ed728caa
//     2026-12-25 (695 tax). So purchases = -total and tax_sales = -sales_tax.
//  2. shipping.payout reserve_bonus IS inside credits. 5af507be 2026-12-25
//     (bonus 577), 85ee0a5d 2026-12-25 (bonus 229) reconcile to 0 counting
//     credits alone. So reserve_bonus is not added.
//  3. ship.commissioned carries the price in cost (with credits_left after
//     it). 3b90160c 2026-10-14: balance 42,718,342, cost 3,719,152,
//     credits_left 38,998,636, a gap of 554 against cost alone, consistent with
//     the 368 sales_tax being charged on top as for exchange buys (the rest is
//     unlogged drain of that era), so sales_tax is booked to tax_sales.
//     Commissions funded by a faction (funded_by set) carry no cost; their
//     labor + royalty is booked to that faction's treasury.
//  4. Builds are paid from the treasury: a81037cd's wallet stayed at 213,268
//     across the 101,000 Alloy Forge build (2026-12-27); cd33120e's wallet
//     moved by -2 on 2026-12-25 against 1,843,100 of upgrades. Account stays
//     treasury.
//
// Found while verifying (not in the original table): crafting.queued with
// storage=faction does not touch the wallet (a81037cd queued 1,920 of
// faction-storage escrow on 2026-12-24 with its wallet unchanged), while
// storage=station escrow does (cd33120e: 24 x 16 = 384 on 2026-12-26). Job
// fees for faction-storage crafts are therefore booked to the treasury.
//
// ship.repair carries no base_id, so own-station handling applies to it only
// if a base_id ever appears; today every repair books as external.
//
// Sales tax is charged once per buy order. Up to 2026-12-22 20:34Z the log
// repeated the order's sales_tax on every fill of a multi-fill buy (1,244
// such groups since 2026-11-01, none carrying an order_id); from 2026-12-23
// 02:39Z the tax sits on one fill and the others carry 0. Balances confirm
// once per order: e97bc9ac 2026-12-07 leaves a residual of +95,943 counting
// tax per fill and -2,300 counting it once per order (its neighbouring days
// show a -3.7k to -4.6k unlogged drain); 4db53d16 2026-11-22 gives +203,839
// against -7,200. No field tells the repeated fills apart, so Classify books
// each fill's tax and the roll must keep only one tax_sales entry per
// SalesTaxOrderKey.
//
// Customs fines leave the wallet: combat.customs_seizure books -fine_assessed
// (equal to credits in every payload) as other_cost. trader-1 2026-12-21:
// wallet residual -166,807 without the 162,126 fine, -4,681 with it (its
// neighbouring days -227 and +685); marketbot_009 2026-12-24 (2,530) and
// 2026-12-25 (1,440) move from -5,966/-1,201 to -3,436/+239, within that
// marketbot's usual unlogged drain.
//
// Fixer events move the fixer's debt, not cash. mission.fixer_cargo_advanced
// is cargo handed over on credit (amount = its value): engineer-1 took 24
// advances worth 71,144 on 2026-12-26 and 28 worth 58,804 on 2026-12-27 with
// wallet residuals of +1,000 and -1,000. mission.fixer_cargo_reclaimed adds
// the value of cargo lost on an abandoned run to the debt (marketbot_009
// 2026-12-24: debt 5,276 + 1,265 = 6,541, then + 720 = 7,261), and
// mission.fixer_settlement carries amount 0 in all 21,848 logged events. All
// three are recognised with no entry. Cash changes hands only in
// mission.fixer_repayment (4 events, 2026-11-24 and 2026-12-01, too few and
// on too noisy days to settle from balances), left unruled.
//
// faction.station_revenue is logged on the PAYER's log (payer_id equals the
// player in all 130,403 events) for a payment at a player station. Often a
// ship.refuel, credits.service_fee or ship.repair of the same player and
// second carries the same money (W52: 5,142 refuels, 1,002 gate tolls, 1
// repair); then it is a duplicate. But 7,524 W52 refuel payments (713,579)
// have no other record: fighter-9 2026-12-23 paid 168 refuels of ~34 (5,702)
// with no ship.refuel and a wallet residual of -5,736; marketbot_032
// 2026-12-21..24 paid ~49k a day with residuals of about -49k, and from
// 2026-12-25 00:27 the same payments come with a ship.refuel. Classify books
// a self-paid station_revenue as a station payment (refuel -> fuel, repair ->
// repairs, otherwise service_fees); the roll drops it when it pairs with a
// cost event of the same player and an equal amount within one second, on
// the same UTC day (StationPayment; see dayAcc.settleMirrors).
//
// faction.withdraw carrying credits is the deposit with the signs reversed
// (13 such events, all {base_id, credits, faction_id}); item withdrawals carry
// no cash.
//
// trading.exchange_fill names no counterparty. When two of our agents trade
// with each other, both fills are logged in the same second with the same
// item, price and quantity and opposite roles (October 2026: 2,701 such
// pairs, 170.7M of the month's 1,118.4M sales). The roll pairs them within a
// UTC day (ExchangeFillKey, dayAcc.settleFills) and books both legs as
// internal with MarkInternalFill; the buyer's sales tax stays external.
//
// Classify emits no zero-amount entry; production outputs are unaffected.

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"
)

// RulesVersion changes whenever Classify's output for a stored event changes,
// so the roll knows to rebuild. 2: cash rows hold the day's closing balance
// (the next day's session.daily_balance), not its opening one. 3: customs
// fines, the fixer debt events and self-paid station_revenue. 5: station
// revenue pairs only on an equal amount within one second, within one day.
// 6: treasury credit withdrawals, own-to-own exchange fills, no zero entries.
// 8: the faction-wide log books the treasury's own rent, labor and income.
const RulesVersion = 9

// Accounts.
const (
	AccountWallet   = "wallet"
	AccountTreasury = "treasury"
)

// Counterparties.
const (
	CounterpartyExternal = "external"
	CounterpartyInternal = "internal"
	CounterpartyUnknown  = "unknown"
)

// Buckets.
const (
	BucketSales           = "sales"
	BucketMissions        = "missions"
	BucketShipping        = "shipping"
	BucketFares           = "fares"
	BucketOtherIncome     = "other_income"
	BucketStationIncome   = "station_income"
	BucketPurchases       = "purchases"
	BucketFuel            = "fuel"
	BucketTaxFuel         = "tax_fuel"
	BucketTaxSales        = "tax_sales"
	BucketTaxProperty     = "tax_property"
	BucketTaxIncome       = "tax_income"
	BucketJobFees         = "job_fees"
	BucketServiceFees     = "service_fees"
	BucketRent            = "rent"
	BucketRepairs         = "repairs"
	BucketFacilityLabor   = "facility_labor"
	BucketOtherCost       = "other_cost"
	BucketCapexFacilities = "capex_facilities"
	BucketCapexShips      = "capex_ships"
	BucketTransfer        = "transfer"
	BucketUnclassified    = "unclassified"
)

// Production kinds.
const (
	KindMined         = "mined"
	KindDroneMined    = "drone_mined"
	KindCrafted       = "crafted"
	KindDeposited     = "deposited"
	KindBuildMaterial = "build_material"
)

// Event is one action-log event. Data holds data_json, all values strings.
type Event struct {
	PlayerID, Type string
	At             time.Time
	Data           map[string]string
}

// Actor is one of our agents.
type Actor struct{ PlayerID, AgentID, FactionID, Fleet string }

// World is the context Classify needs beyond the event itself.
type World struct {
	Actors      map[string]Actor  // by player id
	ByUsername  map[string]string // in-game username -> player id (gift counterparties)
	OwnStations map[string]string // base id -> owning faction id
}

// Entry is one signed cash movement.
type Entry struct {
	Account, Bucket, Counterparty, CounterpartyFaction string
	FactionID                                          string // overrides the actor's faction when set
	Amount                                             float64
}

// Output is one unit of production.
type Output struct {
	Kind, ItemID string
	Units        float64
}

type rule func(Event, World) ([]Entry, []Output)

// moneyFields are the data fields that mark an unruled event as carrying cash.
var moneyFields = []string{"credits", "amount", "cost", "price", "paid", "total"}

var rules = map[string]rule{
	"trading.exchange_fill": func(e Event, _ World) ([]Entry, []Output) {
		switch e.Data["role"] {
		case "seller":
			return []Entry{external(BucketSales, num(e, "total"))}, nil
		case "buyer":
			out := []Entry{external(BucketPurchases, -num(e, "total"))}
			if tax := num(e, "sales_tax"); tax != 0 {
				out = append(out, external(BucketTaxSales, -tax))
			}
			return out, nil
		}
		return nil, nil
	},
	"trading.goods_reserve_bonus":     credit(BucketSales, "credits"),
	"trading.passenger_fare":          credit(BucketFares, "credits"),
	"trading.passenger_reserve_bonus": credit(BucketFares, "credits"),
	"mission.completed":               credit(BucketMissions, "credits"),
	"shipping.payout":                 credit(BucketShipping, "credits"),
	"ship.refuel": func(e Event, w World) ([]Entry, []Output) {
		tax := num(e, "tax_amount")
		var out []Entry
		if tax != 0 {
			out = append(out, external(BucketTaxFuel, -tax))
		}
		return append(out, stationPayment(e, w, BucketFuel, num(e, "total_cost")-tax)...), nil
	},
	"credits.service_fee": func(e Event, w World) ([]Entry, []Output) {
		if e.Data["reason"] == "repair" {
			return nil, nil // the same money as ship.repair
		}
		return stationPayment(e, w, BucketServiceFees, num(e, "amount")), nil
	},
	"ship.repair": func(e Event, w World) ([]Entry, []Output) {
		return stationPayment(e, w, BucketRepairs, num(e, "cost")), nil
	},
	"faction.station_revenue": stationRevenue,
	"other.rent_paid":         credit(BucketRent, "-cost"),
	"tax.property_paid":       credit(BucketTaxProperty, "-paid"),
	"tax.income_paid":         credit(BucketTaxIncome, "-paid"),
	"bounty.paid": func(e Event, _ World) ([]Entry, []Output) {
		if e.Data["paid_from"] != "wallet" {
			return nil, nil
		}
		return []Entry{external(BucketOtherCost, -num(e, "amount"))}, nil
	},
	"salvage.ship_recovered": func(e Event, _ World) ([]Entry, []Output) {
		if e.Data["fee_charged"] != "true" {
			return nil, nil
		}
		return []Entry{external(BucketServiceFees, -num(e, "fee_amount"))}, nil
	},
	"shipping.debt_paid": credit(BucketOtherCost, "-credits"),
	"crafting.queued": func(e Event, _ World) ([]Entry, []Output) {
		return []Entry{jobFee(e, -num(e, "escrow_credits"))}, nil
	},
	"crafting.completed": func(e Event, _ World) ([]Entry, []Output) {
		return []Entry{jobFee(e, num(e, "refunded_credits"))},
			[]Output{{Kind: KindCrafted, ItemID: e.Data["recipe_id"], Units: num(e, "runs")}}
	},
	"faction.facility_built":    facilityBuild,
	"faction.facility_upgraded": facilityBuild,
	"ship.bought_listing":       credit(BucketCapexShips, "-price"),
	"ship.commissioned": func(e Event, _ World) ([]Entry, []Output) {
		if f := e.Data["funded_by"]; f != "" && e.Data["cost"] == "" {
			return []Entry{{
				Account: AccountTreasury, Bucket: BucketCapexShips, Counterparty: CounterpartyExternal,
				FactionID: f, Amount: -(num(e, "labor") + num(e, "royalty")),
			}}, nil
		}
		out := []Entry{external(BucketCapexShips, -num(e, "cost"))}
		if tax := num(e, "sales_tax"); tax != 0 {
			out = append(out, external(BucketTaxSales, -tax))
		}
		return out, nil
	},
	"trading.gift_sent": func(e Event, w World) ([]Entry, []Output) {
		return gift(e, w, "recipient", -1, BucketOtherCost), nil
	},
	"trading.gift_received": func(e Event, w World) ([]Entry, []Output) {
		return gift(e, w, "sender", 1, BucketOtherIncome), nil
	},
	"faction.deposit": func(e Event, w World) ([]Entry, []Output) {
		var outs []Output
		if item := e.Data["item_id"]; item != "" {
			outs = []Output{{Kind: KindDeposited, ItemID: item, Units: num(e, "quantity")}}
		}
		return treasuryTransfer(e, w, -1), outs
	},
	"faction.withdraw": func(e Event, w World) ([]Entry, []Output) {
		return treasuryTransfer(e, w, 1), nil
	},
	"mining.yield":                   produced(KindMined, "resource_id"),
	"drone.deposited":                produced(KindDroneMined, "item_id"),
	"combat.customs_seizure":         credit(BucketOtherCost, "-fine_assessed"),
	"trading.sell_order_created":     credit(BucketServiceFees, "-listing_fee"),
	"salvage.wreck_sold":             credit(BucketOtherIncome, "credits"),
	"ship.listing_sold":              credit(BucketOtherIncome, "price"),
	"mission.fixer_repayment":        credit(BucketOtherCost, "-amount"),
	"other.facility_restored":        credit(BucketRepairs, "-cost"),
	"faction.mission_escrowed":       treasuryCost(BucketOtherCost, "credits"), // escrowed from the treasury
	"faction.ship_license_purchased": treasuryCost(BucketCapexShips, "cost"),
	// A gate site's fee is split: the treasury pays what it holds
	// (gate_site_founded.treasury_paid) and the founder's wallet the rest
	// (gate_site_fee). craftsman-1 2026-11-28: 2,500,000 = 967,271 + 1,532,729.
	"faction.gate_site_founded":         treasuryCost(BucketCapexFacilities, "treasury_paid"),
	"faction.gate_site_fee":             credit(BucketCapexFacilities, "-credits"),
	"ship.treat_personnel":              credit(BucketRepairs, "-credits"),
	"migration.retired_property_refund": credit(BucketOtherIncome, "credits"),
	"crafting.package_queued":           credit(BucketJobFees, "-credits"),
	"trading.offer_received":            none, // an offer, not a payment
	"combat.station_fire":               none, // "amount" is shots fired
	"mission.fixer_cargo_advanced":      none, // fixer debt, not cash
	"mission.fixer_cargo_reclaimed":     none, // fixer debt, not cash
	"mission.fixer_settlement":          none, // fixer debt, not cash
	"session.daily_balance":             none, // cash is handled by the roll
	"tax.weekly_statement":              none,
}

// Classify turns one event into signed cash entries and production outputs.
// recognised is false only for an event type with no rule whose data carries
// a numeric money field; it then returns one zero unclassified entry so the
// roll can count what it missed. Classify is pure.
func Classify(ev Event, w World) (entries []Entry, out []Output, recognised bool) {
	if r, ok := rules[ev.Type]; ok {
		entries, out = r(ev, w)
		return slices.DeleteFunc(entries, func(en Entry) bool { return en.Amount == 0 }), out, true
	}
	for _, k := range moneyFields {
		if s, ok := ev.Data[k]; ok {
			if _, err := strconv.ParseFloat(s, 64); err == nil {
				return []Entry{{Bucket: BucketUnclassified, Counterparty: CounterpartyUnknown}}, nil, false
			}
		}
	}
	return nil, nil, true
}

// SalesTaxOrderKey returns the key that identifies one buy order's sales tax.
// Fills of a single order share the player, the second, the base, the item and
// the sales_tax value. ok is false for anything but a buyer fill with non-zero
// sales_tax. The roll books the tax_sales entry of only the first event per
// key; on logs from 2026-12-23 on, the key never repeats.
func SalesTaxOrderKey(ev Event) (key string, ok bool) {
	if ev.Type != "trading.exchange_fill" || ev.Data["role"] != "buyer" || num(ev, "sales_tax") == 0 {
		return "", false
	}
	return ev.PlayerID + "|" + ev.At.UTC().Format(time.RFC3339) + "|" + ev.Data["base_id"] + "|" +
		ev.Data["item_id"] + "|" + ev.Data["sales_tax"], true
}

// ExchangeFillKey returns the key on which the two fills of one trade between
// two of our agents meet: the second, the item, the price and the quantity.
// seller tells the role. ok is false for anything but a seller or buyer
// exchange fill.
func ExchangeFillKey(ev Event) (key string, seller, ok bool) {
	if ev.Type != "trading.exchange_fill" {
		return "", false, false
	}
	switch ev.Data["role"] {
	case "seller":
		seller = true
	case "buyer":
	default:
		return "", false, false
	}
	return ev.At.UTC().Format(time.RFC3339) + "|" + ev.Data["item_id"] + "|" + ev.Data["price"] + "|" +
		ev.Data["quantity"], seller, true
}

// MarkInternalFill turns the trade entry of a fill (sales or purchases) into
// an internal row with the other agent's faction as counterparty faction, so
// the statement eliminates it like any other internal row. The sales tax,
// paid to the exchange, stays external.
func MarkInternalFill(entries []Entry, cpFaction string) []Entry {
	out := slices.Clone(entries)
	for i, en := range out {
		if en.Bucket == BucketSales || en.Bucket == BucketPurchases {
			out[i].Counterparty, out[i].CounterpartyFaction = CounterpartyInternal, cpFaction
		}
	}
	return out
}

// StationPayment reports whether ev is a station payment that a
// faction.station_revenue record can duplicate (ship.refuel,
// credits.service_fee, ship.repair: mirror false) or that record itself
// (mirror true), with the amount the two carry. ok is false for any other
// event.
func StationPayment(ev Event) (amount float64, mirror, ok bool) {
	switch ev.Type {
	case "faction.station_revenue":
		return num(ev, "amount"), true, true
	case "ship.refuel":
		return num(ev, "total_cost"), false, true
	case "credits.service_fee":
		return num(ev, "amount"), false, true
	case "ship.repair":
		return num(ev, "cost"), false, true
	}
	return 0, false, false
}

// stationRevenue books the payer's own record of a player-station payment.
// An event naming another payer books nothing.
func stationRevenue(e Event, w World) ([]Entry, []Output) {
	if e.Data["payer_id"] != e.PlayerID {
		return nil, nil
	}
	bucket := BucketServiceFees
	switch e.Data["reason"] {
	case "refuel":
		bucket = BucketFuel
	case "repair":
		bucket = BucketRepairs
	}
	return stationPayment(e, w, bucket, num(e, "amount")), nil
}

// num parses a data field; missing or unparseable is 0.
func num(e Event, key string) float64 {
	v, err := strconv.ParseFloat(e.Data[key], 64)
	if err != nil {
		return 0
	}
	return v
}

func external(bucket string, amount float64) Entry {
	return Entry{Account: AccountWallet, Bucket: bucket, Counterparty: CounterpartyExternal, Amount: amount}
}

func none(Event, World) ([]Entry, []Output) { return nil, nil }

// credit books one external wallet entry from field; a leading "-" makes it a cost.
func credit(bucket, field string) rule {
	sign := 1.0
	if field[0] == '-' {
		sign, field = -1, field[1:]
	}
	return func(e Event, _ World) ([]Entry, []Output) {
		return []Entry{external(bucket, sign*num(e, field))}, nil
	}
}

// treasuryCost books field as an external cost paid by the actor's treasury.
func treasuryCost(bucket, field string) rule {
	return func(e Event, _ World) ([]Entry, []Output) {
		return []Entry{{Account: AccountTreasury, Bucket: bucket, Counterparty: CounterpartyExternal, Amount: -num(e, field)}}, nil
	}
}

func produced(kind, itemField string) rule {
	return func(e Event, _ World) ([]Entry, []Output) {
		return nil, []Output{{Kind: kind, ItemID: e.Data[itemField], Units: num(e, "quantity")}}
	}
}

// stationPayment books a payment of cost at base_id. At one of our own
// stations it is internal and the owning faction's treasury books the same
// amount as station income.
func stationPayment(e Event, w World, bucket string, cost float64) []Entry {
	owner, own := w.OwnStations[e.Data["base_id"]]
	if !own {
		return []Entry{external(bucket, -cost)}
	}
	return []Entry{
		{Account: AccountWallet, Bucket: bucket, Counterparty: CounterpartyInternal, CounterpartyFaction: owner, Amount: -cost},
		{Account: AccountTreasury, Bucket: BucketStationIncome, Counterparty: CounterpartyInternal,
			CounterpartyFaction: w.Actors[e.PlayerID].FactionID, FactionID: owner, Amount: cost},
	}
}

// treasuryTransfer books the credits of a faction deposit (sign -1: wallet
// to treasury) or withdrawal (sign +1: treasury to wallet). An event without
// credits books nothing.
func treasuryTransfer(e Event, w World, sign float64) []Entry {
	if _, ok := e.Data["credits"]; !ok {
		return nil
	}
	c, fac := sign*num(e, "credits"), e.Data["faction_id"]
	return []Entry{
		{Account: AccountWallet, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: fac, Amount: c},
		{Account: AccountTreasury, Bucket: BucketTransfer, Counterparty: CounterpartyInternal,
			CounterpartyFaction: w.Actors[e.PlayerID].FactionID, FactionID: fac, Amount: -c},
	}
}

// jobFee books a crafting fee; faction-storage crafts are paid by the treasury.
func jobFee(e Event, amount float64) Entry {
	en := external(BucketJobFees, amount)
	if e.Data["storage"] == "faction" {
		en.Account = AccountTreasury
	}
	return en
}

func facilityBuild(e Event, _ World) ([]Entry, []Output) {
	entries := []Entry{{Account: AccountTreasury, Bucket: BucketCapexFacilities, Counterparty: CounterpartyExternal, Amount: -num(e, "cost")}}
	var mats []struct {
		ItemID   string  `json:"item_id"`
		Quantity float64 `json:"quantity"`
	}
	if json.Unmarshal([]byte(e.Data["materials"]), &mats) != nil {
		return entries, nil
	}
	var outs []Output
	for _, m := range mats {
		outs = append(outs, Output{Kind: KindBuildMaterial, ItemID: m.ItemID, Units: m.Quantity})
	}
	return entries, outs
}

// gift books a credit gift. With one of our agents on the other side
// (looked up by in-game username in field) it is an internal transfer;
// otherwise it is ordinary income or cost.
func gift(e Event, w World, field string, sign float64, outsideBucket string) []Entry {
	if _, ok := e.Data["credits"]; !ok {
		return nil
	}
	c := sign * num(e, "credits")
	if pid, ok := w.ByUsername[e.Data[field]]; ok {
		return []Entry{{Account: AccountWallet, Bucket: BucketTransfer, Counterparty: CounterpartyInternal,
			CounterpartyFaction: w.Actors[pid].FactionID, Amount: c}}
	}
	return []Entry{external(outsideBucket, c)}
}
