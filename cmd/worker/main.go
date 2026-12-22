// Command worker is a thin stub overmind worker process.
//
// It connects to the game server, reports heartbeats to the overmind over the
// control socket, checkpoints its state, and obeys abort/pause/resume.  In
// Plan A it runs no real automation — it proves the
// connect→hello→heartbeat→checkpoint→abort skeleton.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"github.com/rsned/spacemolt/pkg/agent"
	"io"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rsned/spacemolt/pkg/assets"
	"github.com/rsned/spacemolt/pkg/buildinfo"
	"github.com/rsned/spacemolt/pkg/creditreq"
	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/handoff"
	"github.com/rsned/spacemolt/pkg/knowledge"
	"github.com/rsned/spacemolt/pkg/market"
	"github.com/rsned/spacemolt/pkg/outcomes"
	"github.com/rsned/spacemolt/pkg/overmind/checkpoint"
	"github.com/rsned/spacemolt/pkg/overmind/control"
	"github.com/rsned/spacemolt/pkg/persona/enroll"
	"github.com/rsned/spacemolt/pkg/rescue"
	"github.com/rsned/spacemolt/pkg/worker"
)

const (
	// workerDBMaxOpenConns / workerDBMaxIdleConns size this worker's SQLite
	// pools for the knowledge base and the market collector. A worker touches
	// either DB on roughly a 10s cadence, so a wide pool buys nothing, while
	// ~110 workers share one box and one file per DB — see the comment at the
	// open sites for why the package defaults (25/5) are wrong here.
	workerDBMaxOpenConns = 4
	workerDBMaxIdleConns = 2
)

// logLineWriter adapts the worker's prefixed *log.Logger into an io.Writer so
// the decision stream (freight/haul/mission/autopilot/explore reasoning, which
// is written via fmt.Fprintf to a plain io.Writer) inherits the same
// "[worker:<id>] <timestamp>" prefix as the lifecycle log lines. It buffers
// partial writes and emits one logger.Print per complete line so multi-line or
// chunked writes each get a single prefix, and any trailing unterminated
// remainder is held until its newline arrives.
type logLineWriter struct {
	l   *log.Logger
	buf []byte
}

