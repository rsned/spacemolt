-- Agent asset + capability ledger. Keyed on the server's stable hex player_id.
-- Tables mirror the wire shapes: maps become narrow tables, structs become wide
-- ones, so a new skill or faction is a new ROW and needs no migration.
--
-- No foreign keys to the item/ship catalogs on purpose: the legacy agent_ships
-- table declares FOREIGN KEY(class_id) REFERENCES ships(id) and 96% of observed
-- class_id values do not resolve (prospector/prospect, excavator/excavation).
-- Store class_id verbatim and resolve at read time so a mismatch is visible
-- rather than fatal.

CREATE TABLE IF NOT EXISTS agents (
    player_id  TEXT PRIMARY KEY,
    agent_id   TEXT NOT NULL DEFAULT '',
    username   TEXT NOT NULL DEFAULT '',
    first_seen TEXT NOT NULL DEFAULT '',
    last_seen  TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_agents_agent_id ON agents(agent_id);

-- captured_at is PER TABLE, not per agent. The sources refresh on different
-- cadences (carrier profile is two free queries; a storage sweep is N calls),
-- and one agent-level timestamp would make a 20-minute-old skill level and a
-- 6-day-old holding indistinguishable.
-- STATION IDS ARE DUAL-NAMED. Every station can appear under a base id or a
-- poi id, and for 15 of them the two differ: the five empire capitals
-- (confederacy_central_command = sol_central, central_nexus = the_core,
-- frontier_station = mobile_capital, grand_exchange_station = grand_exchange,
-- crimson_war_citadel = war_citadel) are legacy names the server kept live and
-- uses interchangeably, the seven pirate strongholds carry a mechanical
-- "_station" suffix, and three player bases are hex-id pairs.
--
-- This table stores BOTH forms: home_base and docked_at_base are base ids,
-- current_poi is a poi id. agent_hulls.location_base_id is a base id.
--
-- So any reader joining these columns against pois.id silently drops all five
-- capitals and all seven pirate strongholds. There are no FKs here by design,
-- so nothing will error -- it will just under-report. The authoritative map is
-- bases(id, poi_id) in spacemolt-knowledge.db; resolve through it rather than
-- stripping "_station", which only covers the pirate cases and none of the
-- genuine renames. Verified against databot 2026-08-01.
CREATE TABLE IF NOT EXISTS agent_profile (
    player_id      TEXT PRIMARY KEY,
    username       TEXT NOT NULL DEFAULT '',
    empire         TEXT NOT NULL DEFAULT '',
    credits        REAL NOT NULL DEFAULT 0,
    home_base      TEXT NOT NULL DEFAULT '',
    docked_at_base TEXT NOT NULL DEFAULT '',
    current_system TEXT NOT NULL DEFAULT '',
    current_poi    TEXT NOT NULL DEFAULT '',
    active_ship_id TEXT NOT NULL DEFAULT '',
    faction_id     TEXT NOT NULL DEFAULT '',
    faction_rank   TEXT NOT NULL DEFAULT '',
    experience     INTEGER NOT NULL DEFAULT 0,
    captured_at    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_agent_profile_faction ON agent_profile(faction_id);

CREATE TABLE IF NOT EXISTS agent_skills (
    player_id   TEXT NOT NULL,
    skill       TEXT NOT NULL,
    level       INTEGER NOT NULL DEFAULT 0,
    xp          REAL NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, skill)
);
CREATE INDEX IF NOT EXISTS idx_agent_skills_skill ON agent_skills(skill, level);

-- baseline is the load-bearing column, not reputation: reputation floats above
-- baseline from missions and decays back toward it when idle, so baseline is
-- what makes an unlock permanent (an_introduction raises the pirate baseline
-- from -30 to 10, which is what makes stronghold docking stick).
CREATE TABLE IF NOT EXISTS agent_standings (
    player_id          TEXT NOT NULL,
    faction            TEXT NOT NULL,
    reputation         INTEGER NOT NULL DEFAULT 0,
    baseline           INTEGER NOT NULL DEFAULT 0,
    outstanding_bounty INTEGER NOT NULL DEFAULT 0,
    jailed_until       TEXT NOT NULL DEFAULT '',
    captured_at        TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, faction)
);
CREATE INDEX IF NOT EXISTS idx_agent_standings_faction ON agent_standings(faction, baseline);

