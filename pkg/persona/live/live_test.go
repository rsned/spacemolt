package live

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/presence"
)

var t0 = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

type env struct {
	t   *testing.T
	r   Resolver
	dir string
	ovm string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{t: t, dir: filepath.Join(root, "agents"), ovm: filepath.Join(root, "overmind")}
	for _, d := range []string{e.dir, e.ovm} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.r = Resolver{AgentsDir: e.dir, OvermindDir: e.ovm, PIDAlive: func(int) bool { return true }}
	return e
}

func (e *env) pres(id string, mut func(*presence.Presence)) {
	e.t.Helper()
	p := presence.Presence{AgentID: id, PID: 42, WrittenAt: t0.Add(-10 * time.Second)}
	if mut != nil {
		mut(&p)
	}
	d := filepath.Join(e.dir, id)
	if err := os.MkdirAll(d, 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := presence.Write(d, p); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) file(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.ovm, name), []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) fleet(name, worker string) {
	e.file(name, `{"captured_at":"x","workers":[{"agent_id":"`+worker+`","healthy":true,"extra":1}]}`)
}

func (e *env) expect(id, want string) {
	e.t.Helper()
	ok, reason := e.r.Live(id, t0)
	if ok != (want == "") || reason != want {
		e.t.Fatalf("Live(%s) = %v,%q want reason %q", id, ok, reason, want)
	}
}

func TestLiveHappyPath(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.fleet("hunt-status.json", "p1")
	e.file("fleet-watch-status.json", `{"workers":[{"agent_id":"p1","healthy":true}]}`)
	e.file("idle-status.json.retired", `{"workers":[{"agent_id":"p1","healthy":true}]}`)
	e.expect("p1", "")
}

func TestResolveNoPresence(t *testing.T) {
	e := newEnv(t)
	e.fleet("hunt-status.json", "p1")
	e.expect("p1", "no_presence")
}

func TestResolveStalePresence(t *testing.T) {
	e := newEnv(t)
	e.fleet("hunt-status.json", "p1")
	e.pres("p1", func(p *presence.Presence) { p.WrittenAt = t0.Add(-3 * time.Minute) })
	e.expect("p1", "stale_presence")
	e.pres("p1", func(p *presence.Presence) { p.WrittenAt = t0.Add(3 * time.Minute) })
	e.expect("p1", "stale_presence")
}

func TestResolvePIDDead(t *testing.T) {
	e := newEnv(t)
	e.fleet("hunt-status.json", "p1")
	e.pres("p1", nil)
	e.r.PIDAlive = func(int) bool { return false }
	e.expect("p1", "pid_dead")
}

func TestResolveFlags(t *testing.T) {
	cases := map[string]func(*presence.Presence){
		"paused":       func(p *presence.Presence) { p.Paused = true },
		"draining":     func(p *presence.Presence) { p.Status.Drained = true },
		"quiesced":     func(p *presence.Presence) { p.Status.Quiesced = true },
		"disconnected": func(p *presence.Presence) { p.Status.Disconnected = true },
	}
	for want, mut := range cases {
		t.Run(want, func(t *testing.T) {
			e := newEnv(t)
			e.fleet("hunt-status.json", "p1")
			e.pres("p1", mut)
			e.expect("p1", want)
		})
	}
	t.Run("displaced", func(t *testing.T) {
		e := newEnv(t)
		e.fleet("hunt-status.json", "p1")
		e.pres("p1", func(p *presence.Presence) { p.Status.Displaced = true })
		e.expect("p1", "disconnected")
	})
}

