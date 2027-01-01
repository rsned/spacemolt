package worker

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
	"github.com/rsned/spacemolt/pkg/buildinfo"
	"github.com/rsned/spacemolt/pkg/creditreq"
	"github.com/rsned/spacemolt/pkg/customs"
	"github.com/rsned/spacemolt/pkg/explore"
	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/handoff"
	"github.com/rsned/spacemolt/pkg/huntdecide"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/market"
	"github.com/rsned/spacemolt/pkg/outcomes"
)

// WorkerDispatch is the lean, headless command dispatch used by cmd/worker. It
// covers the curated worker-script vocabulary only; each command maps directly
// to a game.GameClient method, plus shared KB-capture for tracking commands.
// Unknown commands return an error (never silently ignored). KB may be nil, in
// which case tracking commands degrade to a no-op capture (movement/mining still
// work).
type WorkerDispatch struct {
	Client game.GameClient
	// dryDesks remembers stations whose fuel desk answered dry, so the idle
	// "refuel" stops asking an outpost with no fuel source every pass.
	dryDeskMu  sync.Mutex
	dryDesks   dryDeskState
	dryDeskNow func() time.Time // test seam; nil = time.Now
	// Outcomes, when set, receives the outcome of work whose command stays
	// best-effort nil -- ensure_home's trip to the pinned station -- so the line
	// dashboard can still name the refusal (behaviour:ensure_home).
	Outcomes *outcomes.Log
	KB       knowledge.Base
	Market   *market.Collector
	// Assets is the agent asset + capability ledger (data/assets.db). Nil
	// disables capture entirely: asset capture is strictly less important than
	// any paying activity and must never be a new way for a pass to fail.
	Assets *assets.Store
	// CreditQueue and CreditHistory are the shared credit-request channel
	// (--credit-requests). pay_credit_requests needs both; nil errors out.
	CreditQueue   *creditreq.Queue
	CreditHistory *creditreq.History
	// creditPayHalted latches after an unrecorded payment; only a restart clears it.
	creditPayHalted bool
	Out             io.Writer
	AgentID         string // claim owner for opportunity-claiming roles (e.g. hauler)
	Station         string // home base id: pins the assist and missionrunner roles
	GiftTo          string // hunt: collector agent id banked parts are gifted to (empty = bank only)
	// ResidentStatusPath is the marketbot overmind's status file (hunt): docked
	// beside a marketbot listed there, banked parts are gifted to it. Empty =
	// never.
	ResidentStatusPath string
	// HuntAmmoCap is the most credits a hunt sortie spends on ammunition
	// (0 -> huntDefaultAmmoCreditCap). HuntExplore is the per-kind exploration
	// rate of the hunt decisions; nil or empty leaves every kind at 0.
	HuntAmmoCap float64
	HuntExplore map[huntdecide.Kind]float64
	Role        string // --role; fit_drones keeps the harvester a role depends on
	// TourRecipientSystem is a test seam for deliver_tour's location check.
	// Nil reads the fleet status files.
	TourRecipientSystem func(agent string) (string, error)
	Rescue              RescueQueue // shared stranded-worker rescue queue, used by the assist role
	// AgentsDir is where agent credential files live (<AgentsDir>/<agent-id>/
	// credentials.json), used by Deliver to resolve a gift recipient's agent
	// id to its in-game username. Empty -> DefaultAgentsDir ("data/agents").
	AgentsDir string
	// SweepRing, SweepStartDeg and SweepLaunchCost configure the
	// pathfinder_sweep role (--sweep-ring etc.): the ring radius in LY, the
	// starting angle in degrees, and the launch-cost estimate the first
	// launch replaces with a measurement.
	SweepRing     float64
	SweepStartDeg float64
	// SweepSpanDeg ends a new lap after this many degrees; 0 is a full lap.
	SweepSpanDeg    float64
	SweepLaunchCost float64
	// SweepStage is the optional pre-lap route "refuel,launch,target"
	// (--sweep-stage); see sweep.ParseStage.
	SweepStage string
	// SweepMode "void" runs the interior void sweep; SweepVoidRun is its
	// shared zone ledger.
	SweepMode    string
	SweepVoidRun string
	// AvoidSystemsPath overrides DefaultAvoidSystemsPath (tests).
	AvoidSystemsPath string
	// FrontierWedge is the frontier_explore role's compass direction (E, NE,
	// N, NW, W, SW, S, SE); FrontierRun is the shared ledger, empty for
	// DefaultFrontierRun. Launch cost comes from SweepLaunchCost.
	FrontierWedge string
	FrontierRun   string
	// ExploreStaleDays is the explore step's revisit age in days; 0 (or
	// negative) keeps DefaultExploreStaleTicks (1 day).
	ExploreStaleDays int
	// TowMode is the tow role's yard action (towModeScrap default, or
	// towModeSell); TowHomeStation its delivery base id (empty =
	// DefaultTowHomeBaseID).
	TowMode, TowHomeStation string
	// frontierTour and frontierCharted are test seams for the frontier
	// role's per-system exploration and its charted-ground check.
	frontierTour    func(ctx context.Context) (explore.Result, error)
	frontierCharted func(ctx context.Context, systemID string) bool
	// frontierSurvey (the pre-flight survey power reading) and frontierNav
	// (lane travel, with the run's extra systems to avoid) are seams too.
	frontierSurvey func(ctx context.Context) (int, error)
	frontierNav    func(ctx context.Context, system, poi string, avoid map[string]string) error
	// note is what the last command left for its outcome (see TakeNote).
	noteMu sync.Mutex
	note   string
	// frontierHalt is why the frontier role stopped for the operator (survey
	// power under 90); it lasts until the worker restarts.
	frontierHalt string
	// sweepTour and sweepExploreStep are test seams for the sweep's
	// arrival tour and explore-run step; nil runs systemTour / Explore.
	sweepTour        func(ctx context.Context, deps ExploreDeps) error
	sweepExploreStep func(ctx context.Context, deps ExploreDeps) error
	// sweepCapture is the test seam for the per-landing capture; nil runs
	// sweepLandingCapture.
	sweepCapture func(ctx context.Context, sysID string)
	// Handoff is the shared stock-handoff queue (--handoff-queue). The haul
	// role requests a consigned route's gift through it; nil leaves consigned
	// routes unrunnable (they release before the hauler flies).
	Handoff *handoff.Queue
	// ConsignOffered is this agent's --consign-offer and --shopkeep item set
	// (DepositHeld): items faction deposits leave in personal storage. Offers are read
	// from personal storage, so the faction_deposit sweeps leave these alone.
	ConsignOffered map[string]bool
	// SpikeItems, when set (--spike-consign), returns the items with an
	// active market spike; faction deposits leave those in personal storage
	// too, so pulled spike stock is not swept back before a hauler claims it.
	// nil = none.
	SpikeItems func(ctx context.Context) map[string]bool
	// EnableFreight opts the missions role into the /shipping carrier path
	// (freight evaluated co-equally with the mission board). Default false =
	// the freight code is fully inert.
	EnableFreight bool
	// FreightMaxPackages caps concurrent freight contracts; see
	// MissionDeps.FreightMaxPackages. 0/1 = single-contract v1 behavior.
	FreightMaxPackages int
	// FreightBootstrap enables the probationary loss-leader floor relaxation for
	// the missions role. Defaults on when EnableFreight is set; false is the
	// kill switch. See MissionDeps.FreightBootstrap.
	FreightBootstrap bool
	// MissionCategories is the mission-board category allowlist for the
	// missions role (nil/empty -> delivery only; the learning pool adds
	// "exploration").
	MissionCategories []string
	// Pipeline pins the pipeline_miner role's mine-and-hand-off route
	// (--pipeline). Nil leaves the pipeline_mine verb erroring.
	Pipeline *Pipeline
	// restingPOIs records resource POIs this worker found depleted, by POI id,
	// so MineQtyAt leaves them to regrow (see MineDepletedRest).
	restingPOIs map[string]time.Time

	// treasury rate-limits faction-treasury rescue withdrawals across idle passes.
	// Held here (not per Run call) so the cooldown survives between command passes.
	treasury *treasuryRescue
	// safePoint counts consecutive unreadable safe-point checks so a store
	// outage cannot disable the park and drain gates indefinitely.
	safePoint safePointFailures
	// desert tracks consecutive dry haul passes for the opportunity-desert
	// escape (wider radius, then relocation to a capital). Per worker process.
	desert *haulDesert
	// shuttle carries cross-pass shuttle memory (dry-pass streak + reposition
	// cursor) so the idle→idle→reposition cadence survives between passes.
	shuttle *shuttleState
	// huntBoard suppresses the hunt role's three mission queries on a pass
	// that would only re-ask what the last one answered. Held here, like
	// treasury, so the backoff survives between command passes -- a per-pass
	// instance would reset every time and suppress nothing.
	huntBoard *huntBoardGate
	// huntUnarmed holds a hunter that ended a sortie blocked_unarmed from
	// provisioning again on every pass. Held here for the same reason as
	// huntBoard.
	huntUnarmed *huntUnarmedGate
	// mission carries cross-pass mission-runner memory (dry-pass streak +
	// reposition cursor), the shuttleState pattern.
	mission *missionRunState
	// StationAccessPath is the learned player-station access map (empty ->
	// DefaultStationAccessPath). Shared across the fleet: one shuttle's refusal
	// teaches every other worker that reads the file.
	StationAccessPath string
	// SecondmentPath is the shared fleet-loan ledger a hauler writes its unlock
	// nomination into (empty disables nominating entirely, which is the default
	// for every fleet but haul). The fleet-secondment reconciler acts on it; the
	// worker only ever appends a request and never moves itself.
	SecondmentPath string
	// FleetName identifies this worker's home fleet in the secondment ledger.
	FleetName string
	// access is the loaded map; accessOnce guards the one-time load + ledger
	// seed so the seeding query runs once per process, not once per pass.
	access     *StationAccess
	accessOnce sync.Once
	// freightPersistOnce guards the one-time load+wire of freight-held persistence.
	freightPersistOnce sync.Once

	// craftPollSleep is the sleep-with-cancellation used between craft_node's
	// completion-poll retries (waitForCraftJob). Defaults to a real ctx-aware
	// time.Sleep (craftPollSleepFunc); tests override it with a zero-delay
	// stand-in so polling loops don't add real wall-clock time to the suite.
	craftPollSleep func(ctx context.Context, d time.Duration) error
	// minePollSleep is the sleep-with-cancellation used between MineQty's
	// Mine() passes (game.SleepTick cadence). Same default/override pattern
	// as craftPollSleep.
	minePollSleep func(ctx context.Context, d time.Duration) error

	// handoffPersist is the CAS-transition primitive HandoffPass/moveHandoffStock
	// use for every write to the handoff queue (progress persist, done, failed).
	// Defaults to a direct pass-through to Queue.Transition; tests override it
	// to inject a persist error (as opposed to a plain CAS-mismatch, which is
	// already reachable by racing a second *handoff.Queue handle against the
	// same file) at an exact call, mirroring the craftPollSleep override pattern.
	handoffPersist handoffTransition

	// ensureHomeNav navigates the ship to (system, poi) for the ensure_home
	// command. Defaults to a real Autopilot round-trip; tests override it to
	// avoid driving the routing loop against a stub client.
	ensureHomeNav func(ctx context.Context, system, poi string) error

	// activitySink, when wired via SetActivitySink, receives a short
	// human-readable description of the role's current unit of work (e.g.
	// "Mission Steel Plate Order"). The worker's heartbeat goroutine reads the
	// same atomic, so roles publish through setActivity rather than touching it
	// directly. nil (tests, non-heartbeat callers) makes setActivity a no-op.
	activitySink *atomic.Pointer[string]

	// progressSink, when wired via SetProgressSink, is the counter the
	// heartbeat reports as control.Status.Progress. nil makes markProgress a
	// no-op.
	progressSink *atomic.Int64

	// ChatBackfill, when set, pulls the current system's chat history into
	// the agent's mbox and reports how many messages it walked. The sweep
	// runs it once per landing: uncharted systems broadcast encoded messages
	// (2026-11-13) and chat history is scoped to the system the ship is in.
	ChatBackfill func(ctx context.Context) (int, error)
}

