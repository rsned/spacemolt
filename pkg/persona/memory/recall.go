package memory

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	day  = 24 * time.Hour
	week = 7 * day
)

// Windows sets how long events stay in memory, and in how much detail.
type Windows struct {
	Specific        time.Duration // regular event shown specifically
	SpecificRefused time.Duration // same, for toll_refused
	Pattern         time.Duration // regular event still counted
	CoreDetail      time.Duration // core event with place and when
	CoreKeep        time.Duration // core event kept at all
}

// DefaultWindows returns the standard memory windows.
func DefaultWindows() Windows {
	return Windows{
		Specific:        72 * time.Hour,
		SpecificRefused: 168 * time.Hour,
		Pattern:         336 * time.Hour,
		CoreDetail:      720 * time.Hour,
		CoreKeep:        4320 * time.Hour,
	}
}

// Names resolves ids to the words used in lines.
type Names struct {
	Pilot func(id string) string       // "" falls back to the id
	Place func(systemID string) string // "" omits the place
}

// Party is one party to an event as it appears in a line: its id
// (OutsidePrefix + game player id for an outside player) and the name
// written in the line.
type Party struct{ ID, Name string }

// Line is one remembered line. Outside lists the outside players named in
// Text, each with the name exactly as written, so a caller can redact them
// by id (two players sharing a display name stay apart).
type Line struct {
	Text    string
	Outside []Party
}

// Present says whether a party counts as present for recall: id is the
// other party, systemID where the encounter happened. A nil Present counts
// everyone.
type Present func(id, systemID string) bool

// MaxNameLen caps a rendered party or place name, in characters.
const MaxNameLen = 40

// clip cuts s to MaxNameLen characters, dropping trailing space left by the cut.
func clip(s string) string {
	if r := []rune(s); len(r) > MaxNameLen {
		return strings.TrimRight(string(r[:MaxNameLen]), " ")
	}
	return s
}

// Counts tallies events of one direction.
type Counts struct{ TollsPaid, TollsRefused, Core int }

// Standing is what a set of pilots has done and received.
type Standing struct{ Done, Received Counts } // Done: a "mine" pilot was the actor

// template holds the wording for one kind and side. For a core kind, fresh
// is the specific line and faded the "a while back" line; for a regular kind,
// faded is the pattern-only line. fired, when set, replaces fresh when shots
// were fired in the same encounter.
type template struct{ fresh, fired, faded string }

type side struct {
	kind  Kind
	actor bool
}

// Placeholders: {You} and {A}/{T} carry the "and N others" suffix, {Aname}
// does not; {amount} is " of N cr" or empty; {place} is " at P" or
// empty.
var templates = map[side]template{
	{TollPaid, false}: {fresh: "{A} took a toll{amount} off you {when}", faded: "{A} has taken a toll off you {n} times {window}"},
	{TollPaid, true}:  {fresh: "{You} took a toll{amount} off {T} {when}", faded: "{You} have taken a toll off {T} {n} times {window}"},
	{TollRefused, false}: {fresh: "You refused {A}'s toll {when} and got away with it", fired: "You refused {A}'s toll {when}",
		faded: "You have refused {A}'s toll {n} times {window}"},
	{TollRefused, true}: {fresh: "{T} refused your toll {when} and you let it go", fired: "{T} refused your toll {when}",
		faded: "{T} has refused your toll {n} times {window}"},
	{FiredOn, false}:     {fresh: "{A} shot you up{place} {when}", faded: "{A} shot you up a while back"},
	{FiredOn, true}:      {fresh: "{You} shot up {T}{place} {when}", faded: "{You} shot up {T} a while back"},
	{StoodGround, true}:  {fresh: "{You} stood your ground against {T}{place} {when}", faded: "{You} stood your ground against {T} a while back"},
	{StoodGround, false}: {fresh: "{A} stood up to you{place} {when}", faded: "{A} stood up to you a while back"},
	{GangedUp, false}:    {fresh: "{Aname} and others cornered you{place} {when}", faded: "{Aname} and others cornered you a while back"},
	{GangedUp, true}:     {fresh: "You and others cornered {T}{place} {when}", faded: "You and others cornered {T} a while back"},
	{Warned, false}:      {fresh: "{A} warned you off trouble{place} {when}", faded: "{A} warned you off trouble a while back"},
	{Warned, true}:       {fresh: "{You} warned {T} off trouble{place} {when}", faded: "{You} warned {T} off trouble a while back"},
	{Rescued, false}:     {fresh: "{A} got you out of trouble{place} {when}", faded: "{A} got you out of trouble a while back"},
	{Rescued, true}:      {fresh: "{You} got {T} out of trouble{place} {when}", faded: "{You} got {T} out of trouble a while back"},
	{ShipLost, false}:    {fresh: "You lost your ship to {A}{place} {when}", faded: "You lost your ship to {A} a while back"},
	{ShipLost, true}:     {fresh: "{You} destroyed {T}'s ship{place} {when}", faded: "{You} destroyed {T}'s ship a while back"},
}

