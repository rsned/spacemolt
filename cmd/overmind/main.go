// Command overmind is the supervisor process that manages worker agents.
//
// It loads a fleet roster, starts a Unix-socket control server, and spawns
// worker subprocesses via DefaultSpawn. Workers connect back over the socket
// to send heartbeats; overmind logs a compact status table every
// game.SleepMedium and sends an Abort to each connected worker on shutdown.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rsned/spacemolt/pkg/buildinfo"
	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/market"
	"github.com/rsned/spacemolt/pkg/overmind/balances"
	"github.com/rsned/spacemolt/pkg/overmind/control"
	"github.com/rsned/spacemolt/pkg/overmind/supervisor"
	"github.com/rsned/spacemolt/pkg/overmind/tasks"
	"github.com/rsned/spacemolt/pkg/rescue"
)

func main() {
	socketPath := flag.String("socket", "data/overmind/overmind.sock", "Unix socket path for worker control channel")
	workerBin := flag.String("worker-bin", "bin/worker", "Path to the worker binary")
	fleetPath := flag.String("fleet", "data/overmind/fleet.yaml", "Path to fleet roster YAML")
	tasksPath := flag.String("tasks", "data/overmind/tasks.yaml", "Path to the assigned-task seed file")
	stagger := flag.Duration("stagger", 0, "Extra delay between initial worker launches (0 = let the host-wide connection gate pace)")
	connectBudget := flag.Int("connect-budget", 0, "Dials per minute for this host's connection gate (0 = game.ConnectDialBudget); exported to workers as SPACEMOLT_CONNECT_BUDGET")
	restartBatch := flag.Int("restart-batch", 1, "Max worker relaunches per reap tick (per-IP /login pacing for mass restarts; <=0 disables)")
	removeDrainTimeout := flag.Duration("remove-drain-timeout", supervisor.DefaultRemoveDrainTimeout,
		"How long a removed worker may drain before it is force-stopped; 0 waits indefinitely for it to stand down at its role's safe point (use for zero-abort rolling upgrades of long-running fleets like haul)")
	statusPath := flag.String("status-file", "data/overmind/fleet-status.json", "Live fleet status snapshot file (rewritten each tick)")
	historyPath := flag.String("history-file", "data/overmind/fleet-history.jsonl", "Append-only daily balance history (one row per agent per UTC day)")
	marketDBPath := flag.String("market-db-path", "data/market.db", "Path to market.db for quarter-hourly fleet_timeseries snapshots")
	rescueQueuePath := flag.String("rescue-queue", "data/overmind/rescue-queue.json", "Shared stranded-worker rescue queue file")
	rescueHistPath := flag.String("rescue-history", "data/overmind/rescue-history.jsonl", "Archive of completed rescue records")
	rescueFee := flag.Int("rescue-fee", 1000, "Flat credit fee a rescued worker gifts its rescuer on its next dock (0 disables)")
	fleetName := flag.String("fleet-name", "", "Fleet name stamped on rescue records (default: socket basename)")
	kbPath := flag.String("kb-path", "data/spacemolt-knowledge.db", "Knowledge base for rescue-fuel routing")
	planQueuePath := flag.String("plan-queue", "", "Path to the craft-plan dispatch queue dir (empty disables the plan runner)")
	planStateDir := flag.String("plan-state-dir", "data/overmind/craft-plans", "Directory for persisted craft-plan run state")
	handoffQueuePath := flag.String("handoff-queue", "data/overmind/handoff-queue.json", "Shared crafting-brain stock handoff queue file (forwarded to every spawned worker when non-empty; consumed by the plan runner only when --plan-queue is set)")
	assetsDBPath := flag.String("assets-db-path", "data/assets.db", "Agent asset ledger DB path, forwarded to every spawned worker as --assets-db-path when non-empty (empty disables asset capture fleet-wide)")
	secondmentPath := flag.String("secondment-ledger", "", "Fleet-loan ledger forwarded to every worker as --secondment-ledger when non-empty. Set on the haul fleet so a hauler that finishes a delivery in nebula space can nominate itself for the pirate-unlock chain (empty = no worker in this fleet nominates)")
	holdersRosterPath := flag.String("holders-roster", "data/overmind/mb-fleet.yaml", "Fleet roster YAML for marketbot stock holders (the plan runner's Managed set; required when --plan-queue is set)")
	overridesPath := flag.String("overrides-file", "", "Membership overrides sidecar (default: <socket dir>/<fleet>-overrides.json)")
	flag.Parse()

	// Workers inherit the environment (the supervisor sets no cmd.Env), and
	// game.DefaultGateConfig reads this override, so export it before anything
	// is spawned.
	if *connectBudget > 0 {
		if err := os.Setenv("SPACEMOLT_CONNECT_BUDGET", strconv.Itoa(*connectBudget)); err != nil {
			log.Fatalf("set SPACEMOLT_CONNECT_BUDGET: %v", err)
		}
	}

	logger := log.New(os.Stdout, "[overmind] ", log.LstdFlags)

	// ── Step 0b: Rescue-queue setup (fleet name default, KB handle, queue) ────
	if *fleetName == "" {
		*fleetName = strings.TrimSuffix(filepath.Base(*socketPath), ".sock")
	}
	if *overridesPath == "" {
		*overridesPath = strings.TrimSuffix(*socketPath, ".sock") + "-overrides.json"
	}
	var kb knowledge.Base
	if sqliteKB, kbErr := knowledge.NewSQLiteKB(knowledge.Config{DBPath: *kbPath, WAL: true}); kbErr != nil {
		logger.Printf("warning: open KB %s: %v (rescue fuel falls back to %d)", *kbPath, kbErr, rescue.FuelFallback)
	} else {
		kb = sqliteKB
	}
	queue := rescue.NewQueue(*rescueQueuePath)

	// ── Step 1: Load fleet roster (yaml minus dashboard membership overrides) ─
	rs := &rosterState{}
	specs, ok := rs.reload(*fleetPath, *overridesPath, logger)
	if !ok {
		logger.Fatalf("load fleet: unreadable at boot")
	}
	logger.Printf("loaded %d worker spec(s) from %s (overrides: %s)", len(specs), *fleetPath, *overridesPath)

	// ── Step 2: Build fleet registry, control server, and supervisor ─────────
	fleet := supervisor.NewFleet()

	srv, err := supervisor.NewServer(*socketPath, fleet, logger)
	if err != nil {
		logger.Fatalf("new server: %v", err)
	}

	sup := supervisor.NewSupervisor(srv, fleet, specs, supervisor.SpawnWith(supervisor.SpawnConfig{
		WorkerBin:        *workerBin,
		HandoffQueuePath: *handoffQueuePath,
		AssetsDBPath:     *assetsDBPath,
		SecondmentPath:   *secondmentPath,
		FleetName:        *fleetName,
	}), logger)
	sup.StaggerInterval = *stagger
	sup.RemoveDrainTimeout = *removeDrainTimeout
	sup.RestartBatch = *restartBatch
	srv.SetAdminHook(makeAdminHook(rs, sup, *overridesPath, logger))

	// ── Step 2b: Load task store and wire event hook ──────────────────────────
	var taskStore *tasks.Store
	if loaded, terr := tasks.LoadTasks(*tasksPath); terr != nil {
		logger.Printf("tasks: %v (continuing with no tasks)", terr)
		taskStore = tasks.NewStore(nil, logger)
	} else {
		logger.Printf("loaded %d task(s) from %s", len(loaded), *tasksPath)
		taskStore = tasks.NewStore(loaded, logger)
	}
	srv.SetEventHook(func(agentID string, ev control.Event) {
		taskStore.HandleEvent(agentID, ev)
	})

	// ── Step 2c: Plan runner (optional craft-plan execution) ──────────────────
	planRunner := buildPlanRunner(logger, taskStore, specs, *planQueuePath, *planStateDir, *handoffQueuePath, *holdersRosterPath)

	// ── Step 2d: Balance recorder (live status file + daily history) ──────────
	recorder, err := balances.NewRecorder(*statusPath, *historyPath)
	if err != nil {
		logger.Printf("balances: %v (continuing without balance tracking)", err)
	}

	// ── Step 2e: Market collector for quarter-hourly fleet_timeseries snapshots.
	// A failure here disables snapshots only — the fleet must still run.
	var marketCol *market.Collector
	if col, mErr := market.Open(market.Config{DBPath: *marketDBPath, WAL: true}); mErr != nil {
		logger.Printf("market: %v (continuing without fleet_timeseries snapshots)", mErr)
	} else {
		marketCol = col
		defer marketCol.Close() //nolint:errcheck
	}

	// ── Step 3: Signal-cancellable root context ──────────────────────────────
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// ── Step 3a: Rescue-queue wiring (must precede sup.Run so restored
	// quarantines take effect before the supervisor launches anyone) ─────────
	sup.OnQuarantine = makeOnQuarantine(ctx, logger, queue, kb, *fleetName)
	restoreQuarantine(logger, fleet, queue, *rescueHistPath, *fleetName)
	stallRetries := newStallRetry()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGHUP)
	go func() {
		for sig := range sigCh {
			switch sig {
			case syscall.SIGINT, syscall.SIGTERM:
				logger.Printf("received signal %v, shutting down", sig)
				cancel()
				return
			case syscall.SIGUSR1:
				logger.Printf("received SIGUSR1: draining fleet")
				go drainFleet(srv, fleet, logger)
			case syscall.SIGUSR2:
				logger.Printf("received SIGUSR2: resuming fleet")
				n := broadcast(srv, fleet.Snapshot(), control.TypeResume, nil, func(m string) { logger.Print(m) })
				logger.Printf("resume sent to %d workers", n)
			case syscall.SIGHUP:
				logger.Printf("received SIGHUP: reloading fleet roster")
				if eff, ok := rs.reload(*fleetPath, *overridesPath, logger); ok {
					if reqs, safe := safeDiff(sup.Roster(), eff, logger); safe {
						for _, r := range reqs {
							sup.EnqueueMembership(r)
						}
						logger.Printf("SIGHUP: %d membership change(s) enqueued", len(reqs))
					}
				}
			}
		}
	}()

	// ── Step 4: Start server (Canceled is expected on clean shutdown) ─────────
	go func() {
		if err := srv.Serve(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Printf("server error: %v", err)
		}
	}()

	// ── Step 5: Start supervisor ──────────────────────────────────────────────
	go func() {
		if err := sup.Run(ctx); err != nil {
			logger.Printf("supervisor error: %v", err)
		}
	}()

	logger.Printf("overmind running; socket=%s worker-bin=%s fleet=%s", *socketPath, *workerBin, *fleetPath)

	// ── Step 6: Status ticker ─────────────────────────────────────────────────
	ticker := time.NewTicker(game.SleepMedium)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			// ── Step 7: Best-effort abort all connected workers ──────────────
			logger.Printf("sending abort to connected workers")
			for _, w := range fleet.Snapshot() {
				env, envErr := control.NewEnvelope(control.TypeAbort, w.AgentID, control.Abort{
					Reason: "overmind shutdown",
				})
				if envErr != nil {
					logger.Printf("build abort envelope for %q: %v", w.AgentID, envErr)
					continue
				}
				if sendErr := srv.Send(w.AgentID, env); sendErr != nil {
					// Not an error — worker may not be connected yet or may have exited.
					logger.Printf("send abort to %q: %v", w.AgentID, sendErr)
				}
			}
			logger.Printf("overmind shutdown complete")
			return

		case <-ticker.C:
			snap := fleet.Snapshot()
			taskStore.AssignPending(snap, srv)
			if planRunner != nil {
				planRunner.Tick()
			}
			logFleetSnapshot(logger, snap)
			recordBalances(ctx, logger, recorder, marketCol, snap, rs.removedList())
			pollRescues(logger, sup, queue, *rescueHistPath, *fleetName, "data/agents", *rescueFee, snap, stallRetries)
		}
	}
}