-- NO foreign key on class_id: see the header note. Also no agent_storage_ships
-- table — list_ships already reports every owned hull AND its location, and
-- OwnedShip is a strict superset of StorageShip, so view_storage's ships array
-- is a cross-check rather than a second source.
CREATE TABLE IF NOT EXISTS agent_hulls (
    player_id        TEXT NOT NULL,
    ship_id          TEXT NOT NULL,
    class_id         TEXT NOT NULL DEFAULT '',
    class_name       TEXT NOT NULL DEFAULT '',
    is_active        INTEGER NOT NULL DEFAULT 0,
    hull_current     INTEGER NOT NULL DEFAULT 0,
    hull_max         INTEGER NOT NULL DEFAULT 0,
    hull_raw         TEXT NOT NULL DEFAULT '',
    fuel_current     INTEGER NOT NULL DEFAULT 0,
    fuel_max         INTEGER NOT NULL DEFAULT 0,
    fuel_raw         TEXT NOT NULL DEFAULT '',
    cargo_used       INTEGER NOT NULL DEFAULT 0,
    location         TEXT NOT NULL DEFAULT '',
    location_base_id TEXT NOT NULL DEFAULT '',
    modules          INTEGER NOT NULL DEFAULT 0,
    listing_id       TEXT NOT NULL DEFAULT '',
    listing_price    INTEGER NOT NULL DEFAULT 0,
    listing_base_id  TEXT NOT NULL DEFAULT '',
    captured_at      TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, ship_id)
);
CREATE INDEX IF NOT EXISTS idx_agent_hulls_base ON agent_hulls(location_base_id);
CREATE INDEX IF NOT EXISTS idx_agent_hulls_class ON agent_hulls(class_id);

-- CarrierProfile + CarrierCapacity + CarrierTierProgress flattened into one
-- row. The remaining_* columns are what make "who is still in probation and
-- how far off are they" a query instead of a worker-log sweep.
CREATE TABLE IF NOT EXISTS agent_carrier (
    player_id                       TEXT PRIMARY KEY,
    tier                            TEXT NOT NULL DEFAULT '',
    successful_deliveries           INTEGER NOT NULL DEFAULT 0,
    delivered_value                 INTEGER NOT NULL DEFAULT 0,
    priority_deliveries             INTEGER NOT NULL DEFAULT 0,
    returns                         INTEGER NOT NULL DEFAULT 0,
    breaches                        INTEGER NOT NULL DEFAULT 0,
    defaults                        INTEGER NOT NULL DEFAULT 0,
    active_contracts                INTEGER NOT NULL DEFAULT 0,
    active_liability                INTEGER NOT NULL DEFAULT 0,
    outstanding_debt                INTEGER NOT NULL DEFAULT 0,
    debt_blocks_acceptance          INTEGER NOT NULL DEFAULT 0,
    next_tier                       TEXT NOT NULL DEFAULT '',
    at_maximum_tier                 INTEGER NOT NULL DEFAULT 0,
    required_successful_deliveries  INTEGER NOT NULL DEFAULT 0,
    remaining_successful_deliveries INTEGER NOT NULL DEFAULT 0,
    required_delivered_value        INTEGER NOT NULL DEFAULT 0,
    remaining_delivered_value       INTEGER NOT NULL DEFAULT 0,
    active_contract_limit           INTEGER NOT NULL DEFAULT 0,
    active_contracts_unlimited      INTEGER NOT NULL DEFAULT 0,
    aggregate_liability_limit       INTEGER NOT NULL DEFAULT 0,
    remaining_aggregate_liability   INTEGER NOT NULL DEFAULT 0,
    single_package_liability_limit  INTEGER NOT NULL DEFAULT 0,
    liability_unlimited             INTEGER NOT NULL DEFAULT 0,
    captured_at                     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_agent_carrier_tier ON agent_carrier(tier);

-- Derived, never hand-written: materialised by pkg/assets rules on every
-- capture. A TABLE rather than a SQL view because the rules live in Go;
-- expressing them in SQL too would fork the definitions and let them drift.
--
-- This is a SCREENING FILTER, not a promise. The workers' own gates
-- (buildMissionCandidate, freightCandidate, haulGate) are per-pass and
-- live-priced and remain authoritative at accept time.
CREATE TABLE IF NOT EXISTS agent_capability (
    player_id       TEXT NOT NULL,
    capability      TEXT NOT NULL,
    eligible        INTEGER NOT NULL DEFAULT 0,
    blocking_reason TEXT NOT NULL DEFAULT '',
    as_of           TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, capability)
);
CREATE INDEX IF NOT EXISTS idx_agent_capability_lookup ON agent_capability(capability, eligible);