func (w *logLineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.l.Print(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func main() {
	agentID := flag.String("agent", "", "Agent ID (required, e.g. miner-1)")
	role := flag.String("role", "idle", "Worker role (e.g. miner, trader)")
	station := flag.String("station", "", "Home station POI (optional)")
	socketPath := flag.String("socket", "", "Unix socket path to overmind control channel")
	dbPath := flag.String("db-path", "", "Path to checkpoint DB (default: data/agents/<agent>/checkpoint.db)")
	rolesPath := flag.String("roles", filepath.Join("data", "overmind", "roles.yaml"), "Path to roles config")
	kbPath := flag.String("kb-path", filepath.Join("data", "spacemolt-knowledge.db"), "Path to shared knowledge base")
	marketDBPath := flag.String("market-db-path", filepath.Join("data", "market.db"), "Path to market collector database")
	assetsDBPath := flag.String("assets-db-path", "data/assets.db", "path to the agent asset ledger; empty disables asset capture")
	rescueQueuePath := flag.String("rescue-queue", filepath.Join("data", "overmind", "rescue-queue.json"), "Shared stranded-worker rescue queue file")
	handoffQueuePath := flag.String("handoff-queue", "", "Shared crafting-brain stock handoff queue file (empty disables handoff fulfillment)")
	missionCategories := flag.String("mission-categories", "", "Comma-separated mission-board categories for the missions role (empty = delivery only; learning pool: delivery,exploration)")
	enableFreight := flag.Bool("enable-freight", false, "Opt the missions role into the /shipping carrier path (freight evaluated co-equally with the mission board; default off)")
	sweepRing := flag.Float64("sweep-ring", 0, "pathfinder_sweep: ring radius in LY from the galaxy centre")
	sweepStartDeg := flag.Float64("sweep-start-deg", 0, "pathfinder_sweep: starting angle in degrees (CCW from +x)")
	sweepSpanDeg := flag.Float64("sweep-span-deg", 0, "pathfinder_sweep: end the lap after this many degrees swept (0 = full 360° lap)")
	sweepMode := flag.String("sweep-mode", "", "pathfinder_sweep: \"void\" flies the interior void sweep instead of a ring lap")
	sweepVoidRun := flag.String("sweep-void-run", "data/sweep/void-run.json", "pathfinder_sweep void mode: shared zone ledger")
	sweepStage := flag.String("sweep-stage", "", "pathfinder_sweep: optional pre-lap route refuel,launch,target (system ids)")
	towMode := flag.String("tow-mode", "", "tow: what the salvage yard does with the wreck, scrap or sell (empty = scrap)")
	towHomeStation := flag.String("tow-home-station", "", "tow: home base id the loot and scrap are delivered to (empty = Cloverfield)")
	exploreStaleDays := flag.Int("explore-stale-days", 0, "explore: revisit a system once it is this many days old (0 = 1 day)")
	frontierWedge := flag.String("frontier-wedge", "", "frontier_explore: compass direction to work (E, NE, N, NW, W, SW, S, SE)")
	frontierRun := flag.String("frontier-run", worker.DefaultFrontierRun, "frontier_explore: shared frontier ledger")
	sweepLaunchCost := flag.Float64("sweep-launch-cost", 0, "pathfinder_sweep: estimated fuel per pathfinder launch (the first launch measures it)")
	freightMaxPackages := flag.Int("freight-max-packages", 1, "Max concurrent freight contracts for the missions role (sub-project C multi-package trips; 1 = single-contract v1 behavior)")
	consignSpec := flag.String("consign", "", "Standing consignment rules, comma-separated item:recipient:min[:keep] — hand allow-listed goods from this station's personal storage to a named hauler on each idle pass (e.g. adamantite_ore:salvager-2:50). Explicit allow-list only: gifting is irreversible.")
	residentStatus := flag.String("resident-status", "data/overmind/mb-status.json", "Marketbot overmind status file (hunt role): docked at a station where a marketbot listed there is docked, banked creature parts are gifted to it (empty = never)")
	giftTo := flag.String("gift-to", "", "Collector hauler agent id (hunt role): banked creature parts are gifted to it at the home station (empty = bank only)")
	huntAmmoCap := flag.Float64("hunt-ammo-cap", 5000, "Most credits a hunter spends on ammunition per sortie (hunt role)")
	huntExploreSpec := flag.String("hunt-explore", "", "Hunt decision exploration rates, comma-separated kind=epsilon with kind provision, return or target, epsilon 0 to 1 (e.g. provision=0.15,return=0.05,target=0.15). Empty leaves exploration off.")
	pipelineSpec := flag.String("pipeline", "", "Pinned pipeline route item,system,poi,to,recipient — the pipeline_miner role mines item at poi in system and hands the whole item line plus any other line the trip grew (never energy_crystal or fuel_cell) to recipient at to on each idle pass.")
	consignOfferSpec := flag.String("consign-offer", "", "Consignment offers, comma-separated item[:keep] — advertise allow-listed goods in this station's personal storage to the hauler fleet as consigned routes; the claiming hauler is gifted them via the handoff queue (needs --handoff-queue). Explicit allow-list only: gifting is irreversible.")
	spikeConsign := flag.Bool("spike-consign", false, "Also offer each item with an active market spike (read from the market DB each idle pass) as a consign offer, and with --faction-pull also pull it from faction storage; faction deposits leave active spike items in personal storage. Never energy_crystal or a --shopkeep item; --consign-offer/--faction-pull entries win. Needs --handoff-queue and a market DB.")
	spikeKeepSpec := flag.String("spike-keep", "", "Units of a spike item kept back when --spike-consign adds it, comma-separated item:keep (unlisted items keep 0)")
	factionPullSpec := flag.String("faction-pull", "", "Items, comma-separated item[:keep] — each idle pass, move these from faction storage, leaving keep units there, into personal storage (bounded by free hold) so consign/shopkeep can see them. Explicit ids only; energy_crystal is refused.")
	shopkeepSpec := flag.String("shopkeep", "", "Shop rules, comma-separated item:start[:floor] — keep one ask open per allow-listed item in this station's personal storage, stepping the price up after a fill and down (never below floor, default max(1, start/2), floor >= 1) when stale. Explicit allow-list only: a sale is irreversible; energy_crystal is refused, and an item may not also be in --consign or --consign-offer.")
	freightBootstrap := flag.Bool("freight-bootstrap", true, "Enable the probationary loss-leader freight floor for the missions role (default on when --enable-freight; set =false to keep freight on but disable bootstrapping)")
	secondmentPath := flag.String("secondment-ledger", "", "Shared fleet-loan ledger a hauler writes its pirate-unlock nomination into (empty disables nominating; only the haul fleet sets it)")
	fleetName := flag.String("fleet-name", "", "This worker's home fleet name, recorded on a secondment nomination so the reconciler knows where to return it")
	creditRequestsPath := flag.String("credit-requests", filepath.Join("data", "overmind", "credit-requests.json"), "Shared credit-request queue file; a worker that cannot pay for a station refuel files a request the banker pays (empty disables)")
	debug := flag.Bool("debug", false, "Enable debug logging")
	flag.Parse()

	// Parse consignment rules up front: a malformed rule must fail the worker
	// at startup rather than silently leaving a collection point accumulating
	// goods forever with nothing to show why.
	if err := worker.ValidateTowMode(*towMode); err != nil {
		log.Fatalf("--tow-mode: %v", err)
	}
	consignRules, consignErr := worker.ParseConsignRules(*consignSpec)
	if consignErr != nil {
		log.Fatalf("--consign: %v", consignErr)
	}
	pipeline, pipelineErr := worker.ParsePipeline(*pipelineSpec)
	if pipelineErr != nil {
		log.Fatalf("--pipeline: %v", pipelineErr)
	}
	consignOffers, offerErr := worker.ParseConsignOffers(*consignOfferSpec)
	if offerErr != nil {
		log.Fatalf("--consign-offer: %v", offerErr)
	}
	factionPullItems, fpErr := worker.ParseFactionPull(*factionPullSpec)
	if fpErr != nil {
		log.Fatalf("--faction-pull: %v", fpErr)
	}
	shopRules, shopErr := worker.ParseShopRules(*shopkeepSpec)
	if shopErr != nil {
		log.Fatalf("--shopkeep: %v", shopErr)
	}
	// An offer the claiming hauler can never be paid out on would strand it at
	// the source, so refuse the combination outright.
	if len(consignOffers) > 0 && *handoffQueuePath == "" {
		log.Fatalf("--consign-offer needs --handoff-queue: the gift to the claiming hauler travels through it")
	}
	spikeKeep, spikeKeepErr := worker.ParseSpikeKeep(*spikeKeepSpec)
	if spikeKeepErr != nil {
		log.Fatalf("--spike-keep: %v", spikeKeepErr)
	}
	if *spikeConsign && *handoffQueuePath == "" {
		log.Fatalf("--spike-consign needs --handoff-queue: the gift to the claiming hauler travels through it")
	}
	if *spikeConsign && *marketDBPath == "" {
		log.Fatalf("--spike-consign needs --market-db-path: active spike items are read from it")
	}
	// The operator's stock only ever alerts; it is never consigned or pulled.
	if *spikeConsign && *agentID == market.OperatorAgent {
		log.Fatalf("--spike-consign is refused for %s: operator stock is never consigned", market.OperatorAgent)
	}
	// The same storage units cannot be both escrowed on the exchange and
	// advertised to haulers, so an item may be shopkept or consigned, not both.
	if overlap := worker.ShopkeepConsignOverlap(shopRules, consignRules, consignOffers); len(overlap) > 0 {
		log.Fatalf("--shopkeep overlaps --consign/--consign-offer on %s: an item is either sold or consigned, not both",
			strings.Join(overlap, ", "))
	}

	if *agentID == "" {
		fmt.Fprintln(os.Stderr, "Usage: worker --agent <agent-id> --socket <path> [flags]")
		flag.PrintDefaults()
		os.Exit(1)
	}

	logger := log.New(os.Stdout, fmt.Sprintf("[worker:%s] ", *agentID), log.LstdFlags)
	// logOut carries the decision stream (freight/haul/mission/etc.) through the
	// prefixed logger so every reasoning line is attributable to this agent.
	logOut := &logLineWriter{l: logger}

	// A bad --hunt-explore is a startup error. The overmind log does not carry
	// worker stderr, so it goes to the worker log as well.
	huntExplore, huntExploreErr := worker.ParseHuntExplore(*huntExploreSpec)
	if huntExploreErr != nil {
		logger.Printf("--hunt-explore: %v", huntExploreErr)
		fmt.Fprintf(os.Stderr, "--hunt-explore: %v\n", huntExploreErr)
		os.Exit(1)
	}

	// Persona enrollment is read once at start. An unreadable file enrolls
	// no one: the worker then runs exactly as it would without the layer.
	personaEnrolled := false
	if enr, enrErr := enroll.Load(enroll.DefaultPath); enrErr != nil {
		logger.Printf("warning: persona enrollment: %v (not enrolled)", enrErr)
	} else {
		personaEnrolled = enr.Has(*agentID)
	}

	// Resolve DB path.
	resolvedDB := *dbPath
	if resolvedDB == "" {
		resolvedDB = filepath.Join("data", "agents", *agentID, "checkpoint.db")
	}

	// ── Step 1: Open checkpoint and load saved known-state ──────────────────
	store, err := checkpoint.Open(resolvedDB)
	if err != nil {
		log.Fatalf("open checkpoint: %v", err)
	}
	defer func() { _ = store.Close() }()

	saved, _, err := store.LoadKnownState()
	if err != nil {
		log.Fatalf("load known state: %v", err)
	}

	// Load saved intent for the standing behavior label.
	savedIntent, hasIntent, err := store.LoadIntent()
	if err != nil {
		log.Fatalf("load intent: %v", err)
	}
	standing := "idle"
	var pendingTask atomic.Pointer[worker.AssignedTask]
	var activeTaskID atomic.Pointer[string]
	// Client-side command-bound expiries. Counted (not just logged) because a
	// single one is a maybe-desync worth a glance while a climbing count is a
	// worker losing sync with the server repeatedly — the state that precedes a
	// strand, and which every existing health check reads as green.
	var cmdTimeouts atomic.Int64
	var lastCmdTimeout atomic.Pointer[string]
	// activity carries the role goroutine's current human-readable unit of work
	// (set via WorkerDispatch.setActivity) for the heartbeat goroutine to report.
	var activity atomic.Pointer[string]
	// progress is the role's forward-motion mark (WorkerDispatch.markProgress),
	// reported so the stall watchdog sees a Pathfinder drift as motion.
	var progress atomic.Int64
	if hasIntent {
		standing = savedIntent.StandingBehavior
		if savedIntent.ActiveTaskID != "" {
			id := savedIntent.ActiveTaskID
			activeTaskID.Store(&id)
		}
	}

	// ── Step 2: Signal handling & root context ───────────────────────────────
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		logger.Printf("received signal %v, shutting down", sig)
		cancel()
	}()

	// ── Step 3: Dial control socket (bounded retry) ──────────────────────────
	//
	// This runs BEFORE the game login on purpose. Logins are paced by the
	// host-wide gate (a rolling dial budget shared by every client on
	// the IP), so on a full-fleet boot a worker can legitimately sit in that
	// queue for minutes. The supervisor's BootTimeout measures launch->Hello,
	// so greeting it only after login made a queued worker look wedged: it
	// would be killed at BootTimeout, relaunched, and land at the back of the
	// queue again — a boot livelock for any fleet larger than
	// BootTimeout/cooldown. Hello needs nothing from the game session, so we
	// send it first and let the supervisor see a live, waiting worker.
	const maxDialAttempts = 10
	var conn net.Conn
	if *socketPath != "" {
		for attempt := range maxDialAttempts {
			if ctx.Err() != nil {
				log.Fatalf("context cancelled before socket connect")
			}
			conn, err = net.Dial("unix", *socketPath)
			if err == nil {
				break
			}
			logger.Printf("dial attempt %d/%d failed: %v; retrying in %v",
				attempt+1, maxDialAttempts, err, game.SleepQuick)
			select {
			case <-time.After(game.SleepQuick):
			case <-ctx.Done():
				log.Fatalf("context cancelled waiting for socket")
			}
		}
		if conn == nil {
			log.Fatalf("could not connect to control socket %s after %d attempts", *socketPath, maxDialAttempts)
		}
		defer func() { _ = conn.Close() }()
		logger.Printf("connected to control socket %s", *socketPath)
	} else {
		logger.Printf("no --socket specified; running without overmind control channel")
	}

	// ── Step 4: Greet the supervisor (before authenticating) ─────────────────
	var enc *control.Encoder
	if conn != nil {
		enc = control.NewEncoder(conn)

		bi := buildinfo.Get()
		builtAt := ""
		if !bi.BuiltAt.IsZero() {
			builtAt = bi.BuiltAt.UTC().Format(time.RFC3339)
		}
		hello := control.Hello{
			AgentID:   *agentID,
			Role:      *role,
			Station:   *station,
			PID:       os.Getpid(),
			Version:   bi.Version,
			Commit:    bi.Commit,
			BuiltAt:   builtAt,
			CodeDirty: bi.CodeDirty,
			Modified:  bi.Modified,
		}
		if err = sendEnvelope(enc, control.TypeHello, *agentID, hello); err != nil {
			log.Fatalf("send hello: %v", err)
		}
		logger.Printf("sent hello")
	}

	// ── Step 5: Connect to game server ───────────────────────────────────────
	//
	// Heartbeat THROUGH the login, not after it. Authentication can take
	// minutes when the host is under a per-IP rate block, and the supervisor's
	// SilenceTimeout is 90s -- so a worker that only started reporting at
	// Step 8 was killed mid-login and respawned into the same block, forcing
	// yet another fresh login. See startBootHeartbeat for the full failure.
	var stopBoot func()
	if enc != nil {
		stopBoot = startBootHeartbeat(ctx, func(st control.Status) error {
			return sendEnvelope(enc, control.TypeStatus, *agentID, st)
		}, game.SleepTick, func(err error) {
			logger.Printf("warning: send boot status: %v", err)
		})
	}

	logger.Printf("connecting to game server as %s", *agentID)
	client, _, err := game.InitializeAgent(*agentID, logger, ctx, *debug)
	// Hand the encoder over before anything else can write to it: stopBoot is
	// synchronous, so once it returns the boot goroutine is gone and the real
	// heartbeat loop is the sole writer. Must run whether or not login
	// succeeded -- but note log.Fatalf below skips defers, which is exactly why
	// this is an explicit call and not one.
	if stopBoot != nil {
		stopBoot()
	}
	if err != nil {
		log.Fatalf("initialize agent: %v", err)
	}
	defer func() {
		if closeErr := client.Close(); closeErr != nil {
			logger.Printf("warning: close client: %v", closeErr)
		}
	}()

	// Fetch fresh state.
	if err := client.GetStatus(ctx); err != nil {
		logger.Printf("warning: get_status: %v", err)
	}
	if err := client.GetSystem(ctx); err != nil {
		logger.Printf("warning: get_system: %v", err)
	}
	st := client.GetState()

	// v0.721.0: every ship should open any fight it is pulled into at flee
	// (auto opens an armed ship at fire). Hunt too: default_stance covers only
	// fights the ship did not start; a hunter's own engagements open at fire.
	if serr := worker.EnsureDefaultStanceFlee(ctx, logOut, &st.Ship, worker.DefaultStanceClient(*role, client)); serr != nil {
		logger.Printf("warning: %v", serr)
	}

	live := buildKnownState(st, int(st.CurrentTick))

	// ── Step 6: Reconcile saved vs live state ────────────────────────────────
	rec := checkpoint.Reconcile(saved, live, 0.25)
	logger.Printf("reconcile: %s", rec.Disposition)

	// Report divergence (if socket available). This stays after reconcile
	// because it needs live state; Hello above did not.
	if conn != nil {
		if rec.Disposition == checkpoint.Diverged {
			detail := strings.Join(rec.Reasons, "; ")
			evt := control.Event{
				Kind:      "reconcile_diverged",
				Detail:    detail,
				Timestamp: time.Now().Format(time.RFC3339Nano),
			}
			if err := sendEnvelope(enc, control.TypeEvent, *agentID, evt); err != nil {
				logger.Printf("warning: send reconcile_diverged event: %v", err)
			} else {
				logger.Printf("reconcile diverged: %s", detail)
			}
		}

		// ── Step 7: Reader goroutine ─────────────────────────────────────────
		var paused atomic.Bool
		var draining atomic.Bool
		var drained atomic.Bool
		// Operator park, read from disk each idle pass so it survives a restart.
		var quiesced atomic.Bool
		var quiesceReason atomic.Value
		quiesceReason.Store("")
		readerDone := make(chan struct{})
		// persona is the heartbeat's persona work; nil unless enrolled.
		var persona *personaWire
		if personaEnrolled {
			persona = &personaWire{agentID: *agentID, agentDir: filepath.Join("data", "agents", *agentID), logger: logger}
		}

		go func() {
			defer close(readerDone)
			dec := control.NewDecoder(conn)
			for {
				env, decErr := dec.Decode()
				if decErr != nil {
					if decErr == io.EOF {
						logger.Printf("control socket closed (EOF)")
					} else {
						logger.Printf("control decode error: %v", decErr)
					}
					cancel()
					return
				}
				switch env.Type {
				case control.TypeAbort:
					var ab control.Abort
					if intoErr := env.Into(&ab); intoErr != nil {
						logger.Printf("warning: decode abort payload: %v", intoErr)
					}
					logger.Printf("received abort: reason=%q flee=%v", ab.Reason, ab.Flee)
					// Save checkpoint before exit.
					liveNow := buildKnownState(client.GetState(), int(client.GetState().CurrentTick))
					if saveErr := store.SaveKnownState(liveNow); saveErr != nil {
						logger.Printf("warning: save known state on abort: %v", saveErr)
					}
					logger.Printf("checkpoint saved; exiting on abort")
					os.Exit(0)
				case control.TypeAssign:
					var as control.Assign
					if intoErr := env.Into(&as); intoErr != nil {
						logger.Printf("warning: decode assign payload: %v", intoErr)
						break
					}
					logger.Printf("received task %q (script=%s)", as.TaskID, as.Script)
					pendingTask.Store(&worker.AssignedTask{ID: as.TaskID, Script: as.Script, Params: as.Params})
				case control.TypePause:
					paused.Store(true)
					logger.Printf("paused")
				case control.TypeResume:
					paused.Store(false)
					draining.Store(false)
					logger.Printf("resumed")
				case control.TypeDrain:
					draining.Store(true)
					logger.Printf("draining: will finish current pass then idle")
				default:
					logger.Printf("unhandled control message type: %s", env.Type)
				}
			}
		}()

		// ── Step 7b: Open shared KB (best-effort) ───────────────────────────
		//
		// Pool sizes are set explicitly rather than taking the package defaults
		// (25 open / 5 idle). A worker queries on a ~10s cadence and can never
		// use 25 connections, but ~110 of them run concurrently on one box
		// against these same two SQLite files — at the default that is up to
		// 2,750 potential connections per DB, whose opener goroutines and WAL
		// lock contention cost far more than the pool ever buys back. Sized for
		// the real access pattern instead; the package defaults are left alone
		// because single-process consumers (the arbitrage scanner, dashboards)
		// legitimately want a wider pool.
		var kb knowledge.Base
		if sqliteKB, kbErr := knowledge.NewSQLiteKB(knowledge.Config{
			DBPath:       *kbPath,
			WAL:          true,
			MaxOpenConns: workerDBMaxOpenConns,
			MaxIdleConns: workerDBMaxIdleConns,
		}); kbErr != nil {
			logger.Printf("warning: open KB %s: %v (tracking disabled)", *kbPath, kbErr)
		} else {
			kb = sqliteKB
			defer func() { _ = sqliteKB.Close() }()
			// Every player the client parses out of a reply or push event
			// (get_system_agents, get_nearby, scans, battles) lands in the
			// KB's seen_player tables. Without this the worker fleet
			// observed thousands of players and recorded none of them.
			agent.WirePlayerObserver(client, sqliteKB, nil)
			agent.WireBoardingObservers(client, sqliteKB)
			agent.WireShipyardObserver(client, sqliteKB, *agentID)
		}

		// ── Step 7b2: Open market collector (best-effort) ───────────────────
		var mc *market.Collector
		if mktColl, mktErr := market.Open(market.Config{
			DBPath:       *marketDBPath,
			WAL:          true,
			MaxOpenConns: workerDBMaxOpenConns,
			MaxIdleConns: workerDBMaxIdleConns,
		}); mktErr != nil {
			logger.Printf("warning: open market DB %s: %v (market snapshots disabled)", *marketDBPath, mktErr)
		} else {
			mc = mktColl
			defer func() { _ = mktColl.Close() }()
		}

		// ── Step 7b3: Open asset ledger (best-effort) ────────────────────────
		var assetStore *assets.Store
		if *assetsDBPath != "" {
			cfg := assets.DefaultConfig()
			cfg.DBPath = *assetsDBPath
			var assetsErr error
			assetStore, assetsErr = assets.Open(cfg)
			if assetsErr != nil {
				// Non-fatal: a worker that cannot open the asset ledger must still
				// do its paying job.
				logger.Printf("warning: open assets DB %s: %v (asset capture disabled)", *assetsDBPath, assetsErr)
				assetStore = nil
			} else {
				defer func() { _ = assetStore.Close() }()
			}
		}

		// ── Step 7c: Standing behavior ───────────────────────────────────────
		roles, rolesErr := worker.LoadRoles(*rolesPath)
		if rolesErr != nil {
			logger.Printf("warning: load roles %s: %v (no standing behavior)", *rolesPath, rolesErr)
		}
		roleCfg, haveRole := roles[*role]
		if haveRole {
			// wc is the client every worker verb and autopilot sees. Wrapped
			// only when credit requests are enabled, so a refuel that fails for
			// lack of credits files a request; otherwise it is the plain client.
			var wc game.GameClient = client
			var creditQueue *creditreq.Queue
			var creditHistory *creditreq.History
			if *creditRequestsPath != "" {
				creditQueue = creditreq.NewQueue(*creditRequestsPath)
				creditHistory = creditreq.NewHistory(filepath.Join(filepath.Dir(*creditRequestsPath), "credit-requests-history.jsonl"))
				creditUsername, _ := worker.UsernameFor("", *agentID) // empty when unreadable
				wc = &worker.CreditRequestingClient{
					GameClient: client,
					Queue:      creditQueue,
					History:    creditHistory,
					AgentID:    *agentID,
					Username:   creditUsername,
					Role:       *role,
					Out:        logOut,
				}
			}
			dispatch := worker.NewWorkerDispatch(wc, kb, mc, logOut)
			dispatch.ConsignOffered = worker.DepositHeld(consignOffers, shopRules)
			// spikeItems reads the active spike items once; a read error is no
			// spike items this pass, never fatal. nil without --spike-consign.
			var spikeItems func(c context.Context, what string) map[string]float64
			if *spikeConsign {
				if mc == nil {
					logger.Printf("spike consign disabled: no market DB")
				} else {
					spikeItems = func(c context.Context, what string) map[string]float64 {
						spike, serr := mc.ActiveSpikeItems(c, time.Now().UTC())
						if serr != nil {
							logger.Printf("%s: read active spike items: %v (none this pass)", what, serr)
							return nil
						}
						return spike
					}
					dispatch.SpikeItems = func(c context.Context) map[string]bool {
						set, serr := worker.SpikeItemSet(c, mc, shopRules, consignRules)
						if serr != nil {
							logger.Printf("faction deposit: read active spike items: %v (none this pass)", serr)
						}
						return set
					}
				}
			}
			dispatch.AgentID = *agentID
			dispatch.Station = *station
			dispatch.GiftTo = *giftTo
			dispatch.ResidentStatusPath = *residentStatus
			dispatch.HuntAmmoCap = *huntAmmoCap
			dispatch.HuntExplore = huntExplore
			dispatch.Role = *role
			dispatch.Assets = assetStore
			dispatch.CreditQueue = creditQueue
			dispatch.CreditHistory = creditHistory
			dispatch.SetActivitySink(&activity)
			dispatch.SetProgressSink(&progress)
			dispatch.Rescue = rescue.NewQueue(*rescueQueuePath)
			if *missionCategories != "" {
				for c := range strings.SplitSeq(*missionCategories, ",") {
					if c = strings.TrimSpace(c); c != "" {
						dispatch.MissionCategories = append(dispatch.MissionCategories, c)
					}
				}
			}
			dispatch.EnableFreight = *enableFreight
			dispatch.FreightMaxPackages = *freightMaxPackages
			dispatch.SweepRing, dispatch.SweepStartDeg, dispatch.SweepLaunchCost = *sweepRing, *sweepStartDeg, *sweepLaunchCost
			dispatch.SweepSpanDeg = *sweepSpanDeg
			dispatch.SweepStage = *sweepStage
			dispatch.SweepMode, dispatch.SweepVoidRun = *sweepMode, *sweepVoidRun
			dispatch.FrontierWedge, dispatch.FrontierRun = *frontierWedge, *frontierRun
			dispatch.ExploreStaleDays = *exploreStaleDays
			dispatch.TowMode, dispatch.TowHomeStation = *towMode, *towHomeStation
			if *role == "pathfinder_sweep" || *role == "frontier_explore" {
				// An enrolled sweep pilot keeps the sweep's per-landing
				// backfill and adds location stamps and alerts.
				opts := sweepMboxOptions()
				if persona != nil {
					opts = enrolledSweepMboxOptions(persona.agentDir)
				}
				if closeMbox, _ := wireMbox(client, dispatch, *agentID, logger, opts); closeMbox != nil {
					defer closeMbox()
					if persona != nil {
						persona.ingesting = true
					}
				}
			} else if persona != nil {
				closeMbox, backfill := wireMbox(client, dispatch, *agentID, logger, personaMboxOptions(persona.agentDir))
				if closeMbox != nil {
					defer closeMbox()
					persona.ingesting = true
					persona.backfill = backfill
					persona.triggerBackfill(ctx) // the post-login pull
				}
			}
			dispatch.FreightBootstrap = *freightBootstrap
			dispatch.SecondmentPath = *secondmentPath
			dispatch.FleetName = *fleetName
			var handoffQueue *handoff.Queue
			if *handoffQueuePath != "" {
				handoffQueue = handoff.NewQueue(*handoffQueuePath)
			}
			dispatch.Handoff = handoffQueue
			dispatch.Pipeline = pipeline
			sched, schedErr := worker.LoadScheduler(filepath.Join("data", "agents", *agentID, "schedule.json"))
			if schedErr != nil {
				logger.Printf("warning: load scheduler: %v", schedErr)
			}
			// Put this worker on its own phase of the boundary grid. Without it
			// every agent sharing a frequency fires in the same second -- on
			// 2026-08-23 that put 110-160 commands/second on the wire and got the
			// shared IP rate-limited for escalating blocks (229s -> 456s -> 911s).
			sched.SetPhaseSeed(*agentID)
			var execMu sync.Mutex
			// One payer for the whole standing session: it announces an unpayable
			// debt once rather than on every idle pass.
			debtPayer := worker.NewDebtPayer(wc, logOut, filepath.Join("data", "agents"), *agentID)
			// Every task, idle line and behaviour outcome lands in the agent's
			// task-outcomes.json for the line dashboard's "why".
			outLog := outcomes.New(filepath.Join("data", "agents", *agentID))
			dispatch.Outcomes = outLog // ensure_home records its own refusals
			go func() {
				deps := worker.StandingDeps{
					Outcomes:   outLog,
					Runner:     dispatch,
					Scheduler:  sched,
					Client:     wc,
					ExecMu:     &execMu,
					Paused:     paused.Load,
					Draining:   draining.Load,
					SetDrained: drained.Store,
					Quiesced: func() (bool, string) {
						return worker.ReadQuiesce(worker.QuiesceFile(*agentID))
					},
					SetQuiesced: func(q bool, reason string) {
						quiesced.Store(q)
						quiesceReason.Store(reason)
					},
					Out:     logOut,
					NowFn:   func() time.Time { return time.Now().UTC() },
					AgentID: *agentID,
					Battle:  worker.BattleGateClient(*role, wc),
					MineIntel: func() worker.MineIntelSource {
						if src, ok := kb.(worker.MineIntelSource); ok {
							return src
						}
						return nil
					}(),
					POIEffects: func() worker.LocationEffectsSink {
						if sink, ok := kb.(worker.LocationEffectsSink); ok {
							return sink
						}
						return nil
					}(),
					NextTask: func() *worker.AssignedTask {
						t := pendingTask.Swap(nil)
						if t != nil {
							id := t.ID
							activeTaskID.Store(&id)
						}
						return t
					},
					// Stand down at the role's own boundary, not wherever the
					// last pass ended: a hauler mid-claim keeps working until
					// its haul completes, then reports drained and is stopped.
					SafeToStandDown: dispatch.AtSafePoint,
					OnCommandTimeout: func(tokens []string, waited time.Duration) {
						n := cmdTimeouts.Add(1)
						cmd := strings.Join(tokens, " ")
						last := fmt.Sprintf("%s @ %s", cmd, time.Now().UTC().Format(time.RFC3339))
						lastCmdTimeout.Store(&last)
						// Distinct and greppable on purpose: this is the moment the
						// worker stopped waiting for a command the server may well
						// have executed, so anything it believes about position,
						// cargo or claims from here on may be stale.
						logger.Printf("COMMAND TIMEOUT after %s: %q (total %d); server may have executed it — state may be desynced",
							waited.Round(time.Millisecond), cmd, n)
					},
					PayDebts: debtPayer.Pay,
					OnTaskResult: func(taskID string, err error) {
						kind := "task_done"
						detail := taskID
						if err != nil {
							kind = "task_failed"
							detail = taskID + ": " + err.Error()
						}
						if sendErr := sendEnvelope(enc, control.TypeEvent, *agentID, control.Event{
							Kind: kind, Detail: detail, Timestamp: time.Now().Format(time.RFC3339Nano),
						}); sendErr != nil {
							logger.Printf("warning: send task event: %v", sendErr)
						}
						activeTaskID.Store(nil)
						logger.Printf("task %s finished: %s", taskID, kind)
					},
				}
				if handoffQueue != nil {
					deps.Handoffs = func(c context.Context) { _ = dispatch.HandoffPass(c, handoffQueue) }
				}
				if len(consignRules) > 0 {
					deps.Consign = func(c context.Context) {
						n, cerr := worker.Consign(c, wc, consignRules,
							func(id string) (string, error) { return worker.UsernameFor("", id) })
						// cerr carries refused gifts (with the server's reason)
						// and unresolvable recipients; either way goods would
						// otherwise accumulate in silence. Log both lines when a
						// pass sent some gifts and had others refused.
						outLog.Record("behaviour:consign", "consign", cerr, time.Now())
						if cerr != nil {
							logger.Printf("consign: %v", cerr)
						}
						if n > 0 {
							logger.Printf("consign: sent %d gift(s)", n)
						}
					}
				}
				if (len(consignOffers) > 0 || spikeItems != nil) && mc != nil {
					var spikeTracker worker.SpikeConsignTracker
					deps.ConsignOffer = func(c context.Context) {
						st := client.GetState()
						if st == nil {
							return
						}
						offers := consignOffers
						if spikeItems != nil {
							offers = worker.MergeSpikeOffers(consignOffers, spikeItems(c, "consign offer"), spikeKeep, shopRules, consignRules)
							// A spike that ended withdraws its offer now,
							// rather than leave the route up until it ages out.
							if zerr := spikeTracker.ZeroEnded(c, wc, mc, *agentID,
								worker.SpikeOnlyItems(consignOffers, offers)); zerr != nil {
								logger.Printf("consign offer: %v", zerr)
							}
						}
						owed, oerr := worker.HandoffOwed(handoffQueue, *agentID, st.Player.DockedAtBase)
						if oerr != nil {
							// Without the owed figure the report would advertise
							// units already promised; skip it and let the last
							// report stand until the queue reads again.
							logger.Printf("consign offer: read handoff queue: %v", oerr)
							return
						}
						rerr := worker.ReportConsignStock(c, wc, mc, *agentID, offers, owed)
						outLog.Record("behaviour:consign_offer", "consign_offer", rerr, time.Now())
						if rerr != nil {
							logger.Printf("consign offer: %v", rerr)
						}
					}
				}
				if len(factionPullItems) > 0 {
					deps.FactionPull = func(c context.Context) {
						rules := factionPullItems
						if spikeItems != nil {
							rules = worker.MergeSpikePulls(factionPullItems, spikeItems(c, "faction_pull"), spikeKeep, shopRules, consignRules)
						}
						_, perr := worker.FactionPull(c, wc, worker.SizeFactionPullRules(c, kb, rules), logOut)
						outLog.Record("behaviour:faction_pull", "faction_pull", perr, time.Now())
						if perr != nil {
							logger.Printf("faction_pull: %v", perr)
						}
					}
				}
				if len(shopRules) > 0 {
					shopPath := filepath.Join("data", "agents", *agentID, "shopkeep.json")
					shopState, lerr := worker.LoadShopState(shopPath)
					if lerr != nil {
						// Without its memory the shopkeeper would re-list at
						// start prices and lose its fill history; leave it off
						// and say why rather than guess.
						logger.Printf("shopkeep disabled: %v", lerr)
					} else {
						deps.Shopkeep = func(c context.Context) {
							_, _, serr := worker.Shopkeep(c, wc, shopRules, shopState, worker.ShopOptions{}, logOut)
							outLog.Record("behaviour:shopkeep", "shopkeep", serr, time.Now())
							if serr != nil {
								logger.Printf("shopkeep: %v", serr)
							}
							if serr := shopState.Save(shopPath); serr != nil {
								logger.Printf("shopkeep: save state: %v", serr)
							}
						}
					}
				}
				if rerr := worker.RunStanding(ctx, roleCfg, deps); rerr != nil {
					logger.Printf("standing behavior ended: %v", rerr)
				}
			}()
			standing = *role
			logger.Printf("standing behavior started for role %q", *role)
		} else {
			logger.Printf("no standing behavior for role %q; idle heartbeat only", *role)
		}

		// ── Step 8: Heartbeat loop ────────────────────────────────────────────
		// Periodic per-command send tally. This is the diagnostic the 2026-09-09
		// IP block lacked: the server keeps no record of what tripped a block,
		// and a bare message total says how much we sent but never WHAT — so one
		// wasteful command repeated fleet-wide is indistinguishable from healthy
		// traffic. Local counting only; it issues no game call of its own.
		tallyTicker := time.NewTicker(game.SleepSendTally)
		defer tallyTicker.Stop()

		ticker := time.NewTicker(game.SleepTick)
		defer ticker.Stop()

	heartbeat:
		for {
			select {
			case <-ctx.Done():
				break heartbeat
			case <-readerDone:
				break heartbeat
			case <-tallyTicker.C:
				if snap := client.SendTallySnapshot(); snap.Total > 0 {
					logger.Print(snap.String())
				}
			case <-ticker.C:
				// Re-arm reconnection if the game connection dropped — a standing
				// worker issues no command to wake the dormant handler on its own.
				if nudgeReconnect(client) {
					logger.Printf("game connection down; requested reconnect")
				}
				nowState := client.GetState()
				nowTick := int(nowState.CurrentTick)

				// Self-heal the faction tag for a worker that joined a faction
				// mid-run: the tag is only carried by faction_info, not any
				// player payload, so fetch it once when we have a faction id but
				// no tag yet. The response populates state asynchronously via the
				// client handler, so this naturally stops once the tag lands.
				if nowState.Player.FactionID != "" && nowState.Player.FactionTag == "" {
					if fiErr := client.FactionInfo(ctx); fiErr != nil {
						logger.Printf("warning: faction_info (tag refresh): %v", fiErr)
					}
				}

				tid := ""
				if p := activeTaskID.Load(); p != nil {
					tid = *p
				}
				act := ""
				if p := activity.Load(); p != nil {
					act = *p
				}
				lct := ""
				if p := lastCmdTimeout.Load(); p != nil {
					lct = *p
				}
				status := buildStatus(nowState, standing, tid, act, statusFlags{
					Drained:            drained.Load(),
					Connected:          client.IsConnected(),
					Displaced:          client.Displaced(),
					Quiesced:           quiesced.Load(),
					QuiesceReason:      quiesceReason.Load().(string),
					CommandTimeouts:    int(cmdTimeouts.Load()),
					LastCommandTimeout: lct,
					Progress:           progress.Load(),
				}, time.Now())
				if sendErr := sendEnvelope(enc, control.TypeStatus, *agentID, status); sendErr != nil {
					logger.Printf("warning: send status: %v", sendErr)
				}

				ks := buildKnownState(nowState, nowTick)
				if saveErr := store.SaveKnownState(ks); saveErr != nil {
					logger.Printf("warning: save known state: %v", saveErr)
				}
				if persona != nil {
					persona.heartbeat(ctx, status, paused.Load(), currentLocation(nowState), time.Now())
				}

				if paused.Load() {
					logger.Printf("heartbeat [paused] system=%s poi=%s credits=%.0f",
						nowState.CurrentSystem, nowState.CurrentPOI, nowState.Credits)
				} else {
					logger.Printf("heartbeat system=%s poi=%s credits=%.0f",
						nowState.CurrentSystem, nowState.CurrentPOI, nowState.Credits)
				}
			}
		}
	} else {
		// No socket: just run heartbeat loop logging state until signal.
		ticker := time.NewTicker(game.SleepTick)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				goto done
			case <-ticker.C:
				if nudgeReconnect(client) {
					logger.Printf("game connection down; requested reconnect")
				}
				nowState := client.GetState()
				ks := buildKnownState(nowState, int(nowState.CurrentTick))
				if saveErr := store.SaveKnownState(ks); saveErr != nil {
					logger.Printf("warning: save known state: %v", saveErr)
				}
				logger.Printf("heartbeat (no socket) system=%s poi=%s credits=%.0f",
					nowState.CurrentSystem, nowState.CurrentPOI, nowState.Credits)
			}
		}
	}

