package pnl

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

// Fixed ids used across the cases.
const (
	tPayer     = "payer0000000000000000000000000001"
	tFactionG  = "factionG00000000000000000000000001"
	tFactionF  = "factionF00000000000000000000000001"
	tOwnBase   = "c976fa7df53c87f9616165d7d411b41a"
	tFriendID  = "friend000000000000000000000000001"
	tFriendFac = "factionH00000000000000000000000001"
)

func testWorld() World {
	return World{
		Actors: map[string]Actor{
			tPayer:    {PlayerID: tPayer, AgentID: "trucker-1", FactionID: tFactionG, Fleet: "route"},
			tFriendID: {PlayerID: tFriendID, AgentID: "miningbot_0000", FactionID: tFriendFac, Fleet: "miners"},
		},
		ByUsername:  map[string]string{"Dexter Calloway": tFriendID},
		OwnStations: map[string]string{tOwnBase: tFactionF},
	}
}

// ev builds an event from a raw data_json payload as stored in action_log_events.
func ev(t *testing.T, typ, dataJSON string) Event {
	t.Helper()
	d := map[string]string{}
	if err := json.Unmarshal([]byte(dataJSON), &d); err != nil {
		t.Fatalf("bad fixture %s: %v", typ, err)
	}
	return Event{PlayerID: tPayer, Type: typ, At: time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC), Data: d}
}

func ext(bucket string, amount float64) Entry {
	return Entry{Account: AccountWallet, Bucket: bucket, Counterparty: CounterpartyExternal, Amount: amount}
}

