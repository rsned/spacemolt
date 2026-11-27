package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// WreckSighting is one wreck a worker has seen. Status is "open", "taken" or
// "gone".
type WreckSighting struct {
	WreckID, Type, ShipClass, POIID, SystemID, VictimName, KillerName string
	ModulesJSON, CargoJSON, InsurancePolicyID, TowedBy                string
	SalvageValue                                                      int
	ExpireTick, SeenTick                                              int64
	SeenAt                                                            time.Time
	SeenBy, Status                                                    string
}

// SalvageYard is a base offering the salvage_yard service.
type SalvageYard struct{ BaseID, BaseName, POIID, SystemID string }

// WreckSightingStore keeps wreck sightings and finds salvage yards.
type WreckSightingStore interface {
	UpsertWreckSightings(ctx context.Context, rows []WreckSighting) error
	OpenWreckSightings(ctx context.Context) ([]WreckSighting, error)
	MarkWreckSighting(ctx context.Context, wreckID, status string) error
	SalvageYards(ctx context.Context) ([]SalvageYard, error)
}

var _ WreckSightingStore = (*SQLiteKB)(nil)

// WreckSightingFromAPI converts a server wreck into an open sighting.
func WreckSightingFromAPI(w serverapi.Wreck, seenBy string, seenTick int64, seenAt time.Time) WreckSighting {
	mods, cargo := "", ""
	if len(w.Modules) > 0 {
		if b, err := json.Marshal(w.Modules); err == nil {
			mods = string(b)
		}
	}
	if len(w.Cargo) > 0 {
		if b, err := json.Marshal(w.Cargo); err == nil {
			cargo = string(b)
		}
	}
	return WreckSighting{
		WreckID: w.ID, Type: w.Type, ShipClass: w.ShipClass, POIID: w.POIID, SystemID: w.SystemID,
		VictimName: w.VictimName, KillerName: w.KillerName, ModulesJSON: mods, CargoJSON: cargo,
		InsurancePolicyID: w.InsurancePolicyID, TowedBy: w.TowedByPlayerID, SalvageValue: w.SalvageValue,
		ExpireTick: w.ExpireTick, SeenTick: seenTick, SeenAt: seenAt, SeenBy: seenBy, Status: "open",
	}
}

// UpsertWreckSightings inserts or overwrites sightings. A taken wreck stays
// taken; a gone wreck seen again without a tower is open again.
func (kb *SQLiteKB) UpsertWreckSightings(ctx context.Context, rows []WreckSighting) error {
	tx, err := kb.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("upsert wreck sightings: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, r := range rows {
		status := r.Status
		if status == "" {
			status = "open"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO wreck_sightings
			(wreck_id, type, ship_class, poi_id, system_id, victim_name, killer_name, modules_json, cargo_json,
			 insurance_policy_id, towed_by, salvage_value, expire_tick, seen_tick, seen_at, seen_by, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(wreck_id) DO UPDATE SET
				type=excluded.type, ship_class=excluded.ship_class, poi_id=excluded.poi_id, system_id=excluded.system_id,
				victim_name=excluded.victim_name, killer_name=excluded.killer_name, modules_json=excluded.modules_json,
				cargo_json=excluded.cargo_json, insurance_policy_id=excluded.insurance_policy_id, towed_by=excluded.towed_by,
				salvage_value=excluded.salvage_value, expire_tick=excluded.expire_tick, seen_tick=excluded.seen_tick,
				seen_at=excluded.seen_at, seen_by=excluded.seen_by,
				status = CASE
					WHEN wreck_sightings.status = 'taken' THEN 'taken'
					WHEN wreck_sightings.status = 'gone' AND excluded.towed_by != '' THEN 'gone'
					ELSE excluded.status END`,
			r.WreckID, r.Type, r.ShipClass, r.POIID, r.SystemID, r.VictimName, r.KillerName, r.ModulesJSON, r.CargoJSON,
			r.InsurancePolicyID, r.TowedBy, r.SalvageValue, r.ExpireTick, r.SeenTick, r.SeenAt.UTC().Format(time.RFC3339),
			r.SeenBy, status); err != nil {
			return fmt.Errorf("upsert wreck %s: %w", r.WreckID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("upsert wreck sightings: %w", err)
	}
	return nil
}

// OpenWreckSightings returns every sighting whose status is open.
func (kb *SQLiteKB) OpenWreckSightings(ctx context.Context) ([]WreckSighting, error) {
	rows, err := kb.db.QueryContext(ctx, `SELECT wreck_id, type, ship_class, poi_id, system_id, victim_name, killer_name,
		modules_json, cargo_json, insurance_policy_id, towed_by, salvage_value, expire_tick, seen_tick, seen_at, seen_by, status
		FROM wreck_sightings WHERE status = 'open' ORDER BY wreck_id`)
	if err != nil {
		return nil, fmt.Errorf("open wreck sightings: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []WreckSighting
	for rows.Next() {
		var r WreckSighting
		var seenAt string
		if err := rows.Scan(&r.WreckID, &r.Type, &r.ShipClass, &r.POIID, &r.SystemID, &r.VictimName, &r.KillerName,
			&r.ModulesJSON, &r.CargoJSON, &r.InsurancePolicyID, &r.TowedBy, &r.SalvageValue, &r.ExpireTick, &r.SeenTick,
			&seenAt, &r.SeenBy, &r.Status); err != nil {
			return nil, fmt.Errorf("scan wreck sighting: %w", err)
		}
		if t, err := time.Parse(time.RFC3339, seenAt); err == nil {
			r.SeenAt = t
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkWreckSighting sets a sighting's status (open, taken or gone).
func (kb *SQLiteKB) MarkWreckSighting(ctx context.Context, wreckID, status string) error {
	if _, err := kb.db.ExecContext(ctx, `UPDATE wreck_sightings SET status = ? WHERE wreck_id = ?`, status, wreckID); err != nil {
		return fmt.Errorf("mark wreck %s %s: %w", wreckID, status, err)
	}
	return nil
}

// SalvageYards lists bases offering the salvage_yard service, skipping bases
// whose POI is unknown.
func (kb *SQLiteKB) SalvageYards(ctx context.Context) ([]SalvageYard, error) {
	rows, err := kb.db.QueryContext(ctx, `SELECT b.id, b.name, b.poi_id, p.system_id
		FROM base_services s
		JOIN bases b ON b.id = s.base_id
		JOIN pois p ON p.id = b.poi_id
		WHERE s.service_name = 'salvage_yard' AND s.available = 1 AND b.poi_id != ''
		ORDER BY b.id`)
	if err != nil {
		return nil, fmt.Errorf("salvage yards: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []SalvageYard
	for rows.Next() {
		var y SalvageYard
		if err := rows.Scan(&y.BaseID, &y.BaseName, &y.POIID, &y.SystemID); err != nil {
			return nil, fmt.Errorf("scan salvage yard: %w", err)
		}
		out = append(out, y)
	}
	return out, rows.Err()
}