// drainFleet broadcasts a drain to all workers, then polls drain quiescence,
// logging progress until the fleet is drained or a bounded number of polls
// elapses (stragglers that cannot reach idle are surfaced, never force-aborted).
func drainFleet(srv *supervisor.Server, fleet *supervisor.Fleet, logger *log.Logger) {
	logf := func(m string) { logger.Print(m) }
	n := broadcast(srv, fleet.Snapshot(), control.TypeDrain, nil, logf)
	logger.Printf("drain sent to %d workers", n)
	const maxPolls = 60 // ~ maxPolls * game.SleepShort upper bound
	for i := 0; i < maxPolls; i++ {
		idle, total, busy := fleet.DrainProgress()
		if drainComplete(idle, total) {
			logger.Printf("fleet drained — safe to stop (%d/%d idle)", idle, total)
			return
		}
		logger.Printf("drain: %d/%d idle — still busy: %v", idle, total, busy)
		time.Sleep(game.SleepShort)
	}
	idle, total, busy := fleet.DrainProgress()
	logger.Printf("drain poll ended: %d/%d idle — still busy: %v (force-stop with SIGTERM if needed)", idle, total, busy)
}

// lastFleetSnapshot is the time of the most recent fleet_timeseries write. It is read and
// written only from the single status-ticker goroutine, so it needs no synchronization.
var lastFleetSnapshot time.Time

