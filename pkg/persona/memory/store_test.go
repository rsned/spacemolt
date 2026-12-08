package memory

import (
	"path/filepath"
	"testing"
	"time"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func ev(k Kind, actor, target string) Event {
	return Event{At: t0, Kind: k, Actor: actor, Target: target}
}

func count(t *testing.T, s *Store) int {
	t.Helper()
	got, err := s.Events(Query{Pilots: []string{"trader-1", "explorer-8"}, IncludeStaged: true})
	if err != nil {
		t.Fatal(err)
	}
	return len(got)
}

func TestGradeOf(t *testing.T) {
	for _, k := range []Kind{TollPaid, TollRefused} {
		if g, ok := GradeOf(k); !ok || g != Regular {
			t.Errorf("%s: %v %v", k, g, ok)
		}
	}
	for _, k := range []Kind{FiredOn, StoodGround, GangedUp, Warned, Rescued, ShipLost} {
		if g, ok := GradeOf(k); !ok || g != Core {
			t.Errorf("%s: %v %v", k, g, ok)
		}
	}
	if _, ok := GradeOf("nope"); ok {
		t.Error("unknown kind graded")
	}
	if len(Kinds()) != 8 {
		t.Errorf("kinds = %d", len(Kinds()))
	}
}

func TestAppendAndEvents(t *testing.T) {
	s := openTest(t)
	if err := s.Append(ev(TollPaid, "pirate-2", "trader-1")); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(ev(FiredOn, "pirate-4", "trader-5")); err != nil {
		t.Fatal(err)
	}
	got, err := s.Events(Query{Pilots: []string{"trader-1"}})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v %v", got, err)
	}
	if got[0].ID == "" || got[0].Encounter != got[0].ID {
		t.Errorf("ids: %+v", got[0])
	}
	got, err = s.Events(Query{Pilots: []string{"trader-1"}, Others: []string{"pirate-4"}})
	if err != nil || len(got) != 0 {
		t.Errorf("others filter: %v %v", got, err)
	}
	got, err = s.Events(Query{Pilots: []string{"trader-1"}, Others: []string{"pirate-2"}})
	if err != nil || len(got) != 1 {
		t.Errorf("others match: %v %v", got, err)
	}
}

func TestAppendEncounterShared(t *testing.T) {
	s := openTest(t)
	a, b := ev(TollRefused, "trader-1", "pirate-2"), ev(FiredOn, "pirate-2", "trader-1")
	if err := s.Append(a, b); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Events(Query{Pilots: []string{"trader-1"}})
	if len(got) != 2 {
		t.Fatalf("got %d", len(got))
	}
	first := got[0].ID
	if got[0].Encounter != got[1].Encounter {
		t.Errorf("encounters differ: %v", got)
	}
	var found bool
	for _, e := range got {
		if e.ID == got[0].Encounter {
			found = true
		}
	}
	if !found || first == "" {
		t.Errorf("encounter is not a row id: %v", got)
	}
}

