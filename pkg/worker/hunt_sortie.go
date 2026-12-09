package worker

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/huntdecide"
	"github.com/rsned/spacemolt/pkg/reload"
)

// A sortie is one job, dock to dock, across as many grounds as it takes
// (spec: "Sortie shape"). Its state lives in <agent dir>/hunt-sortie.json so
// it survives across Hunt passes and restarts; its start and end are written
// to the decision log. With no AgentID every function here is a no-op on disk
// and the in-memory *Sortie still works.

// huntAgentDir is <AgentsDir or DefaultAgentsDir>/<AgentID>; "" when AgentID
// is empty.
func huntAgentDir(deps HuntDeps) string {
	if deps.AgentID == "" {
		return ""
	}
	return filepath.Join(cmp.Or(deps.AgentsDir, DefaultAgentsDir), deps.AgentID)
}

// huntWho is the name a hunt log line carries.
func huntWho(deps HuntDeps) string {
	return cmp.Or(deps.AgentID, "hunt")
}

// huntLoadSortie returns the open sortie, or nil. A corrupt file (including
// one that decodes with no id) logs once, is removed, and counts as none.
func huntLoadSortie(deps HuntDeps, out io.Writer) *huntdecide.Sortie {
	dir := huntAgentDir(deps)
	if dir == "" {
		return nil
	}
	s, err := huntdecide.LoadSortie(dir)
	if err == nil && s != nil && s.ID == "" {
		err = errors.New("no sortie id")
	}
	if err == nil {
		return s
	}
	fmt.Fprintf(out, "hunt[%s]: sortie file unreadable (%v); treating it as no open sortie\n", huntWho(deps), err) //nolint:errcheck
	if cerr := huntdecide.ClearSortie(dir); cerr != nil {
		fmt.Fprintf(out, "hunt[%s]: %v\n", huntWho(deps), cerr) //nolint:errcheck
	}
	return nil
}

// huntSaveSortie writes the sortie file; a failure is logged and the pass goes on.
func huntSaveSortie(deps HuntDeps, out io.Writer, s *huntdecide.Sortie) {
	dir := huntAgentDir(deps)
	if dir == "" || s == nil {
		return
	}
	if err := s.Save(dir); err != nil {
		fmt.Fprintf(out, "hunt[%s]: sortie file not saved: %v\n", huntWho(deps), err) //nolint:errcheck
	}
}

// huntSortieRecord appends a sortie_start or sortie_end record; a failure is
// logged and the pass goes on.
func huntSortieRecord(ctx context.Context, deps HuntDeps, out io.Writer, typ string, s *huntdecide.Sortie, job huntJob, lo reload.Loadout, result string) {
	if huntAgentDir(deps) == "" {
		return
	}
	now := huntNow(deps)
	rec := huntdecide.SortieRecord{
		Type: typ, At: now, SortieID: s.ID, State: huntDecisionState(ctx, deps, job, s, lo), Result: result,
	}
	if err := deps.Decisions.Append(now, rec); err != nil {
		fmt.Fprintf(out, "hunt[%s]: %s record not written: %v\n", huntWho(deps), typ, err) //nolint:errcheck
	}
}

// huntReadLoadout is the loadout for a record; empty when the ship cannot be read.
func huntReadLoadout(ctx context.Context, deps HuntDeps) reload.Loadout {
	lo, err := reload.FetchLoadout(ctx, deps.Client, deps.KB)
	if err != nil {
		return reload.Loadout{}
	}
	return lo
}

// huntNewSortie starts an in-memory sortie for job: nothing is written until
// huntOpenSortie.
func huntNewSortie(deps HuntDeps, job huntJob) *huntdecide.Sortie {
	s := huntdecide.NewSortie(deps.AgentID, huntNow(deps))
	s.JobKind, s.JobID = huntJobKind(job)
	if st := deps.Client.GetState(); st != nil {
		s.StartTick = st.CurrentTick
		s.ShipClass = st.Ship.ClassID
	}
	return s
}