done:
	logger.Printf("shutdown complete")
}

// displaySystem returns a stable, human-facing label for the current system.
// State.CurrentSystem is overloaded: player-data responses write the system id while
// system-data responses write the display name, so the same system can surface either
// way depending on which command last refreshed state. Prefer SystemData.Name when it
// describes the current system; fall back to CurrentSystem so a stale SystemData (e.g.
// mid-travel) never mislabels the location.
func displaySystem(st *game.State) string {
	if st == nil {
		return ""
	}
	cur := st.CurrentSystem
	if name := st.System.Name; name != "" && (cur == "" || st.System.ID == cur || name == cur) {
		return name
	}
	return cur
}

// reconnectable is the subset of *game.Client the heartbeat loop needs to keep
// an idle worker's game connection alive.
type reconnectable interface {
	IsConnected() bool
	RequestReconnect() bool
}

// nudgeReconnect re-arms a dormant reconnection burst when the game connection
// is down. The auto-reconnect handler gives up after a short burst and then
// waits to be re-woken (originally by REPL input); a standing/idle worker never
// issues such a command, so without this it stays game-disconnected after a
// transient outage (e.g. the nightly router/DNS restart) while still
// heartbeating to the overmind. Called every heartbeat tick, it is a no-op when
// connected or when a burst is already in flight. Returns true when it actually
// started a fresh burst (so the caller can log the recovery attempt).
func nudgeReconnect(c reconnectable) bool {
	if c.IsConnected() {
		return false
	}
	return c.RequestReconnect()
}

