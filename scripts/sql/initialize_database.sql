-- SpaceMolt Knowledge Base Database Schema
-- SQLite 3 Compatible
--
-- This file is AUTO-GENERATED from the Go migration runner in
-- pkg/knowledge/sqlite_migrations.go. Do not edit by hand — instead add or
-- modify a migration in sqlite_migrations.go and re-run:
--
--   ./scripts/sql/regenerate_initialize_database.sh
--
-- Use this to initialize a fresh database outside the application:
--
--   sqlite3 spacemolt-knowledge.db < scripts/sql/initialize_database.sql
--
-- Migrations applied: 24
-- Last Regenerated: 2026-12-19

-- ============================================================================
-- TABLES
-- ============================================================================

CREATE TABLE "agent_ships" (
    id TEXT PRIMARY KEY,
    owner_id TEXT NOT NULL,
    class_id TEXT NOT NULL,
    name TEXT,
    hull REAL DEFAULT 0,
    max_hull REAL DEFAULT 0,
    shield REAL DEFAULT 0,
    max_shield REAL DEFAULT 0,
    shield_recharge REAL DEFAULT 0,
    armor REAL DEFAULT 0,
    speed REAL DEFAULT 0,
    fuel REAL DEFAULT 0,
    max_fuel REAL DEFAULT 0,
    cargo_used REAL DEFAULT 0,
    cargo_capacity REAL DEFAULT 0,
    cpu_used REAL DEFAULT 0,
    cpu_capacity REAL DEFAULT 0,
    power_used REAL DEFAULT 0,
    power_capacity REAL DEFAULT 0,
    weapon_slots INTEGER DEFAULT 0,
    defense_slots INTEGER DEFAULT 0,
    utility_slots INTEGER DEFAULT 0,
    docked_at_base TEXT,
    last_updated_tick INTEGER DEFAULT 0,
    FOREIGN KEY (owner_id) REFERENCES players(id) ON DELETE CASCADE,
    FOREIGN KEY (class_id) REFERENCES "ships"(id)
);


CREATE TABLE agents (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	role TEXT NOT NULL,
	empire TEXT,
	status TEXT DEFAULT 'active',
	last_updated_tick INTEGER DEFAULT 0
, wallet_credits INTEGER NOT NULL DEFAULT 0, wallet_updated_at TEXT);


CREATE TABLE anomalies (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	type TEXT NOT NULL, -- 'rich_deposit', 'hostile_zone', 'rare_resource', 'empty_station', etc.
	severity TEXT NOT NULL, -- 'info', 'warning', 'critical', 'opportunity'
	system_id TEXT,
	poi_id TEXT,
	description TEXT NOT NULL,
	details TEXT, -- JSON with additional data
	detected_at TEXT NOT NULL,
	detected_by TEXT,
	status TEXT DEFAULT 'active', -- 'active', 'resolved', 'obsolete'
	last_updated_tick INTEGER DEFAULT 0,
	FOREIGN KEY (system_id) REFERENCES systems(id) ON DELETE CASCADE,
	FOREIGN KEY (poi_id) REFERENCES pois(id) ON DELETE CASCADE
);


CREATE TABLE "base_facilities" (
	base_id TEXT NOT NULL,
	facility_name TEXT NOT NULL,
	instance_id TEXT NOT NULL DEFAULT '',
	description TEXT DEFAULT '',
	category TEXT DEFAULT 'unknown',
	level INTEGER DEFAULT 0,
	active BOOLEAN DEFAULT 1,
	maintenance_satisfied BOOLEAN DEFAULT 1,
	service TEXT DEFAULT '',
	recipe_id TEXT DEFAULT '',
	last_updated_tick INTEGER DEFAULT 0,
	PRIMARY KEY (base_id, instance_id),
	FOREIGN KEY (base_id) REFERENCES bases(id) ON DELETE CASCADE
);


CREATE TABLE base_market (
					id TEXT PRIMARY KEY,
					base_id TEXT NOT NULL,
					item_id TEXT NOT NULL,
					price_each REAL NOT NULL,
					quantity INTEGER NOT NULL,
					is_npc BOOLEAN DEFAULT 1,
					last_updated_tick INTEGER DEFAULT 0,
					FOREIGN KEY (base_id) REFERENCES bases(id) ON DELETE CASCADE
				);


CREATE TABLE base_services (
	base_id TEXT NOT NULL,
	service_name TEXT NOT NULL,
	available BOOLEAN DEFAULT 1,
	PRIMARY KEY (base_id, service_name),
	FOREIGN KEY (base_id) REFERENCES bases(id) ON DELETE CASCADE
);


CREATE TABLE bases (
	id TEXT PRIMARY KEY,
	poi_id TEXT NOT NULL,
	name TEXT NOT NULL,
	description TEXT,
	empire TEXT,
	defense_level INTEGER DEFAULT 0,
	has_drones BOOLEAN DEFAULT 0,
	public_access BOOLEAN DEFAULT 1,
	last_updated_tick INTEGER DEFAULT 0, story TEXT DEFAULT '', pirate_rep_required INTEGER DEFAULT 0, condition TEXT DEFAULT '', condition_text TEXT DEFAULT '', satisfaction_pct INTEGER DEFAULT 0, satisfied_count INTEGER DEFAULT 0, total_service_infra INTEGER DEFAULT 0, type TEXT NOT NULL DEFAULT '', wrecked INTEGER NOT NULL DEFAULT 0,
	FOREIGN KEY (poi_id) REFERENCES pois(id) ON DELETE CASCADE
);


CREATE TABLE change_snapshots (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	entity_type TEXT NOT NULL,   -- 'system', 'poi', 'base'
	entity_id TEXT NOT NULL,
	system_id TEXT NOT NULL,
	change_summary TEXT NOT NULL, -- human-readable description of changes
	old_data TEXT NOT NULL,       -- JSON snapshot of previous values
	detected_by TEXT NOT NULL,    -- agent ID that detected the change
	detected_at_tick INTEGER NOT NULL,
	detected_at TEXT NOT NULL
);


CREATE TABLE connection_metrics (
	from_system TEXT NOT NULL,
	to_system TEXT NOT NULL,
	travel_count INTEGER DEFAULT 0,
	avg_fuel_cost REAL,
	avg_travel_time REAL, -- in game ticks
	last_traveled TEXT,
	traveled_by TEXT,
	last_updated_tick INTEGER DEFAULT 0,
	PRIMARY KEY (from_system, to_system),
	FOREIGN KEY (from_system) REFERENCES systems(id) ON DELETE CASCADE,
	FOREIGN KEY (to_system) REFERENCES systems(id) ON DELETE CASCADE
);


CREATE TABLE connections (
	from_system TEXT NOT NULL,
	to_system TEXT NOT NULL,
	last_updated_tick INTEGER DEFAULT 0, distance INTEGER DEFAULT 0,
	PRIMARY KEY (from_system, to_system),
	FOREIGN KEY (from_system) REFERENCES systems(id) ON DELETE CASCADE,
	FOREIGN KEY (to_system) REFERENCES systems(id) ON DELETE CASCADE
);


CREATE TABLE danger_zones (
	system_id TEXT PRIMARY KEY,
	danger_level INTEGER DEFAULT 0, -- 0-10 scale
	hostile_encounters INTEGER DEFAULT 0,
	player_kills INTEGER DEFAULT 0,
	npc_kills INTEGER DEFAULT 0,
	last_incident TEXT,
	last_updated TEXT NOT NULL,
	FOREIGN KEY (system_id) REFERENCES systems(id) ON DELETE CASCADE
);


CREATE TABLE experiences (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	agent_id TEXT NOT NULL,
	time TEXT NOT NULL,
	type TEXT NOT NULL,
	description TEXT NOT NULL,
	outcome TEXT,
	location TEXT,
	last_updated_tick INTEGER DEFAULT 0
);


CREATE TABLE faction_bases (
					faction_id    TEXT NOT NULL,
					base_id       TEXT NOT NULL,
					base_name     TEXT,
					system_id     TEXT,
					system_name   TEXT,
					poi_id        TEXT,
					services_json TEXT,
					captured_utc  TEXT NOT NULL,
					PRIMARY KEY (faction_id, base_id)
				);