func classifyCase(t *testing.T, e Event, wantEntries []Entry, wantOut []Output, wantRecognised bool) {
	t.Helper()
	got, out, rec := Classify(e, testWorld())
	if rec != wantRecognised {
		t.Errorf("%s: recognised = %v, want %v", e.Type, rec, wantRecognised)
	}
	if len(got) != 0 || len(wantEntries) != 0 {
		if !reflect.DeepEqual(got, wantEntries) {
			t.Errorf("%s: entries\n got  %+v\n want %+v", e.Type, got, wantEntries)
		}
	}
	if len(out) != 0 || len(wantOut) != 0 {
		if !reflect.DeepEqual(out, wantOut) {
			t.Errorf("%s: outputs\n got  %+v\n want %+v", e.Type, out, wantOut)
		}
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name, typ, data string
		entries         []Entry
		out             []Output
		recognised      bool
	}{
		{"sell", "trading.exchange_fill",
			`{"base_id":"mera_sanctum_station","item_id":"processing_core","price":"1008","quantity":"8","role":"seller","source":"spot","total":"8064"}`,
			[]Entry{ext(BucketSales, 8064)}, nil, true},
		{"buy with tax", "trading.exchange_fill",
			`{"base_id":"frontier_station","item_id":"reinforced_frame","price":"1628","quantity":"16","role":"buyer","sales_tax":"260","source":"spot","total":"26048"}`,
			[]Entry{ext(BucketPurchases, -26048), ext(BucketTaxSales, -260)}, nil, true},
		{"buy zero tax", "trading.exchange_fill",
			`{"base_id":"synchrony_hub","item_id":"processed_null_matter","price":"147","quantity":"24","role":"buyer","sales_tax":"0","source":"spot","total":"3528"}`,
			[]Entry{ext(BucketPurchases, -3528)}, nil, true},
		{"goods reserve bonus", "trading.goods_reserve_bonus",
			`{"base_id":"traders_rest_resort_station","credits":"26","fill_id":"7811a1d285f6f548c48bd899eb58603f","item_id":"fury_tempered_plating","reserve_bonus":"26"}`,
			[]Entry{ext(BucketSales, 26)}, nil, true},
		{"passenger fare", "trading.passenger_fare",
			`{"credits":"10721","delivered":"1","station":"Deep Range Outpost"}`,
			[]Entry{ext(BucketFares, 10721)}, nil, true},
		{"passenger reserve bonus", "trading.passenger_reserve_bonus",
			`{"base_id":"deep_range_outpost","credits":"185","reserve_bonus":"185"}`,
			[]Entry{ext(BucketFares, 185)}, nil, true},
		{"mission", "mission.completed",
			`{"credits":"600","credits_promised":"600","credits_shortfall":"0","items_received":"{}","mission_id":"smuggling_courier_claim_2c1e19bfebe5a0a73c14db2b75cd3f23","reputation_changes":"{}","skill_xp":"{\"piloting\":300,\"smuggling\":75}","title":"Special Delivery: Pirate Moonshine to Grand Exchange Station","type":"smuggling"}`,
			[]Entry{ext(BucketMissions, 600)}, nil, true},
		{"shipping payout, bonus inside credits", "shipping.payout",
			`{"base_id":"thane_keep_station","credits":"670","reserve_bonus":"163","shipment_id":"6d1b2adad7976134fefa4c216b57cf36"}`,
			[]Entry{ext(BucketShipping, 670)}, nil, true},
		{"refuel at empire station", "ship.refuel",
			`{"ally_fuel":"0","base_id":"nova_terra_central","empire":"solarian","faction_fuel":"0","fuel":"59","market_cost":"113","reserve_subsidy":"5","tax_amount":"118","total_cost":"231"}`,
			[]Entry{ext(BucketTaxFuel, -118), ext(BucketFuel, -113)}, nil, true},
		{"gate toll at outside station", "credits.service_fee",
			`{"amount":"200","base_id":"c4d82c6e3075aca98e20c990bfa5c615","reason":"gate toll"}`,
			[]Entry{ext(BucketServiceFees, -200)}, nil, true},
		{"gate toll at own station", "credits.service_fee",
			`{"amount":"200","base_id":"` + tOwnBase + `","reason":"gate toll"}`,
			[]Entry{
				{Account: AccountWallet, Bucket: BucketServiceFees, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionF, Amount: -200},
				{Account: AccountTreasury, Bucket: BucketStationIncome, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionG, FactionID: tFactionF, Amount: 200},
			}, nil, true},
		{"service fee repair", "credits.service_fee",
			`{"amount":"225","base_id":"gold_run_extraction_hub","reason":"repair"}`,
			nil, nil, true},
		{"repair", "ship.repair",
			`{"cost":"225","hull_repaired":"45","source":"station"}`,
			[]Entry{ext(BucketRepairs, -225)}, nil, true},
		{"station revenue", "faction.station_revenue",
			`{"amount":"126","base_id":"2e8caabbf604606db0692b3f71751ded","payer":"JohnnyCab","payer_id":"8fd9799a33dd53f3769b7558ca510257","reason":"refuel"}`,
			nil, nil, true},
		{"rent", "other.rent_paid",
			`{"base_id":"crimson_war_citadel","cost":"11","cycles":"1","facility":"Crew Bunk"}`,
			[]Entry{ext(BucketRent, -11)}, nil, true},
		{"property tax", "tax.property_paid",
			`{"empire":"outerrim","owed":"194","paid":"194","unpaid":"0","value":"77885"}`,
			[]Entry{ext(BucketTaxProperty, -194)}, nil, true},
		{"income tax", "tax.income_paid",
			`{"empire":"voidborn","income":"47706","owed":"2862","paid":"2862","unpaid":"0"}`,
			[]Entry{ext(BucketTaxIncome, -2862)}, nil, true},
		{"bounty from wallet", "bounty.paid",
			`{"amount":"128","empire":"nebula","paid_from":"wallet","released":"false"}`,
			[]Entry{ext(BucketOtherCost, -128)}, nil, true},
		{"bounty not from wallet", "bounty.paid",
			`{"amount":"128","empire":"nebula","paid_from":"prepaid","released":"false"}`,
			nil, nil, true},
		{"salvage fee", "salvage.ship_recovered",
			`{"abandoned_poi":"sable_port","fee_amount":"500","fee_charged":"true","hazard":"false","pathfinder":"false","recovery_base":"428b353757ef4100317abd39cbdb79bf","requested":"false"}`,
			[]Entry{ext(BucketServiceFees, -500)}, nil, true},
		{"salvage free", "salvage.ship_recovered",
			`{"abandoned_poi":"sable_port","fee_amount":"0","fee_charged":"false","hazard":"false","pathfinder":"false","recovery_base":"428b353757ef4100317abd39cbdb79bf","requested":"false"}`,
			nil, nil, true},
		{"shipping debt", "shipping.debt_paid",
			`{"creditor_paid":"500","credits":"500","sunk":"0"}`,
			[]Entry{ext(BucketOtherCost, -500)}, nil, true},
		{"craft queued at station", "crafting.queued",
			`{"direction":"forward","escrow_credits":"16","facility_id":"629e06aed591a8cb7deab1e4a6522f62","job_id":"b6f8fe69a3e8edc4d77d413bbce30aec","mode":"craft","quantity":"500","recipe":"Manufacture Fuel Basic","recipe_id":"manufacture_fuel_basic","runs":"2","storage":"station","venue":"H2 Fuel Combustor"}`,
			[]Entry{ext(BucketJobFees, -16)}, nil, true},
		{"craft queued from faction storage", "crafting.queued",
			`{"direction":"forward","escrow_credits":"180","facility_id":"b5d86504ef4f4f386a305bfce7033054","job_id":"74f68df78ffc17a762306a1f131b3b9c","mode":"craft","quantity":"20","recipe":"Sinter Neodymium Magnet","recipe_id":"sinter_neodymium_magnet","runs":"20","storage":"faction","venue":"Neodymium Magnet Sinter"}`,
			[]Entry{{Account: AccountTreasury, Bucket: BucketJobFees, Counterparty: CounterpartyExternal, Amount: -180}}, nil, true},
		{"craft completed", "crafting.completed",
			`{"direction":"forward","facility_id":"workshop:01d893ffd5cceb73e916d58df92eb7ef:c976fa7df53c87f9616165d7d411b41a","job_id":"d58c0b536a2ac0c1eb7cfc712f077845","mode":"craft","recipe":"Purify Argon","recipe_id":"purify_argon","refunded_credits":"4","runs":"7","storage":"station","venue":"Station Workshop"}`,
			[]Entry{ext(BucketJobFees, 4)},
			[]Output{{Kind: KindCrafted, ItemID: "purify_argon", Units: 7}}, true},
		{"facility built", "faction.facility_built",
			`{"base_id":"c976fa7df53c87f9616165d7d411b41a","built_by":"a81037cd551dae1cc88be584b8da938b","cost":"101000","facility":"Alloy Forge","facility_id":"a59d2799d379ace90100733d87561c6b","materials":"[{\"item_id\":\"steel_plate\",\"quantity\":1850},{\"item_id\":\"copper_piping\",\"quantity\":850}]"}`,
			[]Entry{{Account: AccountTreasury, Bucket: BucketCapexFacilities, Counterparty: CounterpartyExternal, Amount: -101000}},
			[]Output{{Kind: KindBuildMaterial, ItemID: "steel_plate", Units: 1850}, {Kind: KindBuildMaterial, ItemID: "copper_piping", Units: 850}}, true},
		{"facility upgraded", "faction.facility_upgraded",
			`{"base_id":"27cfcb657130fed2a2e3daaf5f5c5b19","cost":"702400","facility":"Ring Defense Battery","facility_id":"c27a91eb652dea5b11f31bb98d574e6b","item_id":"ferrous_slug_case","materials":"[{\"item_id\":\"armor_plate\",\"quantity\":500}]","quantity":"100","upgraded_by":"8d09df228da85904ba65e4e07e71e02f"}`,
			[]Entry{{Account: AccountTreasury, Bucket: BucketCapexFacilities, Counterparty: CounterpartyExternal, Amount: -702400}},
			[]Output{{Kind: KindBuildMaterial, ItemID: "armor_plate", Units: 500}}, true},
		{"ship bought", "ship.bought_listing",
			`{"price":"38826","seller":"[Empire Treasury: Solarian Confederacy]","ship_class":"theorem","ship_id":"2e251dfd8ac0673f9ab107390e057962"}`,
			[]Entry{ext(BucketCapexShips, -38826)}, nil, true},
		{"ship commissioned from wallet", "ship.commissioned",
			`{"bare_hull":"true","commission_id":"ecf78130ffc80cf00fae760e0211ab18","cost":"720634","credits_left":"55658","mobile_base_faction_id":"","provide_materials":"true","sales_tax":"402","ship_class":"harmonic","source_missing_materials":"false"}`,
			[]Entry{ext(BucketCapexShips, -720634), ext(BucketTaxSales, -402)}, nil, true},
		{"ship commissioned by faction", "ship.commissioned",
			`{"bare_hull":"false","commission_id":"74fcfed70302777e913fae2f4b79f86b","funded_by":"e727c0e918d994c72db2978fe5b18edc","labor":"1000","royalty":"882","ship_class":"congregation"}`,
			[]Entry{{Account: AccountTreasury, Bucket: BucketCapexShips, Counterparty: CounterpartyExternal, FactionID: "e727c0e918d994c72db2978fe5b18edc", Amount: -1882}}, nil, true},
		{"gift sent to own agent", "trading.gift_sent",
			`{"credits":"100000","message":"PD battery L3 upgrade 2","recipient":"Dexter Calloway","sender":"Filbert Marsh"}`,
			[]Entry{{Account: AccountWallet, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: tFriendFac, Amount: -100000}}, nil, true},
		{"gift sent items only", "trading.gift_sent",
			`{"item_id":"carbon_ore","quantity":"87","recipient":"u_mother_trucker_102","sender":"marketbot_treasure_cache","source":"storage"}`,
			nil, nil, true},
		{"gift received from own agent", "trading.gift_received",
			`{"credits":"50000","recipient":"superuser","sender":"Dexter Calloway"}`,
			[]Entry{{Account: AccountWallet, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: tFriendFac, Amount: 50000}}, nil, true},
		{"gift received from outsider", "trading.gift_received",
			`{"credits":"50000","recipient":"superuser","sender":"the_banker"}`,
			[]Entry{ext(BucketOtherIncome, 50000)}, nil, true},
		{"faction deposit credits", "faction.deposit",
			`{"base_id":"thane_keep_station","credits":"341","faction_id":"10f7b3f724fc29a7981dfb1dfdbf02f5"}`,
			[]Entry{
				{Account: AccountWallet, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: "10f7b3f724fc29a7981dfb1dfdbf02f5", Amount: -341},
				{Account: AccountTreasury, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionG, FactionID: "10f7b3f724fc29a7981dfb1dfdbf02f5", Amount: 341},
			}, nil, true},
		{"faction deposit items", "faction.deposit",
			`{"base_id":"c976fa7df53c87f9616165d7d411b41a","faction_id":"e727c0e918d994c72db2978fe5b18edc","item_id":"nickel_ore","quantity":"5"}`,
			nil, []Output{{Kind: KindDeposited, ItemID: "nickel_ore", Units: 5}}, true},
		{"mining yield", "mining.yield",
			`{"poi_name":"Void Gate Mineral Fields","quantity":"1","resource_id":"carbon_ore","resource_name":"Carbon Ore","system_id":"void_gate","system_name":"Void Gate","ticks":"1"}`,
			nil, []Output{{Kind: KindMined, ItemID: "carbon_ore", Units: 1}}, true},
		{"drone deposit", "drone.deposited",
			`{"base_id":"voss_redoubt_station","drone_id":"005f0d4373ceb223fcc05fffeac133d8","item_id":"adamantite_ore","quantity":"25"}`,
			nil, []Output{{Kind: KindDroneMined, ItemID: "adamantite_ore", Units: 25}}, true},
		{"daily balance", "session.daily_balance",
			`{"balance":"4923156","date":"2026-12-28"}`,
			nil, nil, true},
		{"weekly statement", "tax.weekly_statement",
			`{"statement":"{\"total_paid\":30}"}`,
			nil, nil, true},
		{"unknown money event", "test.unruled_event",
			`{"amount":"7150","base_id":"alpha_centauri_colonial_station","debt_remaining":"0"}`,
			[]Entry{{Bucket: BucketUnclassified, Counterparty: CounterpartyUnknown}}, nil, false},
		{"unknown event without money", "exploration.system_discovered",
			`{"exploration_xp":"5","from_system":"navi","system_id":"summervale","system_name":"Summervale"}`,
			nil, nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			classifyCase(t, ev(t, c.typ, c.data), c.entries, c.out, c.recognised)
		})
	}
}