-- Per-base storage holdings. base_id is the WIRE value (base-id form, e.g.
-- confederacy_central_command), never normalised at write time: keeping it
-- verbatim is what lets a capture be diffed field-for-field against the raw
-- frame. Readers resolve through assets.BaseResolver -- see the dual-named
-- station note above agent_profile.
--
-- Discovered from view_storage's prose hint, which enumerates every base
-- holding items and is AGENT-GLOBAL: one call from anywhere returns the full
-- list, even when queried against a base with no holdings.
CREATE TABLE IF NOT EXISTS agent_storage (
    player_id   TEXT NOT NULL,
    base_id     TEXT NOT NULL,
    credits     INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, base_id)
);
CREATE INDEX IF NOT EXISTS idx_agent_storage_base ON agent_storage(base_id);

-- quantity is REAL, not INTEGER. CargoItem.Quantity is float64 on the wire and
-- bill_of_materials already made the INTEGER mistake, where an INTEGER column
-- silently ceils fractional quantities.
CREATE TABLE IF NOT EXISTS agent_storage_items (
    player_id   TEXT NOT NULL,
    base_id     TEXT NOT NULL,
    item_id     TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    quantity    REAL NOT NULL DEFAULT 0,
    size        INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, base_id, item_id)
);
CREATE INDEX IF NOT EXISTS idx_agent_storage_items_item ON agent_storage_items(item_id);

-- Storage history: every capture_storage pass appends its full picture, so
-- holdings can be diffed over time (drone mining rates per station; see
-- cmd/tools/drone-rates). One storage_history_snapshots row per pass marks
-- that the agent was observed at captured_at, so an item ABSENT from that pass
-- reads as 0 rather than unknown. Append-only; quantity is REAL as above.
CREATE TABLE IF NOT EXISTS storage_history_snapshots (
    player_id   TEXT NOT NULL,
    captured_at TEXT NOT NULL,
    PRIMARY KEY (player_id, captured_at)
);
CREATE TABLE IF NOT EXISTS storage_history (
    player_id   TEXT NOT NULL,
    base_id     TEXT NOT NULL,
    item_id     TEXT NOT NULL,
    quantity    REAL NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL,
    PRIMARY KEY (player_id, base_id, item_id, captured_at)
);
CREATE INDEX IF NOT EXISTS idx_storage_history_time ON storage_history(captured_at);

-- Faction assets get their OWN tables rather than a holder_type discriminator
-- on the agent ones: player_id and faction_id are different id spaces, faction
-- storage carries fuel-bunker columns agents do not have, and no reader can
-- forget a WHERE holder_type filter that does not exist.
CREATE TABLE IF NOT EXISTS faction_profile (
    faction_id   TEXT PRIMARY KEY,
    name         TEXT NOT NULL DEFAULT '',
    tag          TEXT NOT NULL DEFAULT '',
    leader_id    TEXT NOT NULL DEFAULT '',
    treasury     INTEGER NOT NULL DEFAULT 0,
    member_count INTEGER NOT NULL DEFAULT 0,
    owned_bases  INTEGER NOT NULL DEFAULT 0,
    captured_at  TEXT NOT NULL DEFAULT ''
);

