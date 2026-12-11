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

// Describe renders the groups as "3x proximity_mine T2, 1x void_mines T1".
func (m MineSighting) Describe() string {
	parts := make([]string, 0, len(m.Groups))
	for _, g := range m.Groups {
		if h := g.Count - g.Yours; h > 0 {
			parts = append(parts, fmt.Sprintf("%dx %s T%d", h, g.MineType, g.Tier))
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

func nonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