func TestClassifyRefuelAtEmpireStation(t *testing.T) {
	e := ev(t, "ship.refuel", `{"base_id":"treasure_cache_trading_post","empire":"nebula","market_cost":"31","tax_amount":"32","total_cost":"63"}`)
	classifyCase(t, e, []Entry{ext(BucketTaxFuel, -32), ext(BucketFuel, -31)}, nil, true)
}

func TestClassifyRefuelAtOwnStation(t *testing.T) {
	e := ev(t, "ship.refuel", `{"ally_fuel":"0","base_id":"`+tOwnBase+`","empire":"","faction_fuel":"0","fuel":"18","market_cost":"34","reserve_subsidy":"0","tax_amount":"0","total_cost":"34"}`)
	classifyCase(t, e, []Entry{
		{Account: AccountWallet, Bucket: BucketFuel, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionF, Amount: -34},
		{Account: AccountTreasury, Bucket: BucketStationIncome, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionG, FactionID: tFactionF, Amount: 34},
	}, nil, true)
}

func TestClassifyStationRevenueBooksNothing(t *testing.T) {
	e := ev(t, "faction.station_revenue", `{"amount":"665","base_id":"784309214f105860a16a0c100a70eb14","payer":"JohhnyCab","payer_id":"cbd9e049cad7661e3c43efc80201bc7d","reason":"refuel"}`)
	entries, out, rec := Classify(e, testWorld())
	if len(entries) != 0 || len(out) != 0 || !rec {
		t.Fatalf("got entries %+v out %+v recognised %v; want none, none, true", entries, out, rec)
	}
}

