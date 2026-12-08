package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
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

// openExistingMemory opens memory.db for the read-only commands, which
// never create the file or its directory.
func openExistingMemory(root string) (*memory.Store, error) {
	path := memoryDBPath(root)
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("no event memory at %s (nothing remembered yet)", path)
	}
	return memory.Open(path)
}

// checkPersona rejects an id with no persona file.
func checkPersona(root, id string) error {
	if _, err := os.Stat(filepath.Join(root, "agents", id, "persona.yaml")); err != nil {
		return fmt.Errorf("%s has no persona.yaml under %s", id, filepath.Join(root, "agents"))
	}
	return nil
}

// checkFleetPilot rejects a fleet pilot with no persona file or on the denylist.
func checkFleetPilot(root, id string) error {
	if slices.Contains(enroll.Denylist, id) {
		return fmt.Errorf("%s is on the enrolment denylist", id)
	}
	return checkPersona(root, id)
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
	if *amount < 0 {
		return fail("--amount must not be negative")
	}
	// One --actor-name / --target-name names one player.
	for flagName, ids := range map[string][]string{"--actor": actors, "--target": targets} {
		if n := len(slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !memory.IsOutside(id) })); n > 1 {
			return fail("%s names %d outside players; enter one outside player per side", flagName, n)
		}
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
// --pilot P [--present a,b] [--staged=true]; persona memory --crew A --vs B;
// and persona memory --list [--pilot P]. All are read-only: none creates
// memory.db.
func runMemoryTo(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("memory", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", "data", "data directory")
	cfgPath := fs.String("config", "", "persona service config (default: <root>/personas/config.yaml if present, else built-in memory defaults)")
	pilot := fs.String("pilot", "", "the remembering pilot")
	present := fs.String("present", "", "comma-separated parties present (default: everyone the pilot has events with)")
	crew := fs.String("crew", "", "with --vs: print crew-versus-crew standing for this crew")
	vs := fs.String("vs", "", "the other crew, with --crew")
	staged := fs.Bool("staged", true, "include staged events")
	list := fs.Bool("list", false, "print raw events, oldest first")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(stderr, "persona memory: "+format+"\n", a...)
		return 2
	}
	pilots := splitIDs(*pilot)
	for _, id := range pilots {
		if err := checkPersona(*root, id); err != nil {
			return fail("--pilot: %v", err)
		}
	}
	if (*crew == "") != (*vs == "") {
		return fail("--crew and --vs go together")
	}
	if !*list && *crew == "" && len(pilots) != 1 {
		return fail("--pilot (one pilot) is required")
	}
	st, err := openExistingMemory(*root)
	if err != nil {
		return fail("%v", err)
	}
	defer func() { _ = st.Close() }()

	if *list {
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
	cfg, err := memoryConfig(*root, *cfgPath)
	if err != nil {
		return fail("%v", err)
	}
	now := time.Now().UTC()
	since := now.Add(-cfg.Windows.CoreKeep)
	if cfg.Since.After(since) {
		since = cfg.Since
	}
	agents := filepath.Join(*root, "agents")
	if *crew != "" {
		return crewVsCrew(stdout, fail, st, agents, *crew, *vs, since, now, *staged, cfg.Windows)
	}

	me := pilots[0]
	evs, err := st.Recollect(me, since, now, *staged)
	if err != nil {
		return fail("%v", err)
	}
	// Standing counts the pilot's own rows; recall sees whole encounters.
	otherOf := func(e memory.Event) (string, string) {
		if e.Actor == me {
			return e.Target, e.TargetName
		}
		return e.Actor, e.ActorName
	}
	var own []memory.Event
	var parties []string
	partyName := map[string]string{}
	for _, e := range evs {
		if e.Actor != me && e.Target != me {
			continue
		}
		own = append(own, e)
		o, n := otherOf(e)
		if !slices.Contains(parties, o) {
			parties = append(parties, o)
		}
		if n != "" {
			partyName[o] = n
		}
	}
	sort.Strings(parties)
	var isPresent memory.Present
	if *present != "" {
		shown := splitIDs(*present)
		isPresent = func(id, _ string) bool { return slices.Contains(shown, id) }
	}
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
	for _, l := range memory.Recall(evs, me, isPresent, now, cfg.Windows, names, cfg.MaxLines) {
		_, _ = fmt.Fprintln(stdout, l.Text)
	}

	mine := func(id string) bool { return id == me }
	row := func(label string, others []string) {
		var sub []memory.Event
		for _, e := range own {
			if o, _ := otherOf(e); slices.Contains(others, o) {
				sub = append(sub, e)
			}
		}
		printStanding(stdout, label, memory.StandingOf(sub, mine, now, cfg.Windows))
	}
	pilotName(me)
	crews := map[string][]string{}
	for _, o := range parties {
		label := o
		if n := partyName[o]; n != "" {
			label = o + " (" + n + ")"
		}
		row(label, []string{o})
		if isFleet(o) {
			pilotName(o)
			if c := crewOf[o]; c != "" && c != crewOf[me] {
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

// memoryConfig is the memory config the CLI uses: path when given, else
// <root>/personas/config.yaml when it exists (as the service would), else
// the built-in defaults.
func memoryConfig(root, path string) (service.MemoryConfig, error) {
	if path == "" {
		def := filepath.Join(root, "personas", "config.yaml")
		if _, err := os.Stat(def); errors.Is(err, fs.ErrNotExist) {
			return service.DefaultConfig().Memory, nil
		}
		path = def
	}
	c, err := service.LoadConfig(path)
	if err != nil {
		return service.MemoryConfig{}, err
	}
	return c.Memory, nil
}

func printStanding(w io.Writer, label string, s memory.Standing) {
	_, _ = fmt.Fprintf(w, "standing %s: done paid=%d refused=%d core=%d | received paid=%d refused=%d core=%d\n", label,
		s.Done.TollsPaid, s.Done.TollsRefused, s.Done.Core, s.Received.TollsPaid, s.Received.TollsRefused, s.Received.Core)
}

// crewVsCrew prints what crew a has done to and received from crew b.
func crewVsCrew(stdout io.Writer, fail func(string, ...any) int, st *memory.Store, agents, a, b string,
	since, now time.Time, staged bool, w memory.Windows) int {
	if a == b {
		return fail("--crew and --vs name the same crew")
	}
	members := map[string][]string{}
	for _, id := range fleetIDs(filepath.Dir(agents)) {
		if p, err := spec.LoadPersona(agents, id); err == nil && p.Crew != "" {
			members[p.Crew] = append(members[p.Crew], id)
		}
	}
	for _, c := range []string{a, b} {
		if len(members[c]) == 0 {
			return fail("no persona under %s is in crew %s", agents, c)
		}
	}
	evs, err := st.Events(memory.Query{Pilots: members[a], Others: members[b], Since: since, Until: now, IncludeStaged: staged})
	if err != nil {
		return fail("%v", err)
	}
	inA := func(id string) bool { return slices.Contains(members[a], id) }
	printStanding(stdout, "crew "+a+" vs crew "+b, memory.StandingOf(evs, inA, now, w))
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
