package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/overmind/control"
	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/fleetid"
	"github.com/rsned/spacemolt/pkg/persona/presence"
	"github.com/rsned/spacemolt/pkg/persona/render"
	"github.com/rsned/spacemolt/pkg/persona/spec"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

// sayOn queues an outside message on channel, stamped at sys/poi, with server
// time and ingest time both at the env's current time + 1s.
func (e *env) sayOn(channel, sys, poi, content string) {
	e.box.msgs = append(e.box.msgs, mbox.Message{
		ID: fmt.Sprintf("m%d", len(e.box.msgs)), Channel: channel,
		SenderID: "pid-x", Sender: "Rando", Content: content,
		TimestampUTC: e.now.Add(time.Second), IngestedAt: e.now.Add(time.Second),
		SystemID: sys, POIID: poi, Source: "push",
	})
}

func (e *env) dropped() map[string]int {
	e.t.Helper()
	return e.status().Pilots[pilot].DroppedToday
}

func replyCalls(m *fakeModel) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.calls {
		if r.Contract == render.ContractReply {
			n++
		}
	}
	return n
}

// I1: distress broadcasts and stored server pushes are never chat.
func TestEmergencyAndEventRowsAreNotChat(t *testing.T) {
	for _, mode := range []string{ModeCount, ModeShadow} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t, mode)
			e.tick(t0)
			e.sayOn("emergency", "sol", "", "MAYDAY MAYDAY Blackbeard out of fuel at sol, salvage for the void")
			e.box.msgs = append(e.box.msgs, mbox.Message{
				ID: "event-1", Channel: "event", SenderID: "server", Sender: "battle_update",
				Content: `{"message":"Blackbeard salvage plunder"}`, TimestampUTC: e.now.Add(time.Second),
				IngestedAt: e.now.Add(time.Second), SystemID: "sol", POIID: "sol_station", Source: "push",
			})
			e.tick(t0.Add(30 * time.Second))
			e.tick(t0.Add(time.Hour))
			e.noModelCalls()
			p := e.status().Pilots[pilot]
			if p.DroppedToday["channel"] != 2 || p.CountsToday["addressed"] != 0 || p.CountsToday["ambient"] != 0 {
				t.Fatalf("counts %+v dropped %+v", p.CountsToday, p.DroppedToday)
			}
		})
	}
}

// I1: policy.speech decides; a channel the persona switches off is dropped.
func TestSpeechPolicySwitchesChannelsOff(t *testing.T) {
	e := newEnv(t, ModeShadow)
	writeFile(t, filepath.Join(e.root, "agents", pilot, "persona.yaml"),
		strings.Replace(personaYAML, "system: {on: true, max_per_day: 6}", "system: {on: false}", 1))
	e.chatRun("pid-x", "Rando", "Blackbeard, who are you?") // on system
	e.noModelCalls()
	if e.dropped()["channel"] != 1 {
		t.Fatalf("dropped %+v", e.dropped())
	}
}