// huntOpenSortie starts a sortie for job (s, or a new one when s is nil),
// writes the sortie_start record and saves the file.
func huntOpenSortie(ctx context.Context, deps HuntDeps, out io.Writer, job huntJob, lo reload.Loadout, s *huntdecide.Sortie) *huntdecide.Sortie {
	if s == nil {
		s = huntNewSortie(deps, job)
	}
	if huntAgentDir(deps) == "" {
		return s
	}
	huntSortieRecord(ctx, deps, out, "sortie_start", s, job, lo, "")
	huntSaveSortie(deps, out, s)
	fmt.Fprintf(out, "hunt[%s]: sortie %s out for %s %s\n", huntWho(deps), s.ID, s.JobKind, s.JobID) //nolint:errcheck
	return s
}

// huntCloseSortie writes sortie_end, calls deps.ReportSortie(result), and
// clears the file. Nil sortie: no-op.
func huntCloseSortie(ctx context.Context, deps HuntDeps, out io.Writer, s *huntdecide.Sortie, job huntJob, result string) {
	if s == nil {
		return
	}
	huntReleaseClaim(deps)
	result = huntSortieLostShip(deps, out, s, result)
	if dir := huntAgentDir(deps); dir != "" {
		huntSortieRecord(ctx, deps, out, "sortie_end", s, job, huntReadLoadout(ctx, deps), result)
		if err := huntdecide.ClearSortie(dir); err != nil {
			fmt.Fprintf(out, "hunt[%s]: %v\n", huntWho(deps), err) //nolint:errcheck
		}
		fmt.Fprintf(out, "hunt[%s]: sortie %s closed: %s (%d ground(s), %d fight(s), %d kill(s))\n", //nolint:errcheck
			huntWho(deps), s.ID, result, len(s.Grounds), s.Fights, s.Kills)
		if job.home {
			huntNoteHomeSweep(deps, out, s.Kills)
		}
	}
	if deps.ReportSortie != nil {
		deps.ReportSortie(result)
	}
}

// huntSortieLostShip returns ResultDestroyed in place of result when the
// sortie closes in a different hull from the one it left in. On 2026-11-26
// pirate-7 attacked a cloudwhale (3,501 hull, 80 a hit) for a Lumen Oil need,
// died fleeing, respawned in a cobble, and the sortie closed
// returned_damaged: the one result the flee had set.
func huntSortieLostShip(deps HuntDeps, out io.Writer, s *huntdecide.Sortie, result string) string {
	st := deps.Client.GetState()
	if s.ShipClass == "" || st == nil || st.Ship.ClassID == "" || st.Ship.ClassID == s.ShipClass {
		return result
	}
	fmt.Fprintf(out, "hunt[%s]: SHIP DESTROYED on sortie %s: left in a %s, closing in a %s (last engaged: %s)\n", //nolint:errcheck
		huntWho(deps), s.ID, s.ShipClass, st.Ship.ClassID, cmp.Or(s.LastEngaged, "nothing"))
	return huntdecide.ResultDestroyed
}

// huntSortiePending records the result a sortie closes with once docked.
func huntSortiePending(deps HuntDeps, out io.Writer, s *huntdecide.Sortie, result string) {
	s.PendingResult = result
	huntSaveSortie(deps, out, s)
}

// huntSortieJobStub is the job a sortie names, for the record that closes it
// when the job itself is no longer in hand.
func huntSortieJobStub(s *huntdecide.Sortie) huntJob {
	switch s.JobKind {
	case "home":
		return huntJob{boardID: "home grounds", title: "home grounds", home: true}
	case "need":
		return huntJob{boardID: s.JobID, need: &huntNeed{MissionID: s.JobID}}
	}
	return huntJob{boardID: s.JobID, activeID: s.JobID}
}

// huntResume is what a sortie found open out at a ground does this pass.
type huntResume int

const (
	// huntResumeGo: the job is rebuilt; carry on with the sortie.
	huntResumeGo huntResume = iota
	// huntResumeHold: the held missions could not be read; hold the pass and
	// leave the sortie as it is.
	huntResumeHold
	// huntResumeGone: the job is no longer held (expired, completed
	// elsewhere); the sortie ends interrupted.
	huntResumeGone
)