// SetActivitySink wires the shared atomic the worker heartbeat reads so role
// commands can publish a "current activity" string for the fleet status page.
// The caller (cmd/worker) owns the pointer; the dispatch only writes through it.
func (d *WorkerDispatch) SetActivitySink(p *atomic.Pointer[string]) { d.activitySink = p }

// SetProgressSink wires the counter the worker heartbeat reports as its
// progress mark. The caller (cmd/worker) owns it; the dispatch only bumps it.
func (d *WorkerDispatch) SetProgressSink(p *atomic.Int64) { d.progressSink = p }

// markProgress records forward motion the heartbeat's system/POI/credits
// cannot show, so the overmind's stall watchdog leaves the worker alone.
func (d *WorkerDispatch) markProgress() {
	if d.progressSink != nil {
		d.progressSink.Add(1)
	}
}

// setActivity publishes s as the worker's current activity (cleared with ""),
// no-op when no sink is wired.
func (d *WorkerDispatch) setActivity(s string) {
	if d.activitySink != nil {
		d.activitySink.Store(&s)
	}
}

// publishActivity is the nil-safe way a role reports its current activity: the
// SetActivity hook is nil in tests and any non-dispatch caller.
func publishActivity(set func(string), s string) {
	if set != nil {
		set(s)
	}
}

// ensureFreightPersistence loads any persisted held-freight set into mission state
// and wires the persist callback so later mutations write through to disk. Inert
// unless this is a freight worker with an AgentID (no file churn for the general
// pool). Idempotent: the load+wire happens at most once per dispatch.
func (d *WorkerDispatch) ensureFreightPersistence() {
	if !d.EnableFreight || d.AgentID == "" || d.mission == nil {
		return
	}
	d.freightPersistOnce.Do(func() {
		path := freightHeldPath(d.agentsDir(), d.AgentID)
		if held, err := loadHeldFreight(path); err != nil {
			fmt.Fprintf(d.Out, "freight: load held set %s: %v; starting empty\n", path, err) //nolint:errcheck
		} else {
			for _, c := range held {
				d.mission.addHeldFreight(c)
			}
		}
		d.mission.persistHeld = func(cs []*serverapi.ShipmentContract) {
			if err := saveHeldFreight(path, cs); err != nil {
				fmt.Fprintf(d.Out, "freight: persist held set: %v\n", err) //nolint:errcheck
			}
		}
	})
}