func TestClassifyRepairNotDoubleCounted(t *testing.T) {
	repair := ev(t, "ship.repair", `{"cost":"225","hull_repaired":"45","source":"station"}`)
	fee := ev(t, "credits.service_fee", `{"amount":"225","base_id":"gold_run_extraction_hub","reason":"repair"}`)
	var total float64
	for _, e := range []Event{repair, fee} {
		entries, _, rec := Classify(e, testWorld())
		if !rec {
			t.Errorf("%s not recognised", e.Type)
		}
		for _, en := range entries {
			total += en.Amount
		}
	}
	classifyCase(t, repair, []Entry{ext(BucketRepairs, -225)}, nil, true)
	classifyCase(t, fee, nil, nil, true)
	if total != -225 {
		t.Errorf("repair + fee total = %v, want -225", total)
	}
}

func TestClassifyGiftToOutsider(t *testing.T) {
	e := ev(t, "trading.gift_sent", `{"credits":"1000","message":"rescue fuel reimbursement","recipient":"shipside_assist_haven","sender":"Samuel Hargrove"}`)
	classifyCase(t, e, []Entry{ext(BucketOtherCost, -1000)}, nil, true)
}

func TestClassifyFormerlyUnruledEvents(t *testing.T) {
	for _, c := range []struct {
		typ, data string
		want      []Entry
	}{
		{"trading.sell_order_created", `{"item_id":"iron_ore","listing_fee":"125","price":"1","quantity":"25000"}`, []Entry{ext(BucketServiceFees, -125)}},
		{"trading.sell_order_created", `{"item_id":"iron_ore","listing_fee":"0","price":"1","quantity":"25000"}`, nil},
		{"salvage.wreck_sold", `{"credits":"4731","ship_class":"underwriter"}`, []Entry{ext(BucketOtherIncome, 4731)}},
		{"ship.listing_sold", `{"buyer":"x","price":"25000"}`, []Entry{ext(BucketOtherIncome, 25000)}},
		{"mission.fixer_repayment", `{"amount":"7150","debt_remaining":"0"}`, []Entry{ext(BucketOtherCost, -7150)}},
		{"other.facility_restored", `{"cost":"946","facility":"Crew Bunk"}`, []Entry{ext(BucketRepairs, -946)}},
		{"faction.mission_escrowed", `{"credits":"100"}`, []Entry{{Account: AccountTreasury, Bucket: BucketOtherCost, Counterparty: CounterpartyExternal, Amount: -100}}},
		{"migration.retired_property_refund", `{"credits":"490000"}`, []Entry{ext(BucketOtherIncome, 490000)}},
		{"faction.gate_site_fee", `{"base_id":"b","credits":"1532729"}`, []Entry{ext(BucketCapexFacilities, -1532729)}},
		{"faction.gate_site_founded", `{"fee":"2500000","treasury_paid":"967271"}`,
			[]Entry{{Account: AccountTreasury, Bucket: BucketCapexFacilities, Counterparty: CounterpartyExternal, Amount: -967271}}},
		{"ship.treat_personnel", `{"credits":"11088","crew":"112"}`, []Entry{ext(BucketRepairs, -11088)}},
		{"trading.offer_received", `{"credits":"0","note":"x"}`, nil},
		{"combat.station_fire", `{"amount":"1","hit":"false"}`, nil},
	} {
		classifyCase(t, ev(t, c.typ, c.data), c.want, nil, true)
	}
}