// huntResumeSortieJob rebuilds the job of a sortie found open out at a
// ground: home from the file, a mission or need from the held missions
// (huntResumeJobRead, so every resume gate applies again).
func huntResumeSortieJob(ctx context.Context, deps HuntDeps, out io.Writer, who string, s *huntdecide.Sortie, wildlifeOnly bool) (huntJob, huntResume) {
	if s.JobKind == "home" {
		return huntSortieJobStub(s), huntResumeGo
	}
	job, ok, read := huntResumeJobRead(ctx, deps, out, who, wildlifeOnly)
	if !read {
		fmt.Fprintf(out, "hunt[%s]: sortie %s: held missions unreadable; held for next pass\n", who, s.ID) //nolint:errcheck
		return huntJob{}, huntResumeHold
	}
	if !ok {
		fmt.Fprintf(out, "hunt[%s]: sortie %s: %s %s is no longer held\n", who, s.ID, s.JobKind, s.JobID) //nolint:errcheck
		return huntJob{}, huntResumeGone
	}
	kind, id := huntJobKind(job)
	if kind != s.JobKind || (s.JobID != id && s.JobID != job.activeID && s.JobID != job.boardID) {
		fmt.Fprintf(out, "hunt[%s]: sortie %s was for %s %s, but the held job is %s %s\n", who, s.ID, s.JobKind, s.JobID, kind, id) //nolint:errcheck
		return huntJob{}, huntResumeGone
	}
	return job, huntResumeGo
}

// huntMaxDeliveryResumes is how many passes may carry on one cut-short
// delivery before the ship goes to a station instead: a leg that keeps
// failing must not hold a hunter in open space.
const huntMaxDeliveryResumes = 3

// huntResumeDelivery carries on a need's delivery leg that the last pass left
// unfinished: the sortie is pending interrupted, the need is still held, the
// hull is fit to deliver and the hold has everything the need asks for. It
// reports whether it took the pass. Anything else (parts short, need gone,
// missions unreadable, hull damaged, huntMaxDeliveryResumes spent) is left to
// the ordinary path, which brings the ship in to a station.
func huntResumeDelivery(ctx context.Context, deps HuntDeps, out io.Writer, who string, s *huntdecide.Sortie, wildlifeOnly bool) bool {
	if s.PendingResult != huntdecide.ResultInterrupted || s.JobKind != "need" || s.DeliveryResumes >= huntMaxDeliveryResumes {
		return false
	}
	if _, repaired := huntHullRepaired(deps.Client.GetState()); !repaired {
		return false
	}
	job, res := huntResumeSortieJob(ctx, deps, out, who, s, wildlifeOnly)
	if res != huntResumeGo || job.need == nil {
		return false
	}
	if held := huntReadHeld(ctx, deps, out, *job.need); held < job.need.Quantity {
		return false
	}
	fmt.Fprintf(out, "hunt[%s]: sortie %s: delivery of %d %s was cut short; carrying on from here\n", //nolint:errcheck
		who, s.ID, job.need.Quantity, job.need.ItemID)
	huntStartJob(&deps, job, wildlifeOnly)
	s.DeliveryResumes++
	huntSaveSortie(deps, out, s)
	result := huntdecide.ResultInterrupted
	if huntDeliverNeed(ctx, deps, out, who, job) {
		result = huntdecide.ResultCompleted
		huntSortiePending(deps, out, s, result)
	}
	if st := deps.Client.GetState(); st != nil && st.Doc {
		huntCloseSortie(ctx, deps, out, s, job, result)
	}
	return true
}

// huntResumeHullOK is the hard hull gate in front of a resumed sortie's
// first leg: the hull must be known and at or above huntReturnRepairHull.
// frac is the hull fraction, 0 when unknown.
func huntResumeHullOK(st *game.State) (frac float64, ok bool) {
	if st == nil || st.Ship.MaxHull <= 0 {
		return 0, false
	}
	frac = st.Ship.Hull / st.Ship.MaxHull
	return frac, frac >= huntReturnRepairHull
}

// huntResumeStayAt is the ground a resumed sortie re-reads before moving on:
// the one the ship stands at, when it is the sortie's last ground and held
// quarry there. "" otherwise.
func huntResumeStayAt(s *huntdecide.Sortie, currentPOI string) string {
	if n := len(s.Grounds); n > 0 && currentPOI != "" && s.Grounds[n-1].POI == currentPOI && s.Grounds[n-1].Quarry {
		return currentPOI
	}
	return ""
}

