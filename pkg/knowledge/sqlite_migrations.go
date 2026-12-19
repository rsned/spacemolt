package knowledge

import (
	"database/sql"
	_ "embed"
	"fmt"

	_ "modernc.org/sqlite"
)

// Migration represents a database schema migration.
//
// Exactly one of sql or fn carries the change. Use fn when the change cannot
// be expressed idempotently in SQLite SQL -- ADD COLUMN being the case that
// matters, since runMigrations decides what to apply from MAX(version), so
// replaying any migration replays every one above it.
type Migration struct {
	version int
	name    string
	sql     string
	fn      func(tx *sql.Tx) error
}

// ensureColumn adds a column only when the table lacks it. SQLite has no
// ADD COLUMN IF NOT EXISTS, and a bare ALTER fails the whole migration on a
// replay.
func ensureColumn(tx *sql.Tx, table, column, decl string) error {
	var n int
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column,
	).Scan(&n); err != nil {
		return fmt.Errorf("inspect %s.%s: %w", table, column, err)
	}
	if n > 0 {
		return nil
	}
	if _, err := tx.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, decl)); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, column, err)
	}
	return nil
}

// collapseFloor is the ledger version a database must have reached to be
// opened by this build. The 1..59 migration chain was collapsed on
// 2026-09-08 into initial_schema.sql, recorded as version 59 so a database
// that came through the old chain (live is exactly at 59) skips it while a
// fresh database gets the whole schema in one statement batch. A database
// with a ledger above 0 but below the floor would silently miss the
// collapsed migrations, so runMigrations refuses it instead.
const collapseFloor = 59

// collapseUpgradeCommit is the last build that still carries the full
// 1..59 chain; it can bring a pre-floor database up to 59.
const collapseUpgradeCommit = "d4350708"

// initialSchemaSQL is the complete schema as of migration 60, dumped from a
// fresh database. Future schema changes are new migration entries; never
// edit this file or an already-applied migration in place.
//
//go:embed initial_schema.sql
var initialSchemaSQL string

