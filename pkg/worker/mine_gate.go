package worker

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

// Mines (v0.767.0) detonate on battle participants at the POI they were
// placed at and then burn hull for 60-120 ticks; a mined transit lane cost a
// freighter in Ascella on 2026-12-11 (operator report). The gate below runs
// beside the hazard gate: on reaching a new undocked POI it reads get_poi
// once, leaves a POI that shows hostile mines, and refuses to fly into or mine
// at a POI seen mined within mineMemory. It reuses ErrHazardEscape and
// ErrHazardRefused so loops stop the same way they do for a deadly hazard.

// mineMemory is how long a sighting keeps a POI off limits. Launchers burn
// for 60-120 ticks, but how long a placed mine lasts is not published; six
// hours is a guess that a fresh get_poi on a later visit corrects.
const mineMemory = 6 * time.Hour

// mineClient is the slice of game.GameClient the gate needs.
type mineClient interface {
	GetPOI(ctx context.Context) error
	GetState() *game.State
}

// MineIntelSource is the faction intel the gate also consults (v0.774.0):
// the mines any member's ship read at a POI, so a ship refuses a mined POI it
// has never visited. knowledge.SQLiteKB implements it.
type MineIntelSource interface {
	IntelMinesAt(ctx context.Context, poiID string) (knowledge.IntelMineReading, bool, error)
}

// minedPOI returns the recent hostile sighting at the POI ref names, if any:
// this ship's own reading first, else a verified faction-intel reading no
// older than mineMemory. intel may be nil.
func minedPOI(ctx context.Context, intel MineIntelSource, st *game.State, ref string, now time.Time) (game.MineSighting, bool) {
	if st == nil || ref == "" {
		return game.MineSighting{}, false
	}
	id := ref
	if p := systemPOI(st, ref); p != nil {
		id = p.ID
	}
	if s, ok := st.MinesSeen[id]; ok {
		// Our own reading is the freshest truth about this POI, clear or not.
		if s.Recent(now, mineMemory) {
			return s, true
		}
	}
	if st.MinesCheckedPOI == id {
		return game.MineSighting{}, false
	}
	return intelMineSighting(ctx, intel, st, id, now)
}

// intelMineSighting turns faction intel's reading at poiID into a sighting.
// A hand-submitted list (no read tick) is unverified and ignored, and so is
// one older than mineMemory by the game clock.
func intelMineSighting(ctx context.Context, intel MineIntelSource, st *game.State, poiID string, now time.Time) (game.MineSighting, bool) {
	if intel == nil {
		return game.MineSighting{}, false
	}
	r, ok, err := intel.IntelMinesAt(ctx, poiID)
	if err != nil || !ok || r.ReadAtTick <= 0 {
		return game.MineSighting{}, false
	}
	age := time.Duration(0)
	if st.CurrentTick > r.ReadAtTick {
		age = time.Duration(st.CurrentTick-r.ReadAtTick) * game.SleepTick
	}
	if age > mineMemory {
		return game.MineSighting{}, false
	}
	s := game.MineSighting{POIID: poiID, SystemID: r.SystemID, Hostile: r.Hostile, SeenAt: now.Add(-age), FromIntel: true}
	if p := systemPOI(st, poiID); p != nil {
		s.POIName = p.Name
	}
	for _, g := range r.Groups {
		s.Groups = append(s.Groups, serverapi.VisibleMineGroup{MineType: g.MineType, Count: g.Count, Yours: g.Ours})
	}
	return s, true
}

// mineRefusal reports why tokens must not run: travel to, or mining at, a POI
// seen mined. Empty when the command may run.
func mineRefusal(ctx context.Context, intel MineIntelSource, st *game.State, tokens []string, now time.Time) string {
	if st == nil || len(tokens) == 0 {
		return ""
	}
	var ref string
	switch strings.ToLower(tokens[0]) {
	case "travel":
		if len(tokens) < 2 {
			return ""
		}
		ref = tokens[1]
	case "mine":
		if st.Doc {
			return ""
		}
		ref = st.CurrentPOI
	default:
		return ""
	}
	s, ok := minedPOI(ctx, intel, st, ref, now)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%s was seen mined %s ago%s (%s)",
		nonEmpty(s.POIName, s.POIID), now.Sub(s.SeenAt).Round(time.Minute), s.Source(), s.Describe())
}