CREATE TABLE faction_facilities (
					faction_id    TEXT NOT NULL,
					base_id       TEXT NOT NULL,
					facility_id   TEXT NOT NULL,
					facility_type TEXT,
					category      TEXT,
					level         INTEGER NOT NULL DEFAULT 0,
					status        TEXT,
					recipe_id     TEXT,
					details_json  TEXT,
					captured_utc  TEXT NOT NULL,
					PRIMARY KEY (faction_id, base_id, facility_id)
				);


CREATE TABLE faction_fuel_bunkers (
					faction_id    TEXT NOT NULL,
					base_id       TEXT NOT NULL,
					base_name     TEXT,
					fuel_reserve  INTEGER NOT NULL DEFAULT 0,
					fuel_capacity INTEGER NOT NULL DEFAULT 0,
					captured_utc  TEXT NOT NULL,
					PRIMARY KEY (faction_id, base_id)
				);


CREATE TABLE faction_intel_connections (
					faction_id   TEXT NOT NULL,
					system_id    TEXT NOT NULL,
					to_system_id TEXT NOT NULL,
					distance     INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (faction_id, system_id, to_system_id)
				);


CREATE TABLE faction_intel_mines (
					faction_id   TEXT NOT NULL,
					poi_id       TEXT NOT NULL,
					system_id    TEXT NOT NULL,
					mine_type    TEXT NOT NULL,
					count        INTEGER NOT NULL DEFAULT 0,
					ours         INTEGER NOT NULL DEFAULT 0,
					read_at_tick INTEGER NOT NULL DEFAULT 0,
					captured_utc TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (faction_id, poi_id, mine_type)
				);


CREATE TABLE faction_intel_pois (
					faction_id      TEXT NOT NULL,
					poi_id          TEXT NOT NULL,
					system_id       TEXT NOT NULL,
					name            TEXT NOT NULL DEFAULT '',
					type            TEXT NOT NULL DEFAULT '',
					class           TEXT NOT NULL DEFAULT '',
					description     TEXT NOT NULL DEFAULT '',
					base_id         TEXT NOT NULL DEFAULT '',
					base_name       TEXT NOT NULL DEFAULT '',
					deep_core       INTEGER NOT NULL DEFAULT 0,
					hazard_type     TEXT NOT NULL DEFAULT '',
					hazard_severity INTEGER NOT NULL DEFAULT 0,
					position_x      REAL NOT NULL DEFAULT 0,
					position_y      REAL NOT NULL DEFAULT 0,
					read_at_tick    INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (faction_id, poi_id)
				);


CREATE TABLE faction_intel_resources (
					faction_id        TEXT NOT NULL,
					poi_id            TEXT NOT NULL,
					system_id         TEXT NOT NULL,
					resource_id       TEXT NOT NULL,
					richness          INTEGER NOT NULL DEFAULT 0,
					remaining         INTEGER NOT NULL DEFAULT 0,
					max_remaining     INTEGER NOT NULL DEFAULT 0,
					depletion_percent REAL NOT NULL DEFAULT 0,
					read_at_tick      INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (faction_id, poi_id, resource_id)
				);


CREATE TABLE faction_intel_systems (
					faction_id        TEXT NOT NULL,
					system_id         TEXT NOT NULL,
					name              TEXT NOT NULL DEFAULT '',
					empire            TEXT NOT NULL DEFAULT '',
					police_level      INTEGER NOT NULL DEFAULT 0,
					description       TEXT NOT NULL DEFAULT '',
					submitted_by      TEXT NOT NULL DEFAULT '',
					submitter_name    TEXT NOT NULL DEFAULT '',
					submitted_at_tick INTEGER NOT NULL DEFAULT 0,
					auto_synced       INTEGER NOT NULL DEFAULT 0,
					query_tick        INTEGER NOT NULL DEFAULT 0,
					captured_utc      TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (faction_id, system_id)
				);


CREATE TABLE faction_members (
					faction_id    TEXT NOT NULL,
					player_id     TEXT NOT NULL,
					username      TEXT,
					role          TEXT,
					joined_utc    TEXT,
					last_seen_utc TEXT,
					is_online     INTEGER NOT NULL DEFAULT 0,
					captured_utc  TEXT NOT NULL,
					PRIMARY KEY (faction_id, player_id)
				);


CREATE TABLE faction_missions (
					faction_id TEXT NOT NULL,
					base_id TEXT NOT NULL,
					mission_id TEXT NOT NULL,
					title TEXT,
					type TEXT,
					description TEXT,
					giver_name TEXT,
					rewards_json TEXT,
					objectives_json TEXT,
					assigned_player_id TEXT,
					expiration_utc TEXT,
					captured_utc TEXT NOT NULL,
					PRIMARY KEY (faction_id, base_id, mission_id)
				);


CREATE TABLE faction_orders (
					faction_id TEXT NOT NULL,
					base_id TEXT NOT NULL,
					order_id TEXT NOT NULL,
					side TEXT,
					item_id TEXT,
					item_name TEXT,
					price_each REAL NOT NULL DEFAULT 0,
					quantity REAL NOT NULL DEFAULT 0,
					captured_utc TEXT NOT NULL,
					PRIMARY KEY (faction_id, base_id, order_id)
				);


CREATE TABLE faction_relations (
					faction_id        TEXT NOT NULL,
					target_faction_id TEXT NOT NULL,
					target_name       TEXT,
					target_tag        TEXT,
					kind              TEXT NOT NULL,
					reason            TEXT,
					terms             TEXT,
					our_kills         INTEGER NOT NULL DEFAULT 0,
					their_kills       INTEGER NOT NULL DEFAULT 0,
					started_utc       TEXT,
					captured_utc      TEXT NOT NULL,
					PRIMARY KEY (faction_id, target_faction_id, kind)
				);


CREATE TABLE faction_rooms (
					faction_id   TEXT NOT NULL,
					base_id      TEXT NOT NULL,
					room_id      TEXT NOT NULL,
					name         TEXT,
					access       TEXT,
					description  TEXT,
					captured_utc TEXT NOT NULL,
					PRIMARY KEY (faction_id, base_id, room_id)
				);


CREATE TABLE faction_storage (
					faction_id   TEXT NOT NULL,
					base_id      TEXT NOT NULL,
					credits      INTEGER NOT NULL DEFAULT 0,
					item_count   INTEGER NOT NULL DEFAULT 0,
					captured_utc TEXT NOT NULL,
					PRIMARY KEY (faction_id, base_id)
				);


CREATE TABLE faction_storage_items (
					faction_id   TEXT NOT NULL,
					base_id      TEXT NOT NULL,
					item_id      TEXT NOT NULL,
					name         TEXT,
					quantity     REAL NOT NULL DEFAULT 0,
					size         INTEGER NOT NULL DEFAULT 0,
					captured_utc TEXT NOT NULL,
					PRIMARY KEY (faction_id, base_id, item_id)
				);


CREATE TABLE factions (
					faction_id      TEXT PRIMARY KEY,
					name            TEXT,
					tag             TEXT,
					leader_id       TEXT,
					leader_username TEXT,
					treasury        INTEGER,
					member_count    INTEGER,
					owned_bases     INTEGER,
					description     TEXT,
					charter         TEXT,
					emblem          TEXT,
					primary_color   TEXT,
					secondary_color TEXT,
					founded_utc     TEXT,
					intel_systems   INTEGER,
					intel_trade     INTEGER,
					captured_utc    TEXT NOT NULL
				);


CREATE TABLE hostile_attacks (
					hostile_type TEXT NOT NULL,
					battle_id    TEXT NOT NULL DEFAULT '',
					weapon_name  TEXT NOT NULL DEFAULT '',
					damage_type  TEXT NOT NULL DEFAULT '',
					shot_kind    TEXT NOT NULL DEFAULT '',
					shots        INTEGER NOT NULL DEFAULT 0,
					hits         INTEGER NOT NULL DEFAULT 0,
					damage_total REAL NOT NULL DEFAULT 0,
					damage_min   REAL NOT NULL DEFAULT 0,
					damage_max   REAL NOT NULL DEFAULT 0,
					observed_utc TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (hostile_type, battle_id, weapon_name, damage_type, shot_kind)
				);


