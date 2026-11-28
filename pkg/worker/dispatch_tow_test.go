package worker

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func TestDispatchTowRole(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	var log strings.Builder
	d := NewWorkerDispatch(f, kb, nil, &log)
	d.AgentID = "looter-1"
	d.AvoidSystemsPath = "/nonexistent/avoid.json"
	if !d.Supports("tow") {
		t.Fatal("tow is not a supported command")
	}
	if err := d.Run(context.Background(), []string{"tow"}); err != nil {
		t.Fatalf("Run tow: %v\n%s", err, log.String())
	}
	if !strings.Contains(log.String(), "tow: no towable wreck") {
		t.Errorf("log missing no-target line:\n%s", log.String())
	}
}

func TestDispatchTowRejectsBadMode(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	d := NewWorkerDispatch(f, towKBFixture(t), nil, &strings.Builder{})
	d.TowMode = "melt"
	err := d.Run(context.Background(), []string{"tow"})
	if err == nil || !strings.Contains(err.Error(), "melt") {
		t.Fatalf("err = %v, want an error naming mode melt", err)
	}
}

// failRunner counts calls to the tow command and always fails, like a role
// with no reachable salvage yard.
type failRunner struct {
	mu sync.Mutex
	n  int
}

func (r *failRunner) Run(context.Context, []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n++
	return context.DeadlineExceeded
}

// The standing idle loop paces the tow role: a command that fails every time
// is retried once per IdleInterval, not in a tight loop.
func TestTowRoleFailingDoesNotSpin(t *testing.T) {
	r := &failRunner{}
	var mu sync.Mutex
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	sched, _ := LoadScheduler(t.TempDir() + "/sched.json")
	deps := StandingDeps{
		Runner: r, Scheduler: sched, Client: stateClient{st: nil}, ExecMu: &mu,
		Paused: func() bool { return false }, IdleInterval: 50 * time.Millisecond, AgentID: "looter-1",
	}
	roles, err := LoadRoles("../../data/overmind/roles.yaml")
	if err != nil {
		t.Fatal(err)
	}
	role, ok := roles["tow"]
	if !ok {
		t.Fatal("roles.yaml has no tow role")
	}
	_ = RunStanding(ctx, role, deps)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.n == 0 || r.n > 6 {
		t.Errorf("tow ran %d times in 150ms at a 50ms interval; want 1..6", r.n)
	}
}

// Finding 1: in production every role worker's client is a
// CreditRequestingClient wrapping the game client, which promotes only
// game.GameClient methods. The tow role must still reach the yard verbs.
func TestTowRoleThroughCreditRequestingClient(t *testing.T) {
	t.Parallel()
	f := newTowFake(t)
	kb := towKBFixture(t)
	kb.seed(t, towSighting("w1"))
	f.wrecks["field_belt"] = []serverapi.Wreck{{ID: "w1", Type: "ship", ShipClass: "skiff", POIID: "field_belt", SystemID: "field", SalvageValue: 1000}}
	var log strings.Builder
	wrapped := &CreditRequestingClient{GameClient: f, AgentID: "looter-1", Out: &log}
	d := NewWorkerDispatch(wrapped, kb, nil, &log)
	d.AgentID = "looter-1"
	d.AvoidSystemsPath = "/nonexistent/avoid.json"
	if err := d.Run(context.Background(), []string{"tow"}); err != nil {
		t.Fatalf("Run tow: %v\n%s", err, log.String())
	}
	if !slices.Contains(f.calls, "scrap_wreck") {
		t.Errorf("calls = %v, want scrap_wreck\n%s", f.calls, log.String())
	}
}

// Minor (startup validation): --tow-mode is checked once at startup so a typo
// fails the worker with a clear message instead of every tow pass.
func TestValidateTowMode(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"", "scrap", "sell"} {
		if err := ValidateTowMode(ok); err != nil {
			t.Errorf("ValidateTowMode(%q) = %v, want nil", ok, err)
		}
	}
	if err := ValidateTowMode("melt"); err == nil || !strings.Contains(err.Error(), "melt") {
		t.Errorf("ValidateTowMode(melt) = %v, want an error naming melt", err)
	}
}