// buildStatus constructs a control.Status heartbeat snapshot from game state.
// connected reports whether the game-server connection is currently live; when
// false the supervisor leaves the worker to the reconnect gate instead of
// restarting it (a restart's fresh login deepens a per-IP block).
// statusFlags groups the worker's gate/liveness bits. They were positional
// parameters until the operator park was added; at that point the call sites
// read "false, true, false" and said nothing about which was which.
type statusFlags struct {
	Drained       bool   // held idle by a drain (fleet SIGUSR1 or a pending removal)
	Connected     bool   // game-server connection is up
	Displaced     bool   // server closed the socket with 4001 session_replaced; parked
	Quiesced      bool   // held idle by an operator park (data/agents/<id>/quiesce.json)
	QuiesceReason string // operator's note, surfaced on the dashboard
	// CommandTimeouts is the process-lifetime count of dispatched commands that
	// blew the worker's own command bound; LastCommandTimeout names the newest.
	CommandTimeouts    int
	LastCommandTimeout string
	// Progress is the role's forward-motion mark (see control.Status.Progress).
	Progress int64
}

func buildStatus(st *game.State, standing, taskID, activity string, f statusFlags, now time.Time) control.Status {
	return control.Status{
		Disconnected: !f.Connected,
		Displaced:    f.Displaced,
		System:       displaySystem(st),
		POI:          st.CurrentPOI,
		// Docked must reflect a real station/outpost dock, not merely "parked at
		// some POI": st.Doc is the server flag (true only at station/outpost,
		// false at gas clouds/suns/planets and during transit), so a hauler
		// passing through a station-less system no longer reports a phantom dock.
		Docked:             st.Doc && !st.Traveling,
		Hull:               st.Hull,
		MaxHull:            st.MaxHull,
		Fuel:               st.Fuel,
		MaxFuel:            st.MaxFuel,
		Credits:            st.Credits,
		CargoUsed:          st.Ship.CargoUsed,
		CargoCapacity:      st.Ship.CargoCapacity,
		ShipClass:          st.Ship.ClassID,
		StandingBehavior:   standing,
		ActiveTaskID:       taskID,
		Activity:           activity,
		FactionID:          st.Player.FactionID,
		FactionTag:         st.Player.FactionTag,
		Drained:            f.Drained,
		Quiesced:           f.Quiesced,
		QuiesceReason:      f.QuiesceReason,
		CommandTimeouts:    f.CommandTimeouts,
		LastCommandTimeout: f.LastCommandTimeout,
		Progress:           f.Progress,
		HeldSince:          heldSince(st),
		Timestamp:          now.Format(time.RFC3339Nano),
	}
}