CREATE TABLE hostile_loadouts (
					hostile_id   TEXT NOT NULL,
					hostile_type TEXT NOT NULL,
					module_name  TEXT NOT NULL,
					category     TEXT NOT NULL DEFAULT '',
					count        INTEGER NOT NULL DEFAULT 0,
					battle_id    TEXT NOT NULL DEFAULT '',
					observed_utc TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (hostile_id, module_name)
				);


CREATE TABLE hostile_sightings (
					id           INTEGER PRIMARY KEY AUTOINCREMENT,
					hostile_id   TEXT NOT NULL,
					hostile_type TEXT NOT NULL,
					system_id    TEXT NOT NULL DEFAULT '',
					poi_id       TEXT NOT NULL DEFAULT '',
					hull         INTEGER NOT NULL DEFAULT 0,
					shield       INTEGER NOT NULL DEFAULT 0,
					in_battle    INTEGER NOT NULL DEFAULT 0,
					game_tick    INTEGER NOT NULL DEFAULT 0,
					observed_utc TEXT NOT NULL DEFAULT '',
					agent_id     TEXT NOT NULL DEFAULT ''
				);


CREATE TABLE hostile_types (
					hostile_type   TEXT PRIMARY KEY,
					kind           TEXT NOT NULL DEFAULT '',
					class          TEXT NOT NULL DEFAULT '',
					name           TEXT NOT NULL DEFAULT '',
					max_hull       INTEGER NOT NULL DEFAULT 0,
					max_shield     INTEGER NOT NULL DEFAULT 0,
					first_seen_utc TEXT NOT NULL DEFAULT '',
					last_seen_utc  TEXT NOT NULL DEFAULT ''
				);


CREATE TABLE item_ammo (
    item_id    TEXT PRIMARY KEY REFERENCES items(id),
    ammo_type  TEXT NOT NULL
, modifiers TEXT);


CREATE TABLE item_consumable_effects (
    item_id     TEXT PRIMARY KEY REFERENCES items(id),
    effect_type TEXT NOT NULL,
    subtype     TEXT,
    amount      INTEGER,
    duration    INTEGER,
    stat        TEXT
);


CREATE TABLE item_defenses (
    item_id             TEXT PRIMARY KEY REFERENCES item_modules(item_id),
    armor_bonus         INTEGER,
    hull_bonus          INTEGER,
    shield_bonus        INTEGER,
    shield_recharge_bonus INTEGER,
    armor_repair_rate   INTEGER,
    resistance_bonus    TEXT,
    damage_reduction    REAL,
    cloak_strength      INTEGER,
    cooldown            INTEGER,
    damage              INTEGER,
    damage_type         TEXT,
    range               INTEGER
);


CREATE TABLE item_mining (
    item_id      TEXT PRIMARY KEY REFERENCES item_modules(item_id),
    mining_power INTEGER NOT NULL DEFAULT 0,
    mining_range INTEGER NOT NULL DEFAULT 0
);


CREATE TABLE item_modules (
    item_id     TEXT PRIMARY KEY REFERENCES items(id),
    type        TEXT NOT NULL,
    type_id     TEXT NOT NULL,
    cpu_usage   INTEGER NOT NULL DEFAULT 0,
    power_usage INTEGER NOT NULL DEFAULT 0,
    hidden      BOOLEAN NOT NULL DEFAULT 0,
    special     TEXT
, slot TEXT);


CREATE TABLE item_utilities (
    item_id          TEXT PRIMARY KEY REFERENCES item_modules(item_id),
    speed_bonus      INTEGER,
    cargo_bonus      INTEGER,
    cloak_strength   INTEGER,
    scanner_power    INTEGER,
    accuracy_bonus   INTEGER,
    tracking_bonus   INTEGER,
    signature_bonus  INTEGER,
    fuel_efficiency  REAL,
    drone_bandwidth  INTEGER,
    drone_capacity   INTEGER,
    harvest_power    INTEGER,
    harvest_range    INTEGER,
    survey_power     INTEGER,
    survey_range     INTEGER,
    tow_speed_penalty INTEGER,
    cooldown         INTEGER
, cpu_bonus INTEGER, max_fuel_bonus INTEGER, hull_penalty INTEGER, speed_penalty INTEGER);


CREATE TABLE item_weapons (
    item_id     TEXT PRIMARY KEY REFERENCES item_modules(item_id),
    damage      INTEGER NOT NULL DEFAULT 0,
    damage_type TEXT NOT NULL,
    range       INTEGER,
    reach       INTEGER,
    cooldown    INTEGER NOT NULL DEFAULT 0,
    ammo_type   TEXT,
    magazine_size INTEGER
, armor_bypass_bonus REAL, shield_bypass_bonus REAL);


CREATE TABLE items (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT,
    category TEXT,
    rarity TEXT,
    size INTEGER DEFAULT 1,
    base_value INTEGER DEFAULT 0,
    stackable BOOLEAN DEFAULT 0,
    tradeable BOOLEAN DEFAULT 0,
    last_updated_tick INTEGER DEFAULT 0
, hazardous BOOLEAN DEFAULT 0, power_bonus INTEGER DEFAULT 0, quest_item BOOLEAN NOT NULL DEFAULT 0, extracted_by TEXT, required_skills TEXT, region_lock TEXT, passenger_economy_berths INTEGER NOT NULL DEFAULT 0, passenger_business_berths INTEGER NOT NULL DEFAULT 0, passenger_first_berths INTEGER NOT NULL DEFAULT 0);


CREATE TABLE knowledge_exports (
	id TEXT PRIMARY KEY,
	created_at TEXT NOT NULL,
	created_by TEXT,
	description TEXT,
	systems_count INTEGER DEFAULT 0,
	pois_count INTEGER DEFAULT 0,
	experiences_count INTEGER DEFAULT 0,
	export_data TEXT, -- JSON snapshot
	last_updated_tick INTEGER DEFAULT 0
);


CREATE TABLE market_buy_orders (
					station_id    TEXT NOT NULL,
					system_id     TEXT,
					item_id       TEXT NOT NULL,
					item_name     TEXT,
					price_each    REAL NOT NULL DEFAULT 0,
					quantity      REAL NOT NULL DEFAULT 0,
					source        TEXT,
					captured_utc  TEXT NOT NULL
				, my_quantity REAL NOT NULL DEFAULT 0);


CREATE TABLE market_demand_history (
					station_id     TEXT NOT NULL,
					system_id      TEXT,
					item_id        TEXT NOT NULL,
					item_name      TEXT,
					bucket_utc     TEXT NOT NULL,
					captured_utc   TEXT NOT NULL,
					best_price     REAL NOT NULL DEFAULT 0,
					total_qty      REAL NOT NULL DEFAULT 0,
					sm_best_price  REAL NOT NULL DEFAULT 0,
					sm_qty         REAL NOT NULL DEFAULT 0,
					order_count    INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (station_id, item_id, bucket_utc)
				);


CREATE TABLE market_sell_orders (
					station_id    TEXT NOT NULL,
					system_id     TEXT,
					item_id       TEXT NOT NULL,
					item_name     TEXT,
					price_each    REAL NOT NULL DEFAULT 0,
					quantity      REAL NOT NULL DEFAULT 0,
					my_quantity   REAL NOT NULL DEFAULT 0,
					source        TEXT,
					captured_utc  TEXT NOT NULL
				);


CREATE TABLE market_supply_history (
					station_id     TEXT NOT NULL,
					system_id      TEXT,
					item_id        TEXT NOT NULL,
					item_name      TEXT,
					bucket_utc     TEXT NOT NULL,
					captured_utc   TEXT NOT NULL,
					best_price     REAL NOT NULL DEFAULT 0,
					total_qty      REAL NOT NULL DEFAULT 0,
					sm_best_price  REAL NOT NULL DEFAULT 0,
					sm_qty         REAL NOT NULL DEFAULT 0,
					order_count    INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (station_id, item_id, bucket_utc)
				);