-- fuel_reserve/fuel_capacity are the faction's bunker at that base. They ride
-- the view_faction_storage response, so they are columns here rather than a
-- separate faction_fuel_bunkers table.
CREATE TABLE IF NOT EXISTS faction_storage (
    faction_id    TEXT NOT NULL,
    base_id       TEXT NOT NULL,
    credits       INTEGER NOT NULL DEFAULT 0,
    fuel_reserve  INTEGER NOT NULL DEFAULT 0,
    fuel_capacity INTEGER NOT NULL DEFAULT 0,
    captured_at   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (faction_id, base_id)
);
CREATE INDEX IF NOT EXISTS idx_faction_storage_base ON faction_storage(base_id);

CREATE TABLE IF NOT EXISTS faction_storage_items (
    faction_id  TEXT NOT NULL,
    base_id     TEXT NOT NULL,
    item_id     TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    quantity    REAL NOT NULL DEFAULT 0,
    size        INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (faction_id, base_id, item_id)
);
CREATE INDEX IF NOT EXISTS idx_faction_storage_items_item ON faction_storage_items(item_id);

-- What each named storage extension ("bucket") at a base holds. Kept apart
-- from faction_storage_items, which is main storage only: a station whose
-- upkeep is pointed at a bucket burns the bucket and nothing else. Replaced
-- with the rest of the faction's storage on every capture.
CREATE TABLE IF NOT EXISTS faction_bucket_items (
    faction_id  TEXT NOT NULL,
    base_id     TEXT NOT NULL,
    bucket_id   TEXT NOT NULL,
    bucket_name TEXT NOT NULL DEFAULT '',
    item_id     TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    quantity    REAL NOT NULL DEFAULT 0,
    size        INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (faction_id, base_id, bucket_id, item_id)
);
CREATE INDEX IF NOT EXISTS idx_faction_bucket_items_base ON faction_bucket_items(base_id, bucket_id);

-- Lifetime death and loss counters, straight off get_status. APPEND-ON-CHANGE:
-- a row is written only when a counter differs from the agent's latest row, so
-- the table is a series of events rather than one hourly row per agent.
--
-- This is deliberately NOT the replaceSet pattern the other asset tables use.
-- agent_hulls deletes and reinserts, which makes it impossible to tell that a
-- hull ever existed — and a ship loss is exactly the thing we went looking for
-- and could not find. Counters only ever ratchet upward, so appending on change
-- is both cheap and the whole point.
CREATE TABLE IF NOT EXISTS agent_stats (
    player_id                  TEXT NOT NULL,
    captured_at                TEXT NOT NULL,
    ships_lost                 INTEGER NOT NULL DEFAULT 0,
    ships_destroyed            INTEGER NOT NULL DEFAULT 0,
    deaths_by_pirate           INTEGER NOT NULL DEFAULT 0,
    deaths_by_player           INTEGER NOT NULL DEFAULT 0,
    deaths_by_self_destruct    INTEGER NOT NULL DEFAULT 0,
    deaths_by_wildlife         INTEGER NOT NULL DEFAULT 0,
    insurance_claims_made      INTEGER NOT NULL DEFAULT 0,
    insurance_payouts_received INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (player_id, captured_at)
);
CREATE INDEX IF NOT EXISTS idx_agent_stats_player ON agent_stats(player_id, captured_at DESC);

