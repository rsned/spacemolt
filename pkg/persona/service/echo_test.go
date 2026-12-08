package service

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/overmind/control"
	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/presence"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

const mate = "pirate-2"

// newEchoEnv is newEnv plus a second enrolled pilot, pirate-2, docked at the
// same station with a persona that knows pirate-1.
func newEchoEnv(t *testing.T, echo EchoConfig) *env {
	t.Helper()
	e := newEnv(t, ModeShadow)
	e.cfg.Echo = echo
	writeFile(t, filepath.Join(e.root, "personas", "enrolled.yaml"), "pilots: [pirate-1, pirate-2]\n")
	body := strings.NewReplacer(
		"id: pirate-1", "id: pirate-2",
		"name: Blackbeard", "name: Redbeard",
		"aka: [the Terror of the Void]", "aka: [the Scout]",
		`pirate-2: "first mate, loyal to a fault"`, `pirate-1: "the captain"`,
	).Replace(personaYAML)
	writeFile(t, filepath.Join(e.root, "agents", mate, "persona.yaml"), body)
	p := presence.Presence{
		AgentID: mate, PID: os.Getpid(), WrittenAt: e.now, SystemID: "sol", POIID: "sol_station",
		Status: control.Status{System: displayName("sol"), POI: "sol_station", Docked: true},
	}
	if err := presence.Write(filepath.Join(e.root, "agents", mate), p); err != nil {
		t.Fatal(err)
	}
	return e
}

// actingDecisions returns agent's acting-tier decisions, oldest first.
func (e *env) actingDecisions(agent string) []declog.Decision {
	e.t.Helper()
	dir := filepath.Join(e.root, "agents", agent, declog.DecisionsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []declog.Decision
	for _, ent := range entries {
		f, err := os.Open(filepath.Join(dir, ent.Name()))
		if err != nil {
			e.t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var d declog.Decision
			if err := json.Unmarshal(sc.Bytes(), &d); err != nil {
				e.t.Fatal(err)
			}
			if d.Tier == model.TierClaude {
				out = append(out, d)
			}
		}
		_ = f.Close()
	}
	return out
}

// runOpener ticks until pirate-1's first opener has fired and the two ticks
// after it have run. With OpenerEvery 9m and two pilots, pirate-1's first
// attempt is due at t0+3m and pirate-2's at t0+6m.
func runOpener(e *env) {
	e.tick(t0)
	e.tick(t0.Add(3 * time.Minute))
	e.tick(t0.Add(3*time.Minute + 30*time.Second))
	e.tick(t0.Add(4 * time.Minute))
}

func TestEchoOpenerIsHeardAndAnsweredOnce(t *testing.T) {
	e := newEchoEnv(t, EchoConfig{Enabled: true, OpenerPerDay: 2, OpenerEvery: 9 * time.Minute})
	runOpener(e)

	first := e.actingDecisions(pilot)
	if len(first) != 1 {
		t.Fatalf("pirate-1: %d acting decisions, want 1 (the opener): %+v", len(first), first)
	}
	op := first[0]
	if op.Trigger.Kind != string(wake.KindOpener) || !op.WouldSend || !op.Synthetic || op.Channel != "local" {
		t.Errorf("opener = kind %q would_send %v synthetic %v channel %q; want opener/true/true/local",
			op.Trigger.Kind, op.WouldSend, op.Synthetic, op.Channel)
	}

	answers := e.actingDecisions(mate)
	if len(answers) != 1 {
		t.Fatalf("pirate-2: %d acting decisions, want 1 (the answer): %+v", len(answers), answers)
	}
	a := answers[0]
	if a.Trigger.Kind != string(wake.KindFleet) || !a.WouldSend || !a.Synthetic {
		t.Errorf("answer = kind %q would_send %v synthetic %v; want fleet/true/true", a.Trigger.Kind, a.WouldSend, a.Synthetic)
	}
	if a.Trigger.FleetSpeaker != pilot || a.Trigger.ReplyTo != op.ID || a.Trigger.FleetText != op.Output || a.Trigger.Depth != 1 {
		t.Errorf("answer trigger = %+v; want speaker %s, reply_to %s, text %q, depth 1", a.Trigger, pilot, op.ID, op.Output)
	}
	if len(a.Trigger.OutsideIDs) != 0 || len(a.Trigger.OutsideText) != 0 {
		t.Errorf("fleet answer logged outside ids/text: %+v", a.Trigger)
	}
	// The answer is echoed back at depth 2, but pirate-1 spoke under
	// min_gap ago, so nobody answers it.
	if d := e.status().Pilots[mate].DroppedToday["echo_unanswered"]; d != 1 {
		t.Errorf("pirate-2 echo_unanswered = %d, want 1", d)
	}
	last := e.claude.calls[len(e.claude.calls)-1]
	if !strings.Contains(last.User, "Blackbeard said on the local channel") {
		t.Errorf("answer prompt does not quote the speaker by name:\n%s", last.User)
	}
}

func TestEchoOffByDefault(t *testing.T) {
	e := newEchoEnv(t, DefaultConfig().Echo)
	runOpener(e)
	e.tick(t0.Add(2 * time.Hour))
	e.noModelCalls()
}

func TestEchoStopsAtMaxDepth(t *testing.T) {
	e := newEchoEnv(t, EchoConfig{Enabled: true, OpenerPerDay: 2, OpenerEvery: 9 * time.Minute})
	e.cfg.Caps.MaxDepth = 1
	runOpener(e)
	if n := len(e.actingDecisions(pilot)); n != 1 {
		t.Fatalf("pirate-1: %d acting decisions, want 1", n)
	}
	if got := e.actingDecisions(mate); len(got) != 0 {
		t.Errorf("pirate-2 answered past max_depth: %+v", got)
	}
	if d := e.status().Pilots[pilot].DroppedToday["echo_depth"]; d != 1 {
		t.Errorf("pirate-1 echo_depth = %d, want 1", d)
	}
}

func TestOpenerNeedsSomeoneInEarshot(t *testing.T) {
	e := newEchoEnv(t, EchoConfig{Enabled: true, OpenerPerDay: 2, OpenerEvery: 9 * time.Minute})
	// pirate-2 is in another system and shares no crew: nobody hears.
	p := presence.Presence{
		AgentID: mate, PID: os.Getpid(), WrittenAt: e.now, SystemID: "vega", POIID: "vega_station",
		Status: control.Status{System: "Vega", POI: "vega_station", Docked: true},
	}
	if err := presence.Write(filepath.Join(e.root, "agents", mate), p); err != nil {
		t.Fatal(err)
	}
	runOpener(e)
	e.noModelCalls()
	if d := e.status().Pilots[pilot].DroppedToday["opener_alone"]; d != 1 {
		t.Errorf("pirate-1 opener_alone = %d, want 1", d)
	}
}

func TestOpenerDailyCap(t *testing.T) {
	e := newEchoEnv(t, EchoConfig{Enabled: true, OpenerPerDay: 1, OpenerEvery: 9 * time.Minute})
	runOpener(e)
	// Second attempt for pirate-1 is due at t0+12m, past min_gap (10m).
	e.tick(t0.Add(14 * time.Minute))
	openers := 0
	for _, d := range e.actingDecisions(pilot) {
		if d.Trigger.Kind == string(wake.KindOpener) {
			openers++
		}
	}
	if openers != 1 {
		t.Errorf("pirate-1 made %d opener decisions, want 1 (opener_per_day 1)", openers)
	}
	if d := e.status().Pilots[pilot].DroppedToday["opener_day"]; d != 1 {
		t.Errorf("pirate-1 opener_day = %d, want 1", d)
	}
}