// NewWorkerDispatch builds a dispatch over the given client, KB, and optional
// market collector. out receives human-readable progress lines (worker stdout /
// logs).
func NewWorkerDispatch(client game.GameClient, kb knowledge.Base, mc *market.Collector, out io.Writer) *WorkerDispatch {
	if out == nil {
		out = io.Discard
	}
	d := &WorkerDispatch{
		Client: client, KB: kb, Market: mc, Out: out,
		treasury:       &treasuryRescue{},
		desert:         &haulDesert{},
		huntBoard:      &huntBoardGate{},
		huntUnarmed:    &huntUnarmedGate{},
		shuttle:        &shuttleState{},
		mission:        &missionRunState{},
		craftPollSleep: craftPollSleepFunc,
		minePollSleep:  craftPollSleepFunc,
		handoffPersist: defaultHandoffPersist,
	}
	d.ensureHomeNav = func(ctx context.Context, system, poi string) error {
		return Autopilot(ctx, AutopilotDeps{Client: d.Client, Out: d.Out, KB: d.KB}, system, poi)
	}
	return d
}

// supported is the curated command set. Keep in sync with data/scripts and
// data/overmind/roles.yaml; roles_test.go enforces that every command named
// there is present here.
var supported = map[string]bool{
	"undock": true, "dock": true, "travel": true, "jump": true, "autopilot": true, "ensure_home": true,
	"explore": true, "scan": true, "haul": true, "shuttle": true, "assist": true, "missions": true,
	"tow": true, "hunt": true, "pathfinder_sweep": true, "frontier_explore": true, "collect_gifts": true,
	"mine": true, "mine_qty": true, "mine_qty_at": true, "pipeline_mine": true, "deliver": true, "deliver_tour": true, "buy_directed": true, "unlock_gifting": true, "craft_node": true, "craft": true,
	"fit_drones": true, "fit_check": true, "refit_trip": true, "launch_drones": true, "recall_drones": true, "drones": true, "drone_collect": true, "withdraw": true, "script_drones": true,
	"refuel": true, "repair": true, "deposit_all": true, "faction_deposit": true, "faction_deposit_all": true, "faction_restock": true, "faction_withdraw": true, "announce": true, "capture_craft_queue": true, "sell_all": true, "sell_ore": true, "craft_stock": true,
	"view_market": true, "facilities": true, "kb_update": true,
	"update_market": true, "capture_fuel": true, "capture_profile": true,
	"capture_storage": true, "capture_faction": true, "capture_cargo": true,
	"capture_action_log": true, "capture_faction_log": true, "capture_wildlife_attacks": true, "capture_tax": true, "customs_map": true,
	"capture_citizenship": true, "capture_base": true, "pay_credit_requests": true,
	"capture_facilities": true, "capture_station_passengers": true, "capture_intel": true,
	"capture_station_info": true,
	"get_status":           true, "get_system": true, "get_cargo": true,
	// get_system_agents stays in the vocabulary although it is deprecated and
	// dispatches to nothing: Supports() must keep returning true so a stale
	// schedule seed is recognised and skipped instead of falling through to the
	// unknown-command error on every cycle, forever. See its case in Run.
	"get_system_agents": true, "get_nearby": true,
	"release": true, "release_at": true, "faction_accept_invite": true, "switch_hull": true, "buy_listed_ship": true, "refit_mining": true, "refit_keep": true,
}

// Supports reports whether cmd is in the curated worker vocabulary.
func (d *WorkerDispatch) Supports(cmd string) bool { return supported[cmd] }

// redundant reports whether cmd would be a no-op against the state we already
// hold, so the worker can skip the round-trip instead of asking the server to
// tell it something it knows.
//
// Every idle script opens with `refuel` and most close with `travel`/`dock`, and
// all three were sent unconditionally on every pass. Measured 2026-08-23 over
// seven minutes across all fleets: 3,932 "Already docked", 1,071 "Already in
// target system", 976 "tank is already full" -- roughly 6,000 calls that changed
// nothing, peaking at 156 in a single second. That volume is what trips the
// shared per-IP rate limiter, and a block stalls every agent at once.
//
// This guard FAILS OPEN, opposite to the stronghold gate in mine_qty. There, an
// unreadable state must be treated as hostile because guessing wrong costs a
// ship. Here a wrongly-skipped dock strands a worker mid-loop, while a wrongly
// sent one costs a single call -- so anything we cannot positively confirm is
// redundant gets sent.
func (d *WorkerDispatch) redundant(cmd string, args []string) (why string, skip bool) {
	if d.Client == nil {
		return "", false
	}
	st := d.Client.GetState()
	if st == nil {
		return "", false
	}
	switch cmd {
	case "dock":
		// State.Doc is the only trustworthy dock flag: docked_at_base is a
		// PLAYER field the server routinely leaves empty while docked, and two
		// dock paths set Doc without ever recording an id.
		if st.Doc {
			return "already docked", true
		}
	case "undock":
		if !st.Doc {
			return "not docked", true
		}
	case "refuel":
		// MaxFuel 0 means "not loaded yet", not a zero-size tank.
		if st.Ship.MaxFuel > 0 && st.Ship.Fuel >= st.Ship.MaxFuel {
			return "tank full", true
		}
	case "travel":
		// Never suppress mid-leg: while traveling the cached POI can already
		// read as the destination, and skipping would abandon the leg.
		if len(args) > 0 && !st.Traveling && st.CurrentPOI != "" && st.CurrentPOI == args[0] {
			return "already at " + args[0], true
		}
	}
	return "", false
}

// Run dispatches one tokenized command. Token resolution ($SYSTEM$, $STATION$,
// POI-type tokens) is the caller's responsibility (RunStanding resolves before
// calling) — Run treats tokens as literal.
// AtSafePoint reports whether this worker is between units of work, for the
// standing loop's SafeToStandDown gate. Only haul currently has an in-flight
// unit that outlives a pass; every other role is stoppable whenever its pass
// ends, so they report safe.
func (d *WorkerDispatch) AtSafePoint() bool {
	if d.Market == nil {
		return true
	}

	return safePointWithGrace(d.Market, d.AgentID, &d.safePoint, d.Out)
}