-- Server-side action-log events, pulled with get_action_log's since_id cursor.
-- APPEND-ONLY, and the only place a worker's own history survives: the server
-- retains roughly 85 days (measured 2026-08-17) and every other table here is
-- current-state-only, so an event not captured before it ages out is gone.
--
-- This is the forensic record behind a ship loss. combat.ship_destroyed names
-- the cause and system, combat.respawned names the replacement hull, and the
-- trading.* rows immediately before a death are what reconstruct the cargo that
-- went down with it.
--
-- data_json is a flat JSON object of string->string. Each event_type carries its
-- own data shape, so the columns cannot be typed; values are stringified via
-- json.Number to keep large ids and prices exact (see ActionLogFrom).
CREATE TABLE IF NOT EXISTS action_log_events (
    player_id  TEXT    NOT NULL,
    event_id   INTEGER NOT NULL,
    event_type TEXT    NOT NULL,
    category   TEXT    NOT NULL DEFAULT '',
    created_at TEXT    NOT NULL DEFAULT '',
    data_json  TEXT    NOT NULL DEFAULT '{}',
    PRIMARY KEY (player_id, event_id)
);
CREATE INDEX IF NOT EXISTS idx_action_log_events_type ON action_log_events(event_type, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_action_log_events_player ON action_log_events(player_id, created_at DESC);

-- One row per agent: where the since_id walk has reached. Kept in its own table
-- rather than derived from MAX(event_id) because pruning deletes rows, and a
-- fleet whose cheap event types had all aged out would otherwise re-walk the
-- entire log from the beginning.
CREATE TABLE IF NOT EXISTS action_log_cursor (
    player_id     TEXT PRIMARY KEY,
    next_since_id INTEGER NOT NULL DEFAULT 0,
    events_stored INTEGER NOT NULL DEFAULT 0,
    caught_up     INTEGER NOT NULL DEFAULT 0,
    captured_at   TEXT NOT NULL DEFAULT ''
);

-- A faction's action log, pulled with get_action_log's faction_id filter and
-- the same since_id cursor: every member's faction.* events in one stream.
-- APPEND-ONLY and never pruned. It is the only record of the treasury's own
-- spending (faction.maintenance_paid, faction.rent_paid, faction.rent_received)
-- and holds build fees and gate foundings whichever member paid them. Kept
-- apart from action_log_events because the same event also sits in a member's
-- player log; readers of one table must not meet it twice.
CREATE TABLE IF NOT EXISTS faction_log_events (
    faction_id TEXT    NOT NULL,
    event_id   INTEGER NOT NULL,
    event_type TEXT    NOT NULL,
    category   TEXT    NOT NULL DEFAULT '',
    created_at TEXT    NOT NULL DEFAULT '',
    data_json  TEXT    NOT NULL DEFAULT '{}',
    PRIMARY KEY (faction_id, event_id)
);
CREATE INDEX IF NOT EXISTS idx_faction_log_events_time ON faction_log_events(faction_id, created_at);
CREATE INDEX IF NOT EXISTS idx_faction_log_events_type ON faction_log_events(event_type, created_at);

-- One row per faction: where the faction-log walk has reached.
CREATE TABLE IF NOT EXISTS faction_log_cursor (
    faction_id    TEXT PRIMARY KEY,
    next_since_id INTEGER NOT NULL DEFAULT 0,
    events_stored INTEGER NOT NULL DEFAULT 0,
    caught_up     INTEGER NOT NULL DEFAULT 0,
    captured_at   TEXT NOT NULL DEFAULT ''
);

-- One row per agent: the FORWARD-LOOKING tax position from get_tax_estimate.
--
-- The action log records tax after the fact (tax.property_paid / tax.income_paid,
-- with the shortfall becoming an outstanding bounty). This table is the other
-- half: what the NEXT weekly levy will demand, captured before it fires, so an
-- agent that cannot cover it can be topped up instead of bountied.
--
-- Property tax is assessed on SHIP VALUE and by CITIZENSHIP, not by location —
-- a parked, idle hull is taxed exactly like a working one, which is why
-- otherwise-idle bots drain to zero.
CREATE TABLE IF NOT EXISTS agent_tax (
    player_id                TEXT PRIMARY KEY,
    assessed_property_value  INTEGER NOT NULL DEFAULT 0,
    property_tax_total       INTEGER NOT NULL DEFAULT 0,
    income_tax_total         INTEGER NOT NULL DEFAULT 0,
    taxable_income_to_date   INTEGER NOT NULL DEFAULT 0,
    taxable_market_income    INTEGER NOT NULL DEFAULT 0,
    market_sales_to_date     INTEGER NOT NULL DEFAULT 0,
    market_cogs_deducted     INTEGER NOT NULL DEFAULT 0,
    market_loss_carryforward INTEGER NOT NULL DEFAULT 0,
    tax_prepaid              INTEGER NOT NULL DEFAULT 0,
    next_assessment_seconds  INTEGER NOT NULL DEFAULT 0,
    collection_active        INTEGER NOT NULL DEFAULT 0,
    note                     TEXT    NOT NULL DEFAULT '',
    sales_tax_rates          TEXT    NOT NULL DEFAULT '',
    -- v0.605.0. outstanding_bounty_total is debt ALREADY owed, distinct from
    -- the forward-looking *_tax_total columns above: an unpaid assessment
    -- becomes an empire bounty and a bountied pilot is detained. It is also not
    -- purely a tax figure — paying clears that empire's full criminal record.
    outstanding_bounty_total INTEGER NOT NULL DEFAULT 0,
    -- True when the server has stopped assessing a fully inactive character.
    -- Needed to tell "owes nothing" apart from "not being billed".
    inactivity_exempt        INTEGER NOT NULL DEFAULT 0,
    captured_at              TEXT    NOT NULL DEFAULT ''
);

-- Per-empire breakdown behind agent_tax.outstanding_bounty_total. Separate
-- because pay_bounty settles ONE empire at a time, so the per-empire figure is
-- the payable unit. Replace-set like agent_tax_ships: a settled bounty must
-- stop appearing, or we chase debts that are already cleared.
CREATE TABLE IF NOT EXISTS agent_tax_bounties (
    player_id   TEXT    NOT NULL,
    empire      TEXT    NOT NULL,
    bounty      INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, empire)
);