CREATE TABLE mission_completions (
					mission_id TEXT PRIMARY KEY,
					template_id TEXT NOT NULL DEFAULT '',
					agent_id TEXT NOT NULL DEFAULT '',
					title TEXT NOT NULL DEFAULT '',
					credits_earned INTEGER NOT NULL DEFAULT 0,
					credits_promised INTEGER NOT NULL DEFAULT 0,
					reputation_changes TEXT NOT NULL DEFAULT '{}',
					skill_xp_gained TEXT NOT NULL DEFAULT '{}',
					items_received TEXT NOT NULL DEFAULT '{}',
					chain_next TEXT NOT NULL DEFAULT '',
					tick INTEGER NOT NULL DEFAULT 0,
					completed_at TEXT NOT NULL
				, recipes_unlocked TEXT NOT NULL DEFAULT '[]', message TEXT NOT NULL DEFAULT '');


CREATE TABLE mission_objectives (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    mission_id        TEXT NOT NULL,
    sort_order        INTEGER NOT NULL DEFAULT 0,
    type              TEXT NOT NULL,
    description       TEXT,
    item_id           TEXT,
    quantity          INTEGER DEFAULT 0,
    system_id         TEXT,
    system_name       TEXT,
    target_base_id    TEXT,
    target_base_name  TEXT,
    FOREIGN KEY (mission_id) REFERENCES mission_templates(id) ON DELETE CASCADE
);


CREATE TABLE mission_prerequisites (
					mission_id TEXT NOT NULL,
					requires_mission_id TEXT NOT NULL,
					mission_title TEXT NOT NULL DEFAULT '',
					requires_title TEXT NOT NULL DEFAULT '',
					mission_base_id TEXT NOT NULL DEFAULT '',
					mission_system_id TEXT NOT NULL DEFAULT '',
					agent_id TEXT NOT NULL DEFAULT '',
					first_seen_tick INTEGER NOT NULL DEFAULT 0,
					last_seen_tick INTEGER NOT NULL DEFAULT 0,
					first_seen_at TEXT NOT NULL,
					last_seen_at TEXT NOT NULL,
					PRIMARY KEY (mission_id, requires_mission_id)
				);


CREATE TABLE mission_template_locations (
    mission_id       TEXT NOT NULL,
    base_id          TEXT NOT NULL,
    system_id        TEXT,
    first_seen_tick  INTEGER DEFAULT 0,
    last_seen_tick   INTEGER DEFAULT 0,
    first_seen_at    TEXT,
    last_seen_at     TEXT,
    PRIMARY KEY (mission_id, base_id),
    FOREIGN KEY (mission_id) REFERENCES mission_templates(id) ON DELETE CASCADE
);


CREATE TABLE mission_templates (
    id                  TEXT PRIMARY KEY,
    title               TEXT NOT NULL,
    description         TEXT,
    type                TEXT,
    difficulty          INTEGER DEFAULT 0,
    giver_name          TEXT,
    giver_title         TEXT,
    faction_id          TEXT,
    faction_name        TEXT,
    dialog_offer        TEXT,
    dialog_accept       TEXT,
    dialog_decline      TEXT,
    dialog_complete     TEXT,
    chain_next          TEXT,
    repeatable          INTEGER DEFAULT 0,
    expires_in_ticks    INTEGER DEFAULT 0,
    rewards_credits     INTEGER DEFAULT 0,
    rewards_skill_xp    TEXT DEFAULT '{}',
    rewards_items       TEXT DEFAULT '{}',
    requirements        TEXT DEFAULT '{}',
    required_modules    TEXT DEFAULT '[]',
    provided_items      TEXT DEFAULT '{}',
    procedural          INTEGER DEFAULT 0,
    first_seen_tick     INTEGER DEFAULT 0,
    last_seen_tick      INTEGER DEFAULT 0,
    first_seen_at       TEXT,
    last_seen_at        TEXT
, exclusive_base_id TEXT, exclusive_system_id TEXT, exclusive_source TEXT, exclusive_seen_tick INTEGER, exclusive_seen_at TEXT, rewards_reputation INTEGER NOT NULL DEFAULT 0, rewards_pirate_rep INTEGER NOT NULL DEFAULT 0);


CREATE TABLE passengers (
					citizen_id     TEXT PRIMARY KEY,
					name           TEXT NOT NULL,
					citizenship    TEXT,
					bio            TEXT,
					class          TEXT,
					first_seen_utc TEXT NOT NULL,
					last_seen_utc  TEXT NOT NULL,
					sighting_count INTEGER NOT NULL DEFAULT 1
				);


CREATE TABLE player_skills (
    player_id TEXT NOT NULL,
    skill_id TEXT NOT NULL,
    level INTEGER DEFAULT 0,
    current_xp REAL DEFAULT 0,
    PRIMARY KEY (player_id, skill_id),
    FOREIGN KEY (player_id) REFERENCES players(id) ON DELETE CASCADE
);


CREATE TABLE player_stats (
    player_id TEXT PRIMARY KEY,
    ships_destroyed INTEGER DEFAULT 0,
    times_destroyed INTEGER DEFAULT 0,
    ore_mined REAL DEFAULT 0,
    credits_earned REAL DEFAULT 0,
    credits_spent REAL DEFAULT 0,
    trades_completed INTEGER DEFAULT 0,
    systems_discovered INTEGER DEFAULT 0,
    items_crafted INTEGER DEFAULT 0,
    missions_completed INTEGER DEFAULT 0,
    bases_destroyed INTEGER DEFAULT 0,
    distance_traveled INTEGER DEFAULT 0,
    pirates_destroyed INTEGER DEFAULT 0,
    ships_lost INTEGER DEFAULT 0,
    time_played INTEGER DEFAULT 0,
    last_updated_tick INTEGER DEFAULT 0,
    FOREIGN KEY (player_id) REFERENCES players(id) ON DELETE CASCADE
);


CREATE TABLE players (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL,
    empire TEXT,
    credits REAL DEFAULT 0,
    current_system TEXT,
    current_poi TEXT,
    current_ship_id TEXT,
    home_base TEXT,
    docked_at_base TEXT,
    faction_id TEXT,
    faction_rank TEXT,
    experience INTEGER DEFAULT 0,
    last_updated_tick INTEGER DEFAULT 0
);


CREATE TABLE poi_location_effects (
					poi_id           TEXT NOT NULL,
					category         TEXT NOT NULL,
					extra_output_pct INTEGER NOT NULL DEFAULT 0,
					labor_pct        INTEGER NOT NULL DEFAULT 0,
					speed_pct        INTEGER NOT NULL DEFAULT 0,
					seen_tick        INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (poi_id, category)
				);


CREATE TABLE poi_resources (
	poi_id TEXT NOT NULL,
	resource_id TEXT NOT NULL,
	richness REAL NOT NULL,
	remaining REAL NOT NULL,
	last_updated_tick INTEGER DEFAULT 0, detected_by TEXT, max_remaining REAL NOT NULL DEFAULT 0,
	PRIMARY KEY (poi_id, resource_id),
	FOREIGN KEY (poi_id) REFERENCES pois(id) ON DELETE CASCADE
);


CREATE TABLE pois (
	id TEXT PRIMARY KEY,
	system_id TEXT NOT NULL,
	name TEXT NOT NULL,
	type TEXT NOT NULL,
	description TEXT,
	position_x REAL NOT NULL,
	position_y REAL NOT NULL,
	base_id TEXT,
	last_updated_tick INTEGER DEFAULT 0, class TEXT, hidden BOOLEAN NOT NULL DEFAULT 0, reveal_difficulty INTEGER NOT NULL DEFAULT 0, expires_at TEXT, detected_by TEXT, wormhole_prediction_needed INTEGER NOT NULL DEFAULT 0, wormhole_destination TEXT NOT NULL DEFAULT '', hazard_type TEXT NOT NULL DEFAULT '', hazard_severity INTEGER NOT NULL DEFAULT 0, hazard_seen_tick INTEGER NOT NULL DEFAULT 0, parent_id TEXT NOT NULL DEFAULT '',
	FOREIGN KEY (system_id) REFERENCES systems(id) ON DELETE CASCADE
);