func TestResolvePlayAsLease(t *testing.T) {
	e := newEnv(t)
	e.fleet("hunt-status.json", "p1")
	e.pres("p1", nil)
	if err := os.WriteFile(filepath.Join(e.dir, "p1", "play_as.lease"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	e.expect("p1", "play_as_lease")
}

func TestResolveNoFleetEntry(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.fleet("hunt-status.json", "other")
	e.expect("p1", "no_fleet_entry")
}

func TestResolveUnparseableStatusFile(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.file("hunt-status.json", `{not json`)
	e.expect("p1", "fleet_status_unreadable")
	e.fleet("haul-status.json", "p1")
	e.expect("p1", "fleet_status_unreadable")
}

func TestResolveWrongTypedStatusField(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.file("hunt-status.json", `{"workers":[{"agent_id":"p1","healthy":"yes"}]}`)
	e.expect("p1", "fleet_status_unreadable")
}

func TestResolveUnreadableStatusFile(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.fleet("hunt-status.json", "p1")
	// A directory named like a status file cannot be read as a file.
	if err := os.Mkdir(filepath.Join(e.ovm, "bad-status.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.expect("p1", "fleet_status_unreadable")
}

func TestResolveVanishedStatusFileSkipped(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.fleet("hunt-status.json", "p1")
	// A dangling symlink matches the glob but reads as ErrNotExist.
	if err := os.Symlink(filepath.Join(e.ovm, "nope"), filepath.Join(e.ovm, "gone-status.json")); err != nil {
		t.Fatal(err)
	}
	e.expect("p1", "")
}

func TestResolveLeaseStatErrorFailsClosed(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.fleet("hunt-status.json", "p1")
	e.r.Stat = func(string) (os.FileInfo, error) { return nil, os.ErrPermission }
	e.expect("p1", "play_as_lease")
}

func TestResolveRejectsDuplicateFleetEntry(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.fleet("hunt-status.json", "p1")
	e.fleet("unlock-status.json", "p1")
	e.expect("p1", "multiple_fleet_entries")
}

func TestResolveRemoved(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.file("hunt-status.json", `{"removed":["p1"],"workers":[]}`)
	e.expect("p1", "removed")
	// A single worker entry elsewhere is judged on its own.
	e.fleet("haul-status.json", "p1")
	e.expect("p1", "")
	e.file("nullremoved-status.json", `{"removed":null,"workers":[]}`)
	e.expect("p1", "")
}

func TestResolveQuarantined(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.file("hunt-status.json", `{"workers":[{"agent_id":"p1","healthy":true,"quarantined":{"since":"x"}}]}`)
	e.expect("p1", "quarantined")
	e.file("hunt-status.json", `{"workers":[{"agent_id":"p1","healthy":true,"quarantined":false}]}`)
	e.expect("p1", "")
	e.file("hunt-status.json", `{"workers":[{"agent_id":"p1","healthy":true,"quarantined":null}]}`)
	e.expect("p1", "")
	e.file("hunt-status.json", `{"workers":[{"agent_id":"p1","healthy":true,"quarantined":true}]}`)
	e.expect("p1", "quarantined")
}

func TestResolveUnhealthy(t *testing.T) {
	e := newEnv(t)
	e.pres("p1", nil)
	e.file("hunt-status.json", `{"workers":[{"agent_id":"p1","healthy":false}]}`)
	e.expect("p1", "unhealthy")
}

func TestFleetFrozen(t *testing.T) {
	e := newEnv(t)
	if e.r.FleetFrozen(nil, t0) {
		t.Fatal("empty list must not be frozen")
	}
	e.pres("a", nil)
	e.pres("b", nil)
	e.pres("c", func(p *presence.Presence) { p.WrittenAt = t0.Add(-time.Hour) })
	ids := []string{"a", "b", "c", "d"} // d never wrote presence: 1 stale of 3
	if e.r.FleetFrozen(ids, t0) {
		t.Fatal("1 of 3 stale must not be frozen")
	}
	e.pres("b", func(p *presence.Presence) { p.WrittenAt = t0.Add(-time.Hour) })
	if !e.r.FleetFrozen(ids, t0) {
		t.Fatal("2 of 3 stale must be frozen")
	}
	// Exactly half of the ever-present pilots stale is not frozen.
	e.pres("e", nil)
	if e.r.FleetFrozen([]string{"a", "b", "c", "d", "e"}, t0) {
		t.Fatal("2 of 4 stale (exactly half) must not be frozen")
	}
}

// Newly enrolled pilots whose workers have never written presence do not make
// the fleet look frozen; a freeze needs at least three pilots that ever had
// presence.
func TestFleetFrozenIgnoresNeverPresent(t *testing.T) {
	e := newEnv(t)
	e.pres("a", nil)
	if e.r.FleetFrozen([]string{"a", "n1", "n2", "n3", "n4", "n5"}, t0) {
		t.Fatal("pilots that never wrote presence counted as frozen")
	}
	stale := func(p *presence.Presence) { p.WrittenAt = t0.Add(-time.Hour) }
	e.pres("a", stale)
	e.pres("b", stale)
	if e.r.FleetFrozen([]string{"a", "b", "n1"}, t0) {
		t.Fatal("two ever-present pilots are too few to declare a freeze")
	}
	if err := os.MkdirAll(filepath.Join(e.dir, "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "c", presence.FileName), []byte("{torn"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !e.r.FleetFrozen([]string{"a", "b", "c", "n1"}, t0) {
		t.Fatal("three stale or unreadable presence files must be frozen")
	}
}

func TestDefaultPIDAlive(t *testing.T) {
	if !defaultPIDAlive(os.Getpid()) {
		t.Fatal("own pid must be alive")
	}
	if defaultPIDAlive(0) || defaultPIDAlive(-1) {
		t.Fatal("non-positive pid must not be alive")
	}
}
