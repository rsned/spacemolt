package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/buildinfo"
	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/overmind/control"
	"github.com/rsned/spacemolt/pkg/persona/presence"
)

// An enrolled pilot backfills the channels a persona speaks into, and every
// push addressed to the pilot (private/admin/support, or empire-official) is
// both stored and raised as an alert line for the operator.
func TestPersonaChannels(t *testing.T) {
	dir := t.TempDir()
	opts := personaMboxOptions(dir)
	if want := []string{"system", "local", "faction"}; !slices.Equal(opts.backfill.Channels, want) {
		t.Errorf("persona channels %v, want %v", opts.backfill.Channels, want)
	}
	if opts.backfill.MaxPerChannel != 100 || !opts.backfill.ResetCursor {
		t.Errorf("persona backfill %+v, want MaxPerChannel 100 and ResetCursor", opts.backfill)
	}
	if !opts.locate {
		t.Error("persona options do not stamp location")
	}

	store, err := mbox.Open(filepath.Join(dir, "mbox.db"))
	if err != nil {
		t.Fatalf("open mbox: %v", err)
	}
	defer func() { _ = store.Close() }()
	ing := mbox.NewIngester(store)
	handle := chatHandler(ing, opts, log.New(io.Discard, "", 0))

	ts := "2026-12-04T10:00:00Z"
	msgs := []serverapi.ChatMessage{
		{ID: "m-system", Channel: "system", SenderID: "p1", Sender: "Ann", Content: "hello sector", TimestampUTC: ts},
		{ID: "m-private", Channel: "private", SenderID: "p2", Sender: "Bob", Content: "psst", TimestampUTC: ts},
		{ID: "m-admin", Channel: "admin", SenderID: "dev", Sender: "DevTeam", Content: "warning", TimestampUTC: ts},
		{ID: "m-support", Channel: "support", SenderID: "sup", Sender: "Support", Content: "ticket", TimestampUTC: ts},
		{ID: "m-official", Channel: "local", SenderID: "npc_authority_revenue", Sender: "Revenue", Content: "tax due", TimestampUTC: ts, EmpireOfficial: true},
		{ID: "m-faction", Channel: "faction", SenderID: "p3", Sender: "Cid", Content: "o7", TimestampUTC: ts},
	}
	for _, m := range msgs {
		handle(m)
	}
	for _, m := range msgs {
		got, gerr := store.Get(m.ID)
		if gerr != nil || got == nil {
			t.Errorf("message %s not stored: %v", m.ID, gerr)
		}
	}

	f, err := os.Open(filepath.Join(dir, personaAlertsFile))
	if err != nil {
		t.Fatalf("open alerts: %v", err)
	}
	defer func() { _ = f.Close() }()
	var gotIDs []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var a map[string]any
		if jerr := json.Unmarshal(sc.Bytes(), &a); jerr != nil {
			t.Fatalf("alert line %q: %v", sc.Text(), jerr)
		}
		for _, k := range []string{"at", "channel", "sender_id", "sender", "content"} {
			if _, ok := a[k]; !ok {
				t.Errorf("alert line %q lacks %q", sc.Text(), k)
			}
		}
		gotIDs = append(gotIDs, a["content"].(string))
	}
	if want := []string{"psst", "warning", "ticket", "tax due"}; !slices.Equal(gotIDs, want) {
		t.Errorf("alert contents %v, want %v", gotIDs, want)
	}
}

// The sweep roles' wiring must not drift: same backfill options, no location
// stamping and no alerts file.
func TestSweepOptionsUnchanged(t *testing.T) {
	o := sweepMboxOptions()
	if !reflect.DeepEqual(o.backfill, sweepBackfillOptions()) {
		t.Errorf("sweep backfill %+v, want %+v", o.backfill, sweepBackfillOptions())
	}
	if o.locate || o.alertPath != "" {
		t.Errorf("sweep options gained persona behaviour: %+v", o)
	}
}

func TestPresenceFromStatus(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	st := control.Status{System: "Sol", Docked: true}
	p := buildPresence(st, location{System: "sol", POI: "sol_station"}, true, true, now)
	if p.PID != os.Getpid() {
		t.Errorf("PID = %d, want %d", p.PID, os.Getpid())
	}
	if bi := buildinfo.Get(); p.Commit != bi.Commit || p.Dirty != bi.CodeDirty {
		t.Errorf("commit/dirty = %q/%v, want %q/%v", p.Commit, p.Dirty, bi.Commit, bi.CodeDirty)
	}
	if !slices.Equal(p.Capabilities, []string{presence.CapChatIngest}) {
		t.Errorf("Capabilities = %v", p.Capabilities)
	}
	if p.SystemID != "sol" || p.POIID != "sol_station" {
		t.Errorf("ids %q/%q, want sol/sol_station", p.SystemID, p.POIID)
	}
	if !p.Paused || !p.WrittenAt.Equal(now) || p.Status.System != "Sol" || !p.Status.Docked {
		t.Errorf("presence %+v does not carry paused/time/status", p)
	}
}