-- Per-ship assessed value behind agent_tax.assessed_property_value. Kept
-- separately because the levy is the sum over hulls, so the lever for cutting it
-- is knowing WHICH hull carries the value.
CREATE TABLE IF NOT EXISTS agent_tax_ships (
    player_id   TEXT    NOT NULL,
    ship_id     TEXT    NOT NULL,
    value       INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, ship_id)
);

-- Citizenship held per agent. Multi-valued: an agent may hold zero or more, and
-- every empire it holds one in assesses income and property tax, so this is the
-- table that says who taxes whom. Distinct from agent_profile.empire, which is
-- the IMMUTABLE origin (birthright gating skills and hulls) and says nothing
-- about tax liability.
CREATE TABLE IF NOT EXISTS agent_citizenship (
    player_id   TEXT NOT NULL,
    empire_id   TEXT NOT NULL,
    granted_at  TEXT NOT NULL DEFAULT '',
    granted_by  TEXT NOT NULL DEFAULT '',
    captured_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, empire_id)
);

-- Citizenship applications and their outcomes. Non-auto-approve empires queue a
-- petition for manual review with no SLA, so the point of this table is the
-- TRANSITION: a row that sits at status='pending' for days is the signal that a
-- review queue is unattended, and decided_at is the only measure of latency we
-- can ever get.
CREATE TABLE IF NOT EXISTS agent_citizenship_petitions (
    petition_id TEXT NOT NULL PRIMARY KEY,
    player_id   TEXT NOT NULL,
    empire_id   TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT '',
    decision    TEXT NOT NULL DEFAULT '',
    fee_paid    INTEGER NOT NULL DEFAULT 0,
    reputation  INTEGER NOT NULL DEFAULT 0,
    credits     INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL DEFAULT '',
    decided_at  TEXT NOT NULL DEFAULT '',
    decided_by  TEXT NOT NULL DEFAULT '',
    first_seen  TEXT NOT NULL DEFAULT '',
    captured_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS agent_citizenship_petitions_player
    ON agent_citizenship_petitions(player_id, status);

-- Per-empire citizenship policy as the server reported it to this agent. The
-- gates (fee/min_balance/min_reputation) and the exclusive flag decide whether a
-- migration is affordable and whether it needs a follow-up renounce, and they
-- are policy that can change under us, so they are captured rather than assumed.
CREATE TABLE IF NOT EXISTS agent_citizenship_policy (
    player_id         TEXT NOT NULL,
    empire_id         TEXT NOT NULL,
    empire_name       TEXT NOT NULL DEFAULT '',
    is_citizen        INTEGER NOT NULL DEFAULT 0,
    has_pending       INTEGER NOT NULL DEFAULT 0,
    open              INTEGER NOT NULL DEFAULT 0,
    exclusive         INTEGER NOT NULL DEFAULT 0,
    auto_approve      INTEGER NOT NULL DEFAULT 0,
    fee               INTEGER NOT NULL DEFAULT 0,
    min_balance       INTEGER NOT NULL DEFAULT 0,
    min_reputation    INTEGER NOT NULL DEFAULT 0,
    your_reputation   INTEGER NOT NULL DEFAULT 0,
    eligible          INTEGER NOT NULL DEFAULT 0,
    ineligible_reason TEXT NOT NULL DEFAULT '',
    captured_at       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, empire_id)
);