// mineRefuge plans the way off a mined POI: dock if it has a base (docked
// ships are not in battles), else the nearest POI with no known hazard and no
// known mines, preferring one with a base.
func mineRefuge(ctx context.Context, intel MineIntelSource, st *game.State, now time.Time) [][]string {
	cur := systemPOI(st, st.CurrentPOI)
	if cur != nil && cur.HasBase {
		return [][]string{{"dock"}}
	}
	var bestBase, bestAny *game.POI
	dBase, dAny := -1.0, -1.0
	for i := range st.System.POIs {
		p := &st.System.POIs[i]
		if (cur != nil && p.ID == cur.ID) || p.Hazard.Damaging() {
			continue
		}
		if _, mined := minedPOI(ctx, intel, st, p.ID, now); mined {
			continue
		}
		d := 0.0
		if cur != nil {
			dx, dy := p.Position.X-cur.Position.X, p.Position.Y-cur.Position.Y
			d = dx*dx + dy*dy
		}
		if p.HasBase && (dBase < 0 || d < dBase) {
			bestBase, dBase = p, d
		}
		if dAny < 0 || d < dAny {
			bestAny, dAny = p, d
		}
	}
	switch {
	case bestBase != nil:
		return [][]string{{"travel", bestBase.ID}, {"dock"}}
	case bestAny != nil:
		return [][]string{{"travel", bestAny.ID}}
	}
	return nil
}

// mineGate runs in front of one command. client may be nil (no arrival
// check) and so may intel (own sightings only). It returns ErrHazardRefused
// for a command aimed at a mined POI and ErrHazardEscape after moving the ship
// off one.
func mineGate(ctx context.Context, out io.Writer, client mineClient, intel MineIntelSource, st *game.State, now time.Time,
	tokens []string, run func(context.Context, []string) error,
) error {
	if why := mineRefusal(ctx, intel, st, tokens, now); why != "" {
		fmt.Fprintf(out, "💣 mines: refusing %q: %s\n", strings.Join(tokens, " "), why) //nolint:errcheck
		return fmt.Errorf("%w: %s", ErrHazardRefused, why)
	}
	if st == nil || st.Doc || st.InBattle || st.CurrentPOI == "" || isMovement(tokens) {
		return nil
	}
	if client != nil && st.MinesCheckedPOI != st.CurrentPOI {
		if err := client.GetPOI(ctx); err != nil {
			fmt.Fprintf(out, "💣 mines: get_poi at %s failed: %v\n", st.CurrentPOI, err) //nolint:errcheck
			return nil
		}
		st = client.GetState()
		if st == nil || st.Doc || st.InBattle {
			return nil
		}
	}
	s, ok := minedPOI(ctx, intel, st, st.CurrentPOI, now)
	if !ok {
		return nil
	}
	why := fmt.Sprintf("%d hostile mines at %s (%s)", s.Hostile, nonEmpty(s.POIName, s.POIID), s.Describe())
	plan := mineRefuge(ctx, intel, st, now)
	if plan == nil {
		fmt.Fprintf(out, "💣 mines: %s — no unmined POI known in this system; continuing\n", why) //nolint:errcheck
		return nil
	}
	fmt.Fprintf(out, "💣 mines: %s — leaving before %q\n", why, strings.Join(tokens, " ")) //nolint:errcheck
	for _, step := range plan {
		if err := run(ctx, step); err != nil {
			fmt.Fprintf(out, "💣 mines: escape step %q failed: %v\n", strings.Join(step, " "), err) //nolint:errcheck
			return fmt.Errorf("%w (%s; escape step %q failed: %w)", ErrHazardEscape, why, strings.Join(step, " "), err)
		}
	}
	fmt.Fprintf(out, "💣 mines: escaped (%s)\n", why) //nolint:errcheck
	return fmt.Errorf("%w: %s", ErrHazardEscape, why)
}
