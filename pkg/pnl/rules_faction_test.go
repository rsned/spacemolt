package pnl

import (
	"testing"
	"time"
)

func TestClassifyFaction(t *testing.T) {
	w := World{Actors: map[string]Actor{"ours": {PlayerID: "ours", AgentID: "a1", FactionID: "F1"}}}
	tre := func(bucket string, amount float64) Entry {
		return Entry{Account: AccountTreasury, Bucket: bucket, Counterparty: CounterpartyExternal, FactionID: "F1", Amount: amount}
	}
	for _, c := range []struct {
		typ, data string
		want      Entry
		ok        bool
	}{
		{"faction.rent_paid", `{"base_id":"x","cost":9758,"cycles":41,"facility":"Faction Lockbox"}`, tre(BucketRent, -9758), true},
		{"faction.rent_received", `{"base_id":"x","credits":5,"facility":"Recruitment Desk"}`, tre(BucketStationIncome, 5), true},
		{"faction.facility_rented", `{"fee_earned":"9","renter_id":"b"}`, tre(BucketStationIncome, 9), true},
		{"faction.maintenance_paid", `{"facility":"Repair Slip","items":"","labor_cost":80}`, tre(BucketFacilityLabor, -80), true},
		{"faction.maintenance_paid", `{"facility":"Repair Slip","items":"x","labor_cost":0}`, Entry{}, false},
		{"faction.production_cycle", `{"facility":"H2 Fuel Combustor","labor_cost":8}`, tre(BucketFacilityLabor, -8), true},
		{"faction.gate_site_founded", `{"fee":2500000,"treasury_paid":2500000}`, tre(BucketCapexFacilities, -2500000), true},
		{"faction.facility_built", `{"built_by":"p","cost":800000}`, tre(BucketCapexFacilities, -800000), true},
		{"faction.ship_license_purchased", `{"cost":10000000,"ship_class":"dialectic"}`, tre(BucketCapexShips, -10000000), true},
		{"faction.station_revenue", `{"amount":54,"payer_id":"stranger","reason":"refuel"}`, tre(BucketStationIncome, 54), true},
		{"faction.station_revenue", `{"amount":54,"payer_id":"ours","reason":"refuel"}`, Entry{}, false},
		{"faction.deposit", `{"credits":"862","faction_id":"F1"}`,
			Entry{Account: AccountTreasury, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: "F1", FactionID: "F1", Amount: 862}, true},
		{"faction.deposit", `{"item_id":"ore","quantity":60}`, Entry{}, false},
		{"faction.withdraw", `{"credits":"5000"}`,
			Entry{Account: AccountTreasury, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: "F1", FactionID: "F1", Amount: -5000}, true},
		{"crafting.queued", `{"escrow_credits":10,"storage":"faction"}`, tre(BucketJobFees, -10), true},
		{"crafting.queued", `{"escrow_credits":10,"storage":"station"}`, Entry{}, false},
		{"faction.refuel", `{"fuel":5,"player_id":"ours"}`, Entry{}, false},
		{"faction.rent_warning", `{"credits_owed":"10"}`, Entry{}, false},
	} {
		data, err := decodeData(c.data)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := ClassifyFaction(Event{Type: c.typ, At: time.Unix(0, 0), Data: data}, "F1", w)
		if ok != c.ok || got != c.want {
			t.Errorf("%s %s = %+v, %v; want %+v, %v", c.typ, c.data, got, ok, c.want, c.ok)
		}
	}
}