// merged is one encounter's rows of one kind, as a single event.
type merged struct {
	encounter       string
	kind            Kind
	grade           Grade
	at              time.Time
	actors, targets []string // sorted, unique
	names           map[string]string
	systemID        string
	amount          int
}

// mergeEvents groups rows by encounter and kind, ignoring rows after now
// and rows of unknown kind. It also returns the encounters with shots fired.
func mergeEvents(evs []Event, now time.Time) ([]*merged, map[string]bool) {
	byKey := map[[2]string]*merged{}
	var out []*merged
	fired := map[string]bool{}
	for i, e := range evs {
		g, ok := GradeOf(e.Kind)
		if !ok || e.At.After(now) {
			continue
		}
		enc := e.Encounter
		if enc == "" {
			enc = e.ID
		}
		if enc == "" {
			enc = "#" + strconv.Itoa(i)
		}
		if e.Kind == FiredOn {
			fired[enc] = true
		}
		key := [2]string{enc, string(e.Kind)}
		m := byKey[key]
		if m == nil {
			m = &merged{encounter: enc, kind: e.Kind, grade: g, at: e.At, names: map[string]string{}, amount: e.Amount}
			byKey[key] = m
			out = append(out, m)
		}
		if e.At.After(m.at) {
			m.at = e.At
		}
		if m.systemID == "" {
			m.systemID = e.SystemID
		}
		m.actors = append(m.actors, e.Actor)
		m.targets = append(m.targets, e.Target)
		if e.ActorName != "" {
			m.names[e.Actor] = e.ActorName
		}
		if e.TargetName != "" {
			m.names[e.Target] = e.TargetName
		}
	}
	for _, m := range out {
		slices.Sort(m.actors)
		m.actors = slices.Compact(m.actors)
		slices.Sort(m.targets)
		m.targets = slices.Compact(m.targets)
	}
	return out, fired
}

// StandingOf counts events between the mine set and everyone else in evs:
// regular kinds within w.Pattern, core kinds within w.CoreKeep, none after now.
func StandingOf(evs []Event, mine func(id string) bool, now time.Time, w Windows) Standing {
	ms, _ := mergeEvents(evs, now)
	var st Standing
	notMine := func(id string) bool { return !mine(id) }
	for _, m := range ms {
		keep := w.Pattern
		if m.grade == Core {
			keep = w.CoreKeep
		}
		if now.Sub(m.at) > keep {
			continue
		}
		if slices.ContainsFunc(m.actors, mine) && slices.ContainsFunc(m.targets, notMine) {
			st.Done.add(m)
		}
		if slices.ContainsFunc(m.targets, mine) && slices.ContainsFunc(m.actors, notMine) {
			st.Received.add(m)
		}
	}
	return st
}

func (c *Counts) add(m *merged) {
	switch {
	case m.grade == Core:
		c.Core++
	case m.kind == TollPaid:
		c.TollsPaid++
	case m.kind == TollRefused:
		c.TollsRefused++
	}
}

// view is a merged event seen from the remembering pilot.
type view struct {
	*merged
	actor bool   // the pilot was an actor
	named string // the other-side party the line names: the first present one
}

type entry struct {
	line      Line
	at        time.Time
	core      bool
	other     string
	encounter string
}

// Recall returns at most max lines about what pilot remembers, from evs
// (any order; dated after now ignored). evs should hold whole encounters
// (see Store.Recollect): rows of an encounter that do not involve pilot
// still count toward "and N others" and toward shots fired. An encounter is
// recalled when at least one party on the other side is present; the line
// names the first present one in id order.
func Recall(evs []Event, pilot string, present Present, now time.Time, w Windows, n Names, max int) []Line {
	if max <= 0 {
		return nil
	}
	ms, fired := mergeEvents(evs, now)
	groups := map[string][]view{}
	for _, m := range ms {
		var v view
		switch {
		case slices.Contains(m.actors, pilot):
			v = view{merged: m, actor: true}
		case slices.Contains(m.targets, pilot):
			v = view{merged: m}
		default:
			continue
		}
		i := slices.IndexFunc(v.others(), func(id string) bool { return present == nil || present(id, m.systemID) })
		if i < 0 {
			continue
		}
		v.named = v.others()[i]
		groups[v.named] = append(groups[v.named], v)
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	r := renderer{now: now, names: n}
	var entries []entry
	// Core lines first, for every party, so an encounter shown as a core
	// line under one party drops its regular line under any party.
	shown := map[string]bool{}
	for _, other := range keys {
		vs := groups[other]
		slices.SortFunc(vs, func(a, b view) int { return cmp.Or(b.at.Compare(a.at), cmp.Compare(a.encounter, b.encounter)) })
		cores := 0
		for _, v := range vs {
			if v.grade != Core || cores == 2 {
				continue
			}
			age := now.Sub(v.at)
			if age > w.CoreKeep {
				continue
			}
			t := templates[side{v.kind, v.actor}]
			text := t.faded
			if age <= w.CoreDetail {
				text = t.fresh
			}
			entries = append(entries, entry{r.line(v, text, "", 0, false), v.at, true, other, v.encounter})
			shown[v.encounter] = true
			cores++
		}
	}
	for _, other := range keys {
		vs := groups[other]
		if e, ok := regularLine(vs, shown, fired, w, r); ok {
			e.other = other
			e.encounter = vs[0].encounter
			entries = append(entries, e)
		}
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		if a.core != b.core {
			if a.core {
				return -1
			}
			return 1
		}
		return cmp.Or(b.at.Compare(a.at), cmp.Compare(a.other, b.other), cmp.Compare(a.encounter, b.encounter))
	})
	out := make([]Line, 0, min(len(entries), max))
	for _, e := range entries {
		if len(out) == max {
			break
		}
		out = append(out, e.line)
	}
	return out
}