CREATE TABLE public_facilities (
					station_id     TEXT NOT NULL,
					facility_id    TEXT NOT NULL,
					recipe_id      TEXT NOT NULL DEFAULT '',
					facility_name  TEXT DEFAULT '',
					category       TEXT DEFAULT '',
					level          INTEGER DEFAULT 1,
					rental_fee_per_run INTEGER DEFAULT 0,
					owner_faction  TEXT DEFAULT '',
					public         INTEGER DEFAULT 1,
					details_json   TEXT DEFAULT '',
					last_seen_tick INTEGER DEFAULT 0,
					last_seen_utc  TEXT DEFAULT '',
					PRIMARY KEY (station_id, facility_id)
				);


CREATE TABLE recipe_inputs (
    recipe_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    quantity INTEGER NOT NULL,
    PRIMARY KEY (recipe_id, item_id),
    FOREIGN KEY (recipe_id) REFERENCES recipes(id) ON DELETE CASCADE
);


CREATE TABLE recipe_outputs (
    recipe_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    quantity INTEGER NOT NULL,
    quality_mod BOOLEAN DEFAULT 0,
    PRIMARY KEY (recipe_id, item_id),
    FOREIGN KEY (recipe_id) REFERENCES recipes(id) ON DELETE CASCADE
);


CREATE TABLE "recipes" (
					id TEXT PRIMARY KEY,
					name TEXT NOT NULL,
					description TEXT,
					category TEXT,
					crafting_time REAL DEFAULT 0,
					base_quality INTEGER DEFAULT 0,
					skill_quality_mod INTEGER DEFAULT 0,
					required_skills TEXT DEFAULT '{}',
					last_updated_tick INTEGER DEFAULT 0,
					hidden BOOLEAN DEFAULT 0,
					facility_only BOOLEAN NOT NULL DEFAULT 0,
					no_recycle BOOLEAN NOT NULL DEFAULT 0,
					fuel_output INTEGER NOT NULL DEFAULT 0
				);


CREATE TABLE relic_interactions (
					poi_id       TEXT NOT NULL,
					system_id    TEXT NOT NULL DEFAULT '',
					agent_id     TEXT NOT NULL,
					tick         INTEGER NOT NULL DEFAULT 0,
					outcome      TEXT NOT NULL,
					prompt       TEXT NOT NULL DEFAULT '',
					message      TEXT NOT NULL DEFAULT '',
					data_copied  INTEGER NOT NULL DEFAULT 0,
					items_json   TEXT NOT NULL DEFAULT '',
					mission_json TEXT NOT NULL DEFAULT '',
					error        TEXT NOT NULL DEFAULT '',
					observed_utc TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (poi_id, agent_id, tick)
				);


CREATE TABLE resource_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	poi_id TEXT NOT NULL,
	resource_id TEXT NOT NULL,
	richness REAL NOT NULL,
	remaining REAL NOT NULL,
	game_tick INTEGER NOT NULL,
	recorded_at TEXT NOT NULL,
	agent_id TEXT,
	last_updated_tick INTEGER DEFAULT 0,
	FOREIGN KEY (poi_id) REFERENCES pois(id) ON DELETE CASCADE
);


CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at TEXT NOT NULL
		);


CREATE TABLE seen_player_events (
					id          INTEGER PRIMARY KEY AUTOINCREMENT,
					player_id   TEXT NOT NULL,
					observer_id TEXT NOT NULL DEFAULT '',
					system_id   TEXT NOT NULL,
					poi_id      TEXT NOT NULL DEFAULT '',
					ship_class  TEXT,
					source      TEXT NOT NULL,
					in_combat   INTEGER NOT NULL DEFAULT 0,
					tick        INTEGER NOT NULL DEFAULT 0,
					seen_at_utc TEXT NOT NULL
				);


CREATE TABLE seen_player_ships (
					player_id       TEXT NOT NULL,
					ship_class      TEXT NOT NULL,
					first_seen_utc  TEXT NOT NULL,
					last_seen_utc   TEXT NOT NULL,
					sighting_count  INTEGER NOT NULL DEFAULT 1,
					PRIMARY KEY (player_id, ship_class)
				);


CREATE TABLE seen_player_sightings (
					player_id         TEXT NOT NULL,
					system_id         TEXT NOT NULL,
					poi_id            TEXT NOT NULL DEFAULT '',
					bucket_hour_utc   TEXT NOT NULL,
					ship_class        TEXT,
					source            TEXT NOT NULL,
					in_combat         INTEGER NOT NULL DEFAULT 0,
					first_seen_utc    TEXT NOT NULL,
					last_seen_utc     TEXT NOT NULL,
					observation_count INTEGER NOT NULL DEFAULT 1,
					PRIMARY KEY (player_id, system_id, poi_id, bucket_hour_utc)
				);


CREATE TABLE seen_players (
					player_id        TEXT PRIMARY KEY,
					username         TEXT NOT NULL,
					faction_id       TEXT,
					faction_tag      TEXT,
					clan_tag         TEXT,
					primary_color    TEXT,
					secondary_color  TEXT,
					status_message   TEXT,
					anonymous        INTEGER NOT NULL DEFAULT 0,
					first_seen_utc   TEXT NOT NULL,
					last_seen_utc    TEXT NOT NULL,
					sighting_count   INTEGER NOT NULL DEFAULT 1
				);


CREATE TABLE seen_prize_events (
					id          INTEGER PRIMARY KEY AUTOINCREMENT,
					prize_id    TEXT NOT NULL,
					ship_id     TEXT NOT NULL DEFAULT '',
					ship_class  TEXT NOT NULL DEFAULT '',
					ship_name   TEXT NOT NULL DEFAULT '',
					actor_id    TEXT NOT NULL DEFAULT '',
					status      TEXT NOT NULL DEFAULT '',
					wait_reason TEXT NOT NULL DEFAULT '',
					hull        INTEGER NOT NULL DEFAULT 0,
					max_hull    INTEGER NOT NULL DEFAULT 0,
					shield      INTEGER NOT NULL DEFAULT 0,
					max_shield  INTEGER NOT NULL DEFAULT 0,
					in_combat   INTEGER NOT NULL DEFAULT 0,
					system_id   TEXT NOT NULL DEFAULT '',
					poi_id      TEXT NOT NULL DEFAULT '',
					source      TEXT NOT NULL DEFAULT '',
					tick        INTEGER NOT NULL DEFAULT 0,
					observer_id TEXT NOT NULL DEFAULT '',
					seen_at_utc TEXT NOT NULL DEFAULT ''
				);


CREATE TABLE "ship_build_materials" (
    ship_class_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    quantity INTEGER NOT NULL,
    PRIMARY KEY (ship_class_id, item_id),
    FOREIGN KEY (ship_class_id) REFERENCES "ships"(id) ON DELETE CASCADE
);


CREATE TABLE ship_captures (
					boarding_operation_id TEXT NOT NULL,
					battle_id             TEXT NOT NULL DEFAULT '',
					tick                  INTEGER NOT NULL DEFAULT 0,
					captor_id             TEXT NOT NULL DEFAULT '',
					captor_username       TEXT NOT NULL DEFAULT '',
					former_owner_id       TEXT NOT NULL DEFAULT '',
					former_owner_username TEXT NOT NULL DEFAULT '',
					ship_id               TEXT NOT NULL DEFAULT '',
					ship_class            TEXT NOT NULL DEFAULT '',
					observer_id           TEXT NOT NULL DEFAULT '',
					seen_at_utc           TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (boarding_operation_id)
				);


CREATE TABLE ship_cargo (
    ship_id TEXT NOT NULL,
    item_id TEXT NOT NULL,
    quantity REAL NOT NULL,
    PRIMARY KEY (ship_id, item_id),
    FOREIGN KEY (ship_id) REFERENCES "agent_ships"(id) ON DELETE CASCADE
);


CREATE TABLE ship_licenses (
					faction_id TEXT NOT NULL,
					ship_class TEXT NOT NULL,
					empire TEXT NOT NULL DEFAULT '',
					agent_id TEXT NOT NULL DEFAULT '',
					cost_paid INTEGER NOT NULL DEFAULT 0,
					tick INTEGER NOT NULL DEFAULT 0,
					seen_at TEXT NOT NULL,
					PRIMARY KEY (faction_id, ship_class)
				);


