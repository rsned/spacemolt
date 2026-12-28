package assets

import (
	"context"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

// factionLogPollsPerRun bounds one faction-log pass. The faction log is every
// member's faction event in one stream (CRFT: 612,000 entries and about 16,000
// more a day on 2026-12-28), so an hourly task at 40 polls takes in 96,000
// entries a day: it works through that backlog in about a week and then stops
// after a poll or two.
const factionLogPollsPerRun = 40

// CaptureFactionLog walks the agent's faction action log forward from its
// stored cursor: get_action_log with faction_id, which serves every member's
// faction.* events, among them the treasury movements no player log carries
// (faction.maintenance_paid, faction.rent_paid, faction.rent_received).
//
// seed starts a walk that has no cursor yet at that since_id. A fresh walk
// otherwise starts at 1, and the server takes about a minute to find a
// faction's first entry from there, longer than a poll waits, so a first run
// is given the id just below the faction's oldest entry. seed is ignored once
// the walk has advanced.
//
// The cursor is per faction and the inserts are idempotent, but two members
// capturing one faction would each walk the same pages: schedule it on one.
// Nothing is pruned: maintenance and rent rows are the labor ledger.
func CaptureFactionLog(ctx context.Context, client game.GameClient, st *Store, seed int64, now time.Time) (ActionLogResult, error) {
	var res ActionLogResult
	if st == nil || client == nil {
		return res, nil
	}
	factionID := factionLogFactionID(ctx, client)
	if factionID == "" {
		return res, nil // not in a faction, or unidentifiable: a source failure, not a pass failure
	}

	cursor, _, err := st.LoadFactionLogCursor(ctx, factionID)
	if err != nil {
		return res, err
	}
	since := cursor.NextSinceID
	if seed > 0 && since <= actionLogFirstSinceID {
		since = seed // no progress yet, whether or not an earlier pass left a cursor row
	}
	since, caughtUp, err := walkActionLog(ctx, client, map[string]any{"faction_id": factionID},
		max(since, actionLogFirstSinceID), factionLogPollsPerRun, cursor.CaughtUp, &res,
		func(evs []ActionLogEvent) (int, error) { return st.InsertFactionLogEvents(ctx, factionID, evs) })
	if err != nil {
		return res, err
	}
	res.Alerts = nil // plunder alerts belong to the player log

	cursor.NextSinceID = since
	cursor.CaughtUp = caughtUp
	cursor.EventsStored += int64(res.Inserted)
	res.CaughtUp = caughtUp
	res.Cursor = since

	return res, st.SaveFactionLogCursor(ctx, factionID, cursor, now)
}

// factionLogFactionID is the agent's faction, asking the server only when
// login has not populated it.
func factionLogFactionID(ctx context.Context, client game.GameClient) string {
	if state := client.GetState(); state != nil && state.Player.FactionID != "" {
		return state.Player.FactionID
	}
	if err := client.GetStatus(ctx); err != nil {
		return ""
	}
	if state := client.GetState(); state != nil {
		return state.Player.FactionID
	}

	return ""
}