// I1: policy.speech max_per_day caps a channel's lines per pilot per day.
func TestSpeechPolicyChannelDayCap(t *testing.T) {
	e := newEnv(t, ModeShadow)
	writeFile(t, filepath.Join(e.root, "agents", pilot, "persona.yaml"),
		strings.Replace(personaYAML, "system: {on: true, max_per_day: 6}", "system: {on: true, max_per_day: 1}", 1))
	if err := e.deps.Ledger.Record(pilot, "system", "someone", false, t0.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.chatRun("pid-x", "Rando", "Blackbeard, who are you?")
	if n := replyCalls(e.claude); n != 0 {
		t.Fatalf("%d reply calls past the channel's daily cap", n)
	}
	if e.dropped()["channel_day"] != 1 {
		t.Fatalf("dropped %+v", e.dropped())
	}
	// Another channel is still open.
	e.tick(t0.Add(time.Hour))
	e.sayOn("local", "sol", "sol_station", "Blackbeard, who are you?")
	e.tick(t0.Add(time.Hour + 30*time.Second))
	e.tick(t0.Add(time.Hour + 30*time.Second + e.cfg.Coalesce))
	if n := replyCalls(e.claude); n != 1 {
		t.Fatalf("local reply calls %d, want 1", n)
	}
}

// I2: freshness is judged on the server timestamp, so a backfilled old row
// (ingested just now, no location stamp) is stale; a fresh push is kept.
func TestStaleByServerTimestamp(t *testing.T) {
	e := newEnv(t, ModeShadow)
	e.tick(t0)
	e.box.msgs = append(e.box.msgs, mbox.Message{
		ID: "old", Channel: "system", SenderID: "pid-x", Sender: "Rando", Content: "Blackbeard, who are you?",
		TimestampUTC: t0.Add(-3 * time.Hour), IngestedAt: t0.Add(time.Second), Source: "backfill",
	})
	e.tick(t0.Add(30 * time.Second))
	e.tick(t0.Add(30*time.Second + e.cfg.Coalesce))
	e.noModelCalls()
	if e.dropped()["stale"] != 1 {
		t.Fatalf("dropped %+v", e.dropped())
	}
	e.sayOn("system", "sol", "sol_station", "Blackbeard, who are you?")
	e.tick(t0.Add(time.Minute))
	e.tick(t0.Add(time.Minute + e.cfg.Coalesce))
	if n := replyCalls(e.claude); n != 1 {
		t.Fatalf("fresh push: %d reply calls, want 1; dropped %+v", n, e.dropped())
	}
	if e.dropped()["stale"] != 1 {
		t.Fatalf("fresh push dropped as stale: %+v", e.dropped())
	}
}

// I3: a burst records how many messages the trigger left out.
func TestBurstRecordsOmitted(t *testing.T) {
	e := newEnv(t, ModeShadow)
	e.tick(t0)
	for i := range 30 {
		e.sayOn("system", "sol", "sol_station", fmt.Sprintf("Blackbeard, salvage news %d", i))
	}
	e.tick(t0.Add(30 * time.Second))
	e.tick(t0.Add(30*time.Second + wake.MaxHold))
	ds := e.decisions()
	if len(ds) != 2 || ds[0].Trigger.Omitted != 30-wake.MaxMessages || len(ds[0].Trigger.OutsideText) != wake.MaxMessages {
		t.Fatalf("decisions %+v; dropped %+v", ds, e.dropped())
	}
}

// I3: a 30-message burst of 100-character lines renders for the shipped
// persona with the largest prompt, inside the 1,300-token budget.
func TestBurstRendersWithinBudget(t *testing.T) {
	agents := filepath.Join("..", "..", "..", "data", "agents")
	personas := filepath.Join("..", "..", "..", "data", "personas")
	c := wake.NewCoalescer(wake.DefaultWindow)
	for i := range 30 {
		c.Add("pirate-2", mbox.Message{Sender: "Rando the Loud", Content: strings.Repeat(fmt.Sprintf("word%02d ", i), 15)[:100]}, t0.Add(time.Duration(i)*time.Second))
	}
	ts := c.Due(t0.Add(wake.MaxHold))
	if len(ts) != 1 {
		t.Fatalf("triggers %d", len(ts))
	}
	for _, id := range []string{"pirate-1", "pirate-2", "pirate-3", "pirate-4", "pirate-5", "prophet-1", "prophet-2"} {
		p, err := spec.LoadPersona(agents, id)
		if err != nil {
			t.Fatal(err)
		}
		in := RequestInput{Persona: p, Trigger: ChatTriggerText(ts[0].Messages), Contract: render.ContractReply, Seed: 1,
			Situation: render.Situation{System: "Sol", POI: "Sol Station", Docked: true}}
		if p.Crew != "" {
			cr, err := spec.LoadCrew(personas, p.Crew)
			if err != nil {
				t.Fatal(err)
			}
			in.Crew = &cr
		}
		if p.Doctrine != "" {
			d, err := spec.LoadDoctrine(personas, p.Doctrine)
			if err != nil {
				t.Fatal(err)
			}
			in.Doctrine = &d
		}
		if _, _, err := BuildRequest(in); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
}

// I6: the location test follows the reply channel's reach.
func TestMovedFollowsChannelReach(t *testing.T) {
	for _, tc := range []struct {
		name     string
		channel  string
		moveTo   [2]string // presence during the call
		wantSend bool
		wantDrop string
	}{
		{"local, same place", "local", [2]string{"sol", "sol_station"}, true, ""},
		{"local, other POI", "local", [2]string{"sol", "sol_belt"}, false, "moved"},
		{"system, other POI", "system", [2]string{"sol", "sol_belt"}, true, ""},
		{"system, other system", "system", [2]string{"beid", "beid_station"}, false, "moved"},
		{"faction, other system", "faction", [2]string{"beid", "beid_station"}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, ModeShadow)
			e.claude.onCall = func() { e.setPresence(tc.moveTo[0], tc.moveTo[1], true) }
			e.tick(t0)
			e.sayOn(tc.channel, "sol", "sol_station", "Blackbeard, who are you?")
			e.tick(t0.Add(30 * time.Second))
			e.tick(t0.Add(30*time.Second + e.cfg.Coalesce))
			ds := e.decisions()
			if len(ds) != 2 || ds[0].WouldSend != tc.wantSend || ds[0].DropReason != tc.wantDrop {
				t.Fatalf("decisions %+v", ds)
			}
		})
	}
}