CREATE TABLE ship_listings (
					id INTEGER PRIMARY KEY AUTOINCREMENT,
					system_id TEXT NOT NULL,
					system_name TEXT NOT NULL,
					station_id TEXT NOT NULL,
					station_name TEXT NOT NULL,
					listing_id TEXT NOT NULL,
					ship_id TEXT NOT NULL,
					class_id TEXT NOT NULL,
					ship_name TEXT,
					category TEXT,
					tier INTEGER,
					scale INTEGER,
					hull INTEGER,
					max_hull INTEGER,
					shield INTEGER,
					modules_count INTEGER,
					price INTEGER NOT NULL,
					seller TEXT,
					listed_at TEXT,
					game_tick INTEGER NOT NULL,
					captured_at TEXT NOT NULL,
					agent_id TEXT,
					FOREIGN KEY (station_id) REFERENCES pois(id) ON DELETE CASCADE
				);


CREATE TABLE ship_modules (
    id TEXT PRIMARY KEY,
    ship_id TEXT NOT NULL,
    type_id TEXT NOT NULL,
    name TEXT,
    type TEXT,
    cpu_usage INTEGER DEFAULT 0,
    power_usage INTEGER DEFAULT 0,
    quality REAL DEFAULT 1,
    quality_grade TEXT,
    wear REAL DEFAULT 0,
    wear_status TEXT,
    last_updated_tick INTEGER DEFAULT 0,
    FOREIGN KEY (ship_id) REFERENCES "agent_ships"(id) ON DELETE CASCADE
);


CREATE TABLE "ships" (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    class TEXT,
    category TEXT,
    description TEXT,
    lore TEXT,
    faction TEXT,
    tier INTEGER DEFAULT 0,
    scale INTEGER DEFAULT 1,
    price INTEGER DEFAULT 0,
    base_hull INTEGER DEFAULT 0,
    base_shield INTEGER DEFAULT 0,
    base_shield_recharge INTEGER DEFAULT 0,
    base_armor INTEGER DEFAULT 0,
    base_speed INTEGER DEFAULT 0,
    base_fuel INTEGER DEFAULT 0,
    cargo_capacity INTEGER DEFAULT 0,
    cpu_capacity INTEGER DEFAULT 0,
    power_capacity INTEGER DEFAULT 0,
    weapon_slots INTEGER DEFAULT 0,
    defense_slots INTEGER DEFAULT 0,
    utility_slots INTEGER DEFAULT 0,
    build_time INTEGER DEFAULT 0,
    shipyard_tier INTEGER DEFAULT 0,
    starter_ship BOOLEAN DEFAULT 0,
    tow_speed_bonus INTEGER DEFAULT 0,
    required_skills TEXT DEFAULT '{}',
    default_modules TEXT DEFAULT '[]',
    flavor_tags TEXT DEFAULT '[]',
    last_updated_tick INTEGER DEFAULT 0
, passive_recipes TEXT DEFAULT '[]', based_on TEXT, npc_role TEXT, special TEXT, required_reputation INTEGER NOT NULL DEFAULT 0, piloting_required INTEGER NOT NULL DEFAULT 0, inherent_capabilities TEXT, required_achievement TEXT DEFAULT '', required_faction_achievement TEXT DEFAULT '', required_faction_leader INTEGER NOT NULL DEFAULT 0, prestige_lock TEXT DEFAULT '', default_loadout_version INTEGER NOT NULL DEFAULT 0, crew_capacity INTEGER NOT NULL DEFAULT 0, marine_capacity INTEGER NOT NULL DEFAULT 0, minimum_crew INTEGER NOT NULL DEFAULT 0, capture_policy TEXT DEFAULT '', capture_policy_reason TEXT DEFAULT '', latch_resistance INTEGER NOT NULL DEFAULT 0, boarding_defense_bonus_pct INTEGER NOT NULL DEFAULT 0);


CREATE TABLE shipyard_quotes (
					id INTEGER PRIMARY KEY AUTOINCREMENT,
					ship_class TEXT NOT NULL,
					station_id TEXT NOT NULL DEFAULT '',
					faction_id TEXT NOT NULL DEFAULT '',
					agent_id TEXT NOT NULL DEFAULT '',
					mode TEXT NOT NULL DEFAULT 'quote',
					labor INTEGER NOT NULL DEFAULT 0,
					material_cost INTEGER NOT NULL DEFAULT 0,
					provide_materials_total INTEGER NOT NULL DEFAULT 0,
					yard_margin INTEGER NOT NULL DEFAULT 0,
					shipyard_tier_here INTEGER NOT NULL DEFAULT 0,
					royalty INTEGER,
					tick INTEGER NOT NULL DEFAULT 0,
					seen_at TEXT NOT NULL,
					raw TEXT NOT NULL DEFAULT ''
				);


CREATE TABLE skills (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT,
    category TEXT,
    max_level INTEGER DEFAULT 10,
    training_source TEXT,
    xp_per_level TEXT DEFAULT '[]',
    bonus_per_level TEXT DEFAULT '{}',
    required_skills TEXT DEFAULT '{}',
    last_updated_tick INTEGER DEFAULT 0
, empire_restriction TEXT DEFAULT '');


CREATE TABLE storage_snapshot_items (
	snapshot_id INTEGER NOT NULL,
	item_id TEXT NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	quantity REAL NOT NULL DEFAULT 0,
	size INTEGER NOT NULL DEFAULT 0,
	FOREIGN KEY (snapshot_id) REFERENCES storage_snapshots(id) ON DELETE CASCADE
);


CREATE TABLE storage_snapshot_ships (
	snapshot_id INTEGER NOT NULL,
	ship_id TEXT NOT NULL,
	class_id TEXT NOT NULL DEFAULT '',
	class_name TEXT NOT NULL DEFAULT '',
	cargo_used INTEGER NOT NULL DEFAULT 0,
	FOREIGN KEY (snapshot_id) REFERENCES storage_snapshots(id) ON DELETE CASCADE
);


CREATE TABLE storage_snapshots (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	agent_id TEXT NOT NULL,
	base_id TEXT NOT NULL,
	credits INTEGER NOT NULL DEFAULT 0,
	captured_at TEXT NOT NULL,
	UNIQUE(agent_id, base_id)
);


CREATE TABLE system_gates (
					from_system       TEXT NOT NULL,
					to_system         TEXT NOT NULL,
					online            INTEGER NOT NULL DEFAULT 0,
					last_updated_tick INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (from_system, to_system)
				);


CREATE TABLE systems (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	position_x REAL NOT NULL,
	position_y REAL NOT NULL,
	police_level INTEGER DEFAULT 0,
	empire TEXT,
	description TEXT,
	last_updated_tick INTEGER DEFAULT 0
, is_stronghold BOOLEAN DEFAULT 0, security_status TEXT DEFAULT '', last_visited_tick INTEGER NOT NULL DEFAULT 0, position_source TEXT NOT NULL DEFAULT 'api');


CREATE TABLE wildlife_attacks (
					species      TEXT NOT NULL,
					battle_id    TEXT NOT NULL DEFAULT '',
					weapon_name  TEXT NOT NULL DEFAULT '',
					damage_type  TEXT NOT NULL DEFAULT '',
					shot_kind    TEXT NOT NULL DEFAULT '',
					shots        INTEGER NOT NULL DEFAULT 0,
					hits         INTEGER NOT NULL DEFAULT 0,
					damage_total REAL NOT NULL DEFAULT 0,
					damage_min   REAL NOT NULL DEFAULT 0,
					damage_max   REAL NOT NULL DEFAULT 0,
					observed_utc TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (species, battle_id, weapon_name, damage_type, shot_kind)
				);


CREATE TABLE wildlife_kill_drops (
					creature_id TEXT NOT NULL,
					game_tick   INTEGER NOT NULL DEFAULT 0,
					item_id     TEXT NOT NULL,
					quantity    REAL NOT NULL DEFAULT 0,
					PRIMARY KEY (creature_id, game_tick, item_id)
				);