// heldSince is the start of the ship's recorded hold (customs warp scrambler)
// as RFC3339, or empty with none. Deliberately not State.Held, which lapses
// after game.HoldStaleAfter: the supervisor bounds the grace itself
// (supervisor.HoldStallGrace), so it needs the start time, not a verdict.
func heldSince(st *game.State) string {
	if st.ActiveHold == nil {
		return ""
	}
	return st.ActiveHold.At.UTC().Format(time.RFC3339Nano)
}

// buildKnownState constructs a checkpoint.KnownState snapshot from game state.
func buildKnownState(st *game.State, tick int) checkpoint.KnownState {
	return checkpoint.KnownState{
		System:  st.CurrentSystem,
		POI:     st.CurrentPOI,
		Docked:  st.Doc && !st.Traveling, // authoritative server flag; see buildStatus
		Credits: st.Credits,
		Tick:    tick,
	}
}

// sendEnvelope wraps a payload in a control.Envelope and writes it.
func sendEnvelope(enc *control.Encoder, t control.Type, agentID string, payload any) error {
	env, err := control.NewEnvelope(t, agentID, payload)
	if err != nil {
		return fmt.Errorf("new envelope %s: %w", t, err)
	}
	if err := enc.Encode(env); err != nil {
		return fmt.Errorf("encode envelope %s: %w", t, err)
	}
	return nil
}
