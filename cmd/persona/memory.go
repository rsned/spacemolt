package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/enroll"
	"github.com/rsned/spacemolt/pkg/persona/memory"
	"github.com/rsned/spacemolt/pkg/persona/service"
	"github.com/rsned/spacemolt/pkg/persona/spec"
)

func runRemember(args []string) int { return runRememberTo(os.Stdout, os.Stderr, args) }
func runMemory(args []string) int   { return runMemoryTo(os.Stdout, os.Stderr, args) }

func memoryDBPath(root string) string { return filepath.Join(root, "personas", "memory.db") }

func openMemory(root string) (*memory.Store, error) {
	if err := os.MkdirAll(filepath.Join(root, "personas"), 0o750); err != nil {
		return nil, err
	}
	return memory.Open(memoryDBPath(root))
}

func splitIDs(s string) []string {
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// checkFleetPilot rejects a fleet pilot with no persona file or on the denylist.
func checkFleetPilot(root, id string) error {
	if slices.Contains(enroll.Denylist, id) {
		return fmt.Errorf("%s is on the enrolment denylist", id)
	}
	if _, err := os.Stat(filepath.Join(root, "agents", id, "persona.yaml")); err != nil {
		return fmt.Errorf("%s has no persona.yaml under %s", id, filepath.Join(root, "agents"))
	}
	return nil
}

func isFleet(id string) bool { return !memory.IsOutside(id) && !memory.IsThing(id) }

// runRememberTo implements: persona remember --root data --kind K --actor A
// --target T --system S [--poi P] [--amount N] [--at RFC3339] [--staged]
// [--actor-name N] [--target-name N].
func runRememberTo(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("remember", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", "data", "data directory")
	kind := fs.String("kind", "", "event kind")
	actor := fs.String("actor", "", "actor id, or comma-separated ids")
	target := fs.String("target", "", "target id, or comma-separated ids")
	actorName := fs.String("actor-name", "", "name of an outside or creature/hazard actor")
	targetName := fs.String("target-name", "", "name of an outside target")
	system := fs.String("system", "", "system id")
	poi := fs.String("poi", "", "poi id")
	amount := fs.Int("amount", 0, "amount (credits for tolls)")
	at := fs.String("at", "", "RFC 3339 time (default now)")
	staged := fs.Bool("staged", false, "mark the event as staged (shadow-only)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(stderr, "persona remember: "+format+"\n", a...)
		return 2
	}

	k := memory.Kind(*kind)
	if _, ok := memory.GradeOf(k); !ok {
		var names []string
		for _, kk := range memory.Kinds() {
			names = append(names, string(kk))
		}
		return fail("unknown kind %q (valid: %s)", *kind, strings.Join(names, ", "))
	}
	actors, targets := splitIDs(*actor), splitIDs(*target)
	if len(actors) == 0 || len(targets) == 0 {
		return fail("--actor and --target are required")
	}
	if *system == "" {
		return fail("--system is required")
	}
	when := time.Now().UTC()
	if *at != "" {
		t, err := time.Parse(time.RFC3339, *at)
		if err != nil {
			return fail("--at: %v", err)
		}
		when = t.UTC()
	}
	if when.After(time.Now().Add(time.Minute)) {
		return fail("--at is in the future")
	}
	for _, id := range append(slices.Clone(actors), targets...) {
		if isFleet(id) {
			if err := checkFleetPilot(*root, id); err != nil {
				return fail("%v", err)
			}
		}
	}
	for _, a := range actors {
		if slices.Contains(targets, a) {
			return fail("%s is on both sides", a)
		}
	}

	var evs []memory.Event
	for _, a := range actors {
		for _, t := range targets {
			e := memory.Event{
				At: when, Kind: k, Actor: a, Target: t, SystemID: *system, POIID: *poi,
				Amount: *amount, Staged: *staged, Source: "operator",
			}
			if !isFleet(a) {
				e.ActorName = *actorName
			}
			if !isFleet(t) {
				e.TargetName = *targetName
			}
			evs = append(evs, e)
		}
	}
	st, err := openMemory(*root)
	if err != nil {
		return fail("%v", err)
	}
	defer func() { _ = st.Close() }()
	if err := st.Append(evs...); err != nil {
		return fail("%v", err)
	}
	for _, e := range evs {
		_, _ = fmt.Fprintln(stdout, eventLine(e))
	}
	return 0
}

func eventLine(e memory.Event) string {
	s := fmt.Sprintf("%s %s %s %s %s %d", e.At.Format(time.RFC3339), e.Kind, e.Actor, e.Target, e.SystemID, e.Amount)
	if e.Staged {
		s += " staged"
	}
	return s + " " + e.Source
}

// runMemoryTo implements: persona memory --root data [--config path]
// --pilot P [--present a,b] [--staged=true], and persona memory --list
// [--pilot P].
func runMemoryTo(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("memory", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", "data", "data directory")
	cfgPath := fs.String("config", "", "persona service config (default: built-in memory defaults)")
	pilot := fs.String("pilot", "", "the remembering pilot")
	present := fs.String("present", "", "comma-separated parties present (default: everyone the pilot has events with)")
	staged := fs.Bool("staged", true, "include staged events")
	list := fs.Bool("list", false, "print raw events, oldest first")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(stderr, "persona memory: "+format+"\n", a...)
		return 2
	}
	st, err := openMemory(*root)
	if err != nil {
		return fail("%v", err)
	}
	defer func() { _ = st.Close() }()

	if *list {
		pilots := splitIDs(*pilot)
		if len(pilots) == 0 {
			pilots = fleetIDs(*root)
		}
		if len(pilots) == 0 {
			return 0
		}
		evs, qerr := st.Events(memory.Query{Pilots: pilots, IncludeStaged: true})
		if qerr != nil {
			return fail("%v", qerr)
		}
		for _, e := range evs {
			_, _ = fmt.Fprintln(stdout, eventLine(e))
		}
		return 0
	}
	if *pilot == "" {
		return fail("--pilot is required")
	}
	cfg := service.DefaultConfig().Memory
	if *cfgPath != "" {
		c, lerr := service.LoadConfig(*cfgPath)
		if lerr != nil {
			return fail("%v", lerr)
		}
		cfg = c.Memory
	}
	now := time.Now().UTC()
	since := now.Add(-cfg.Windows.CoreKeep)
	if cfg.Since.After(since) {
		since = cfg.Since
	}
	evs, err := st.Events(memory.Query{Pilots: []string{*pilot}, Since: since, Until: now, IncludeStaged: *staged})
	if err != nil {
		return fail("%v", err)
	}
	otherOf := func(e memory.Event) (string, string) {
		if e.Actor == *pilot {
			return e.Target, e.TargetName
		}
		return e.Actor, e.ActorName
	}
	var parties []string
	partyName := map[string]string{}
	for _, e := range evs {
		o, n := otherOf(e)
		if !slices.Contains(parties, o) {
			parties = append(parties, o)
		}
		if n != "" {
			partyName[o] = n
		}
	}
	sort.Strings(parties)
	shown := parties
	if *present != "" {
		shown = splitIDs(*present)
	}
	var kept []memory.Event
	for _, e := range evs {
		if o, _ := otherOf(e); slices.Contains(shown, o) {
			kept = append(kept, e)
		}
	}
	agents := filepath.Join(*root, "agents")
	crewOf := map[string]string{}
	pilotName := func(id string) string {
		p, err := spec.LoadPersona(agents, id)
		if err != nil {
			return ""
		}
		crewOf[id] = p.Crew
		return p.Prompt.Name
	}
	names := memory.Names{Pilot: pilotName, Place: func(id string) string { return id }}
	for _, l := range memory.Recall(kept, *pilot, now, cfg.Windows, names, cfg.MaxLines) {
		_, _ = fmt.Fprintln(stdout, l.Text)
	}

	mine := func(id string) bool { return id == *pilot }
	row := func(label string, others []string) {
		var sub []memory.Event
		for _, e := range evs {
			if o, _ := otherOf(e); slices.Contains(others, o) {
				sub = append(sub, e)
			}
		}
		s := memory.StandingOf(sub, mine, now, cfg.Windows)
		_, _ = fmt.Fprintf(stdout, "standing %s: done paid=%d refused=%d core=%d | received paid=%d refused=%d core=%d\n", label,
			s.Done.TollsPaid, s.Done.TollsRefused, s.Done.Core, s.Received.TollsPaid, s.Received.TollsRefused, s.Received.Core)
	}
	pilotName(*pilot)
	crews := map[string][]string{}
	for _, o := range parties {
		label := o
		if n := partyName[o]; n != "" {
			label = o + " (" + n + ")"
		}
		row(label, []string{o})
		if isFleet(o) {
			pilotName(o)
			if c := crewOf[o]; c != "" && c != crewOf[*pilot] {
				crews[c] = append(crews[c], o)
			}
		}
	}
	crewNames := make([]string, 0, len(crews))
	for c := range crews {
		crewNames = append(crewNames, c)
	}
	sort.Strings(crewNames)
	for _, c := range crewNames {
		row("crew "+c, crews[c])
	}
	return 0
}

// fleetIDs lists every agent under root with a persona.yaml.
func fleetIDs(root string) []string {
	entries, err := os.ReadDir(filepath.Join(root, "agents"))
	if err != nil {
		return nil
	}
	var ids []string
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(root, "agents", e.Name(), "persona.yaml")); err == nil {
			ids = append(ids, e.Name())
		}
	}
	return ids
}