func TestClassifyUnknownMoneyEvent(t *testing.T) {
	e := ev(t, "test.unruled_event", `{"amount":"2100","base_id":"treasure_cache_trading_post","debt_remaining":"0"}`)
	classifyCase(t, e, []Entry{{Bucket: BucketUnclassified, Counterparty: CounterpartyUnknown, Amount: 0}}, nil, false)
}

func TestClassifyBadAmount(t *testing.T) {
	e := ev(t, "trading.exchange_fill", `{"total":"abc","role":"seller"}`)
	classifyCase(t, e, nil, nil, true) // an unparseable amount is 0, and a zero entry is not emitted
}

func TestClassifyBadMaterials(t *testing.T) {
	e := ev(t, "faction.facility_built", `{"cost":"100","materials":"not json"}`)
	classifyCase(t, e, []Entry{{Account: AccountTreasury, Bucket: BucketCapexFacilities, Counterparty: CounterpartyExternal, Amount: -100}}, nil, true)
}

// Before 2026-12-23 a multi-fill buy repeated the order's sales_tax on every
// fill (payloads from player b5c93aa7 at 2026-12-22T00:58:57Z). Classify books
// each fill's tax; the fills share one SalesTaxOrderKey so the roll keeps one.
func TestClassifyRepeatedSalesTaxSharesOrderKey(t *testing.T) {
	fills := []string{
		`{"base_id":"grand_exchange_station","item_id":"weapon_core","price":"381","quantity":"39","role":"buyer","sales_tax":"171","source":"spot","total":"14859"}`,
		`{"base_id":"grand_exchange_station","item_id":"weapon_core","price":"381","quantity":"1","role":"buyer","sales_tax":"171","source":"spot","total":"381"}`,
		`{"base_id":"grand_exchange_station","item_id":"weapon_core","price":"381","quantity":"5","role":"buyer","sales_tax":"171","source":"spot","total":"1905"}`,
	}
	keys := map[string]bool{}
	for _, f := range fills {
		e := ev(t, "trading.exchange_fill", f)
		entries, _, _ := Classify(e, testWorld())
		if len(entries) != 2 || entries[1] != ext(BucketTaxSales, -171) {
			t.Errorf("entries %+v, want purchases + tax_sales -171", entries)
		}
		k, ok := SalesTaxOrderKey(e)
		if !ok {
			t.Fatalf("no key for %s", f)
		}
		keys[k] = true
	}
	if len(keys) != 1 {
		t.Errorf("got %d order keys, want 1: %v", len(keys), keys)
	}

	other := ev(t, "trading.exchange_fill", `{"base_id":"grand_exchange_station","item_id":"weapon_core","price":"381","quantity":"6","role":"buyer","sales_tax":"114","source":"spot","total":"2286"}`)
	if k, _ := SalesTaxOrderKey(other); keys[k] {
		t.Errorf("a different order shares key %q", k)
	}
	for _, d := range []string{
		`{"item_id":"weapon_core","role":"buyer","sales_tax":"0","total":"381"}`,
		`{"item_id":"weapon_core","role":"seller","total":"381"}`,
	} {
		if _, ok := SalesTaxOrderKey(ev(t, "trading.exchange_fill", d)); ok {
			t.Errorf("key for untaxed fill %s", d)
		}
	}
	if _, ok := SalesTaxOrderKey(ev(t, "ship.commissioned", `{"cost":"100","sales_tax":"5"}`)); ok {
		t.Error("key for a non-fill event")
	}
}

