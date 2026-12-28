package assets

import (
	"context"
	"testing"
	"time"
)

func newFactionLogClient(replies ...string) *actionLogClient {
	c := newActionLogClient(replies...)
	c.state.Player.FactionID = "f1"

	return c
}

// A seeded first pass starts at the seed, sends the faction filter on every
// poll, stores into the faction table only, and resumes from its own cursor.
func TestCaptureFactionLog_SeededWalkAndResume(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 19, 0, 0, 0, time.UTC)

	short := `{"entries":[{"id":700,"event_type":"faction.maintenance_paid","created_at":"2026-12-28T18:31:51Z","data":{"labor_cost":150,"facility":"Bombardment Battery"}}],"next_since_id":700}`
	c := newFactionLogClient(fullPage(500), short)

	res, err := CaptureFactionLog(ctx, c, st, 499, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Polls != 2 || res.Inserted != actionLogPageSize+1 || !res.CaughtUp || res.Cursor != 700 {
		t.Errorf("first pass = %+v", res)
	}
	if len(c.polls) != 2 || c.polls[0] != 499 {
		t.Errorf("polls = %v, want the first at the seed 499", c.polls)
	}
	if n, _ := st.CountActionLogEvents(ctx, ""); n != 0 {
		t.Errorf("%d rows leaked into action_log_events", n)
	}
	var n int
	var labor string
	if err = st.db.QueryRow(`SELECT COUNT(*), MAX(CASE WHEN event_id=700 THEN json_extract(data_json,'$.labor_cost') END)
		FROM faction_log_events WHERE faction_id='f1'`).Scan(&n, &labor); err != nil {
		t.Fatal(err)
	}
	if n != actionLogPageSize+1 || labor != "150" {
		t.Errorf("stored %d rows, labor_cost %q", n, labor)
	}

	// The seed is ignored once a cursor exists, and a re-fetched id is not stored twice.
	c2 := newFactionLogClient(short)
	res, err = CaptureFactionLog(ctx, c2, st, 1, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(c2.polls) != 1 || c2.polls[0] != 700 || res.Inserted != 0 || !res.CaughtUp {
		t.Errorf("second pass polls %v res %+v", c2.polls, res)
	}
	cur, ok, err := st.LoadFactionLogCursor(ctx, "f1")
	if err != nil || !ok || cur.NextSinceID != 700 || cur.EventsStored != int64(actionLogPageSize+1) || !cur.CaughtUp {
		t.Errorf("cursor = %+v ok=%v err=%v", cur, ok, err)
	}
}

func TestCaptureFactionLog_BudgetAndUnseededStart(t *testing.T) {
	st := openTestStore(t)
	pages := make([]string, 0, factionLogPollsPerRun+5)
	for i := range factionLogPollsPerRun + 5 {
		pages = append(pages, fullPage(int64(1000+i*actionLogPageSize)))
	}
	c := newFactionLogClient(pages...)
	res, err := CaptureFactionLog(context.Background(), c, st, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if res.Polls != factionLogPollsPerRun || res.CaughtUp {
		t.Errorf("res = %+v, want %d polls and not caught up", res, factionLogPollsPerRun)
	}
	if c.polls[0] != 1 {
		t.Errorf("unseeded walk started at %d, want 1", c.polls[0])
	}
}

// A failed first poll (the slow oldest-first read) keeps the cursor where it was.
func TestCaptureFactionLog_PollFailureAndNoFaction(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()
	c := newFactionLogClient()
	c.err = context.DeadlineExceeded
	res, err := CaptureFactionLog(ctx, c, st, 42, time.Now())
	if err != nil || res.Polls != 0 || res.Cursor != 42 {
		t.Errorf("res = %+v err = %v", res, err)
	}

	none := newActionLogClient(fullPage(1))
	res, err = CaptureFactionLog(ctx, none, st, 0, time.Now())
	if err != nil || res.Polls != 0 || len(none.polls) != 0 {
		t.Errorf("factionless agent polled: %+v %v", res, err)
	}
}