func TestLocationDropByReach(t *testing.T) {
	here := presence.Presence{SystemID: "sol", POIID: "sol_station"}
	noIDs := presence.Presence{}
	for _, tc := range []struct {
		name     string
		reach    reach
		sys, poi string
		cur      presence.Presence
		want     string
	}{
		{"local here", reachPOI, "sol", "sol_station", here, ""},
		{"local other poi", reachPOI, "sol", "sol_belt", here, dropMoved},
		{"local presence lacks ids", reachPOI, "sol", "sol_station", noIDs, dropNoLocationIDs},
		{"local presence lacks poi", reachPOI, "sol", "sol_station", presence.Presence{SystemID: "sol"}, dropNoLocationIDs},
		{"local chat lacks poi", reachPOI, "sol", "", here, dropUnlocated},
		{"system here, poi differs", reachSystem, "sol", "sol_belt", here, ""},
		{"system chat with no poi", reachSystem, "sol", "", here, ""},
		{"system other system", reachSystem, "beid", "", here, dropMoved},
		{"system presence lacks ids", reachSystem, "sol", "", noIDs, dropNoLocationIDs},
		{"system chat lacks system", reachSystem, "", "", here, dropUnlocated},
		{"faction anywhere", reachAnywhere, "beid", "x", here, ""},
		{"faction no ids at all", reachAnywhere, "", "", noIDs, ""},
	} {
		if got := locationDrop(tc.reach, tc.sys, tc.poi, tc.cur); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	for ch, want := range map[string]reach{"local": reachPOI, "system": reachSystem, "faction": reachAnywhere, "private": reachAnywhere, "emergency": reachPOI, "": reachPOI} {
		if got := channelReach(ch); got != want {
			t.Errorf("channelReach(%q) = %v, want %v", ch, got, want)
		}
	}
}

// I6 / T14-1: presence written by an older worker (no ids) is its own reason.
func TestPresenceWithoutIDsIsNoLocationIDs(t *testing.T) {
	e := newEnv(t, ModeShadow)
	e.writePresence(presence.Presence{Status: control.Status{System: "Sol", POI: "sol_station", Docked: true}})
	e.tick(t0)
	e.sayOn("system", "sol", "sol_station", "Blackbeard, who are you?")
	e.tick(t0.Add(30 * time.Second))
	e.tick(t0.Add(30*time.Second + e.cfg.Coalesce))
	if n := replyCalls(e.claude); n != 0 {
		t.Fatalf("%d reply calls", n)
	}
	if d := e.dropped(); d["no_location_ids"] != 1 || d["moved"] != 0 {
		t.Fatalf("dropped %+v", d)
	}
}

// Minor 1: chat skipped while not live or without a player id is counted.
func TestSkippedChatIsCounted(t *testing.T) {
	t.Run("not live", func(t *testing.T) {
		e := newEnv(t, ModeCount)
		e.tick(t0)
		e.res.notLive[pilot] = "paused"
		e.say("pid-x", "Rando", "Blackbeard, who are you?")
		e.say("pid-x", "Rando", "Blackbeard?")
		e.tick(t0.Add(30 * time.Second))
		if d := e.dropped(); d["not_live"] != 2 {
			t.Fatalf("dropped %+v", d)
		}
	})
	t.Run("no player id", func(t *testing.T) {
		e := newEnv(t, ModeCount)
		writeFile(t, filepath.Join(e.root, "agents", pilot, "credentials.json"), `{"username":"pirate-1"}`)
		id, err := fleetid.Load(filepath.Join(e.root, "agents"))
		if err != nil {
			t.Fatal(err)
		}
		e.deps.Identity = id
		e.tick(t0)
		e.say("pid-x", "Rando", "Blackbeard, who are you?")
		e.tick(t0.Add(30 * time.Second))
		if d := e.dropped(); d["no_player_id"] != 1 {
			t.Fatalf("dropped %+v", d)
		}
	})
}

// Minor 6: purge reaches every agent with a decision log, even while frozen.
func TestPurgeEveryDecisionDirEvenFrozen(t *testing.T) {
	e := newEnv(t, ModeShadow)
	old := t0.AddDate(0, 0, -100)
	for _, agent := range []string{pilot, "retired-9"} {
		l := declog.NewLog(filepath.Join(e.root, "agents", agent))
		if err := l.Append(old, declog.Decision{ID: "x", At: old, Pilot: agent,
			Trigger: declog.TriggerRec{Kind: "ambient", OutsideText: []string{"secret words"}}}); err != nil {
			t.Fatal(err)
		}
	}
	e.res.frozen = true
	e.tick(t0)
	for _, agent := range []string{pilot, "retired-9"} {
		b, err := os.ReadFile(filepath.Join(e.root, "agents", agent, declog.DecisionsDir, old.Format("2006-01-02")+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "secret words") {
			t.Errorf("%s: outside text not purged", agent)
		}
	}
}

// Minor 17: a chosen move is counted apart from speech.
func TestMovesCountedApartFromSpeech(t *testing.T) {
	e := newEnv(t, ModeShadow)
	e.claude.choiceSays = `{"thought": "rest", "choice": "rest_at:sol_station"}`
	e.tick(t0)
	e.tick(t0.Add(e.cfg.Heartbeat))
	p := e.status().Pilots[pilot]
	if p.MovesToday != 1 || p.WouldSendToday != 0 {
		t.Fatalf("moves %d would_send %d", p.MovesToday, p.WouldSendToday)
	}
	if st := e.status(); st.Fleet.MovesToday != 1 {
		t.Fatalf("fleet moves %d", st.Fleet.MovesToday)
	}
}

// Minor 16: trigger text never presents a POI id as a place name.
func TestTriggerTextAvoidsPOIIDs(t *testing.T) {
	e := newEnv(t, ModeShadow)
	e.setPresence("sol", "treasure_cache_station", true)
	e.tick(t0)
	e.tick(t0.Add(e.cfg.Heartbeat))
	if len(e.claude.calls) != 1 {
		t.Fatalf("calls %d", len(e.claude.calls))
	}
	u := e.claude.calls[0].User
	if strings.Contains(u, "docked at treasure_cache_station") || !strings.Contains(u, "docked at a station") {
		t.Fatalf("trigger text:\n%s", u)
	}
	// A display name, when the status carries one, is used.
	e.writePresence(presence.Presence{SystemID: "sol", POIID: "treasure_cache_station",
		Status: control.Status{System: "Sol", POI: "Treasure Cache", Docked: true}})
	e.tick(t0.Add(2 * e.cfg.Heartbeat))
	if len(e.claude.calls) != 2 || !strings.Contains(e.claude.calls[1].User, "docked at Treasure Cache") {
		t.Fatalf("calls %+v", e.claude.calls)
	}
}

// N1: with two addressing senders and a burst after them, the reply answers
// the most recent addressing sender, and the trigger stays addressed.
func TestAddressedSurvivesBurstAndAnswersLatest(t *testing.T) {
	for _, tc := range []struct {
		reply string
		clean bool
	}{{"Aye, Yolanda, over here then.", true}, {"Aye, Xander, hello to you.", false}} {
		e := newEnv(t, ModeShadow)
		e.claude.reply = tc.reply
		e.tick(t0)
		add := func(id, name, content string) {
			e.box.msgs = append(e.box.msgs, mbox.Message{
				ID: fmt.Sprintf("m%d", len(e.box.msgs)), Channel: "system", SenderID: id, Sender: name, Content: content,
				TimestampUTC: e.now.Add(time.Second), IngestedAt: e.now.Add(time.Second), SystemID: "sol", POIID: "sol_station", Source: "push",
			})
		}
		add("pid-x", "Xander", "Blackbeard, hello")
		add("pid-y", "Yolanda", "Blackbeard, over here")
		for i := range 4 {
			add("pid-z", "Zed", fmt.Sprintf("chatter %d", i))
		}
		e.tick(t0.Add(30 * time.Second))
		e.tick(t0.Add(30*time.Second + wake.MaxHold))
		ds := e.decisions()
		if len(ds) != 2 || ds[0].Trigger.Kind != "addressed" {
			t.Fatalf("decisions %+v", ds)
		}
		if ds[0].WouldSend != tc.clean {
			t.Fatalf("%q: would_send %v violations %v; the target must be Yolanda", tc.reply, ds[0].WouldSend, ds[0].Violations)
		}
	}
	// A longer burst after the address keeps the trigger addressed.
	e := newEnv(t, ModeCount)
	e.tick(t0)
	e.say("pid-y", "Yolanda", "Blackbeard, over here")
	for i := range 10 {
		e.say("pid-z", "Zed", fmt.Sprintf("chatter %d", i))
	}
	e.tick(t0.Add(30 * time.Second))
	e.tick(t0.Add(30*time.Second + wake.MaxHold))
	if p := e.status().Pilots[pilot]; p.CountsToday["addressed"] != 1 || p.CountsToday["ambient"] != 0 {
		t.Fatalf("counts %+v", p.CountsToday)
	}
}