CREATE TABLE wildlife_kills (
					creature_id    TEXT NOT NULL,
					game_tick      INTEGER NOT NULL DEFAULT 0,
					species        TEXT NOT NULL DEFAULT '',
					creature_name  TEXT NOT NULL DEFAULT '',
					role           TEXT NOT NULL DEFAULT '',
					max_hull       INTEGER NOT NULL DEFAULT 0,
					system_id      TEXT NOT NULL DEFAULT '',
					poi_id         TEXT NOT NULL DEFAULT '',
					battle_id      TEXT NOT NULL DEFAULT '',
					duration_ticks INTEGER NOT NULL DEFAULT 0,
					damage_dealt   INTEGER NOT NULL DEFAULT 0,
					damage_taken   INTEGER NOT NULL DEFAULT 0,
					wreck_id       TEXT NOT NULL DEFAULT '',
					salvage_value  INTEGER NOT NULL DEFAULT 0,
					carcass_read   INTEGER NOT NULL DEFAULT 0,
					killed_utc     TEXT NOT NULL DEFAULT '',
					agent_id       TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (creature_id, game_tick)
				);


CREATE TABLE wildlife_observations (
					creature_id   TEXT    NOT NULL,
					game_tick     INTEGER NOT NULL,
					observed_utc  TEXT    NOT NULL DEFAULT '',
					species       TEXT    NOT NULL DEFAULT '',
					name          TEXT    NOT NULL DEFAULT '',
					stage         TEXT    NOT NULL DEFAULT '',
					role          TEXT    NOT NULL DEFAULT '',
					hull          INTEGER NOT NULL DEFAULT 0,
					max_hull      INTEGER NOT NULL DEFAULT 0,
					in_combat     INTEGER NOT NULL DEFAULT 0,
					branded       INTEGER NOT NULL DEFAULT 0,
					system_id     TEXT    NOT NULL DEFAULT '',
					poi_id        TEXT    NOT NULL DEFAULT '',
					agent_id      TEXT    NOT NULL DEFAULT '',
					PRIMARY KEY (creature_id, game_tick)
				);


CREATE TABLE wildlife_sightings (
					id              INTEGER PRIMARY KEY AUTOINCREMENT,
					species         TEXT NOT NULL,
					system_id       TEXT NOT NULL DEFAULT '',
					poi_id          TEXT NOT NULL DEFAULT '',
					source          TEXT NOT NULL DEFAULT '',
					observed_count  INTEGER NOT NULL DEFAULT 0,
					abundance       TEXT NOT NULL DEFAULT '',
					ranched         INTEGER NOT NULL DEFAULT 0,
					branded         INTEGER NOT NULL DEFAULT 0,
					in_combat       INTEGER NOT NULL DEFAULT 0,
					bloom_status    TEXT NOT NULL DEFAULT '',
					bloom_intensity REAL NOT NULL DEFAULT 0,
					game_tick       INTEGER NOT NULL DEFAULT 0,
					observed_utc    TEXT NOT NULL DEFAULT '',
					agent_id        TEXT NOT NULL DEFAULT ''
				, survey_power INTEGER NOT NULL DEFAULT 0);


CREATE TABLE wildlife_species (
					species           TEXT PRIMARY KEY,
					name              TEXT NOT NULL DEFAULT '',
					role              TEXT NOT NULL DEFAULT '',
					max_hull          INTEGER NOT NULL DEFAULT 0,
					max_shield        INTEGER NOT NULL DEFAULT 0,
					danger            TEXT NOT NULL DEFAULT '',
					danger_scanned_utc TEXT NOT NULL DEFAULT '',
					habitats          TEXT NOT NULL DEFAULT '',
					first_seen_utc    TEXT NOT NULL DEFAULT '',
					last_seen_utc     TEXT NOT NULL DEFAULT ''
				, scan_traits TEXT NOT NULL DEFAULT '', scan_revealed TEXT NOT NULL DEFAULT '', ranchable INTEGER NOT NULL DEFAULT 0, description TEXT NOT NULL DEFAULT '');


CREATE TABLE wildlife_stage_lore (
					species      TEXT NOT NULL,
					stage        TEXT NOT NULL DEFAULT '',
					display_name TEXT NOT NULL DEFAULT '',
					description  TEXT NOT NULL DEFAULT '',
					scanned_utc  TEXT NOT NULL DEFAULT '', max_hull INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (species, stage)
				);


CREATE TABLE wildlife_surveys (
					id             INTEGER PRIMARY KEY AUTOINCREMENT,
					system_id      TEXT NOT NULL DEFAULT '',
					poi_id         TEXT NOT NULL DEFAULT '',
					poi_type       TEXT NOT NULL DEFAULT '',
					source         TEXT NOT NULL DEFAULT '',
					species_seen   INTEGER NOT NULL DEFAULT 0,
					creatures_seen INTEGER NOT NULL DEFAULT 0,
					game_tick      INTEGER NOT NULL DEFAULT 0,
					observed_utc   TEXT NOT NULL DEFAULT '',
					agent_id       TEXT NOT NULL DEFAULT ''
				, survey_power INTEGER NOT NULL DEFAULT 0);


CREATE TABLE wreck_sightings (
					wreck_id            TEXT PRIMARY KEY,
					type                TEXT NOT NULL DEFAULT '',
					ship_class          TEXT NOT NULL DEFAULT '',
					poi_id              TEXT NOT NULL DEFAULT '',
					system_id           TEXT NOT NULL DEFAULT '',
					victim_name         TEXT NOT NULL DEFAULT '',
					killer_name         TEXT NOT NULL DEFAULT '',
					modules_json        TEXT NOT NULL DEFAULT '',
					cargo_json          TEXT NOT NULL DEFAULT '',
					insurance_policy_id TEXT NOT NULL DEFAULT '',
					towed_by            TEXT NOT NULL DEFAULT '',
					salvage_value       INTEGER NOT NULL DEFAULT 0,
					expire_tick         INTEGER NOT NULL DEFAULT 0,
					seen_tick           INTEGER NOT NULL DEFAULT 0,
					seen_at             TEXT NOT NULL DEFAULT '',
					seen_by             TEXT NOT NULL DEFAULT '',
					status              TEXT NOT NULL DEFAULT 'open'
				, tow_failures INTEGER NOT NULL DEFAULT 0);


CREATE TABLE xp_observations (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    agent_id TEXT NOT NULL,
    action TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '',
    source TEXT NOT NULL DEFAULT 'action',
    skill_id TEXT NOT NULL,
    xp_delta REAL NOT NULL,
    level_delta INTEGER NOT NULL DEFAULT 0,
    level_before INTEGER NOT NULL,
    level_after INTEGER NOT NULL,
    game_tick INTEGER NOT NULL,
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    mission_id TEXT DEFAULT NULL,
    quantity INTEGER NOT NULL DEFAULT 1
);


-- ============================================================================
-- INDEXES
-- ============================================================================

CREATE INDEX faction_facilities_faction ON faction_facilities(faction_id);

CREATE INDEX faction_members_faction   ON faction_members(faction_id);

CREATE INDEX faction_missions_faction ON faction_missions(faction_id);

CREATE INDEX faction_orders_faction ON faction_orders(faction_id);

CREATE INDEX faction_relations_faction  ON faction_relations(faction_id);

CREATE INDEX faction_rooms_faction      ON faction_rooms(faction_id);

CREATE INDEX faction_storage_faction    ON faction_storage(faction_id);

CREATE INDEX idx_agent_ships_class ON agent_ships(class_id);

CREATE INDEX idx_agent_ships_owner ON agent_ships(owner_id);

CREATE INDEX idx_anomalies_poi ON anomalies(poi_id, status);

CREATE INDEX idx_anomalies_system ON anomalies(system_id, status);

CREATE INDEX idx_anomalies_type_severity ON anomalies(type, severity, detected_at DESC);

CREATE INDEX idx_base_facilities_category ON base_facilities(category);

CREATE INDEX idx_base_facilities_recipe ON base_facilities(recipe_id);

CREATE INDEX idx_base_market_base_id ON base_market(base_id);

CREATE INDEX idx_base_market_item_id ON base_market(item_id);

CREATE INDEX idx_bases_poi_id ON bases(poi_id);

CREATE INDEX idx_change_snapshots_agent ON change_snapshots(detected_by, detected_at DESC);

CREATE INDEX idx_change_snapshots_entity ON change_snapshots(entity_type, entity_id, detected_at DESC);