func TestAppendRejects(t *testing.T) {
	s := openTest(t)
	bad := ev("nope", "pirate-2", "trader-1")
	same := ev(FiredOn, "trader-1", "trader-1")
	noTarget := ev(FiredOn, "pirate-2", "")
	noTime := ev(FiredOn, "pirate-2", "trader-1")
	noTime.At = time.Time{}
	for name, e := range map[string]Event{"kind": bad, "same": same, "target": noTarget, "at": noTime} {
		if err := s.Append(ev(TollPaid, "pirate-2", "trader-1"), e); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if n := count(t, s); n != 0 {
		t.Errorf("wrote %d rows", n)
	}
}

func TestAppendOutside(t *testing.T) {
	s := openTest(t)
	e := ev(FiredOn, "player:abc123", "trader-1")
	e.ActorName = "Vexx"
	if err := s.Append(e); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Events(Query{Pilots: []string{"trader-1"}})
	if len(got) != 1 || got[0].ActorName != "Vexx" {
		t.Fatalf("got %+v", got)
	}
	staged := e
	staged.Staged = true
	noName := e
	noName.ActorName = ""
	both := e
	both.Target = "player:zzz"
	both.TargetName = "Zed"
	for name, x := range map[string]Event{"staged": staged, "noname": noName, "both": both} {
		if err := s.Append(x); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestAppendThing(t *testing.T) {
	s := openTest(t)
	a := ev(ShipLost, "creature:molt_leviathan", "explorer-8")
	a.ActorName = "a Molt Leviathan"
	b := ev(ShipLost, "hazard:radiation", "explorer-8")
	b.ActorName = "radiation"
	c := a
	c.Staged = true
	for _, e := range []Event{a, b, c} {
		if err := s.Append(e); err != nil {
			t.Errorf("%+v: %v", e, err)
		}
	}
	asTarget := ev(FiredOn, "trader-1", "creature:molt_leviathan")
	asTarget.TargetName = "a Molt Leviathan"
	noName := ev(ShipLost, "creature:x", "explorer-8")
	for name, e := range map[string]Event{"target": asTarget, "noname": noName} {
		if err := s.Append(e); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestEventsStagedAndWindow(t *testing.T) {
	s := openTest(t)
	st := ev(Warned, "trader-1", "trader-2")
	st.Staged, st.Source = true, "stager"
	st.At = t0.Add(time.Hour)
	op := ev(Rescued, "trader-2", "trader-1")
	op.Source = "operator"
	late := ev(Rescued, "trader-2", "trader-1")
	late.At = t0.Add(48 * time.Hour)
	if err := s.Append(op, st, late); err != nil {
		t.Fatal(err)
	}
	q := Query{Pilots: []string{"trader-1"}}
	if got, _ := s.Events(q); len(got) != 2 {
		t.Errorf("unstaged = %d", len(got))
	}
	q.IncludeStaged = true
	if got, _ := s.Events(q); len(got) != 3 {
		t.Errorf("staged = %d", len(got))
	}
	q.Since, q.Until = t0.Add(30*time.Minute), t0.Add(2*time.Hour)
	if got, _ := s.Events(q); len(got) != 1 || got[0].Kind != Warned {
		t.Errorf("window = %v", got)
	}
	q = Query{Pilots: []string{"trader-1"}, IncludeStaged: true, Source: "stager"}
	if got, _ := s.Events(q); len(got) != 1 || !got[0].Staged {
		t.Errorf("source = %v", got)
	}
}

func TestEventsManyRowsBounded(t *testing.T) {
	s := openTest(t)
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	var evs []Event
	for i := range 500 {
		e := ev(TollPaid, "pirate-2", "trader-1")
		e.At = now.Add(-time.Duration(i) * 400 * 24 * time.Hour / 500)
		evs = append(evs, e)
	}
	if err := s.Append(evs...); err != nil {
		t.Fatal(err)
	}
	since := now.Add(-180 * 24 * time.Hour)
	got, err := s.Events(Query{Pilots: []string{"trader-1"}, Since: since})
	if err != nil || len(got) == 0 || len(got) >= 500 {
		t.Fatalf("len %d err %v", len(got), err)
	}
	for i, e := range got {
		if e.At.Before(since) || (i > 0 && e.At.Before(got[i-1].At)) {
			t.Fatalf("row %d out of window or order", i)
		}
	}
}

func TestAppendRejectsMore(t *testing.T) {
	s := openTest(t)
	thingToll := func(k Kind) Event {
		e := ev(k, "creature:molt_leviathan", "trader-1")
		e.ActorName = "a Molt Leviathan"
		return e
	}
	negative := ev(TollPaid, "pirate-2", "trader-1")
	negative.Amount = -5
	stagedOutTarget := ev(FiredOn, "pirate-2", "player:zzz")
	stagedOutTarget.TargetName, stagedOutTarget.Staged = "Zed", true
	thingOutTarget := ev(ShipLost, "hazard:radiation", "player:zzz")
	thingOutTarget.ActorName, thingOutTarget.TargetName = "radiation", "Zed"
	for name, e := range map[string]Event{
		"thing toll_paid": thingToll(TollPaid), "thing toll_refused": thingToll(TollRefused),
		"negative amount": negative, "staged outside target": stagedOutTarget, "thing vs outside": thingOutTarget,
	} {
		if err := s.Append(e); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if n := count(t, s); n != 0 {
		t.Errorf("wrote %d rows", n)
	}
}

func TestAppendOutsideTarget(t *testing.T) {
	s := openTest(t)
	e := ev(FiredOn, "pirate-2", "player:zzz")
	e.TargetName = "Zed"
	if err := s.Append(e); err != nil {
		t.Fatal(err)
	}
	got, err := s.Events(Query{Pilots: []string{"pirate-2"}})
	if err != nil || len(got) != 1 || got[0].Target != "player:zzz" || got[0].TargetName != "Zed" || got[0].ActorName != "" {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestRecollectWholeEncounter(t *testing.T) {
	s := openTest(t)
	var group []Event
	for _, p := range []string{"pirate-2", "pirate-3", "pirate-4"} {
		for _, tg := range []string{"trader-1", "trader-5"} {
			group = append(group, ev(FiredOn, p, tg))
		}
	}
	if err := s.Append(group...); err != nil {
		t.Fatal(err)
	}
	other := ev(Warned, "pirate-3", "trader-5") // another encounter, without pirate-2
	staged := ev(TollPaid, "pirate-2", "trader-9")
	staged.Staged = true
	old := ev(TollPaid, "pirate-2", "trader-1")
	old.At = t0.Add(-48 * time.Hour)
	for _, e := range []Event{other, staged, old} {
		if err := s.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Recollect("pirate-2", t0.Add(-time.Hour), t0.Add(time.Hour), false)
	if err != nil || len(got) != 6 {
		t.Fatalf("got %d rows %v: %+v", len(got), err, got)
	}
	if got, _ := s.Recollect("pirate-2", t0.Add(-time.Hour), time.Time{}, true); len(got) != 7 {
		t.Fatalf("with staged: %d", len(got))
	}
	if got, _ := s.Recollect("pirate-2", time.Time{}, time.Time{}, false); len(got) != 7 {
		t.Fatalf("no window: %d", len(got))
	}
	if got, _ := s.Recollect("trader-9", time.Time{}, time.Time{}, false); len(got) != 0 {
		t.Fatalf("staged-only pilot: %d", len(got))
	}
}

func TestOpenWAL(t *testing.T) {
	s := openTest(t)
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode %q %v", mode, err)
	}
}
