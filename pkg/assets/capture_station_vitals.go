package assets

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

// StationVitalsTTL is how long base, facility and station-info snapshots are
// kept per station (operator, 2026-12-11): long enough to see two weeks of
// trends from hourly captures, short enough that the tables stay small.
const StationVitalsTTL = 14 * 24 * time.Hour

// stationVitalsTables are pruned together by PruneStationVitals.
var stationVitalsTables = []string{"base_snapshots", "facility_snapshots", "station_info_snapshots"}

// PruneStationVitals deletes baseID's snapshots older than StationVitalsTTL.
// It runs after each capture, so each delete touches at most an hour of rows.
func (s *Store) PruneStationVitals(ctx context.Context, baseID string, now time.Time) error {
	if baseID == "" {
		return nil
	}
	cutoff := rfc3339(now.Add(-StationVitalsTTL))
	for _, t := range stationVitalsTables {
		if _, err := s.db.ExecContext(ctx,
			"DELETE FROM "+t+" WHERE base_id = ? AND captured_at < ?", baseID, cutoff); err != nil {
			return fmt.Errorf("assets: prune %s %s: %w", t, baseID, err)
		}
	}
	return nil
}

// StationInfoSnapshot is one `station info` reading.
type StationInfoSnapshot struct {
	BaseID             string `json:"base_id"`
	Name               string `json:"name"`
	PublicAccess       bool   `json:"public_access"`
	BuildAccess        string `json:"build_access"`
	MarketFeeBps       int64  `json:"market_fee_bps"`
	RefuelPriceEach    int64  `json:"refuel_price_each"`
	RepairPricePerHull int64  `json:"repair_price_per_hull"`
	// Gate is the reply's gate block, present only at a jump-gate end.
	Gate *StationGate `json:"gate"`
	Raw  string       `json:"-"`
}

// GateUpkeep is one gate end's upkeep state: how many cycles its stock covers
// and what it is short of (item -> units per cycle; may be fractional).
type GateUpkeep struct {
	CyclesCovered int64              `json:"upkeep_cycles_covered"`
	Short         map[string]float64 `json:"upkeep_short"`
}

// StationGate is the `gate` block of `station info` at a jump-gate end.
// v0.833.0 added ClosedReason and Partner (the far end's upkeep): before it,
// upkeep_short could silently describe either end.
type StationGate struct {
	Online       bool   `json:"online"`
	ClosedReason string `json:"closed_reason"`
	GateUpkeep
	Partner *GateUpkeep `json:"partner_upkeep"`
}

// shortJSON renders an upkeep_short map for a TEXT column; empty is "".
func shortJSON(m map[string]float64) string {
	if len(m) == 0 {
		return ""
	}
	b, err := json.Marshal(m) // map keys marshal sorted: stable across captures
	if err != nil {
		return ""
	}
	return string(b)
}

// StationInfoFrom decodes a raw `station info` reply. ok is false when the
// reply is unreadable or names no base_id.
func StationInfoFrom(raw []byte) (StationInfoSnapshot, bool) {
	var s StationInfoSnapshot
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil || s.BaseID == "" {
		return StationInfoSnapshot{}, false
	}
	s.Raw = string(raw)
	return s, true
}

// InsertStationInfo appends one station-info reading.
func (s *Store) InsertStationInfo(ctx context.Context, agentID string, si StationInfoSnapshot, now time.Time) error {
	pub := 0
	if si.PublicAccess {
		pub = 1
	}
	var (
		online, cycles, pCycles int64
		reason, short, pShort   string
	)
	if g := si.Gate; g != nil {
		if g.Online {
			online = 1
		}
		reason, cycles, short = g.ClosedReason, g.CyclesCovered, shortJSON(g.Short)
		if g.Partner != nil {
			pCycles, pShort = g.Partner.CyclesCovered, shortJSON(g.Partner.Short)
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO station_info_snapshots (base_id, agent_id, captured_at, name, public_access, build_access,
			market_fee_bps, refuel_price_each, repair_price_per_hull, raw,
			gate_online, gate_closed_reason, gate_cycles_covered, gate_upkeep_short,
			partner_cycles_covered, partner_upkeep_short)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		si.BaseID, agentID, rfc3339(now), si.Name, pub, si.BuildAccess,
		si.MarketFeeBps, si.RefuelPriceEach, si.RepairPricePerHull, si.Raw,
		online, reason, cycles, short, pCycles, pShort)
	if err != nil {
		return fmt.Errorf("assets: insert station info %s: %w", si.BaseID, err)
	}
	return nil
}

// CaptureStationInfo records `station info` at the docked station, which must
// be one our faction owns. A failed read (not docked at ours, server error)
// leaves the history unchanged; an unreadable reply is an error.
func CaptureStationInfo(ctx context.Context, client game.GameClient, st *Store, agentID string, now time.Time) error {
	if st == nil || client == nil {
		return nil
	}
	if state := client.GetState(); state == nil || !state.Doc {
		return nil
	}
	if err := client.RawCommand(ctx, "station", map[string]any{"action": "info"}); err != nil {
		return nil //nolint:nilerr // a source failure must never fail the capture pass
	}
	raw := client.GetRawJSON("station_info")
	si, ok := StationInfoFrom(raw)
	if !ok {
		return fmt.Errorf("assets: station info reply unreadable (%d bytes)", len(raw))
	}
	if err := st.InsertStationInfo(ctx, agentID, si, now); err != nil {
		return err
	}
	return st.PruneStationVitals(ctx, si.BaseID, now)
}