-- agent_cargo is the MANIFEST of an agent's active hold, the companion to
-- agent_hulls.cargo_used, which records only the scalar. Without it a hold reads
-- as "301/315" and nothing can say what the 301 units are: 200 starshine sat
-- unseen in explorer-5's hold for ten days while the mission layer insisted it
-- carried none (2026-10-02).
--
-- Keyed by (player_id, ship_id, item_id): an agent owns many hulls and each has
-- its own hold. Rows are replaced per (player, ship), never merged, so a hold
-- that empties reads empty rather than carrying a stale manifest forward.
CREATE TABLE IF NOT EXISTS agent_cargo (
    player_id   TEXT NOT NULL,
    ship_id     TEXT NOT NULL,
    item_id     TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    quantity    REAL NOT NULL DEFAULT 0,
    unit_size   INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (player_id, ship_id, item_id)
);
CREATE INDEX IF NOT EXISTS idx_agent_cargo_item ON agent_cargo(item_id);

-- base_snapshots: one row per capture_base pass of a docked station's get_base
-- (defense, power, life support, fuel, tourism). Append-only history, so
-- tourism_revenue (a lifetime counter) differences into a rate.
CREATE TABLE IF NOT EXISTS base_snapshots (
    base_id             TEXT    NOT NULL,
    agent_id            TEXT    NOT NULL DEFAULT '',
    condition           TEXT    NOT NULL DEFAULT '',
    hull                INTEGER NOT NULL DEFAULT 0,
    max_hull            INTEGER NOT NULL DEFAULT 0,
    shield              INTEGER NOT NULL DEFAULT 0,
    max_shield          INTEGER NOT NULL DEFAULT 0,
    weapon_dps          INTEGER NOT NULL DEFAULT 0,
    weapon_reach        INTEGER NOT NULL DEFAULT 0,
    armor               INTEGER NOT NULL DEFAULT 0,
    satisfaction_pct    INTEGER NOT NULL DEFAULT 0,
    dining_points       INTEGER NOT NULL DEFAULT 0,
    leisure_points      INTEGER NOT NULL DEFAULT 0,
    tourism_revenue     INTEGER NOT NULL DEFAULT 0,
    life_support_supply INTEGER NOT NULL DEFAULT 0,
    life_support_demand INTEGER NOT NULL DEFAULT 0,
    power_supply        INTEGER NOT NULL DEFAULT 0,
    power_draw          INTEGER NOT NULL DEFAULT 0,
    battery_capacity    INTEGER NOT NULL DEFAULT 0,
    battery_stored      INTEGER NOT NULL DEFAULT 0,
    fuel_reserve        INTEGER NOT NULL DEFAULT 0,
    fuel_capacity       INTEGER NOT NULL DEFAULT 0,
    -- station role (v0.748-v0.750): role facility, and raw JSON of
    -- get_base category_modifiers / role_effects ('' when none)
    role                TEXT    NOT NULL DEFAULT '',
    role_tier           INTEGER NOT NULL DEFAULT 0,
    role_facility       TEXT    NOT NULL DEFAULT '',
    category_modifiers  TEXT    NOT NULL DEFAULT '',
    role_effects        TEXT    NOT NULL DEFAULT '',
    -- v0.832.1 get_base degraded_services JSON ('' when none is short)
    degraded_services   TEXT    NOT NULL DEFAULT '',
    captured_at         TEXT    NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_base_snapshots_base ON base_snapshots(base_id, captured_at);

-- facility_snapshots: one row per facility per capture_facilities pass of a
-- docked station's `facility list`. Append-only; a pass shares one captured_at,
-- so the newest pass is "rows at max(captured_at)". maintenance_satisfied is
-- NULL for facilities with no upkeep (offices, production lines).
CREATE TABLE IF NOT EXISTS facility_snapshots (
    base_id               TEXT    NOT NULL,
    agent_id              TEXT    NOT NULL DEFAULT '',
    captured_at           TEXT    NOT NULL,
    facility_id           TEXT    NOT NULL,
    type                  TEXT    NOT NULL DEFAULT '',
    name                  TEXT    NOT NULL DEFAULT '',
    category              TEXT    NOT NULL DEFAULT '',
    recipe                TEXT    NOT NULL DEFAULT '',
    level                 INTEGER NOT NULL DEFAULT 0,
    maintenance_satisfied INTEGER,
    maintenance_level     INTEGER NOT NULL DEFAULT 0,
    queued_runs           INTEGER NOT NULL DEFAULT 0,
    queued_items          INTEGER NOT NULL DEFAULT 0,
    backlog_ticks         INTEGER NOT NULL DEFAULT 0,
    items_per_hour        REAL    NOT NULL DEFAULT 0,
    upkeep_burn           TEXT    NOT NULL DEFAULT '',  -- JSON {item_id: avg units per 100-tick cycle}
    damaged               INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_facility_snapshots_base ON facility_snapshots(base_id, captured_at);

-- station_info_snapshots: one row per capture_station_info pass (`station
-- info` at one of our stations): access, fees, contraband and gate config.
-- raw keeps the whole reply. Like base/facility snapshots it is pruned to
-- StationVitalsTTL per station on every capture. gate_* columns are filled
-- only at a jump-gate end (v0.833.0 closed_reason + partner_upkeep);
-- *_upkeep_short are JSON {item_id: units per cycle}, '' when nothing is short.
CREATE TABLE IF NOT EXISTS station_info_snapshots (
    base_id               TEXT    NOT NULL,
    agent_id              TEXT    NOT NULL DEFAULT '',
    captured_at           TEXT    NOT NULL,
    name                  TEXT    NOT NULL DEFAULT '',
    public_access         INTEGER NOT NULL DEFAULT 0,
    build_access          TEXT    NOT NULL DEFAULT '',
    market_fee_bps        INTEGER NOT NULL DEFAULT 0,
    refuel_price_each     INTEGER NOT NULL DEFAULT 0,
    repair_price_per_hull INTEGER NOT NULL DEFAULT 0,
    raw                   TEXT    NOT NULL DEFAULT '',
    gate_online           INTEGER NOT NULL DEFAULT 0,
    gate_closed_reason    TEXT    NOT NULL DEFAULT '',
    gate_cycles_covered   INTEGER NOT NULL DEFAULT 0,
    gate_upkeep_short     TEXT    NOT NULL DEFAULT '',
    partner_cycles_covered INTEGER NOT NULL DEFAULT 0,
    partner_upkeep_short  TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_station_info_snapshots_base ON station_info_snapshots(base_id, captured_at);

-- station_passenger_snapshots: one row per capture_station_passengers pass
-- (list_station_passengers at the docked station): queue, lounge and fare state.
CREATE TABLE IF NOT EXISTS station_passenger_snapshots (
    base_id           TEXT    NOT NULL,
    agent_id          TEXT    NOT NULL DEFAULT '',
    captured_at       TEXT    NOT NULL,
    waiting           INTEGER NOT NULL DEFAULT 0,
    lounge_occupancy  INTEGER NOT NULL DEFAULT 0,
    lounge_capacity   INTEGER NOT NULL DEFAULT 0,
    demand_level      TEXT    NOT NULL DEFAULT '',
    fare_surge        REAL    NOT NULL DEFAULT 0,
    market_conditions TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_station_passenger_snapshots_base ON station_passenger_snapshots(base_id, captured_at);
