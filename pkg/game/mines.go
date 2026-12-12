package game

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// Mines (v0.767.0): a mine launcher places mines at a POI, and they detonate
// on battle participants there, then burn hull through shields and armour for
// 60-120 ticks. A mined lane is an ambush: a raider fights at the POI and the
// mines add a blast and a burn to every volley. get_poi lists the mines our
// ship can see at the POI it is at ("mines": [{mine_type, tier, count,
// yours}]); concealed ones may not show.

// MineSighting is what one get_poi read showed at a POI.
type MineSighting struct {
	POIID    string
	POIName  string
	SystemID string
	// Hostile counts the mines we did not place (count - yours).
	Hostile int
	Groups  []serverapi.VisibleMineGroup
	SeenAt  time.Time
	// FromIntel marks a sighting taken from faction intel (another member's
	// ship read it) rather than from this ship's own get_poi or arrival.
	FromIntel bool
}

// Source is " (faction intel)" for an intel sighting, else "".
func (m MineSighting) Source() string {
	if m.FromIntel {
		return " (faction intel)"
	}
	return ""
}

// HostileMineCount sums the visible mines that are not ours.
func HostileMineCount(groups []serverapi.VisibleMineGroup) int {
	n := 0
	for _, g := range groups {
		if h := g.Count - g.Yours; h > 0 {
			n += h
		}
	}
	return n
}

// Recent reports whether the sighting is younger than maxAge at now.
func (m MineSighting) Recent(now time.Time, maxAge time.Duration) bool {
	return m.Hostile > 0 && !m.SeenAt.IsZero() && now.Sub(m.SeenAt) <= maxAge
}

// Describe renders the groups as "3x proximity_mines, 1x void_mines".
func (m MineSighting) Describe() string {
	parts := make([]string, 0, len(m.Groups))
	for _, g := range m.Groups {
		if h := g.Count - g.Yours; h > 0 {
			parts = append(parts, fmt.Sprintf("%dx %s", h, g.MineType))
		}
	}
	return strings.Join(parts, ", ")
}

func copyMineSightings(m map[string]MineSighting) map[string]MineSighting {
	if m == nil {
		return nil
	}
	out := make(map[string]MineSighting, len(m))
	for k, v := range m {
		v.Groups = append([]serverapi.VisibleMineGroup(nil), v.Groups...)
		out[k] = v
	}
	return out
}

// recordMinesLocked notes what a get_poi read showed at poi: a sighting when
// it lists hostile mines, a cleared entry when it lists none. It marks poi as
// checked and returns the alert line to log (empty when there is nothing to
// report). Caller holds c.mu.
func (c *Client) recordMinesLocked(poi POI, payload map[string]any) string {
	var groups []serverapi.VisibleMineGroup
	if raw, ok := payload["mines"]; ok {
		if data, err := json.Marshal(raw); err == nil {
			_ = json.Unmarshal(data, &groups)
		}
	}
	c.state.MinesCheckedPOI = poi.ID
	hostile := HostileMineCount(groups)
	if hostile == 0 {
		delete(c.state.MinesSeen, poi.ID)
		return ""
	}
	if c.state.MinesSeen == nil {
		c.state.MinesSeen = map[string]MineSighting{}
	}
	s := MineSighting{
		POIID: poi.ID, POIName: poi.Name, SystemID: c.state.CurrentSystem,
		Hostile: hostile, Groups: groups, SeenAt: time.Now(),
	}
	c.state.MinesSeen[poi.ID] = s
	return alertTag("MINES", stderrIsTTY()) + fmt.Sprintf("💣 MINES: %d hostile at %s (%s): %s",
		hostile, nonEmptyStr(poi.Name, poi.ID), c.state.CurrentSystem, s.Describe())
}

// recordArrivalMinesLocked reads the mines a travel or jump arrival lists
// (v0.774.0) for the POI the ship just reached. The server omits the list when
// the ship sees none, so an arrival is a full check of that POI and saves the
// mine gate its own get_poi. Caller holds c.mu and has already set CurrentPOI.
func (c *Client) recordArrivalMinesLocked(payload map[string]any) string {
	id := c.state.CurrentPOI
	if id == "" {
		return ""
	}
	poi := POI{ID: id}
	for _, p := range c.state.System.POIs {
		if p.ID == id {
			poi = p
			break
		}
	}
	return c.recordMinesLocked(poi, payload)
}

func nonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