// regularLine picks at most one regular line from vs (newest first), for
// the kind and side of the newest regular event.
func regularLine(vs []view, shown, fired map[string]bool, w Windows, r renderer) (entry, bool) {
	i := slices.IndexFunc(vs, func(v view) bool { return v.grade == Regular })
	if i < 0 {
		return entry{}, false
	}
	k := side{vs[i].kind, vs[i].actor}
	var same []view
	for _, v := range vs[i:] {
		if v.grade == Regular && (side{v.kind, v.actor}) == k {
			same = append(same, v)
		}
	}
	c7, c14 := 0, 0
	for _, v := range same {
		age := r.now.Sub(v.at)
		if age <= week {
			c7++
		}
		if age <= w.Pattern {
			c14++
		}
	}
	specific := w.Specific
	if k.kind == TollRefused {
		specific = w.SpecificRefused
	}
	t := templates[k]
	j := slices.IndexFunc(same, func(v view) bool { return !shown[v.encounter] })
	if j >= 0 && r.now.Sub(same[j].at) <= specific {
		v := same[j]
		text := t.fresh
		if t.fired != "" && fired[v.encounter] {
			text = t.fired
		}
		switch {
		case c7 >= 2:
			text += "; " + spell(c7) + " times this week"
		case c14 >= 3:
			text += "; " + spell(c14) + " times in the last two weeks"
		}
		return entry{line: r.line(v, text, "", 0, false), at: v.at}, true
	}
	switch {
	case c7 >= 2:
		return entry{line: r.line(same[0], t.faded, "this week", c7, true), at: same[0].at}, true
	case c14 >= 3:
		return entry{line: r.line(same[0], t.faded, "in the last two weeks", c14, true), at: same[0].at}, true
	}
	return entry{}, false
}

// others returns the pilots on the opposite side from the remembering one.
func (v view) others() []string {
	if v.actor {
		return v.targets
	}
	return v.actors
}

type renderer struct {
	now   time.Time
	names Names
}

func (r renderer) name(m *merged, id string) string {
	if s := m.names[id]; s != "" {
		return clip(s)
	}
	if r.names.Pilot != nil {
		if s := r.names.Pilot(id); s != "" {
			return clip(s)
		}
	}
	return clip(id)
}

// line fills text for v. A pattern line names only the first party of each
// side, as it speaks of many events rather than one.
func (r renderer) line(v view, text, window string, n int, pattern bool) Line {
	more := func(ids []string) string {
		if pattern || len(ids) < 2 {
			return ""
		}
		if len(ids) == 2 {
			return " and one other"
		}
		return " and " + spell(len(ids)-1) + " others"
	}
	aName, tName := r.name(v.merged, v.actors[0]), r.name(v.merged, v.targets[0])
	named := r.name(v.merged, v.named)
	if v.actor {
		tName = named
	} else {
		aName = named
	}
	amount, place := "", ""
	if v.amount != 0 {
		amount = " of " + thousands(v.amount) + " cr"
	}
	if r.names.Place != nil && v.systemID != "" {
		if p := r.names.Place(v.systemID); p != "" {
			place = " at " + clip(p)
		}
	}
	text = strings.NewReplacer(
		"{You}", "You"+more(v.actors),
		"{Aname}", aName,
		"{A}", aName+more(v.actors),
		"{T}", tName+more(v.targets),
		"{amount}", amount,
		"{place}", place,
		"{when}", whenWords(r.now.Sub(v.at)),
		"{n}", spell(n),
		"{window}", window,
	).Replace(text) + "."
	l := Line{Text: text}
	if IsOutside(v.named) {
		l.Outside = []Party{{ID: v.named, Name: named}}
	}
	return l
}

func whenWords(age time.Duration) string {
	switch {
	case age < day:
		return "today"
	case age < 2*day:
		return "yesterday"
	case age < week:
		return spell(int(age/day)) + " days ago"
	case age < 2*week:
		return "last week"
	}
	return spell(int(age/week)) + " weeks ago"
}

var smallNumbers = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve"}

// spell writes n in words up to twelve, in digits above.
func spell(n int) string {
	if n >= 0 && n < len(smallNumbers) {
		return smallNumbers[n]
	}
	return strconv.Itoa(n)
}

// thousands writes n with comma separators.
func thousands(n int) string {
	s := strconv.Itoa(n)
	sign := ""
	if n < 0 {
		sign, s = "-", s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return sign + b.String()
}