CREATE INDEX idx_change_snapshots_system ON change_snapshots(system_id, detected_at DESC);

CREATE INDEX idx_connection_metrics_from ON connection_metrics(from_system, avg_fuel_cost ASC);

CREATE INDEX idx_connections_from ON connections(from_system);

CREATE INDEX idx_connections_to ON connections(to_system);

CREATE INDEX idx_danger_zones_level ON danger_zones(danger_level DESC);

CREATE INDEX idx_experiences_agent_id ON experiences(agent_id, time DESC);

CREATE INDEX idx_faction_intel_mines_system ON faction_intel_mines(faction_id, system_id);

CREATE INDEX idx_faction_intel_pois_hazard ON faction_intel_pois(hazard_severity);

CREATE INDEX idx_faction_intel_pois_system ON faction_intel_pois(faction_id, system_id);

CREATE INDEX idx_faction_intel_resources_item ON faction_intel_resources(resource_id);

CREATE INDEX idx_hostile_loadouts_type ON hostile_loadouts(hostile_type);

CREATE INDEX idx_hostile_sightings_id ON hostile_sightings(hostile_id);

CREATE INDEX idx_hostile_sightings_where ON hostile_sightings(system_id, poi_id);

CREATE INDEX idx_item_ammo_type ON item_ammo(ammo_type);

CREATE INDEX idx_item_consumable_effects_type ON item_consumable_effects(effect_type);

CREATE INDEX idx_item_modules_type ON item_modules(type);

CREATE INDEX idx_item_modules_type_id ON item_modules(type_id);

CREATE INDEX idx_item_weapons_ammo_type ON item_weapons(ammo_type);

CREATE INDEX idx_item_weapons_damage_type ON item_weapons(damage_type);

CREATE INDEX idx_items_category ON items(category);

CREATE INDEX idx_mission_completions_template
					ON mission_completions(template_id);

CREATE INDEX idx_mission_locations_base    ON mission_template_locations(base_id);

CREATE INDEX idx_mission_objectives_mission ON mission_objectives(mission_id);

CREATE INDEX idx_mission_prerequisites_requires
					ON mission_prerequisites(requires_mission_id);

CREATE INDEX idx_mission_templates_exclusive_base
					ON mission_templates(exclusive_base_id);

CREATE INDEX idx_mission_templates_faction ON mission_templates(faction_id);

CREATE INDEX idx_mission_templates_type    ON mission_templates(type);

CREATE INDEX idx_players_empire ON players(empire);

CREATE INDEX idx_poi_location_effects_category ON poi_location_effects(category);

CREATE INDEX idx_pois_expires_at ON pois(expires_at);

CREATE INDEX idx_pois_hazard ON pois(hazard_severity) WHERE hazard_severity > 0;

CREATE INDEX idx_pois_system_id ON pois(system_id);

CREATE INDEX idx_public_facilities_recipe ON public_facilities(recipe_id);

CREATE INDEX idx_recipes_category ON recipes(category);

CREATE INDEX idx_relic_interactions_outcome ON relic_interactions(outcome);

CREATE INDEX idx_resource_history_poi_resource ON resource_history(poi_id, resource_id, game_tick DESC);

CREATE INDEX idx_resource_history_tick ON resource_history(game_tick DESC);

CREATE INDEX idx_seen_prize_events_place ON seen_prize_events(system_id, tick);

CREATE INDEX idx_seen_prize_events_prize ON seen_prize_events(prize_id, tick);

CREATE INDEX idx_ship_captures_battle ON ship_captures(battle_id);

CREATE INDEX idx_ship_captures_captor ON ship_captures(captor_id, tick DESC);

CREATE INDEX idx_ship_captures_owner ON ship_captures(former_owner_id, tick DESC);

CREATE INDEX idx_ship_listings_class ON ship_listings(class_id, captured_at DESC);

CREATE INDEX idx_ship_listings_station ON ship_listings(station_id, captured_at DESC);

CREATE INDEX idx_ship_modules_ship ON ship_modules(ship_id);

CREATE INDEX idx_ships_class ON ships(class);

CREATE INDEX idx_ships_faction ON ships(faction);

CREATE INDEX idx_shipyard_quotes_ship_class
					ON shipyard_quotes(ship_class);

CREATE INDEX idx_skills_category ON skills(category);

CREATE INDEX idx_storage_snapshot_items_snapshot ON storage_snapshot_items(snapshot_id);

CREATE INDEX idx_storage_snapshot_ships_snapshot ON storage_snapshot_ships(snapshot_id);

CREATE INDEX idx_storage_snapshots_agent ON storage_snapshots(agent_id);

CREATE INDEX idx_wildlife_attacks_damage_type ON wildlife_attacks(damage_type);

CREATE INDEX idx_wildlife_attacks_species ON wildlife_attacks(species);

CREATE INDEX idx_wildlife_kill_drops_item ON wildlife_kill_drops(item_id);

CREATE INDEX idx_wildlife_kills_species ON wildlife_kills(species, killed_utc DESC);

CREATE INDEX idx_wildlife_obs_species_stage
					ON wildlife_observations(species, stage, max_hull);

CREATE INDEX idx_wildlife_obs_tick
					ON wildlife_observations(game_tick);

CREATE INDEX idx_wildlife_sightings_place ON wildlife_sightings(system_id, poi_id, observed_utc DESC);

CREATE INDEX idx_wildlife_sightings_species ON wildlife_sightings(species, observed_utc DESC);

CREATE INDEX idx_wildlife_surveys_place
					ON wildlife_surveys(system_id, poi_id, game_tick DESC);

CREATE INDEX idx_wildlife_surveys_time
					ON wildlife_surveys(observed_utc DESC);

CREATE INDEX idx_wreck_sightings_status ON wreck_sightings(status);

CREATE INDEX idx_xp_obs_action ON xp_observations(action);

CREATE INDEX idx_xp_obs_agent ON xp_observations(agent_id);

CREATE INDEX idx_xp_obs_skill ON xp_observations(skill_id);

CREATE INDEX idx_xp_obs_source ON xp_observations(source);

CREATE INDEX market_buy_orders_item ON market_buy_orders(item_id);

CREATE INDEX market_buy_orders_station_item ON market_buy_orders(station_id, item_id);

CREATE INDEX market_demand_history_item ON market_demand_history(item_id, bucket_utc);

CREATE INDEX market_sell_orders_item ON market_sell_orders(item_id);

CREATE INDEX market_sell_orders_station_item ON market_sell_orders(station_id, item_id);

CREATE INDEX market_supply_history_item ON market_supply_history(item_id, bucket_utc);

CREATE INDEX passengers_citizenship ON passengers(citizenship);

CREATE INDEX passengers_name ON passengers(name);

CREATE UNIQUE INDEX seen_events_observation
					ON seen_player_events(observer_id, player_id, system_id, tick) WHERE tick > 0;

CREATE INDEX seen_events_player_time ON seen_player_events(player_id, seen_at_utc);

CREATE INDEX seen_events_system_time ON seen_player_events(system_id, seen_at_utc);

CREATE INDEX seen_player_ships_class ON seen_player_ships(ship_class);

CREATE INDEX seen_players_faction   ON seen_players(faction_id);

CREATE INDEX seen_players_last_seen ON seen_players(last_seen_utc);

CREATE INDEX seen_players_username  ON seen_players(username);

CREATE UNIQUE INDEX seen_prize_observation
					ON seen_prize_events(observer_id, prize_id, system_id, tick) WHERE tick > 0;

CREATE INDEX seen_sightings_last   ON seen_player_sightings(last_seen_utc);

CREATE INDEX seen_sightings_system ON seen_player_sightings(system_id, bucket_hour_utc);


-- ============================================================================
-- MIGRATION VERSION RECORDS
-- ============================================================================

INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (59, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (60, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (61, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (62, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (63, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (64, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (65, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (66, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (67, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (68, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (69, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (70, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (71, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (72, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (73, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (74, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (75, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (76, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (77, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (78, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (79, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (80, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (81, datetime('now'));
INSERT OR IGNORE INTO schema_migrations (version, applied_at) VALUES (82, datetime('now'));

