package wake

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/overmind/control"
	"github.com/rsned/spacemolt/pkg/persona/fleetid"
	"github.com/rsned/spacemolt/pkg/persona/presence"
)

const wildlifeKillsSchema = `CREATE TABLE wildlife_kills (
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
CREATE INDEX idx_wildlife_kills_species ON wildlife_kills(species, killed_utc DESC);`

func testIdentity(t *testing.T) *fleetid.Identity {
	t.Helper()
	root := t.TempDir()
	for agent, pid := range map[string]string{"marketbot_home": "pid-mb", "pirate-8": "pid-p8"} {
		dir := filepath.Join(root, agent)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		body := fmt.Sprintf(`{"username":"%s","player_id":"%s"}`, agent, pid)
		if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	id, err := fleetid.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// on is the speech set every Keep test pilot has switched on.
var on = map[string]bool{"system": true, "local": true, "faction": true}

var cfg = FilterConfig{NPCSenderPatterns: []string{"[NPC]", "Dockmaster"}, AdPatterns: []string{"buy cheap"}}

func TestFilterDropsOwnAndNPC(t *testing.T) {
	id := testIdentity(t)
	kept := 0
	for i := range 30 {
		m := mbox.Message{Channel: "system", SenderID: "pid-mb", Sender: "marketbot_home", Content: "selling ore"}
		if i%2 == 1 {
			m = mbox.Message{Channel: "system", SenderID: "npc-1", Sender: "Station DOCKMASTER", Content: "docking"}
		}
		if ok, _ := Keep(m, "pid-p8", on, id, cfg); ok {
			kept++
		}
	}
	if kept != 0 {
		t.Fatalf("kept %d, want 0", kept)
	}
}

func TestFilterIgnoresNameCopy(t *testing.T) {
	id := testIdentity(t)
	// An outsider copying an own-fleet name is still an outsider.
	m := mbox.Message{Channel: "system", SenderID: "pid-x", Sender: "marketbot_home", Content: "hello"}
	if ok, _ := Keep(m, "pid-p8", on, id, cfg); !ok {
		t.Fatal("outsider with copied name dropped")
	}
}

func TestFilterKeepsAddressedOutside(t *testing.T) {
	id := testIdentity(t)
	m := mbox.Message{Channel: "local", SenderID: "pid-x", Sender: "Rando", Content: "hey blackbeard, got fuel?"}
	if ok, r := Keep(m, "pid-p8", on, id, cfg); !ok {
		t.Fatalf("dropped: %s", r)
	}
	if !Addresses(m.Content, "Pirate-8", []string{"Blackbeard"}) {
		t.Fatal("aka not matched")
	}
}

func TestAddressesWholeWord(t *testing.T) {
	if Addresses("also, that's all", "Al", nil) {
		t.Fatal("Al matched inside words")
	}
	if !Addresses("hi AL!", "Al", nil) {
		t.Fatal("Al not matched case-insensitively")
	}
	if Addresses("anything", "", []string{""}) {
		t.Fatal("empty names matched")
	}
}

func TestFilterDropsSelfAndAds(t *testing.T) {
	id := testIdentity(t)
	if ok, r := Keep(mbox.Message{SenderID: "pid-p8"}, "pid-p8", on, id, cfg); ok || r != "self" {
		t.Fatalf("self: %v %s", ok, r)
	}
	if ok, r := Keep(mbox.Message{Channel: "system", SenderID: "o", Content: "BUY CHEAP creds"}, "pid-p8", on, id, cfg); ok || r != "ad" {
		t.Fatalf("ad: %v %s", ok, r)
	}
}

func TestFilterUnaddressedOutsideIsAmbient(t *testing.T) {
	id := testIdentity(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	m := mbox.Message{Channel: "system", SenderID: "pid-x", Sender: "Rando", Content: "anyone selling fuel?", SystemID: "sol"}
	if ok, r := Keep(m, "pid-p8", on, id, cfg); !ok {
		t.Fatalf("dropped: %s", r)
	}
	c := NewCoalescer(0)
	c.Names = func(string) (string, []string) { return "pirate-8", []string{"Blackbeard"} }
	c.Add("pirate-8", m, now)
	got := c.Due(now.Add(DefaultWindow))
	if len(got) != 1 || got[0].Kind != KindAmbient || !got[0].Outside || got[0].System != "sol" {
		t.Fatalf("got %+v", got)
	}
	m.Content = "yo Blackbeard"
	c.Add("pirate-8", m, now)
	got = c.Due(now.Add(DefaultWindow))
	if len(got) != 1 || got[0].Kind != KindAddressed {
		t.Fatalf("got %+v", got)
	}
}

func TestEmpireOfficialBecomesAlert(t *testing.T) {
	id := testIdentity(t)
	for _, m := range []mbox.Message{
		{SenderID: "solarian", EmpireOfficial: true, Content: "notice"},
		{SenderID: "x", Channel: "private", Content: "psst"},
		{SenderID: "x", Channel: "admin", Content: "psst"},
		{SenderID: "x", Channel: "support", Content: "psst"},
	} {
		if ok, r := Keep(m, "pid-p8", on, id, cfg); ok || r != "alert" {
			t.Fatalf("%+v: keep=%v reason=%q", m, ok, r)
		}
	}
}

func TestCoalescerMergesWithinWindow(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c := NewCoalescer(4 * time.Minute)
	for i := range 3 {
		c.Add("pirate-8", mbox.Message{Content: fmt.Sprint(i)}, t0.Add(time.Duration(i)*time.Minute))
	}
	// The window closes MaxHold after the FIRST message, even though the
	// last one arrived only two minutes before.
	if got := c.Due(t0.Add(MaxHold - time.Second)); len(got) != 0 {
		t.Fatalf("early: %+v", got)
	}
	got := c.Due(t0.Add(MaxHold))
	if len(got) != 1 || len(got[0].Messages) != 3 || !got[0].At.Equal(t0.Add(MaxHold)) {
		t.Fatalf("got %+v", got)
	}
	if again := c.Due(t0.Add(time.Hour)); len(again) != 0 {
		t.Fatal("trigger emitted twice")
	}
}

func TestArrivalOnSystemChangeOnly(t *testing.T) {
	// Status.System is a display name; arrivals key on the system id.
	mk := func(sys string) presence.Presence {
		return presence.Presence{SystemID: sys, POIID: sys + "_station", Status: control.Status{System: "Name of " + sys}}
	}
	prev := map[string]presence.Presence{"a": mk("sol"), "b": mk("sol")}
	cur := map[string]presence.Presence{"a": mk("sol"), "b": mk("beid"), "c": mk("lhs")}
	got := ArrivalTriggers(prev, cur)
	if len(got) != 1 || got[0].Pilot != "b" || got[0].System != "beid" || got[0].POI != "beid_station" || got[0].Kind != KindArrival {
		t.Fatalf("got %+v", got)
	}
}

func TestKillTriggersSinceCursor(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(wildlifeKillsSchema); err != nil {
		t.Fatal(err)
	}
	ins := func(id, agent, utc string) {
		t.Helper()
		if _, err2 := db.Exec(`INSERT INTO wildlife_kills (creature_id, game_tick, species, system_id, killed_utc, agent_id)
			VALUES (?, 1, 'moltling', 'beid', ?, ?)`, id, utc, agent); err2 != nil {
			t.Fatal(err2)
		}
	}
	ins("c1", "pirate-8", "2026-12-04T19:16:26Z")
	ins("c2", "pirate-8", "2026-12-04T19:20:00Z")
	ins("c3", "other", "2026-12-04T19:30:00Z")
	ins("c4", "pirate-8", "2026-12-04T10:00:00Z")

	since := time.Date(2026, 12, 4, 19, 0, 0, 0, time.UTC)
	got, cur, err := KillTriggers(db, []string{"pirate-8"}, since)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Kind != KindKill || got[0].System != "beid" {
		t.Fatalf("got %+v", got)
	}
	if want := time.Date(2026, 12, 4, 19, 20, 0, 0, time.UTC); !cur.Equal(want) {
		t.Fatalf("cursor %v want %v", cur, want)
	}
	got, cur2, err := KillTriggers(db, []string{"pirate-8"}, cur)
	if err != nil || len(got) != 0 || !cur2.Equal(cur) {
		t.Fatalf("second poll: %+v %v %v", got, cur2, err)
	}
}

func TestCounts(t *testing.T) {
	c := NewCounts()
	c.AddTrigger(Trigger{Pilot: "p", Kind: KindKill})
	c.AddTrigger(Trigger{Pilot: "p", Kind: KindKill})
	c.AddDropped("npc")
	if c.ByPilotKind["p"][KindKill] != 2 || c.Dropped["npc"] != 1 {
		t.Fatalf("%+v", c)
	}
}

func killDB(t *testing.T) (*sql.DB, func(id, agent, utc string)) {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(wildlifeKillsSchema); err != nil {
		t.Fatal(err)
	}
	return db, func(id, agent, utc string) {
		t.Helper()
		if _, e := db.Exec(`INSERT INTO wildlife_kills (creature_id, game_tick, killed_utc, agent_id) VALUES (?, 1, ?, ?)`, id, utc, agent); e != nil {
			t.Fatal(e)
		}
	}
}

func TestKillTriggersBadTimestampReported(t *testing.T) {
	db, ins := killDB(t)
	ins("good", "pirate-8", "2026-12-04T19:16:26Z")
	ins("bad", "pirate-8", "2026-12-04T19:17:00Z-garbage")
	got, cur, err := KillTriggers(db, []string{"pirate-8"}, time.Date(2026, 12, 4, 19, 0, 0, 0, time.UTC))
	if len(got) != 1 || !cur.Equal(time.Date(2026, 12, 4, 19, 16, 26, 0, time.UTC)) {
		t.Fatalf("got %+v cursor %v", got, cur)
	}
	if err == nil || !strings.Contains(err.Error(), `"bad"`) || !strings.Contains(err.Error(), "garbage") {
		t.Fatalf("err %v does not name the row", err)
	}
}

func TestKillTriggersSameSecondAndFractional(t *testing.T) {
	db, ins := killDB(t)
	since := time.Date(2026, 12, 4, 19, 0, 0, 0, time.UTC)
	ins("a", "pirate-8", "2026-12-04T19:16:26Z")
	ins("b", "pirate-8", "2026-12-04T19:16:26Z")
	ins("f", "pirate-8", "2026-12-04T19:16:26.7Z")
	got, cur, err := KillTriggers(db, []string{"pirate-8"}, since)
	if err != nil || len(got) != 3 {
		t.Fatalf("first poll: %+v %v", got, err)
	}
	if want := time.Date(2026, 12, 4, 19, 16, 26, 700_000_000, time.UTC); !cur.Equal(want) {
		t.Fatalf("cursor %v want %v", cur, want)
	}
	got, _, err = KillTriggers(db, []string{"pirate-8"}, cur)
	if err != nil || len(got) != 0 {
		t.Fatalf("repeat: %+v %v", got, err)
	}
	// A later fractional kill after a whole-second cursor is not skipped.
	ins("g", "pirate-8", "2026-12-04T19:20:00.5Z")
	got, _, err = KillTriggers(db, []string{"pirate-8"}, time.Date(2026, 12, 4, 19, 20, 0, 0, time.UTC))
	if err != nil || len(got) != 1 || got[0].Event["creature_name"] == nil {
		t.Fatalf("fractional: %+v %v", got, err)
	}
}

func TestArrivalSkipsEmptySystem(t *testing.T) {
	mk := func(sys string) presence.Presence {
		return presence.Presence{SystemID: sys, Status: control.Status{System: "Sol"}}
	}
	got := ArrivalTriggers(map[string]presence.Presence{"a": mk("")}, map[string]presence.Presence{"a": mk("sol")})
	if len(got) != 0 {
		t.Fatalf("spurious arrival: %+v", got)
	}
}

func TestKeepChannelAllowlist(t *testing.T) {
	id := testIdentity(t)
	for _, tc := range []struct {
		name string
		m    mbox.Message
		on   map[string]bool
	}{
		{"emergency MAYDAY", mbox.Message{Channel: "emergency", SenderID: "pid-x", Sender: "Wexler", Content: "MAYDAY out of fuel at the_levy"}, on},
		{"server event", mbox.Message{Channel: "event", SenderID: "server", Sender: "battle_update", Content: "{}"}, on},
		{"unknown channel", mbox.Message{Channel: "trade", SenderID: "pid-x", Content: "hello"}, on},
		{"empty channel", mbox.Message{SenderID: "pid-x", Content: "hello"}, on},
		{"system switched off", mbox.Message{Channel: "system", SenderID: "pid-x", Content: "hello"}, map[string]bool{"local": true}},
		{"no persona speech", mbox.Message{Channel: "local", SenderID: "pid-x", Content: "hello"}, nil},
	} {
		if ok, r := Keep(tc.m, "pid-p8", tc.on, id, cfg); ok || r != "channel" {
			t.Errorf("%s: keep=%v reason=%q, want dropped as channel", tc.name, ok, r)
		}
	}
	for _, ch := range []string{"system", "local", "faction"} {
		if ok, r := Keep(mbox.Message{Channel: ch, SenderID: "pid-x", Content: "hello"}, "pid-p8", on, id, cfg); !ok {
			t.Errorf("%s: dropped as %q", ch, r)
		}
	}
}

func TestKeepDropsEmptySenderID(t *testing.T) {
	id := testIdentity(t)
	m := mbox.Message{Channel: "system", Sender: "Unknown source", Content: "0x1f 0x2a"}
	if ok, r := Keep(m, "pid-p8", on, id, cfg); ok || r != "no_sender_id" {
		t.Fatalf("keep=%v reason=%q, want no_sender_id", ok, r)
	}
}

// Steady chat, one message every 30 s, must still close windows: the first
// trigger fires MaxHold after the first message, not after a quiet spell.
func TestCoalescerFiresUnderSteadyChat(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c := NewCoalescer(DefaultWindow)
	var triggers []Trigger
	for i := range 40 { // 20 minutes
		now := t0.Add(time.Duration(i) * 30 * time.Second)
		triggers = append(triggers, c.Due(now)...)
		c.Add("pirate-8", mbox.Message{Content: fmt.Sprint(i)}, now)
	}
	if len(triggers) < 4 {
		t.Fatalf("%d triggers in 20 minutes of steady chat, want at least 4", len(triggers))
	}
	if !triggers[0].At.Equal(t0.Add(MaxHold)) {
		t.Fatalf("first trigger at %v, want %v", triggers[0].At, t0.Add(MaxHold))
	}
}

func TestCoalescerKeepsNewestMessages(t *testing.T) {
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c := NewCoalescer(DefaultWindow)
	for i := range 30 {
		c.Add("pirate-8", mbox.Message{Content: fmt.Sprint(i)}, t0.Add(time.Duration(i)*time.Second))
	}
	got := c.Due(t0.Add(MaxHold))
	if len(got) != 1 {
		t.Fatalf("got %d triggers", len(got))
	}
	tr := got[0]
	if len(tr.Messages) != MaxMessages || tr.Omitted != 30-MaxMessages {
		t.Fatalf("messages %d omitted %d, want %d and %d", len(tr.Messages), tr.Omitted, MaxMessages, 30-MaxMessages)
	}
	if tr.Messages[0].Content != "22" || tr.Messages[MaxMessages-1].Content != "29" {
		t.Fatalf("kept %q..%q, want the newest 22..29", tr.Messages[0].Content, tr.Messages[MaxMessages-1].Content)
	}
}

func addressedBatch(t *testing.T, msgs []mbox.Message) Trigger {
	t.Helper()
	t0 := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	c := NewCoalescer(DefaultWindow)
	c.Names = func(string) (string, []string) { return "pirate-8", []string{"Blackbeard"} }
	for i, m := range msgs {
		c.Add("pirate-8", m, t0.Add(time.Duration(i)*time.Second))
	}
	got := c.Due(t0.Add(MaxHold))
	if len(got) != 1 {
		t.Fatalf("got %d triggers", len(got))
	}
	return got[0]
}

func chatter(n int) []mbox.Message {
	var out []mbox.Message
	for i := range n {
		out = append(out, mbox.Message{ID: fmt.Sprintf("c%d", i), Sender: "Crowd", Content: fmt.Sprintf("chatter %d", i)})
	}
	return out
}

// N1: an addressed message followed by more than MaxMessages others still
// makes the trigger addressed and stays among the rendered messages.
func TestCoalescerKeepsAddressedMessage(t *testing.T) {
	msgs := append([]mbox.Message{{ID: "a", Sender: "Rando", Content: "Blackbeard, got fuel?"}}, chatter(10)...)
	tr := addressedBatch(t, msgs)
	if tr.Kind != KindAddressed || len(tr.Messages) != MaxMessages || tr.Omitted != 3 {
		t.Fatalf("kind %s messages %d omitted %d, want addressed, %d, 3", tr.Kind, len(tr.Messages), tr.Omitted, MaxMessages)
	}
	var ids []string
	for _, m := range tr.Messages {
		ids = append(ids, m.ID)
	}
	if want := "a c3 c4 c5 c6 c7 c8 c9"; strings.Join(ids, " ") != want {
		t.Fatalf("rendered %v, want %s (addressed message plus the newest others, in order)", ids, want)
	}
}

// N1: of two addressing messages the most recent is kept; the older one may
// be trimmed like any other.
func TestCoalescerKeepsMostRecentAddressing(t *testing.T) {
	msgs := []mbox.Message{
		{ID: "x", Sender: "Xander", Content: "Blackbeard, hello"},
		{ID: "y", Sender: "Yolanda", Content: "Blackbeard, over here"},
	}
	tr := addressedBatch(t, append(msgs, chatter(10)...))
	if tr.Kind != KindAddressed || tr.Omitted != 4 || tr.Messages[0].ID != "y" || tr.Messages[len(tr.Messages)-1].ID != "c9" {
		t.Fatalf("trigger %+v", tr)
	}
}

// N1: a burst with no addressing message is trimmed to the newest, as before.
func TestCoalescerAmbientBurstUnchanged(t *testing.T) {
	tr := addressedBatch(t, chatter(11))
	if tr.Kind != KindAmbient || tr.Omitted != 3 || tr.Messages[0].ID != "c3" || tr.Messages[MaxMessages-1].ID != "c10" {
		t.Fatalf("trigger %+v", tr)
	}
}