// huntSortieGround takes the sortie to its next ground with quarry, within
// huntMaxSortieGrounds across the sortie. stayAt, when set, is the ground the
// ship already stands at (huntResumeStayAt): it is read first and hunted
// again if quarry is still there, without counting as a new ground. Each
// ground reached is added to s.Grounds and the file saved. ok=false ends the
// pass. PendingResult is no_quarry only when the cap is reached or the search
// ran out of grounds with nothing found; a search cut short (a read error, a
// failed leg, an ambush) sets interrupted. Either way the next pass does not
// resume: it recovers to a station and closes the sortie there.
func huntSortieGround(ctx context.Context, deps HuntDeps, out io.Writer, who string, job huntJob, s *huntdecide.Sortie, wildlifeOnly bool, stayAt string) ([]serverapi.NearbyCreature, bool) {
	predatorAt := ""
	if stayAt != "" {
		quarry, predator, ok := huntReadGround(ctx, deps, out, who, job, wildlifeOnly, stayAt)
		if !ok {
			huntSortiePending(deps, out, s, huntdecide.ResultInterrupted)
			return nil, false
		}
		if len(quarry) > 0 {
			fmt.Fprintf(out, "hunt[%s]: sortie %s: quarry still at %s; hunting on here\n", who, s.ID, stayAt) //nolint:errcheck
			return quarry, true
		}
		if predator {
			predatorAt = stayAt
		}
	}
	remaining := huntMaxSortieGrounds - len(s.Grounds)
	if remaining <= 0 {
		fmt.Fprintf(out, "hunt[%s]: sortie %s has visited %d ground(s), the most one sortie may; %s held for next pass\n", //nolint:errcheck
			who, s.ID, len(s.Grounds), job.boardID)
		huntSortiePending(deps, out, s, huntdecide.ResultNoQuarry)
		huntLeavePredatorGround(ctx, deps, out, who, predatorAt)
		return nil, false
	}
	quarry, reached, ok, end := huntFindQuarry(ctx, deps, out, who, job, wildlifeOnly, s.Visited(), remaining)
	if len(reached) > 0 {
		s.Grounds = append(s.Grounds, reached...)
		huntSaveSortie(deps, out, s)
	}
	if ok {
		return quarry, true
	}
	result := huntdecide.ResultInterrupted
	if end == huntSearchExhausted {
		result = huntdecide.ResultNoQuarry
	}
	huntSortiePending(deps, out, s, result)
	huntLeavePredatorGround(ctx, deps, out, who, predatorAt)
	return nil, false
}

// huntReturnOptions are the options of a return decision: continue only when
// the ship can fire, rearm only with an ammo-fed weapon fitted (not explored
// before the first fight), repair always (never explored).
func huntReturnOptions(st huntdecide.State, s *huntdecide.Sortie) []huntdecide.Option {
	hullFrac := 0.0
	if st.MaxHull > 0 {
		hullFrac = st.Hull / st.MaxHull
	}
	reserve := huntHasReserve(st)
	var opts []huntdecide.Option
	if huntCanFire(st) {
		opts = append(opts, huntdecide.Option{
			ID: huntOptContinue, Features: map[string]any{"hull_frac": hullFrac, "has_reserve": reserve},
		})
	}
	if slices.ContainsFunc(st.Weapons, func(w huntdecide.Weapon) bool { return w.AmmoType != "" }) {
		opts = append(opts, huntdecide.Option{
			ID: huntOptRearm, Features: map[string]any{"has_reserve": reserve, "jumps_to_home": st.JumpsToHome},
			NoExplore: s.Fights < 1,
		})
	}
	opts = append(opts, huntdecide.Option{
		ID: huntOptRepair, Features: map[string]any{"hull_frac": hullFrac, "jumps_to_station": st.JumpsToStation},
		NoExplore: true,
	})
	return opts
}