// crossedQuarterBoundary reports whether now is in a later 15-minute bucket than last (a
// zero last always returns true, so the overmind snapshots once on startup).
func crossedQuarterBoundary(last, now time.Time) bool {
	if last.IsZero() {
		return true
	}
	bucket := func(t time.Time) int64 { return t.UTC().Unix() / 900 }
	return bucket(now) > bucket(last)
}

// recordBalances writes the live status file and, at the first tick past a UTC
// midnight, appends a daily balance snapshot. On quarter-hour boundaries it also writes a
// per-hauler fleet_timeseries row to marketCol (nil disables it). Errors are logged, never
// fatal — reporting must not take down the fleet supervisor.
func recordBalances(ctx context.Context, logger *log.Logger, recorder *balances.Recorder, marketCol *market.Collector, snap []supervisor.WorkerInfo, removedIDs []string) {
	if recorder == nil {
		return
	}
	now := time.Now()
	live := make([]balances.LiveRecord, 0, len(snap))
	for _, w := range snap {
		st := w.LastStatus
		live = append(live, balances.LiveRecord{
			AgentID: w.AgentID, Role: w.Role, System: st.System, POI: st.POI,
			Docked: st.Docked, Credits: st.Credits, Hull: st.Hull, MaxHull: st.MaxHull,
			Fuel: st.Fuel, MaxFuel: st.MaxFuel,
			CargoUsed: st.CargoUsed, CargoCapacity: st.CargoCapacity, ShipClass: st.ShipClass,
			StandingBehavior: st.StandingBehavior, Activity: st.Activity,
			Quiesced: st.Quiesced, QuiesceReason: st.QuiesceReason,
			CommandTimeouts: st.CommandTimeouts, LastCommandTimeout: st.LastCommandTimeout,
			ActiveTaskID: st.ActiveTaskID, FactionID: st.FactionID, FactionTag: st.FactionTag,
			Healthy: w.Healthy, Restarts: w.Restarts,
			Quarantined: w.Quarantined, QuarantineReason: w.QuarantineReason,
			Leaving: w.Leaving,
			// Seen requires a real status heartbeat (Timestamp is always set on
			// one), not merely a Hello — otherwise credits read as a bogus 0
			// before the first heartbeat, poisoning the starting balance.
			Seen: st.Timestamp != "", LastSeen: w.LastSeen.UTC().Format(time.RFC3339),
			Version: w.Version, Commit: w.Commit, BuiltAt: w.BuiltAt,
			CodeDirty: w.CodeDirty, Modified: w.Modified,
		})
	}
	bi := buildinfo.Get()
	ov := balances.OvermindBuild{
		Version: bi.Version, Commit: bi.Commit, CodeDirty: bi.CodeDirty, Modified: bi.Modified,
	}
	if !bi.BuiltAt.IsZero() {
		ov.BuiltAt = bi.BuiltAt.UTC().Format(time.RFC3339)
	}
	if err := recorder.WriteStatus(live, removedIDs, ov, now); err != nil {
		logger.Printf("balances: write status: %v", err)
	}
	if n, err := recorder.MaybeSnapshotDaily(live, now); err != nil {
		logger.Printf("balances: daily snapshot: %v", err)
	} else if n > 0 {
		logger.Printf("balances: captured daily balance snapshot for %s (%d agent(s))", now.UTC().Format("2006-01-02"), n)
	}

	// Quarter-hourly time-series snapshot of haulers (dashboard credit-balance line).
	if marketCol != nil && crossedQuarterBoundary(lastFleetSnapshot, now) {
		rows := make([]market.FleetSnapshot, 0, len(live))
		for _, lr := range live {
			if lr.Role != "hauler" || !lr.Seen {
				continue
			}
			rows = append(rows, market.FleetSnapshot{
				TS: now.UTC().Format(time.RFC3339), AgentID: lr.AgentID, Role: lr.Role,
				System: lr.System, Docked: lr.Docked, Credits: lr.Credits, Fuel: lr.Fuel,
				MaxFuel: lr.MaxFuel, CargoUsed: lr.CargoUsed, CargoCapacity: lr.CargoCapacity,
			})
		}
		if err := marketCol.RecordFleetSnapshot(ctx, rows); err != nil {
			logger.Printf("balances: fleet_timeseries snapshot: %v", err)
		} else {
			lastFleetSnapshot = now
			logger.Printf("balances: captured fleet_timeseries snapshot (%d hauler(s))", len(rows))
		}
	}
}

// logFleetSnapshot prints a compact table of current worker status.
func logFleetSnapshot(logger *log.Logger, workers []supervisor.WorkerInfo) {
	if len(workers) == 0 {
		logger.Printf("fleet status: no workers registered")
		return
	}
	logger.Printf("fleet status (%d workers):", len(workers))
	logger.Printf("  %-20s %-12s %-20s %6s  %-7s  %s",
		"AGENT", "ROLE", "SYSTEM", "HULL%", "HEALTHY", "RESTARTS")
	for _, w := range workers {
		hullPct := 0.0
		if w.LastStatus.MaxHull > 0 {
			hullPct = 100.0 * w.LastStatus.Hull / w.LastStatus.MaxHull
		}
		healthy := "yes"
		if !w.Healthy {
			healthy = "no"
		}
		logger.Printf("  %-20s %-12s %-20s %5.1f%%  %-7s  %d",
			w.AgentID, w.Role, w.LastStatus.System, hullPct, healthy, w.Restarts)
	}
}