// A pilot whose mbox is not wired (it failed to open, or the pilot has no
// standing role) must not claim chat ingest.
func TestPresenceWithoutIngest(t *testing.T) {
	p := buildPresence(control.Status{}, location{}, false, false, time.Now())
	if len(p.Capabilities) != 0 {
		t.Errorf("Capabilities = %v, want none", p.Capabilities)
	}
}

// An enrolled sweep pilot keeps the sweep's backfill exactly and gains
// location stamps and the alerts file.
func TestEnrolledSweepOptions(t *testing.T) {
	dir := t.TempDir()
	o := enrolledSweepMboxOptions(dir)
	if !reflect.DeepEqual(o.backfill, sweepBackfillOptions()) {
		t.Errorf("enrolled sweep backfill %+v, want %+v", o.backfill, sweepBackfillOptions())
	}
	if !o.locate {
		t.Error("enrolled sweep options do not stamp location")
	}
	if want := filepath.Join(dir, personaAlertsFile); o.alertPath != want {
		t.Errorf("alertPath = %q, want %q", o.alertPath, want)
	}
	if o.label != sweepMboxOptions().label {
		t.Errorf("label = %q, want the sweep label", o.label)
	}
}

func TestArrivalTriggersBackfill(t *testing.T) {
	var d systemChangeDetector
	var fired []string
	for _, sys := range []string{"a", "a", "b"} {
		if d.Arrived(sys) {
			fired = append(fired, sys)
		}
	}
	if !slices.Equal(fired, []string{"b"}) {
		t.Errorf("fired on %v, want [b]", fired)
	}
}

// A backfill already in flight swallows further triggers; the trigger itself
// returns at once.
func TestBackfillSingleFlight(t *testing.T) {
	release := make(chan struct{})
	var calls atomic.Int32
	p := &personaWire{backfill: func(context.Context) {
		calls.Add(1)
		<-release
	}}
	p.triggerBackfill(context.Background())
	p.triggerBackfill(context.Background())
	close(release)
	for p.running.Load() {
		runtime.Gosched()
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("backfill ran %d times, want 1", n)
	}
}

// The heartbeat publishes presence.json under the agent's own id.
func TestHeartbeatWritesPresence(t *testing.T) {
	dir := t.TempDir()
	p := &personaWire{agentID: "pirate-2", agentDir: dir, logger: log.New(io.Discard, "", 0), ingesting: true}
	p.heartbeat(context.Background(), control.Status{System: "Sol"}, false, location{System: "sol", POI: "sol_station"}, time.Now())
	got, err := presence.Read(dir)
	if err != nil {
		t.Fatalf("read presence: %v", err)
	}
	if got.AgentID != "pirate-2" || got.Status.System != "Sol" || got.SystemID != "sol" || got.POIID != "sol_station" || !slices.Equal(got.Capabilities, []string{presence.CapChatIngest}) {
		t.Errorf("presence %+v", got)
	}
}

// The location ids are the system id even when state.CurrentSystem holds the
// display name (system-data responses overwrite it with the name).
func TestCurrentLocationUsesIDs(t *testing.T) {
	for _, c := range []struct {
		cur, id, name, want string
	}{
		{"Sol", "sol", "Sol", "sol"},   // CurrentSystem overwritten by the name
		{"sol", "sol", "Sol", "sol"},   // CurrentSystem from player data
		{"beid", "sol", "Sol", "beid"}, // stale SystemData: trust CurrentSystem
		{"", "sol", "Sol", "sol"},
		{"", "", "", ""},
	} {
		st := &game.State{CurrentSystem: c.cur, CurrentPOI: "poi_1"}
		st.System.ID, st.System.Name = c.id, c.name
		got := currentLocation(st)
		if got.System != c.want || got.POI != "poi_1" {
			t.Errorf("currentLocation(%q, id %q, name %q) = %+v, want %q", c.cur, c.id, c.name, got, c.want)
		}
	}
	if got := currentLocation(nil); got != (location{}) {
		t.Errorf("nil state: %+v", got)
	}
}