// trader-1, 2026-12-21: wallet residual -166,807 without the fine, -4,681 with it.
func TestClassifyCustomsSeizure(t *testing.T) {
	e := ev(t, "combat.customs_seizure", `{"base_id":"the_experiment_research_station","contraband_value":"81063","credits":"162126","empire_id":"voidborn","fine_assessed":"162126","items":"[{\"contraband\":true,\"item_id\":\"ghost_rounds\",\"quantity\":1,\"value\":65084},{\"contraband\":true,\"item_id\":\"nerve_burn\",\"quantity\":1,\"value\":15979}]","officer_name":"[CUSTOMS] Collective Transit - Experiment Aperture","seized_items":"[\"1x Ghost Rounds\",\"1x Nerve Burn\"]","system_id":"the_experiment","total_value":"81063"}`)
	classifyCase(t, e, []Entry{ext(BucketOtherCost, -162126)}, nil, true)
}

// Fixer advances, settlements and reclaims move the fixer debt, not cash:
// engineer-1 took 71,144 of advances on 2026-12-26 with a wallet residual of +1,000.
func TestClassifyFixerDebtEventsNoCash(t *testing.T) {
	for _, e := range []Event{
		ev(t, "mission.fixer_cargo_advanced", `{"amount":"776","items":"{\"hot_cell\":8}","mission_id":"smuggling_courier_claim_f3d6eb7daa2096e6c2ad69bfef4811f0"}`),
		ev(t, "mission.fixer_settlement", `{"allowance":"10000","amount":"0","debt":"2100","mission_id":"smuggling_courier_claim_f3d6eb7daa2096e6c2ad69bfef4811f0"}`),
		ev(t, "mission.fixer_cargo_reclaimed", `{"amount":"1265","base_id":"treasure_cache_trading_post","debt":"6541","items":"{}","mission_id":"smuggling_courier_claim_a75a3fa896570057b7f8442d08aa47be"}`),
	} {
		classifyCase(t, e, nil, nil, true)
	}
}