// huntReturnDecision asks the seam after a fight. Returns huntOptContinue,
// huntOptRearm or huntOptRepair. When nothing can fire no decision is made and
// the return is forced: huntOptRearm. An unreadable ship continues: the hard
// gates between engagements still apply.
func huntReturnDecision(ctx context.Context, deps HuntDeps, out io.Writer, job huntJob, s *huntdecide.Sortie) string {
	who := huntWho(deps)
	lo, err := reload.FetchLoadout(ctx, deps.Client, deps.KB)
	if err != nil {
		fmt.Fprintf(out, "hunt[%s]: return check skipped: %v\n", who, err) //nolint:errcheck
		return huntOptContinue
	}
	st := huntDecisionState(ctx, deps, job, s, lo)
	if !huntCanFire(st) {
		fmt.Fprintf(out, "hunt[%s]: no weapon can fire after the fight; returning to rearm\n", who) //nolint:errcheck
		return huntOptRearm
	}
	opts := huntReturnOptions(st, s)
	choice := huntDecider(deps).Decide(ctx, huntdecide.Decision{
		Kind: huntdecide.KindReturn, SortieID: s.ID, Seq: s.NextSeq(), State: st, Options: opts,
	})
	huntSaveSortie(deps, out, s)
	id := choice.OptionID
	if !slices.ContainsFunc(opts, func(o huntdecide.Option) bool { return o.ID == id }) {
		id = huntOptContinue
	}
	if id != huntOptContinue {
		fmt.Fprintf(out, "hunt[%s]: return decision: %s (%s)\n", who, id, choice.Reason) //nolint:errcheck
	}
	return id
}

// huntHeadHome sets s.PendingResult, saves, and flies to the rearm or repair
// station and docks. The next pass, docked, closes the sortie. A failed leg
// is logged (and a battle escaped); the next pass recovers to a station.
func huntHeadHome(ctx context.Context, deps HuntDeps, out io.Writer, who string, s *huntdecide.Sortie, choice string) {
	result := huntdecide.ResultReturnedDry
	if choice == huntOptRepair {
		result = huntdecide.ResultReturnedDamaged
	}
	huntSortiePending(deps, out, s, result)

	var err error
	if choice == huntOptRepair {
		err = huntGoRepair(ctx, deps, out, who)
	} else {
		err = huntGoRearm(ctx, deps, out, who, huntReadLoadout(ctx, deps))
	}
	if err != nil {
		fmt.Fprintf(out, "hunt[%s]: heading home (%s): %v; the next pass recovers to a station\n", who, result, err) //nolint:errcheck
		huntEscapeBattle(ctx, deps, out, who, "heading home", err)
	}
}

// huntGoRepair flies to the nearest repair station and docks.
func huntGoRepair(ctx context.Context, deps HuntDeps, out io.Writer, who string) error {
	st := deps.Client.GetState()
	if st == nil || deps.KB == nil {
		return errors.New("no position or knowledge base to find a repair station")
	}
	from := cmp.Or(st.System.ID, st.CurrentSystem)
	sys, poi := huntNearestRepairStation(ctx, deps.KB, from, "", huntPoliceFloor(deps))
	if poi == "" {
		return fmt.Errorf("no repair station known within %d jump(s) of %s", huntRepairSearchJumps, from)
	}
	fmt.Fprintf(out, "hunt[%s]: hull %.0f/%.0f; going to repair at %s/%s\n", who, st.Ship.Hull, st.Ship.MaxHull, sys, poi) //nolint:errcheck
	publishActivity(deps.SetActivity, "Hunt · going to repair")
	if err := huntFlyTo(ctx, deps, out, false, sys, poi); err != nil {
		return fmt.Errorf("repair leg to %s: %w", poi, err)
	}
	return nil
}

// huntLoadoutAmmo is the total of fitting ammo items aboard. A stack that
// feeds several weapons counts once.
func huntLoadoutAmmo(lo reload.Loadout) int {
	seen := map[string]bool{}
	n := 0
	for _, e := range lo.Plan {
		for _, c := range e.Candidates {
			if !seen[c.ItemID] {
				seen[c.ItemID] = true
				n += int(c.Quantity)
			}
		}
	}
	return n
}

// huntReloadCounted is huntReload that also reports how many ammo items the
// reload consumed: the drop in fitting ammo aboard across it.
func huntReloadCounted(ctx context.Context, deps HuntDeps, out io.Writer, who string) (armed bool, spent int) {
	lo, err := reload.FetchLoadout(ctx, deps.Client, deps.KB)
	if err != nil {
		fmt.Fprintf(out, "hunt[%s]: reload check skipped: %v\n", who, err) //nolint:errcheck
		return true, 0
	}
	armed = huntReloadPlan(ctx, deps, out, who, lo.Plan)
	if len(lo.Plan) == 0 {
		return armed, 0
	}
	after, err := reload.FetchLoadout(ctx, deps.Client, deps.KB)
	if err != nil {
		return armed, 0
	}
	return armed, max(0, huntLoadoutAmmo(lo)-huntLoadoutAmmo(after))
}
