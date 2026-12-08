package memory

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

var recallNow = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

var recallNames = Names{
	Pilot: func(id string) string {
		return map[string]string{
			"pirate-2": "Roland Redbeard",
			"pirate-3": "Bartleby Bluebeard",
			"pirate-4": "Gillian Greybeard",
			"trader-1": "Marcus",
			"trader-5": "Preston Price",
		}[id]
	},
	Place: func(id string) string {
		return map[string]string{"treasure_cache": "Treasure Cache", "kitalpha": "Kitalpha"}[id]
	},
}

// recallLog collects every line produced through recall while non-nil.
var recallLog *[]string

// rev builds an event in its own encounter at the given age.
func rev(id string, k Kind, actor, target string, age time.Duration) Event {
	return Event{ID: id, Encounter: id, At: recallNow.Add(-age), Kind: k, Actor: actor, Target: target,
		SystemID: "treasure_cache", Amount: 1000}
}

func recallLines(evs []Event, pilot string, n Names, maxLines int) []Line {
	lines := Recall(evs, pilot, nil, recallNow, DefaultWindows(), n, maxLines)
	if recallLog != nil {
		for _, l := range lines {
			*recallLog = append(*recallLog, l.Text)
		}
	}
	return lines
}

func recall(evs []Event, pilot string) []string {
	return texts(recallLines(evs, pilot, recallNames, 3))
}

func texts(lines []Line) []string {
	out := []string{}
	for _, l := range lines {
		out = append(out, l.Text)
	}
	return out
}

func wantLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if want == nil {
		want = []string{}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestRecallFreshToll(t *testing.T) {
	evs := []Event{rev("e1", TollPaid, "pirate-2", "trader-1", 30*time.Hour)}
	wantLines(t, recall(evs, "trader-1"), "Roland Redbeard took a toll of 1,000 cr off you yesterday.")
	wantLines(t, recall(evs, "pirate-2"), "You took a toll of 1,000 cr off Marcus yesterday.")
}

func TestRecallPatternWeek(t *testing.T) {
	var evs []Event
	for i, h := range []int{30, 54, 78, 102} {
		evs = append(evs, rev(fmt.Sprint("e", i), TollPaid, "pirate-2", "trader-1", time.Duration(h)*time.Hour))
	}
	wantLines(t, recall(evs, "trader-1"), "Roland Redbeard took a toll of 1,000 cr off you yesterday; four times this week.")
}

func TestRecallPatternTwoWeeks(t *testing.T) {
	evs := []Event{
		rev("e1", TollPaid, "pirate-2", "trader-1", 30*time.Hour),
		rev("e2", TollPaid, "pirate-2", "trader-1", 9*day),
		rev("e3", TollPaid, "pirate-2", "trader-1", 12*day),
	}
	wantLines(t, recall(evs, "trader-1"),
		"Roland Redbeard took a toll of 1,000 cr off you yesterday; three times in the last two weeks.")
}

func TestRecallPatternOnly(t *testing.T) {
	evs := []Event{
		rev("e1", TollPaid, "pirate-2", "trader-1", 5*day),
		rev("e2", TollPaid, "pirate-2", "trader-1", 8*day),
		rev("e3", TollPaid, "pirate-2", "trader-1", 11*day),
	}
	wantLines(t, recall(evs, "trader-1"), "Roland Redbeard has taken a toll off you three times in the last two weeks.")
}

func TestRecallSingleOldRegularGone(t *testing.T) {
	wantLines(t, recall([]Event{rev("e1", TollPaid, "pirate-2", "trader-1", 5*day)}, "trader-1"))
	wantLines(t, recall([]Event{rev("e1", TollPaid, "pirate-2", "trader-1", 15*day)}, "trader-1"))
}

func TestRecallRefusedWindows(t *testing.T) {
	evs := []Event{rev("e1", TollRefused, "pirate-2", "trader-1", 5*day)}
	wantLines(t, recall(evs, "trader-1"), "You refused Roland Redbeard's toll five days ago and got away with it.")
	wantLines(t, recall(evs, "pirate-2"), "Marcus refused your toll five days ago and you let it go.")
}

func TestRecallRefusalWithFire(t *testing.T) {
	a := rev("e1", TollRefused, "pirate-2", "trader-1", 30*time.Hour)
	b := rev("e2", FiredOn, "pirate-2", "trader-1", 30*time.Hour)
	b.Encounter = a.Encounter
	wantLines(t, recall([]Event{a, b}, "trader-1"), "Roland Redbeard shot you up at Treasure Cache yesterday.")
}

func TestRecallCoreStages(t *testing.T) {
	for _, c := range []struct {
		age  time.Duration
		want []string
	}{
		{10 * day, []string{"Roland Redbeard shot you up at Treasure Cache last week."}},
		{20 * day, []string{"Roland Redbeard shot you up at Treasure Cache two weeks ago."}},
		{60 * day, []string{"Roland Redbeard shot you up a while back."}},
		{181 * day, nil},
	} {
		wantLines(t, recall([]Event{rev("e1", FiredOn, "pirate-2", "trader-1", c.age)}, "trader-1"), c.want...)
	}
}

func TestRecallOrderAndCap(t *testing.T) {
	evs := []Event{
		rev("e1", FiredOn, "pirate-4", "trader-1", 40*day),
		rev("e2", TollPaid, "pirate-2", "trader-1", 30*time.Hour),
		rev("e3", Warned, "pirate-2", "trader-1", 3*day),
	}
	wantLines(t, texts(recallLines(evs, "trader-1", recallNames, 2)),
		"Roland Redbeard warned you off trouble at Treasure Cache three days ago.",
		"Gillian Greybeard shot you up a while back.")

	evs = []Event{
		rev("e1", FiredOn, "pirate-2", "trader-1", 2*day),
		rev("e2", FiredOn, "pirate-2", "trader-1", 3*day),
		rev("e3", FiredOn, "pirate-2", "trader-1", 4*day),
	}
	wantLines(t, recall(evs, "trader-1"),
		"Roland Redbeard shot you up at Treasure Cache two days ago.",
		"Roland Redbeard shot you up at Treasure Cache three days ago.")
}

func TestRecallBothDirections(t *testing.T) {
	evs := []Event{
		rev("e1", TollPaid, "pirate-2", "trader-1", 30*time.Hour),
		rev("e2", StoodGround, "trader-1", "pirate-2", 20*time.Hour),
	}
	wantLines(t, recall(evs, "trader-1"),
		"You stood your ground against Roland Redbeard at Treasure Cache today.",
		"Roland Redbeard took a toll of 1,000 cr off you yesterday.")
	wantLines(t, recall(evs, "pirate-2"),
		"Marcus stood up to you at Treasure Cache today.",
		"You took a toll of 1,000 cr off Marcus yesterday.")
}

func TestRecallGroupEncounter(t *testing.T) {
	var evs []Event
	for _, p := range []string{"pirate-4", "pirate-2", "pirate-3"} {
		e := rev("e-"+p, FiredOn, p, "trader-1", 30*time.Hour)
		e.Encounter = "enc"
		evs = append(evs, e)
	}
	wantLines(t, recall(evs, "trader-1"), "Roland Redbeard and two others shot you up at Treasure Cache yesterday.")
	wantLines(t, recall(evs, "pirate-3"), "You and two others shot up Marcus at Treasure Cache yesterday.")

	evs = nil
	for _, tg := range []string{"trader-5", "trader-1"} {
		e := rev("e-"+tg, FiredOn, "pirate-2", tg, 30*time.Hour)
		e.Encounter = "enc"
		evs = append(evs, e)
	}
	wantLines(t, recall(evs, "pirate-2"), "You shot up Marcus and one other at Treasure Cache yesterday.")
}

func TestRecallGroupCountsEncounters(t *testing.T) {
	var evs []Event
	for i, age := range []time.Duration{30 * time.Hour, 3 * day} {
		for _, p := range []string{"pirate-2", "pirate-3", "pirate-4"} {
			e := rev(fmt.Sprint("e", i, p), TollPaid, p, "trader-1", age)
			e.Encounter = fmt.Sprint("enc", i)
			evs = append(evs, e)
		}
	}
	got := recall(evs, "trader-1")
	if len(got) != 1 || !strings.Contains(got[0], "took a toll of 1,000 cr off you ") ||
		!strings.HasSuffix(got[0], "; two times this week.") {
		t.Errorf("got %q", got)
	}
	st := StandingOf(evs, func(id string) bool { return id == "trader-1" }, recallNow, DefaultWindows())
	if st.Received.TollsPaid != 2 {
		t.Errorf("standing %+v", st)
	}
}

func TestRecallOutsidePlayer(t *testing.T) {
	e := rev("e1", FiredOn, "player:abc123", "trader-1", 30*time.Hour)
	e.ActorName = "Vexx"
	lines := recallLines([]Event{e}, "trader-1", recallNames, 3)
	if len(lines) != 1 || lines[0].Text != "Vexx shot you up at Treasure Cache yesterday." ||
		!reflect.DeepEqual(lines[0].Outside, []Party{{ID: "player:abc123", Name: "Vexx"}}) {
		t.Errorf("got %+v", lines)
	}
	lines = recallLines([]Event{rev("e2", FiredOn, "pirate-2", "trader-1", 30*time.Hour)}, "trader-1", recallNames, 3)
	if len(lines) != 1 || len(lines[0].Outside) != 0 {
		t.Errorf("fleet line %+v", lines)
	}
	st := StandingOf([]Event{e}, func(id string) bool { return id == "trader-1" }, recallNow, DefaultWindows())
	if st.Received.Core != 1 {
		t.Errorf("standing %+v", st)
	}
}

func TestRecallShipLostToThing(t *testing.T) {
	thing := func(id, name string, age time.Duration) []Event {
		e := rev("e1", ShipLost, id, "trader-1", age)
		e.ActorName, e.SystemID = name, "kitalpha"
		return []Event{e}
	}
	lines := recallLines(thing("creature:molt_leviathan", "a Molt Leviathan", 8*day), "trader-1", recallNames, 3)
	if len(lines) != 1 || lines[0].Text != "You lost your ship to a Molt Leviathan at Kitalpha last week." ||
		len(lines[0].Outside) != 0 {
		t.Errorf("got %+v", lines)
	}
	wantLines(t, recall(thing("creature:molt_leviathan", "a Molt Leviathan", 60*day), "trader-1"),
		"You lost your ship to a Molt Leviathan a while back.")
	wantLines(t, recall(thing("hazard:radiation", "radiation", 30*time.Hour), "trader-1"),
		"You lost your ship to radiation at Kitalpha yesterday.")
}

func TestRecallFutureIgnored(t *testing.T) {
	evs := []Event{rev("e1", FiredOn, "pirate-2", "trader-1", -time.Hour)}
	wantLines(t, recall(evs, "trader-1"))
	st := StandingOf(evs, func(id string) bool { return id == "trader-1" }, recallNow, DefaultWindows())
	if st != (Standing{}) {
		t.Errorf("standing %+v", st)
	}
}

func TestRecallFallbacks(t *testing.T) {
	bare := Names{Pilot: func(string) string { return "" }, Place: func(string) string { return "" }}
	evs := []Event{rev("e1", FiredOn, "pirate-2", "trader-1", 30*time.Hour)}
	wantLines(t, texts(recallLines(evs, "trader-1", bare, 3)), "pirate-2 shot you up yesterday.")
	e := rev("e1", TollPaid, "pirate-2", "trader-1", 30*time.Hour)
	e.Amount = 0
	wantLines(t, recall([]Event{e}, "trader-1"), "Roland Redbeard took a toll off you yesterday.")
}

func TestRecallManyEvents(t *testing.T) {
	var evs []Event
	for i := range 300 {
		age := 30*time.Minute + time.Duration(i)*(14*day/300)
		evs = append(evs, rev(fmt.Sprint("e", i), TollPaid, "pirate-2", "trader-1", age))
	}
	wantLines(t, recall(evs, "trader-1"), "Roland Redbeard took a toll of 1,000 cr off you today; 150 times this week.")
}

func TestRecallNoDates(t *testing.T) {
	var log []string
	recallLog = &log
	defer func() { recallLog = nil }()
	for name, f := range map[string]func(*testing.T){
		"FreshToll": TestRecallFreshToll, "PatternWeek": TestRecallPatternWeek,
		"PatternTwoWeeks": TestRecallPatternTwoWeeks, "PatternOnly": TestRecallPatternOnly,
		"SingleOldRegularGone": TestRecallSingleOldRegularGone, "RefusedWindows": TestRecallRefusedWindows,
		"RefusalWithFire": TestRecallRefusalWithFire, "CoreStages": TestRecallCoreStages,
		"OrderAndCap": TestRecallOrderAndCap, "BothDirections": TestRecallBothDirections,
		"GroupEncounter": TestRecallGroupEncounter, "GroupCountsEncounters": TestRecallGroupCountsEncounters,
		"OutsidePlayer": TestRecallOutsidePlayer, "ShipLostToThing": TestRecallShipLostToThing,
		"FutureIgnored": TestRecallFutureIgnored, "Fallbacks": TestRecallFallbacks,
		"ManyEvents": TestRecallManyEvents, "GroupPresent": TestRecallGroupPresent,
		"GroupRefusalFiredElsewhere": TestRecallGroupRefusalFiredElsewhere, "NameTruncated": TestRecallNameTruncated,
	} {
		t.Run(name, f)
	}
	if len(log) == 0 {
		t.Fatal("no lines collected")
	}
	date := regexp.MustCompile(`\b20\d\d\b|(?i)\b(january|february|march|april|may|june|july|august|september|october|november|december)\b`)
	for _, l := range log {
		if date.MatchString(l) {
			t.Errorf("line has a date: %q", l)
		}
	}
}

func TestStandingOf(t *testing.T) {
	events := func(target, prefix string) []Event {
		var evs []Event
		for i, d := range []int{1, 5, 13, 20} {
			evs = append(evs, rev(fmt.Sprint(prefix, "p", i), TollPaid, "pirate-2", target, time.Duration(d)*day))
		}
		evs = append(evs,
			rev(prefix+"r", TollRefused, "pirate-2", target, 2*day),
			rev(prefix+"f1", FiredOn, "pirate-2", target, 100*day),
			rev(prefix+"f2", FiredOn, "pirate-2", target, 200*day))
		return evs
	}
	evs := events("trader-1", "a")
	w := DefaultWindows()
	want := Counts{TollsPaid: 3, TollsRefused: 1, Core: 1}
	if got := StandingOf(evs, func(id string) bool { return id == "trader-1" }, recallNow, w); got != (Standing{Received: want}) {
		t.Errorf("trader-1: %+v", got)
	}
	if got := StandingOf(evs, func(id string) bool { return id == "pirate-2" }, recallNow, w); got != (Standing{Done: want}) {
		t.Errorf("pirate-2: %+v", got)
	}
	evs = append(evs, events("trader-5", "b")...)
	both := func(id string) bool { return id == "trader-1" || id == "trader-5" }
	if got := StandingOf(evs, both, recallNow, w); got != (Standing{Received: Counts{TollsPaid: 6, TollsRefused: 2, Core: 2}}) {
		t.Errorf("both: %+v", got)
	}
}

func TestRecallMaxZeroOrNegative(t *testing.T) {
	evs := []Event{rev("a", TollPaid, "pirate-2", "trader-1", time.Hour)}
	for _, m := range []int{0, -1, -100} {
		if got := recallLines(evs, "trader-1", recallNames, m); got != nil {
			t.Errorf("max %d: got %v, want nil", m, got)
		}
	}
}

func TestRecallSameTimeDeterministic(t *testing.T) {
	evs := []Event{
		rev("b", FiredOn, "pirate-2", "trader-1", time.Hour),
		rev("a", Warned, "pirate-2", "trader-1", time.Hour),
	}
	want := texts(recallLines(evs, "trader-1", recallNames, 3))
	for range 50 {
		if got := texts(recallLines(evs, "trader-1", recallNames, 3)); !reflect.DeepEqual(got, want) {
			t.Fatalf("order changed: got %v, want %v", got, want)
		}
	}
	if len(want) != 2 || !strings.Contains(want[0], "warned") {
		t.Errorf("want encounter a (warned) first, got %v", want)
	}
}

// groupFire is a 3-pirates-against-2-merchants fired_on encounter, one row
// per pair, all under one encounter id.
func groupFire() []Event {
	var evs []Event
	for _, p := range []string{"pirate-2", "pirate-3", "pirate-4"} {
		for _, tg := range []string{"trader-1", "trader-5"} {
			e := rev("e-"+p+tg, FiredOn, p, tg, 30*time.Hour)
			e.Encounter = "enc"
			evs = append(evs, e)
		}
	}
	return evs
}

func presentSet(ids ...string) Present {
	return func(id, _ string) bool { return slices.Contains(ids, id) }
}

func TestRecallGroupPresent(t *testing.T) {
	evs := groupFire()
	at := func(pilot string, p Present) []string {
		return texts(Recall(evs, pilot, p, recallNow, DefaultWindows(), recallNames, 3))
	}
	// The target names the first PRESENT pirate; the count is the whole encounter.
	wantLines(t, at("trader-1", presentSet("pirate-3", "pirate-4")),
		"Bartleby Bluebeard and two others shot you up at Treasure Cache yesterday.")
	wantLines(t, at("trader-5", presentSet("pirate-4")),
		"Gillian Greybeard and two others shot you up at Treasure Cache yesterday.")
	// An actor counts its co-actors and names the present merchant.
	wantLines(t, at("pirate-3", presentSet("trader-5")),
		"You and two others shot up Preston Price and one other at Treasure Cache yesterday.")
	wantLines(t, at("pirate-2", presentSet("trader-1", "trader-5")),
		"You and two others shot up Marcus and one other at Treasure Cache yesterday.")
	// Nobody from the other side present: nothing.
	wantLines(t, at("trader-1", presentSet("trader-5", "pirate-9")))
	wantLines(t, at("pirate-2", presentSet("pirate-3")))
}

func TestRecallGroupRefusalFiredElsewhere(t *testing.T) {
	// trader-1 refused pirate-2; the fire in the same encounter came from
	// pirate-3 at trader-5. Shots were fired, so no "let it go" wording.
	a := rev("e1", TollRefused, "pirate-2", "trader-1", 30*time.Hour)
	b := rev("e2", FiredOn, "pirate-3", "trader-5", 30*time.Hour)
	b.Encounter = a.Encounter
	evs := []Event{a, b}
	wantLines(t, texts(Recall(evs, "trader-1", presentSet("pirate-2"), recallNow, DefaultWindows(), recallNames, 3)),
		"You refused Roland Redbeard's toll yesterday.")
	wantLines(t, texts(Recall(evs, "pirate-2", presentSet("trader-1"), recallNow, DefaultWindows(), recallNames, 3)),
		"Marcus refused your toll yesterday.")
}

func TestRecallNameTruncated(t *testing.T) {
	long := strings.Repeat("Vexxington-", 8) // 88 characters
	e := rev("e1", FiredOn, "player:abc123", "trader-1", 30*time.Hour)
	e.ActorName = long
	names := Names{Place: func(string) string { return strings.Repeat("Placeland ", 10) }}
	lines := recallLines([]Event{e}, "trader-1", names, 3)
	if len(lines) != 1 {
		t.Fatalf("got %+v", lines)
	}
	want := long[:MaxNameLen] + " shot you up at " + strings.TrimSpace(strings.Repeat("Placeland ", 4)) + " yesterday."
	if lines[0].Text != want {
		t.Errorf("got  %q\nwant %q", lines[0].Text, want)
	}
	if !reflect.DeepEqual(lines[0].Outside, []Party{{ID: "player:abc123", Name: long[:MaxNameLen]}}) {
		t.Errorf("outside %+v", lines[0].Outside)
	}
	p := rev("e2", FiredOn, "pirate-9", "trader-1", 30*time.Hour)
	pilotNames := Names{Pilot: func(string) string { return strings.Repeat("ä", 50) }}
	if got := texts(recallLines([]Event{p}, "trader-1", pilotNames, 3)); len(got) != 1 ||
		got[0] != strings.Repeat("ä", MaxNameLen)+" shot you up yesterday." {
		t.Errorf("pilot name: %q", got)
	}
}