// migrations returns all migrations in order.
func migrations() []Migration {
	return []Migration{
		{
			version: collapseFloor,
			name:    "baseline_2026_09_08",
			sql:     initialSchemaSQL,
		},
		{
			// Reconciles the LIVE database with what a fresh one gets.
			// Commit fff8e9cb (2026-05-20) changed the faction_orders /
			// faction_missions primary keys by editing migration 35 in
			// place after the live DB had already applied it, so live kept
			// the old two-column keys; base_market on live still has the
			// pre-collapse column defaults. Audit 2026-09-08: these three
			// tables were the only column-level drift. Each table is
			// rebuilt by copy so any rows present survive (all three were
			// empty on live at audit time).
			version: 60,
			name:    "reconcile_live_shapes",
			sql: `
				-- Hand-built pre-collapse fixtures may lack these tables entirely;
				-- create them in their final shape first so the copy below
				-- always has a source.
				CREATE TABLE IF NOT EXISTS faction_orders (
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
				CREATE TABLE IF NOT EXISTS faction_missions (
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
				CREATE TABLE IF NOT EXISTS base_market (
					id TEXT PRIMARY KEY,
					base_id TEXT NOT NULL,
					item_id TEXT NOT NULL,
					price_each REAL NOT NULL,
					quantity INTEGER NOT NULL,
					is_npc BOOLEAN DEFAULT 1,
					last_updated_tick INTEGER DEFAULT 0,
					FOREIGN KEY (base_id) REFERENCES bases(id) ON DELETE CASCADE
				);

				CREATE TABLE faction_orders_v60_copy AS SELECT * FROM faction_orders;
				DROP TABLE faction_orders;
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
				INSERT OR IGNORE INTO faction_orders
					SELECT faction_id, base_id, order_id, side, item_id, item_name, price_each, quantity, captured_utc
					FROM faction_orders_v60_copy;
				DROP TABLE faction_orders_v60_copy;
				CREATE INDEX IF NOT EXISTS faction_orders_faction ON faction_orders(faction_id);

				CREATE TABLE faction_missions_v60_copy AS SELECT * FROM faction_missions;
				DROP TABLE faction_missions;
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
				INSERT OR IGNORE INTO faction_missions
					SELECT faction_id, base_id, mission_id, title, type, description, giver_name, rewards_json, objectives_json, assigned_player_id, expiration_utc, captured_utc
					FROM faction_missions_v60_copy;
				DROP TABLE faction_missions_v60_copy;
				CREATE INDEX IF NOT EXISTS faction_missions_faction ON faction_missions(faction_id);

				CREATE TABLE base_market_v60_copy AS SELECT * FROM base_market;
				DROP TABLE base_market;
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
				INSERT OR IGNORE INTO base_market
					SELECT id, base_id, item_id, price_each, COALESCE(quantity, 0), COALESCE(is_npc, 0), last_updated_tick
					FROM base_market_v60_copy;
				DROP TABLE base_market_v60_copy;
				CREATE INDEX IF NOT EXISTS idx_base_market_base_id ON base_market(base_id);
				CREATE INDEX IF NOT EXISTS idx_base_market_item_id ON base_market(item_id);
			`,
		},
		{
			version: 61,
			name:    "mission_exclusive_base",
			sql: `
				-- mission_template_locations records where a mission has been
				-- SEEN on a board. It cannot express where a mission can be
				-- TAKEN: single-station is the overwhelming default (11,365 of
				-- 11,389 templates have exactly one row), so a row count is no
				-- evidence of a binding, and a mission nobody has seen listed
				-- has no row at all even when the server states its giver.
				--
				-- These columns hold the authoritative statement instead,
				-- written only from a source that ASSERTS exclusivity -- today
				-- the accept_mission refusal ("This mission is only available
				-- at X"). exclusive_base_id is a RESOLVED base id, never the
				-- display name the refusal quotes.
			`,
			fn: func(tx *sql.Tx) error {
				for _, c := range []struct{ name, decl string }{
					{"exclusive_base_id", "TEXT"},
					{"exclusive_system_id", "TEXT"},
					{"exclusive_source", "TEXT"},
					{"exclusive_seen_tick", "INTEGER"},
					{"exclusive_seen_at", "TEXT"},
				} {
					if err := ensureColumn(tx, "mission_templates", c.name, c.decl); err != nil {
						return err
					}
				}
				_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_mission_templates_exclusive_base
					ON mission_templates(exclusive_base_id)`)
				return err
			},
		},
		{
			version: 62,
			name:    "wildlife_observations",
			sql: `
				-- One row per INDIVIDUAL creature per game tick.
				--
				-- wildlife_species holds one row per species with a max_hull
				-- that only ratchets upward, which stopped being meaningful on
				-- 2026-10-14: leviathan-class hull varies per individual and
				-- creatures are sighted at a growth stage carried in the
				-- display name ("Hoarfrost Leviathan Hatchling" 312 HP vs
				-- "Juvenile Hoarfrost Leviathan" 743). A single species row
				-- therefore reports the largest animal ever seen under a name
				-- that may have been met at any stage.
				--
				-- The PRIMARY KEY is what makes the counts honest. The explore
				-- loop looks twice per POI on purpose, to beat the arrival
				-- race, and both looks land in the SAME tick -- so
				-- (creature_id, game_tick) collapses the duplicate while
				-- leaving a genuine re-sighting at a later tick as its own
				-- row. A naive row count reports a population at twice its
				-- real size.
				--
				-- creature_id is stable as an animal grows, so an individual
				-- accumulates rows whose stage and hull change over its life.
				-- That is the point: a per-stage histogram counts DISTINCT
				-- creature_id WITHIN each stage, so a matured animal still
				-- counts at the stage it was observed in rather than draining
				-- the lower bands as it grows.
				--
				-- stage is derived from name at write time so queries need no
				-- name parsing; name is kept raw beside it so history can be
				-- recomputed if the stage vocabulary gains a word.
				-- stage = '' means MATURE, not unknown.
				--
				-- hull is the live reading and max_hull this individual's own
				-- maximum -- never the species'. A mid-combat hull is the only
				-- evidence that creature damage does not persist out of combat.
				CREATE TABLE IF NOT EXISTS wildlife_observations (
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
				CREATE INDEX IF NOT EXISTS idx_wildlife_obs_species_stage
					ON wildlife_observations(species, stage, max_hull);
				CREATE INDEX IF NOT EXISTS idx_wildlife_obs_tick
					ON wildlife_observations(game_tick);
			`,
		},
		{
			version: 63,
			name:    "wildlife_stage_lore",
			sql: `
				-- One lore entry per (species, growth stage).
				--
				-- A creature's DESCRIPTION varies by stage exactly as its name
				-- does: "A pale hatchling that trails a thin mist of frost. It
				-- is too small to take a frost-lurker alone and lives on
				-- scraps, and it bolts from any ship." is a Hoarfrost
				-- Leviathan HATCHLING, not the species.
				--
				-- wildlife_species holds one row per species and its upsert is
				-- last-write-wins on a non-empty description, so a juvenile
				-- scan overwrote the adult's lore and flipped back on the next
				-- scan of another stage. Canonicalising the NAME made that
				-- worse rather than better: observed live 2026-10-17, every
				-- staged species carried a juvenile description under the
				-- canonical adult name -- the guide said a "Cloudwhale" was
				-- young and a "Hoarfrost Leviathan" was a hatchling.
				--
				-- stage = '' means MATURE, matching wildlife_observations.
				-- display_name keeps the stage-qualified name as scanned, so
				-- the entry can be rendered with the words the server used.
				CREATE TABLE IF NOT EXISTS wildlife_stage_lore (
					species      TEXT NOT NULL,
					stage        TEXT NOT NULL DEFAULT '',
					display_name TEXT NOT NULL DEFAULT '',
					description  TEXT NOT NULL DEFAULT '',
					scanned_utc  TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (species, stage)
				);
			`,
		},
		{
			version: 64,
			name:    "wildlife_stage_lore_hull",
			sql: `
				-- Hull is per stage as much as lore is.
				--
				-- wildlife_species.max_hull only ratchets UP, so it converges
				-- on the ADULT and reports that under a row that may have been
				-- met as a hatchling: hoarfrost read 769 while the hatchling we
				-- killed was 312, so threat assessment off the species row
				-- overestimates a hatchling by 2.5x.
				--
				-- wildlife_observations already gives the observed population
				-- range per stage. This column is the SCAN-sourced figure,
				-- different in provenance and the only per-stage hull available
				-- for a stage get_nearby has never listed. It ratchets up
				-- within its stage, mirroring the species rule one level down,
				-- because individuals vary inside a stage (molt juveniles run
				-- 481-691).
			`,
			fn: func(tx *sql.Tx) error {
				return ensureColumn(tx, "wildlife_stage_lore", "max_hull", "INTEGER NOT NULL DEFAULT 0")
			},
		},
		{
			version: 65,
			name:    "bases_type_and_wrecked",
			sql: `
				-- A base is not always somewhere we can dock.
				--
				-- /api/stations returns type (station|outpost) and wrecked, and
				-- stations-refresh has always PARSED type and thrown it away --
				-- bases had no column for it. So from the knowledge base an
				-- outpost, a wrecked station and a healthy one are
				-- indistinguishable, and the fleet can only learn the
				-- difference by flying there and being refused.
				--
				-- type=outpost is faction-members-only, explicitly. 21 of 87
				-- bases are outposts and every one offers zero services. On
				-- 2026-10-21 johnny_cab (a roaming taxi, no home pin) drifted
				-- onto Ironlight Argon Shoal -- an outpost -- cached "docked",
				-- and failed every send_gift with not_docked for hours while
				-- the status file reported it healthy and docked.
				--
				-- Two distinct traps, both invisible until now:
				--   * lhs_1140 holds BOTH Ironlight Crossroads (station) and
				--     Ironlight Argon Shoal (outpost). Pick wrong, get stuck.
				--   * 19 systems hold ONLY outposts. They are effectively
				--     station-less for us -- no fuel, no market, no repair, no
				--     dockable alternative -- and routing there is a dead end
				--     of the same shape as a stronghold.
				--
				-- wrecked is stored but deliberately NOT treated as undockable.
				-- Mera Sanctum is wrecked with zero services yet hosts 89
				-- facilities including one of only two public Backwater Stills,
				-- so it gates SERVICE expectations (fuel/repair/market), never
				-- docking or facility use.
			`,
			fn: func(tx *sql.Tx) error {
				if err := ensureColumn(tx, "bases", "type", "TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}

				return ensureColumn(tx, "bases", "wrecked", "INTEGER NOT NULL DEFAULT 0")
			},
		},
		{
			version: 66,
			name:    "shipyard_quotes_and_ship_licenses",
			sql: `
				-- Passive record of shipyard replies, for the hull production
				-- cost page. shipyard_quotes is append-only (one row per
				-- quote/commission reply); royalty is NULL when the reply
				-- carried no royalty text. ship_licenses keeps the latest
				-- purchase per faction and design.
				CREATE TABLE IF NOT EXISTS shipyard_quotes (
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
				CREATE INDEX IF NOT EXISTS idx_shipyard_quotes_ship_class
					ON shipyard_quotes(ship_class);
				CREATE TABLE IF NOT EXISTS ship_licenses (
					faction_id TEXT NOT NULL,
					ship_class TEXT NOT NULL,
					empire TEXT NOT NULL DEFAULT '',
					agent_id TEXT NOT NULL DEFAULT '',
					cost_paid INTEGER NOT NULL DEFAULT 0,
					tick INTEGER NOT NULL DEFAULT 0,
					seen_at TEXT NOT NULL,
					PRIMARY KEY (faction_id, ship_class)
				);
			`,
			fn: func(tx *sql.Tx) error {
				// The one license CRFT owned when this shipped (bought
				// 2026-11-02, before anything recorded purchases).
				_, err := tx.Exec(`
					INSERT OR IGNORE INTO ship_licenses
						(faction_id, ship_class, empire, agent_id, cost_paid, tick, seen_at)
					VALUES ('e727c0e918d994c72db2978fe5b18edc', 'congregation', 'outerrim',
						'craftsman-1', 1000000, 2301382, '2026-11-02T19:54:20Z')`)

				return err
			},
		},
		{
			version: 67,
			name:    "mission_reputation_prerequisites_completions",
			sql: `
				-- v0.685.0 unlocks: one row per "mission requires mission" edge,
				-- learned from complete_mission / view_completed_mission. The
				-- board's chain_next is set on a handful of templates; this is
				-- the real graph.
				CREATE TABLE IF NOT EXISTS mission_prerequisites (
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
				CREATE INDEX IF NOT EXISTS idx_mission_prerequisites_requires
					ON mission_prerequisites(requires_mission_id);
				-- What a completion actually paid, including standing moves per
				-- empire (reputation_changes). One row per mission instance.
				CREATE TABLE IF NOT EXISTS mission_completions (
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
				);
				CREATE INDEX IF NOT EXISTS idx_mission_completions_template
					ON mission_completions(template_id);
			`,
			fn: func(tx *sql.Tx) error {
				// The board's flat reputation/pirate_rep rewards were dropped.
				if err := ensureColumn(tx, "mission_templates", "rewards_reputation", "INTEGER NOT NULL DEFAULT 0"); err != nil {
					return err
				}
				return ensureColumn(tx, "mission_templates", "rewards_pirate_rep", "INTEGER NOT NULL DEFAULT 0")
			},
		},
		{
			version: 68,
			name:    "poi_hazards",
			// v0.687.0 environmental hazards, one per POI, from get_system /
			// get_poi / survey reads and hazard_warning doses.
			fn: func(tx *sql.Tx) error {
				if err := ensureColumn(tx, "pois", "hazard_type", "TEXT NOT NULL DEFAULT ''"); err != nil {
					return err
				}
				if err := ensureColumn(tx, "pois", "hazard_severity", "INTEGER NOT NULL DEFAULT 0"); err != nil {
					return err
				}
				if err := ensureColumn(tx, "pois", "hazard_seen_tick", "INTEGER NOT NULL DEFAULT 0"); err != nil {
					return err
				}
				_, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_pois_hazard ON pois(hazard_severity) WHERE hazard_severity > 0`)
				return err
			},
		},
		{
			version: 69,
			name:    "mission_completions_recipes_unlocked",
			// v0.687.0: complete_mission reports the recipes it taught.
			fn: func(tx *sql.Tx) error {
				return ensureColumn(tx, "mission_completions", "recipes_unlocked", "TEXT NOT NULL DEFAULT '[]'")
			},
		},
		{
			version: 70,
			name:    "mission_completions_message",
			// The completion dialog (complete_mission "message") was shown and
			// dropped; mission_templates.dialog_complete was empty everywhere.
			fn: func(tx *sql.Tx) error {
				return ensureColumn(tx, "mission_completions", "message", "TEXT NOT NULL DEFAULT ''")
			},
		},
		{
			version: 71,
			name:    "pois_parent_id",
			// v0.692.0: get_poi / get_system name the POI a POI is attached
			// to (a station at a planet; seen at Deep Range).
			fn: func(tx *sql.Tx) error {
				return ensureColumn(tx, "pois", "parent_id", "TEXT NOT NULL DEFAULT ''")
			},
		},
		{
			version: 72,
			name:    "hostiles",
			// Hostiles are non-wildlife enemies that are not players: v0.687
			// Frontier Repeaters (pane / spire / monolith) first. A Repeater
			// Monolith destroyed craftsman-1's Survey Vessel at Gloaming on
			// 2026-11-12. Kept apart from wildlife_* by operator request:
			// they are not creatures (no species, ranching, carcasses).
			// Individuals are stored because a repeater_id persists at its
			// POI, unlike a creature's crt_ id.
			sql: `
				CREATE TABLE IF NOT EXISTS hostile_types (
					hostile_type   TEXT PRIMARY KEY,
					kind           TEXT NOT NULL DEFAULT '',
					class          TEXT NOT NULL DEFAULT '',
					name           TEXT NOT NULL DEFAULT '',
					max_hull       INTEGER NOT NULL DEFAULT 0,
					max_shield     INTEGER NOT NULL DEFAULT 0,
					first_seen_utc TEXT NOT NULL DEFAULT '',
					last_seen_utc  TEXT NOT NULL DEFAULT ''
				);
				CREATE TABLE IF NOT EXISTS hostile_sightings (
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
				CREATE INDEX IF NOT EXISTS idx_hostile_sightings_where ON hostile_sightings(system_id, poi_id);
				CREATE INDEX IF NOT EXISTS idx_hostile_sightings_id ON hostile_sightings(hostile_id);
			`,
		},
		{
			version: 73,
			name:    "hostile_attacks",
			// Per-battle offence of hostiles, the hostile_types twin of
			// wildlife_attacks: what a repeater class shoots with and how hard.
			sql: `
				CREATE TABLE IF NOT EXISTS hostile_attacks (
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
			`,
		},
		{
			version: 74,
			name:    "hostile_loadouts",
			// Fitted modules per individual hostile, from battle-log snapshots
			// ("8x Heavy Pulse Laser" on a Repeater Monolith). Keyed by
			// hostile_id so two identical Monoliths do not double the count;
			// a re-read battle replaces that hostile's rows.
			sql: `
				CREATE TABLE IF NOT EXISTS hostile_loadouts (
					hostile_id   TEXT NOT NULL,
					hostile_type TEXT NOT NULL,
					module_name  TEXT NOT NULL,
					category     TEXT NOT NULL DEFAULT '',
					count        INTEGER NOT NULL DEFAULT 0,
					battle_id    TEXT NOT NULL DEFAULT '',
					observed_utc TEXT NOT NULL DEFAULT '',
					PRIMARY KEY (hostile_id, module_name)
				);
				CREATE INDEX IF NOT EXISTS idx_hostile_loadouts_type ON hostile_loadouts(hostile_type);
			`,
		},
		{
			version: 75,
			name:    "systems_position_source",
			// Where a system's coordinates came from: 'api' (the map, exact),
			// 'estimate' (operator-written; the API gives frontier systems
			// none) or 'measured' (a pathfinder drift reading on arrival).
			// A measurement replaces only an estimate or a (0,0) placeholder.
			// The 19 estimated frontier systems are exactly those with no
			// lane path to Sol on 2026-11-12.
			fn: func(tx *sql.Tx) error {
				if err := ensureColumn(tx, "systems", "position_source", "TEXT NOT NULL DEFAULT 'api'"); err != nil {
					return err
				}
				_, err := tx.Exec(`UPDATE systems SET position_source = 'estimate' WHERE position_source = 'api' AND id IN (
					'ash_pearl','bristle','brushfield','cold_lens','facing_away','far_wick','gloaming',
					'grey_sill','long_night','narrows','quiet_floor','quiet_low','sallow','short_lane',
					'slow_clock','split_lane','still_point','the_sanctum','whitecap')`)
				return err
			},
		},
		{
			version: 76,
			name:    "faction_intel",
			// The faction intel pool (faction_query_intel), stored for any tool
			// or agent to query: one row per system, POI, deposit and lane, as
			// the faction last recorded them. A sync replaces a system's rows.
			// POI hazards (v0.716.0) are also merged into pois.
			sql: `
				CREATE TABLE IF NOT EXISTS faction_intel_systems (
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
				CREATE TABLE IF NOT EXISTS faction_intel_pois (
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
				CREATE INDEX IF NOT EXISTS idx_faction_intel_pois_system ON faction_intel_pois(faction_id, system_id);
				CREATE INDEX IF NOT EXISTS idx_faction_intel_pois_hazard ON faction_intel_pois(hazard_severity);
				CREATE TABLE IF NOT EXISTS faction_intel_resources (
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
				CREATE INDEX IF NOT EXISTS idx_faction_intel_resources_item ON faction_intel_resources(resource_id);
				CREATE TABLE IF NOT EXISTS faction_intel_connections (
					faction_id   TEXT NOT NULL,
					system_id    TEXT NOT NULL,
					to_system_id TEXT NOT NULL,
					distance     INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (faction_id, system_id, to_system_id)
				);
			`,
		},
		{
			version: 77,
			name:    "system_gates",
			// Player-built jump gates (v0.720.0 get_map gate_connections), one
			// row per gate end as the last map import saw it. Kept apart from
			// connections: an online gate is also listed there, but a gate can
			// go offline (unpaid upkeep) or be dismantled, and it charges a toll.
			sql: `
				CREATE TABLE IF NOT EXISTS system_gates (
					from_system       TEXT NOT NULL,
					to_system         TEXT NOT NULL,
					online            INTEGER NOT NULL DEFAULT 0,
					last_updated_tick INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (from_system, to_system)
				);
			`,
		},
		{
			version: 78,
			name:    "relic_interactions",
			// One row per interact_poi attempt at a relic POI, per agent: what
			// the POI prompted, what the server answered, and what came back.
			sql: `
				CREATE TABLE IF NOT EXISTS relic_interactions (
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
				CREATE INDEX IF NOT EXISTS idx_relic_interactions_outcome ON relic_interactions(outcome);
			`,
		},
		{
			version: 79,
			name:    "wreck_sightings",
			// Every wreck a worker has seen (hunters record them), one row
			// per wreck id, so the tow worker can pick ship wrecks to haul to
			// a salvage yard. status: open | taken | gone.
			sql: `
				CREATE TABLE IF NOT EXISTS wreck_sightings (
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
				);
				CREATE INDEX IF NOT EXISTS idx_wreck_sightings_status ON wreck_sightings(status);
			`,
		},
		{
			version: 80,
			name:    "wreck_sightings_tow_failures",
			// Consecutive tow_wreck failures per wreck (cleared when anyone
			// tows it). The tow worker marks a wreck 'skip' after three, and
			// status 'skip' joins 'taken' as sticky across re-sightings.
			// status: open | taken | gone | skip.
			fn: func(tx *sql.Tx) error {
				return ensureColumn(tx, "wreck_sightings", "tow_failures", "INTEGER NOT NULL DEFAULT 0")
			},
		},
		{
			version: 81,
			name:    "faction_intel_mines",
			// Mines a faction member's ship read at a POI (faction_query_intel,
			// v0.774.0), one row per mine type. Replaced per system on every
			// capture like the other faction_intel_* tables. hostile = count -
			// ours; read_at_tick is the reading's mines_read_at_tick (0 for a
			// hand-submitted list).
			sql: `
				CREATE TABLE IF NOT EXISTS faction_intel_mines (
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
				CREATE INDEX IF NOT EXISTS idx_faction_intel_mines_system ON faction_intel_mines(faction_id, system_id);
			`,
		},
		{
			version: 82,
			name:    "poi_location_effects",
			// get_poi location_effects (v0.767.0): the recipe-category
			// modifiers a station anchored at the POI gets (the "anchor" and
			// "star" sources of get_base category_modifiers). Replaced per POI
			// by a get_poi read that carries any; never cleared by one that
			// does not, since other read paths omit the field.
			sql: `
				CREATE TABLE IF NOT EXISTS poi_location_effects (
					poi_id           TEXT NOT NULL,
					category         TEXT NOT NULL,
					extra_output_pct INTEGER NOT NULL DEFAULT 0,
					labor_pct        INTEGER NOT NULL DEFAULT 0,
					speed_pct        INTEGER NOT NULL DEFAULT 0,
					seen_tick        INTEGER NOT NULL DEFAULT 0,
					PRIMARY KEY (poi_id, category)
				);
				CREATE INDEX IF NOT EXISTS idx_poi_location_effects_category ON poi_location_effects(category);
			`,
		},
	}
}

// runMigrations brings db to the current schema version. Each migration
// runs in its own transaction and is recorded in schema_migrations.
func runMigrations(db *sql.DB) error {
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at TEXT NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("failed to create migrations table: %w", err)
	}

	var currentVersion int
	if err := db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&currentVersion); err != nil {
		return fmt.Errorf("failed to get current migration version: %w", err)
	}
	if currentVersion > 0 && currentVersion < collapseFloor {
		return fmt.Errorf("database schema version %d predates the migration collapse (floor %d): "+
			"upgrade it with a build at or before commit %s, then retry",
			currentVersion, collapseFloor, collapseUpgradeCommit)
	}

	for _, m := range migrations() {
		if m.version <= currentVersion {
			continue
		}
		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("failed to begin transaction for migration %d: %w", m.version, err)
		}
		if m.sql != "" {
			if _, err := tx.Exec(m.sql); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("failed to apply migration %d (%s): %w", m.version, m.name, err)
			}
		}
		if m.fn != nil {
			if err := m.fn(tx); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("failed to apply migration %d (%s): %w", m.version, m.name, err)
			}
		}
		if _, err := tx.Exec(
			"INSERT INTO schema_migrations (version, applied_at) VALUES (?, datetime('now'))",
			m.version,
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("failed to record migration %d: %w", m.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("failed to commit migration %d: %w", m.version, err)
		}
	}
	return nil
}