// fighter-9 (Hunter Hayes) 2026-12-23: 168 self-paid refuels of ~34 at a player
// station, no ship.refuel logged, wallet residual -5,736 against 5,702 of them.
func TestClassifyStationRevenuePaidBySelf(t *testing.T) {
	refuel := ev(t, "faction.station_revenue", `{"amount":"34","base_id":"59b102279f508c17831e557d3df6ad88","payer":"Hunter Hayes","payer_id":"`+tPayer+`","reason":"refuel"}`)
	classifyCase(t, refuel, []Entry{ext(BucketFuel, -34)}, nil, true)

	toll := ev(t, "faction.station_revenue", `{"amount":"200","base_id":"c4d82c6e3075aca98e20c990bfa5c615","payer_id":"`+tPayer+`","reason":"gate toll"}`)
	classifyCase(t, toll, []Entry{ext(BucketServiceFees, -200)}, nil, true)

	own := ev(t, "faction.station_revenue", `{"amount":"34","base_id":"`+tOwnBase+`","payer_id":"`+tPayer+`","reason":"refuel"}`)
	classifyCase(t, own, []Entry{
		{Account: AccountWallet, Bucket: BucketFuel, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionF, Amount: -34},
		{Account: AccountTreasury, Bucket: BucketStationIncome, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionG, FactionID: tFactionF, Amount: 34},
	}, nil, true)
}

// faction.withdraw with credits mirrors the deposit with the signs reversed
// (825388df 2026-12-04, one of the 13 credit withdrawals logged). Item
// withdrawals carry no cash.
func TestClassifyFactionWithdraw(t *testing.T) {
	const fac = "10f7b3f724fc29a7981dfb1dfdbf02f5"
	classifyCase(t, ev(t, "faction.withdraw", `{"base_id":"grand_exchange_station","credits":"5000","faction_id":"`+fac+`"}`),
		[]Entry{
			{Account: AccountWallet, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: fac, Amount: 5000},
			{Account: AccountTreasury, Bucket: BucketTransfer, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionG, FactionID: fac, Amount: -5000},
		}, nil, true)
	classifyCase(t, ev(t, "faction.withdraw",
		`{"base_id":"c976fa7df53c87f9616165d7d411b41a","faction_id":"e727c0e918d994c72db2978fe5b18edc","item_id":"steel_plate","quantity":"200"}`),
		nil, nil, true)
}

// Zero-amount entries are not emitted; production is.
func TestClassifyDropsZeroEntries(t *testing.T) {
	e := ev(t, "crafting.completed", `{"recipe_id":"purify_argon","refunded_credits":"0","runs":"7","storage":"station"}`)
	got, out, rec := Classify(e, testWorld())
	if !rec || len(got) != 0 || len(out) != 1 {
		t.Fatalf("entries %+v, outputs %+v, recognised %v; want no entries and one output", got, out, rec)
	}
	got, _, _ = Classify(ev(t, "trading.exchange_fill", `{"role":"buyer","total":"100","sales_tax":"0"}`), testWorld())
	if len(got) != 1 {
		t.Fatalf("buyer fill entries = %+v, want the purchase alone", got)
	}
}

func TestMarkInternalFill(t *testing.T) {
	entries := []Entry{ext(BucketPurchases, -100), ext(BucketTaxSales, -7)}
	got := MarkInternalFill(entries, tFactionF)
	want := []Entry{
		{Account: AccountWallet, Bucket: BucketPurchases, Counterparty: CounterpartyInternal, CounterpartyFaction: tFactionF, Amount: -100},
		ext(BucketTaxSales, -7),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