func (d *WorkerDispatch) Run(ctx context.Context, tokens []string) error {
	if len(tokens) == 0 {
		return nil
	}
	cmd := tokens[0]
	args := tokens[1:]
	d.TakeNote() // a note belongs to the command that left it
	if why, skip := d.redundant(cmd, args); skip {
		fmt.Fprintf(d.Out, "%s: %s; skipped\n", cmd, why) //nolint:errcheck
		return nil
	}
	switch cmd {
	case "undock":
		return d.Client.Undock(ctx)
	case "dock":
		return d.Client.Dock(ctx)
	case "ensure_home":
		return d.ensureHome(ctx)
	case "mine":
		return d.Client.Mine(ctx)
	case "refuel":
		return d.standingRefuel(ctx)
	case "repair":
		return d.Client.Repair(ctx)
	case "deposit_all":
		return d.Client.DepositAllItems(ctx)
	case "announce":
		return Announce(ctx, d.Client, filepath.Join(DefaultAgentsDir, d.AgentID), d.Out)
	case "capture_craft_queue":
		n, err := CaptureCraftQueue(ctx, d.Client, filepath.Join(DefaultAgentsDir, d.AgentID), time.Now())
		if err == nil {
			fmt.Fprintf(d.Out, "capture_craft_queue: %d job(s)\n", n) //nolint:errcheck
		}
		return err
	case "faction_restock":
		if len(args) < 2 {
			return fmt.Errorf("faction_restock: want ITEM PRICE, got %v", args)
		}
		price, perr := strconv.ParseFloat(args[1], 64)
		if perr != nil || price <= 0 {
			return fmt.Errorf("faction_restock: bad price %q", args[1])
		}
		n, err := FactionRestock(ctx, d.Client, args[0], price)
		if n > 0 {
			fmt.Fprintf(d.Out, "faction_restock: listed %d %s @%.0f\n", n, args[0], price) //nolint:errcheck
		}
		return err
	case "faction_deposit_all":
		n, err := FactionDepositAll(ctx, d.Client, d.depositHeld(ctx))
		if n > 0 {
			fmt.Fprintf(d.Out, "faction_deposit_all: moved %d item type(s) to faction storage\n", n) //nolint:errcheck
		}
		return err
	case "refit_mining":
		if len(args) < 1 {
			return fmt.Errorf("refit_mining: want CLASS [MODULE...] (the hull to fit, e.g. archimedes; modules replace the default Archimedes fit), got %v", args)
		}
		return d.RefitMining(ctx, args[0], args[1:]...)
	case "refit_keep":
		// refit_keep [EXTRA_MODULE...]: refit_ship to current class specs,
		// then restore the old fit plus the extras and the old hold.
		return d.RefitKeep(ctx, args)
	case "buy_listed_ship":
		if len(args) < 2 {
			return fmt.Errorf("buy_listed_ship: want CLASS MAX_PRICE, got %v", args)
		}
		maxPrice, err := strconv.ParseFloat(args[1], 64)
		if err != nil || maxPrice <= 0 {
			return fmt.Errorf("buy_listed_ship: want CLASS MAX_PRICE, got %v", args)
		}
		return d.BuyListedShip(ctx, args[0], maxPrice)
	case "switch_hull":
		if len(args) < 1 {
			return fmt.Errorf("switch_hull: want CLASS, got %v", args)
		}
		return d.SwitchHull(ctx, args[0])
	case "release":
		item, station, recipient, keep, err := parseReleaseArgs(args)
		if err != nil {
			return err
		}
		return d.Release(ctx, item, station, recipient, keep)
	case "release_at":
		item, station, recipient, keep, err := parseReleaseArgs(args)
		if err != nil {
			return fmt.Errorf("release_at: %w", err)
		}
		return d.ReleaseAt(ctx, item, station, recipient, keep)
	case "faction_accept_invite":
		// Joins a faction from a scheduled task, so a running worker joins
		// without a play_as login that would kick its session.
		if len(args) < 1 {
			return fmt.Errorf("faction_accept_invite: want FACTION_ID, got %v", args)
		}
		if err := d.Client.FactionAcceptInvite(ctx, args[0]); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "already") {
				fmt.Fprintf(d.Out, "faction_accept_invite: already a member: %v\n", err) //nolint:errcheck
				return nil
			}
			return fmt.Errorf("faction_accept_invite %s: %w", args[0], err)
		}
		fmt.Fprintf(d.Out, "faction_accept_invite: joined %s\n", args[0]) //nolint:errcheck
		return nil
	case "faction_withdraw":
		if len(args) < 2 {
			return fmt.Errorf("faction_withdraw: want ITEM QTY, got %v", args)
		}
		qty, err := strconv.Atoi(args[1])
		if err != nil || qty < 1 {
			return fmt.Errorf("faction_withdraw: bad qty %q", args[1])
		}
		_, err = FactionWithdraw(ctx, d.Client, args[0], qty, d.Out)
		return err
	case "faction_deposit":
		if len(args) < 1 {
			return fmt.Errorf("faction_deposit: want ITEM, got %v", args)
		}
		if d.depositHeld(ctx)[args[0]] {
			// Not a failure, but not a deposit either: say so in the log and
			// on the task outcome, so an ok here is not read as "deposited".
			d.setNote(fmt.Sprintf("%s not deposited: held in own storage for consign, shopkeep or a price spike; "+
				"`deliver %s QTY <base> <base> faction` moves it", args[0], args[0]))
			return nil
		}
		return FactionDeposit(ctx, d.Client, args[0])
	case "sell_all":
		return d.Client.SellAllBulk(ctx, nil)
	case "sell_ore":
		_, err := SellOre(ctx, d.Client, d.KB, d.Out)
		return err
	case "travel":
		if len(args) < 1 {
			return fmt.Errorf("travel: missing target POI")
		}
		_, err := d.Client.Travel(ctx, args[0])
		return err
	case "jump":
		if len(args) < 1 {
			return fmt.Errorf("jump: missing target system")
		}
		_, err := d.Client.Jump(ctx, args[0])
		return err
	case "autopilot":
		if len(args) < 1 {
			return fmt.Errorf("autopilot: missing target system")
		}
		poi := ""
		if len(args) >= 2 {
			poi = args[1]
		}
		return Autopilot(ctx, AutopilotDeps{
			Client:     d.Client,
			Out:        d.Out,
			KB:         d.KB,
			OnWaypoint: func(ctx context.Context) error { return KBWaypointCapture(ctx, d.Client, d.KB) },
		}, args[0], poi)
	case "pathfinder_sweep":
		return d.PathfinderSweep(ctx)
	case "frontier_explore":
		return d.FrontierExplore(ctx)
	case "explore":
		return Explore(ctx, ExploreDeps{Client: d.Client, KB: d.KB, Out: d.Out, AgentID: d.AgentID, Market: d.Market, AvoidSystemsPath: d.AvoidSystemsPath,
			StaleTicks: int64(max(d.ExploreStaleDays, 0)) * DefaultExploreStaleTicks})
	case "tow":
		// One trip per pass; the standing idle loop paces the next one
		// (IdleInterval), whether this returns nil or an error.
		if err := ValidateTowMode(d.TowMode); err != nil {
			return fmt.Errorf("tow: %w", err)
		}
		mode := cmp.Or(d.TowMode, towModeScrap)
		return TowTrip(ctx, TowDeps{Client: d.Client, KB: d.KB, Out: d.Out, AgentID: d.AgentID, Mode: mode,
			HomeBaseID: cmp.Or(d.TowHomeStation, DefaultTowHomeBaseID), AvoidSystemsPath: d.AvoidSystemsPath})
	case "haul":
		if d.Market == nil {
			fmt.Fprintln(d.Out, "haul: market collector not configured (use --market-db-path)") //nolint:errcheck
			return nil
		}
		return Haul(ctx, HaulDeps{
			Client: d.Client, KB: d.KB, Market: d.Market, Out: d.Out, AgentID: d.AgentID,
			Treasury:          d.treasury,
			Desert:            d.desert,
			FuelPrices:        d.Market,
			SetActivity:       d.setActivity,
			NominateForUnlock: d.nominateUnlockFn(),
			Handoff:           d.Handoff,
			RecaptureBuyMarket: func(ctx context.Context) error {
				if err := d.Client.ViewMarket(ctx, map[string]any{}); err != nil {
					return err
				}
				return market.CaptureFromClient(ctx, d.Client, d.Market)
			},
		})
	case "missions":
		if d.Market == nil {
			fmt.Fprintln(d.Out, "missions: market collector not configured (use --market-db-path)") //nolint:errcheck
			return nil
		}
		d.ensureFreightPersistence()
		return Missions(ctx, MissionDeps{
			Client: d.Client, KB: d.KB, Market: d.Market, Out: d.Out, AgentID: d.AgentID,
			Treasury: d.treasury, FuelPrices: d.Market, State: d.mission,
			HomeStation:        d.Station,
			Categories:         d.MissionCategories,
			EnableFreight:      d.EnableFreight,
			FreightMaxPackages: d.FreightMaxPackages,
			FreightBootstrap:   d.FreightBootstrap,
			SetActivity:        d.setActivity,
			// Exploration dock legs double as market-coverage sweeps: full
			// view_market capture into market.db (haul's recapture pattern)
			// plus the knowledge-side demand ledger.
			capture: func(ctx context.Context) error {
				if err := d.Client.ViewMarket(ctx, map[string]any{}); err != nil {
					return err
				}
				CaptureMarket(ctx, d.Client, d.KB)
				return market.CaptureFromClient(ctx, d.Client, d.Market)
			},
		})
	case "hunt":
		// Both safety gates are deliberately left at their zero values.
		// MaxDifficulty 0 resolves to huntDefaultMaxDifficulty and a nil
		// WildlifeOnly resolves to huntWildlifeOnlyDefault, so hunt_gate.go
		// stays the single place the fleet's risk posture is decided — naming
		// them here would put the policy in two files that can drift, and the
		// unsafe value of the interlock is precisely the one a copied-and-
		// edited call site would produce.
		// With no agent id there is no directory to record under; a nil Log
		// drops records rather than writing into the working directory.
		var huntLog *huntdecide.Log
		if dir := huntAgentDir(HuntDeps{AgentID: d.AgentID, AgentsDir: d.AgentsDir}); dir != "" {
			huntLog = huntdecide.NewLog(dir)
		}
		var sellers func(ctx context.Context, itemID string, minQty float64) ([]market.ItemSeller, error)
		if d.Market != nil {
			sellers = d.Market.FindItemSellers
		}
		var fuelPriceAt FuelPriceAt
		if d.Market != nil {
			fuelPriceAt = buildFuelPriceAt(ctx, d.Market)
		}
		var sortieJumps func(ctx context.Context, itemID string) (float64, bool)
		if d.Assets != nil {
			sortieJumps = huntSortieJumpsFrom(d.Assets, time.Now)
		}
		bi := buildinfo.Get()
		return Hunt(ctx, HuntDeps{
			FuelPriceAt: fuelPriceAt,
			SortieJumps: sortieJumps,
			Client:      d.Client, KB: d.KB, Out: d.Out, AgentID: d.AgentID,
			Decider: huntdecide.Recorder{
				Inner: huntdecide.Explorer{Inner: huntRules{}, Epsilon: d.HuntExplore},
				Log:   huntLog,
			},
			Decisions:     huntLog,
			AmmoCreditCap: d.HuntAmmoCap,
			Sellers:       sellers,
			Version:       bi.Version,
			Commit:        bi.Commit,
			ReportSortie: func(result string) {
				status := outcomes.StatusOK
				if huntdecide.ResultFailed(result) {
					status = outcomes.StatusFailed
				}
				d.Outcomes.RecordStatus("behaviour:hunt_sortie", "hunt", status, result, time.Now())
			},
			// Per-agent chain records (hunt_chain.go) live under the same
			// tree as the credential files, so the worker's --agents-dir
			// governs both; empty resolves to DefaultAgentsDir.
			AgentsDir:   d.AgentsDir,
			SetActivity: d.setActivity,
			boardGate:   d.huntBoard,
			unarmedGate: d.huntUnarmed,
			CaptureAttacks: func(ctx context.Context, battleID string) error {
				return d.CaptureWildlifeAttacks(ctx, []string{battleID})
			},
			// The hunter's base: docked there, a pass banks its spare parts.
			HomeStation: d.Station,
			GiftTo:      d.GiftTo,
			ResidentAt:  ResidentAtFromStatus(d.ResidentStatusPath, time.Now),
		})
	case "collect_gifts":
		// collect_gifts STATION... : the hunter base stations to collect from.
		return CollectGifts(ctx, CollectDeps{Client: d.Client, KB: d.KB, Out: d.Out, AgentsDir: d.AgentsDir}, args)
	case "shuttle":
		return Shuttle(ctx, ShuttleDeps{
			Client: d.Client, KB: d.KB, Out: d.Out, AgentID: d.AgentID, Treasury: d.treasury, State: d.shuttle,
			SetActivity: d.setActivity, Access: d.stationAccess(ctx),
		})
	case "assist":
		if d.Rescue == nil {
			return fmt.Errorf("assist: no rescue queue configured (--rescue-queue)")
		}
		return Assist(ctx, AssistDeps{
			Client: d.Client, KB: d.KB, Queue: d.Rescue, Out: d.Out,
			AgentID: d.AgentID, HomeStation: d.Station,
			SetActivity: d.setActivity, Market: d.Market,
		})
	case "deliver_tour":
		if len(args) != 1 {
			return fmt.Errorf("deliver_tour: want MANIFEST, got %v", args)
		}
		return d.DeliverTour(ctx, args[0])
	case "deliver":
		if len(args) < 5 {
			return fmt.Errorf("deliver: want ITEM QTY FROM TO RECIPIENT, got %v", args)
		}
		qty, err := strconv.Atoi(args[1])
		if err != nil || qty < 1 {
			return fmt.Errorf("deliver: bad qty %q", args[1])
		}
		from := args[2]
		if from == deliverFromCargo {
			from = "" // goods already aboard: no withdraw, straight to TO
		}
		return d.Deliver(ctx, args[0], qty, from, args[3], args[4])
	case "unlock_gifting":
		return unlockGifting(ctx, d.Client, d.Out, settle)
	case "buy_directed":
		if len(args) < 5 {
			return fmt.Errorf("buy_directed: want ITEM QTY STATION MAX_UNIT_PRICE RECIPIENT, got %v", args)
		}
		qty, err := strconv.Atoi(args[1])
		if err != nil || qty < 1 {
			return fmt.Errorf("buy_directed: bad qty %q", args[1])
		}
		maxUnit, err := strconv.ParseFloat(args[3], 64)
		if err != nil {
			return fmt.Errorf("buy_directed: bad max unit price %q", args[3])
		}
		return d.BuyDirected(ctx, args[0], qty, args[2], maxUnit, args[4])
	case "mine_qty":
		if len(args) < 4 {
			return fmt.Errorf("mine_qty: want ITEM QTY TO RECIPIENT, got %v", args)
		}
		qty, err := strconv.Atoi(args[1])
		if err != nil || qty < 1 {
			return fmt.Errorf("mine_qty: bad qty %q", args[1])
		}
		return d.MineQty(ctx, args[0], qty, args[2], args[3])
	case "mine_qty_at":
		if len(args) < 6 {
			return fmt.Errorf("mine_qty_at: want ITEM QTY SYSTEM POI TO RECIPIENT, got %v", args)
		}
		qty, err := strconv.Atoi(args[1])
		if err != nil || qty < 1 {
			return fmt.Errorf("mine_qty_at: bad qty %q", args[1])
		}
		return d.MineQtyAt(ctx, args[0], qty, args[2], args[3], args[4], args[5])
	case "pipeline_mine":
		return d.PipelineMine(ctx)
	case "fit_drones":
		if len(args) < 1 {
			return fmt.Errorf("fit_drones: want SCRIPT [BAYS] [DRONES] [BAY_ITEM] [DRONE_ITEM] [DEPLOY] [STRIP] [RESUME] [STRIP_TYPES], got %v", args)
		}
		bays, drones := 1, 5
		if len(args) >= 2 {
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 1 {
				return fmt.Errorf("fit_drones: bad bays %q", args[1])
			}
			bays = n
		}
		if len(args) >= 3 {
			n, err := strconv.Atoi(args[2])
			if err != nil || n < 1 {
				return fmt.Errorf("fit_drones: bad drones %q", args[2])
			}
			drones = n
		}
		var bayItem, droneItem string
		if len(args) >= 4 {
			bayItem = args[3]
		}
		if len(args) >= 5 {
			droneItem = args[4]
		}
		// Defaults true so every existing caller keeps deploying. Pass false to
		// stop after upload -- see FitDrones on the pre-travel case.
		deploy := true
		if len(args) >= 6 {
			b, err := strconv.ParseBool(args[5])
			if err != nil {
				return fmt.Errorf("fit_drones: bad deploy %q (want true/false)", args[5])
			}
			deploy = b
		}
		// strip defaults FALSE: uninstalling is the exception, and a caller that
		// wants a module removed says so.
		strip := false
		if len(args) >= 7 {
			b, err := strconv.ParseBool(args[6])
			if err != nil {
				return fmt.Errorf("fit_drones: bad strip %q (want true/false)", args[6])
			}
			strip = b
		}
		// resume defaults FALSE so a plain call is the from-scratch fit.
		resume := false
		if len(args) >= 8 {
			b, err := strconv.ParseBool(args[7])
			if err != nil {
				return fmt.Errorf("fit_drones: bad resume %q (want true/false)", args[7])
			}
			resume = b
		}
		// Comma separated module type ids, "-" or absent for none.
		var stripTypes []string
		if len(args) >= 9 && args[8] != "-" {
			stripTypes = strings.Split(args[8], ",")
		}
		return d.FitDrones(ctx, args[0], bays, drones, bayItem, droneItem,
			FitDronesOpts{Deploy: deploy, Strip: strip, Resume: resume, StripTypes: stripTypes})

	case "refit_trip":
		if len(args) < 3 {
			return fmt.Errorf("refit_trip: want HUB HOME SCRIPT [STRIP_TYPES], got %v", args)
		}
		var stripTypes []string
		if len(args) >= 4 && args[3] != "-" {
			stripTypes = strings.Split(args[3], ",")
		}
		return d.RefitTrip(ctx, args[0], args[1], args[2], stripTypes)

	case "fit_check":
		bayItem := ""
		if len(args) >= 1 {
			bayItem = args[0]
		}
		_, err := d.FitCheck(ctx, bayItem)
		return err

	case "withdraw":
		// ITEM QTY from this agent's own storage at the docked station into the
		// hold, so several items can ride one `deliver ... cargo ...` trip.
		if len(args) != 2 {
			return fmt.Errorf("withdraw: want ITEM QTY, got %v", args)
		}
		qty, err := strconv.Atoi(args[1])
		if err != nil || qty < 1 {
			return fmt.Errorf("withdraw: bad qty %q", args[1])
		}
		return d.WithdrawOwn(ctx, args[0], qty)

	case "recall_drones":
		// No args recalls every deployed drone; an optional id recalls just one.
		var droneID string
		if len(args) >= 1 {
			droneID = args[0]
		}
		return d.RecallDrones(ctx, droneID)

	case "drones":
		return d.ShowDrones(ctx)

	case "drone_collect":
		// SYSTEM POI ITEM TO RECIPIENT: fly to the drones' POI once most are
		// full, wait for the TRANSFER hand-off, deliver the haul (deliver's TO
		// and RECIPIENT). A not-yet-full set is a quiet no-op.
		if len(args) != 5 {
			return fmt.Errorf("drone_collect: want SYSTEM POI ITEM TO RECIPIENT, got %v", args)
		}
		return d.DroneCollect(ctx, args[0], args[1], args[2], args[3], args[4])

	case "script_drones":
		// SCRIPT: a bare data/scripts/drones name (no .ds), uploaded to every drone.
		if len(args) != 1 {
			return fmt.Errorf("script_drones: want SCRIPT, got %v", args)
		}
		return d.ScriptDrones(ctx, args[0])

	case "launch_drones":
		// No args deploys every loaded drone; an optional id deploys just one.
		var droneID string
		if len(args) >= 1 {
			droneID = args[0]
		}
		return d.LaunchDrones(ctx, droneID)

	case "craft":
		// Hand-craft in place: the agent converts stock it already holds at
		// the station it is already docked at. Distinct from craft_node,
		// which is the crafting-CHAIN executor and takes a station and a
		// facility and may travel to reach them.
		//
		// quantity is the number of OUTPUT items wanted; the server rounds up
		// to whole runs. For the 5:2 refine_steel that means `craft
		// refine_steel 1000` consumes 2500 iron_ore. Getting that backwards
		// would spend 5x the intended ore on an irreversible conversion, so
		// the arg is validated rather than defaulted.
		if len(args) < 2 {
			return fmt.Errorf("craft: want RECIPE QUANTITY (quantity = OUTPUT items), got %v", args)
		}
		qty, err := strconv.Atoi(args[1])
		if err != nil || qty < 1 {
			return fmt.Errorf("craft: bad QUANTITY %q: want a positive integer count of OUTPUT items", args[1])
		}
		// Optional PRESET (v0.601.3). Omitted means the SERVER default,
		// `fast`, which can route to another player's public facility and
		// prepay their per-run rental fee. Pass `cheap` wherever we own the
		// mill -- own and faction facilities are free.
		if len(args) >= 3 {
			// Validated HERE as well as in the client: a bad preset must fail
			// before any network call, and the script author needs the valid
			// set named at the point the typo was made.
			if !slices.Contains(game.CraftRoutingPresets, args[2]) {
				return fmt.Errorf("craft: invalid PRESET %q: want one of %s",
					args[2], strings.Join(game.CraftRoutingPresets, ", "))
			}

			return d.craftHeld(ctx, args[0], qty, args[2])
		}

		return d.craftHeld(ctx, args[0], qty, "")
	case "craft_stock":
		// craft_stock RECIPE ITEM TARGET [PRESET]: top ITEM in faction storage
		// up to TARGET (held + queued output count toward it).
		if len(args) < 3 {
			return fmt.Errorf("craft_stock: want RECIPE ITEM TARGET [PRESET], got %v", args)
		}
		target, err := strconv.Atoi(args[2])
		if err != nil || target < 1 {
			return fmt.Errorf("craft_stock: bad TARGET %q: want a positive item count", args[2])
		}
		preset := ""
		if len(args) >= 4 {
			if !slices.Contains(game.CraftRoutingPresets, args[3]) {
				return fmt.Errorf("craft_stock: invalid PRESET %q: want one of %s",
					args[3], strings.Join(game.CraftRoutingPresets, ", "))
			}
			preset = args[3]
		}
		return d.CraftStock(ctx, args[0], args[1], target, preset)
	case "craft_node":
		if len(args) < 4 {
			return fmt.Errorf("craft_node: want RECIPE NUM_OUTPUTS STATION FACILITY [EST_FEE], got %v", args)
		}
		numOutputs, err := strconv.Atoi(args[1])
		if err != nil || numOutputs < 1 {
			return fmt.Errorf("craft_node: bad num_outputs %q", args[1])
		}
		var estFee float64
		if len(args) >= 5 && args[4] != "" {
			estFee, err = strconv.ParseFloat(args[4], 64)
			if err != nil {
				return fmt.Errorf("craft_node: bad est_fee %q", args[4])
			}
		}
		return d.CraftOutputs(ctx, args[0], numOutputs, args[2], args[3], estFee)
	case "scan":
		return d.Client.Scan(ctx)
	case "get_status":
		return d.Client.GetStatus(ctx)
	case "get_system":
		// Logs the raw reply too, so an operator can see which POIs this agent
		// can see (hidden POIs are listed only once discovered).
		if err := d.Client.GetSystem(ctx); err != nil {
			return err
		}
		fmt.Fprintf(d.Out, "get_system: %s\n", d.Client.GetRawJSON("system")) //nolint:errcheck
		return nil
	case "get_cargo":
		return d.Client.GetCargo(ctx)
	case "view_market":
		if err := d.Client.ViewMarket(ctx, map[string]any{}); err != nil {
			return err
		}
		CaptureMarket(ctx, d.Client, d.KB)
		return nil
	case "facilities":
		if err := d.Client.Facility(ctx, map[string]any{}); err != nil {
			return err
		}
		return KBUpdateFacilities(ctx, d.Client, d.KB)
	case "kb_update":
		// detectedBy is empty here; Tasks 9/10 will wire the real agent id
		// once WorkerDispatch gains an agent-id field via standing behavior.
		return KBUpdateAll(ctx, d.Client, d.KB, d.Market, "")
	case "update_market":
		// Lightweight, market-only capture into market.db (mirrors play_as):
		// prime the raw cache with ViewMarket, then write the snapshot.
		// CaptureFromClient no-ops gracefully when not at a station.
		if d.Market == nil {
			return fmt.Errorf("update_market: market collector not configured (use --market-db-path)")
		}
		if err := d.Client.ViewMarket(ctx, map[string]any{}); err != nil {
			return err
		}
		return market.CaptureFromClient(ctx, d.Client, d.Market)
	case "get_system_agents":
		// DEPRECATED, deliberately a no-op. Server v0.618.0 emptied this call:
		// it returns no one and warns. It was aliased to get_nearby here, but
		// every role that scheduled it also scheduled get_nearby at the SAME
		// ten_minutely cadence, so the alias made those agents fetch the same
		// data twice per cycle.
		//
		// It is skipped rather than removed or errored because schedule seeding
		// is additive only: the command is already written into 65 agents'
		// schedule.json files and fires forever no matter what roles.yaml says,
		// so the dispatcher is the only place it can actually be stopped.
		// Returning an error instead would turn a stale seed into a permanent
		// failure in every one of those workers' logs.
		return nil
	case "get_nearby":
		// Who is visible right now, at our own POI. Sightings persist through
		// the client's PlayerObserver; nothing to store here. Residents run
		// this on the update_market cadence as a fixed sensor net.
		return d.Client.GetNearby(ctx)
	case "capture_fuel":
		if d.Market == nil {
			return fmt.Errorf("capture_fuel: market collector not configured (use --market-db-path)")
		}
		if err := d.Client.GetBase(ctx); err != nil {
			return err
		}
		return market.CaptureFuelFromClient(ctx, d.Client, d.Market, d.AgentID)
	case "capture_profile":
		// Nil store = capture disabled; not an error. See the Assets field.
		return assets.CaptureProfile(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "capture_storage":
		return assets.CaptureStorage(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "capture_cargo":
		// The manifest of the active hold. agent_hulls records only cargo_used,
		// the scalar, which is why 200 starshine sat unseen in explorer-5's hold
		// for ten days.
		return assets.CaptureCargo(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "capture_faction":
		return assets.CaptureFaction(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "capture_base":
		// The docked station's get_base, appended: defense, power, life
		// support, fuel and tourism revenue over time.
		return assets.CaptureBase(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "pay_credit_requests":
		return d.payCreditRequests(ctx)
	case "capture_facilities":
		// The docked station's `facility list`: production queues, maintenance.
		return assets.CaptureFacilities(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "capture_station_info":
		// `station info` at the docked station (one of ours): access, fees,
		// contraband and gate config over time.
		return assets.CaptureStationInfo(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "capture_station_passengers":
		// The docked station's passenger board; the reply names only the
		// station, so the base id comes from client state.
		var baseID string
		if st := d.Client.GetState(); st != nil {
			baseID = st.Player.DockedAtBase
		}
		return assets.CapturePassengers(ctx, d.Client, d.Assets, d.AgentID, baseID, time.Now())
	case "capture_action_log":
		// Walks the server's action log forward from a stored since_id cursor.
		// Unlike the other captures this one races expiry: the server keeps
		// roughly 85 days, and nothing else records what an agent was carrying
		// when it died.
		res, err := assets.CaptureActionLog(ctx, d.Client, d.Assets, d.AgentID, time.Now())
		for _, ev := range res.Alerts {
			fmt.Fprintln(d.Out, assets.FormatActionLogAlert(d.AgentID, ev)) //nolint:errcheck
		}
		return err
	case "capture_faction_log":
		// Walks the faction's action log (every member's faction.* events,
		// among them the treasury's labor and rent) from a per-faction cursor.
		// An optional since_id seeds a walk that has no cursor yet.
		var seed int64
		if len(args) > 0 {
			n, perr := strconv.ParseInt(args[0], 10, 64)
			if perr != nil || n < 1 {
				return fmt.Errorf("capture_faction_log: since_id %q is not a positive integer", args[0])
			}
			seed = n
		}
		res, err := assets.CaptureFactionLog(ctx, d.Client, d.Assets, seed, time.Now())
		fmt.Fprintf(d.Out, "capture_faction_log: %d polls, %d fetched, %d stored, cursor %d, caught up %v\n", //nolint:errcheck
			res.Polls, res.Fetched, res.Inserted, res.Cursor, res.CaughtUp)
		return err
	case "customs_map":
		// Rebuilds data/overmind/customs-monitored.json from the captured
		// action log; contraband routes read it on every autopilot call.
		if d.Assets == nil {
			return nil
		}
		m, err := RefreshCustomsMap(ctx, d.Assets.DB(), d.KB, customs.DefaultMapPath, customs.DefaultOverridesPath, time.Now())
		if err != nil {
			return err
		}
		fmt.Fprintln(d.Out, customsMapSummary(m)) //nolint:errcheck
		return nil
	case "capture_tax":
		// Reads the NEXT levy a week ahead. An unpayable levy turns into an
		// empire debt that detains the agent and then skims its income, so the
		// only cheap moment to act is before it fires.
		return assets.CaptureTaxEstimate(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "capture_citizenship":
		// Records who actually taxes this agent. agent_profile.empire is the
		// immutable ORIGIN and says nothing about tax liability; citizenship is
		// separate, multi-valued, and every empire holding one assesses you.
		// Also tracks applications, whose only measure of review latency is the
		// pending-to-decided transition this pass observes.
		return assets.CaptureCitizenship(ctx, d.Client, d.Assets, d.AgentID, time.Now())
	case "capture_intel":
		// Copies the faction Intel Center's pool (systems, POIs, deposits,
		// lanes, hazards) into the shared KB so every tool can read it.
		store, ok := d.KB.(knowledge.FactionIntelStore)
		if !ok {
			return nil
		}
		var factionID string
		if st := d.Client.GetState(); st != nil {
			factionID = st.Player.FactionID
		}
		_, err := captureFactionIntel(ctx, d.Client, store, factionID, d.Out)
		return err
	case "capture_wildlife_attacks":
		// Mines finished battles for what the creatures in them were shooting
		// with. Given a battle id it captures just that one; otherwise it drains
		// the queue of battles we killed something in and never read the log of.
		return d.CaptureWildlifeAttacks(ctx, args)
	default:
		return fmt.Errorf("worker dispatch: unsupported command %q", cmd)
	}
}

// ensureHome parks a resident worker docked at its configured home station
// (d.Station). It no-ops when no home is configured or the ship is already
// docked there. The home *system* is resolved live via FindRoute — the last
// hop's system, or the current system when the route is empty — mirroring the
// mobile-home resolution in assist. Best-effort: every failure logs and returns
// nil so the standing loop simply retries on the next idle pass. The refusal
// that kept it from home (or nil once it is home) is recorded as
// behaviour:ensure_home for the line dashboard.
func (d *WorkerDispatch) ensureHome(ctx context.Context) error {
	err := d.ensureHomeOnce(ctx)
	if ctx.Err() == nil {
		d.Outcomes.Record("behaviour:ensure_home", "ensure_home", err, time.Now())
	}
	return nil
}

// ensureHomeOnce makes one attempt and returns what stopped it, logged.
func (d *WorkerDispatch) ensureHomeOnce(ctx context.Context) error {
	home := d.Station
	if home == "" {
		return nil
	}
	st := d.Client.GetState()
	if st != nil && st.CurrentPOI == home && st.Doc {
		return nil // already parked and docked at home
	}
	system := ""
	route, err := d.Client.FindRoute(ctx, home)
	if err != nil {
		// find_route rejects some POI ids outright -- a faction outpost's
		// ("Target system not found", CRFT Alhena gate site 2026-11-30). The KB
		// still knows which system the POI is in, so route by that instead.
		kbSys, _, kerr := resolveBase(ctx, d.KB, home)
		if kerr != nil || kbSys == "" {
			fmt.Fprintf(d.Out, "ensure_home: find_route %s: %v\n", home, err) //nolint:errcheck
			return fmt.Errorf("ensure_home: find_route %s: %w", home, err)
		}
		fmt.Fprintf(d.Out, "ensure_home: find_route %s: %v; using KB system %s\n", home, err, kbSys) //nolint:errcheck
		system = kbSys
		route = nil
	}
	switch {
	case system != "": // resolved from the KB above
	case len(route) > 0:
		system = route[len(route)-1].SystemID
	case st != nil:
		system = st.System.ID
	}
	if system == "" {
		fmt.Fprintf(d.Out, "ensure_home: cannot resolve home system for %s\n", home) //nolint:errcheck
		return fmt.Errorf("ensure_home: cannot resolve home system for %s", home)
	}
	// Travel only when we are not already sitting at the home POI. Re-traveling
	// to a POI we already occupy auto-undocks us every pass (the assist thrash),
	// so the dock never sticks.
	if st == nil || st.CurrentPOI != home {
		if nerr := d.ensureHomeNav(ctx, system, home); nerr != nil {
			fmt.Fprintf(d.Out, "ensure_home: navigate to %s/%s: %v\n", system, home, nerr) //nolint:errcheck
			return fmt.Errorf("ensure_home: navigate to %s/%s: %w", system, home, nerr)
		}
	}
	if derr := d.Client.Dock(ctx); derr != nil && !strings.Contains(derr.Error(), "Already docked") {
		fmt.Fprintf(d.Out, "ensure_home: dock %s: %v\n", home, derr) //nolint:errcheck
		return fmt.Errorf("ensure_home: dock %s: %w", home, derr)
	}
	return nil
}

// DefaultStationAccessPath is where the learned player-station access map lives.
// It sits beside the other shared overmind sidecars (the rescue queue, the
// membership overrides) because it is fleet-wide knowledge, not per-agent state:
// one shuttle discovering a closed station must spare every other worker the
// same wasted trip.
const DefaultStationAccessPath = "data/overmind/station-access.json"

// stationAccess loads the access map once per process and seeds it from the
// asset ledger.
//
// The seed is what makes the map useful immediately. A shuttle acting alone
// would have to strand one passenger per station to learn anything, but the
// ledger already records where every agent in the fleet is docked, and a
// non-empty docked_at_base at a player station is first-hand proof that station
// admits us. On 2026-08-11 that evidence covers Hex Star (nine agents docked)
// and The Obsidian Well -- the two player stations known to be open.
//
// Every failure here is non-fatal and degrades to "less evidence": a missing
// ledger, a query error, or an unreadable map file all leave a usable map whose
// unverified stations simply read as closed.
func (d *WorkerDispatch) stationAccess(ctx context.Context) *StationAccess {
	d.accessOnce.Do(func() {
		path := d.StationAccessPath
		if path == "" {
			path = DefaultStationAccessPath
		}
		d.access = LoadStationAccess(path)
		bases, err := d.Assets.ProvenDockedBases(ctx)
		if err != nil {
			fmt.Fprintf(d.Out, "station access: ledger seed failed: %v; continuing with the stored map\n", err) //nolint:errcheck

			return
		}
		d.access.Seed(bases)
	})

	return d.access
}

// setNote records why the command just run did less than its name says, and
// logs it. TakeNote hands it to whoever records the outcome.
func (d *WorkerDispatch) setNote(note string) {
	fmt.Fprintf(d.Out, "note: %s\n", note) //nolint:errcheck
	d.noteMu.Lock()
	d.note = note
	d.noteMu.Unlock()
}

// TakeNote returns and clears the note left by the last command: a reason an
// ok result should carry (a deposit the hold list stopped). Empty when the
// command did what it says.
func (d *WorkerDispatch) TakeNote() string {
	d.noteMu.Lock()
	defer d.noteMu.Unlock()
	note := d.note
	d.note = ""

	return note
}

// depositHeld is the set of items faction deposits leave in personal storage:
// ConsignOffered plus, with SpikeItems set, the active spike items. Without
// SpikeItems it is ConsignOffered itself.
func (d *WorkerDispatch) depositHeld(ctx context.Context) map[string]bool {
	if d.SpikeItems == nil {
		return d.ConsignOffered
	}
	spike := d.SpikeItems(ctx)
	if len(spike) == 0 {
		return d.ConsignOffered
	}
	held := make(map[string]bool, len(d.ConsignOffered)+len(spike))
	maps.Copy(held, d.ConsignOffered)
	maps.Copy(held, spike)
	return held
}
