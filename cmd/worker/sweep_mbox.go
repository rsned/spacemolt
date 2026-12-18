package main

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"sync/atomic"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/worker"
)

// sweepChatChannels are the chat channels a landing pulls: uncharted systems
// broadcast encoded messages (2026-11-13), and both are scoped to where the
// ship is.
var sweepChatChannels = []string{"system", "local"}

// sweepChatPerChannel bounds one landing's history walk per channel; large
// enough to reach back through a day of landings on the first pull.
const sweepChatPerChannel = 300

// sweepBackfillOptions reads each channel from NOW backwards. Without
// ResetCursor, Backfill resumes below the oldest stored message, so every
// landing walked pre-sweep history and missed the fragments the sweep
// passed (live 2026-11-13). Known rows are skipped, so re-walking is cheap.
func sweepBackfillOptions() mbox.BackfillOptions {
	return mbox.BackfillOptions{Channels: sweepChatChannels, MaxPerChannel: sweepChatPerChannel, ResetCursor: true}
}

// mboxOptions selects what wireMbox records beyond storing every push.
type mboxOptions struct {
	label     string               // log prefix for warnings, e.g. "sweep mbox"
	backfill  mbox.BackfillOptions // the history pull the returned backfill runs
	locate    bool                 // stamp each stored row with the ship's system/POI
	alertPath string               // append alert-worthy chat here; "" for none
}

// sweepMboxOptions is the Pathfinder sweep wiring, unchanged since 2026-11-13.
func sweepMboxOptions() mboxOptions {
	return mboxOptions{label: "sweep mbox", backfill: sweepBackfillOptions()}
}

// wireMbox makes a worker keep what the server tells it: every chat push and
// every non-routine push (game.Client.SetOnPush) is stored in
// data/agents/<id>/mbox.db and logged, and dispatch.ChatBackfill pulls the
// system's chat history (the sweep calls it on each landing). It returns the
// store's close func and that same history pull, or nils when the mbox could
// not be opened.
func wireMbox(client *game.Client, d *worker.WorkerDispatch, agentID string, logger *log.Logger, opts mboxOptions) (closeFn func(), backfill func(context.Context)) {
	store, err := mbox.Open(filepath.Join("data", "agents", agentID, "mbox.db"))
	if err != nil {
		logger.Printf("warning: %s: %v (pushes not recorded)", opts.label, err)
		return nil, nil
	}
	ing := mbox.NewIngester(store)
	ing.SetOwnSenders(mbox.FleetUsernames(filepath.Join("data", "agents")))
	if st := client.GetState(); st != nil && st.Player.ID != "" {
		ing.SetSelfID(st.Player.ID)
	}
	if opts.locate {
		// Safe from the push callbacks: game.Client invokes them with its
		// state lock released, and GetState takes only a read lock.
		ing.SetLocator(func() (string, string) {
			// The same ids presence carries, so the persona service can
			// compare a message's location with the pilot's.
			loc := currentLocation(client.GetState())
			return loc.System, loc.POI
		})
	}
	client.SetOnChatMessage(chatHandler(ing, opts, logger))
	client.SetOnPush(func(typ string, payload map[string]any) {
		ing.HandleEvent(typ, payload)
		msg, _ := payload["message"].(string)
		logger.Printf("push %s: %s", typ, msg)
	})
	d.ChatBackfill = func(ctx context.Context) (int, error) {
		rep, err := ing.Backfill(ctx, client, opts.backfill)
		n := 0
		for _, c := range rep.Channels {
			n += c.Fetched
		}
		return n, err
	}
	backfill = func(ctx context.Context) {
		n, err := d.ChatBackfill(ctx)
		if err != nil {
			logger.Printf("warning: %s backfill: %v (%d fetched)", opts.label, err, n)
			return
		}
		logger.Printf("%s backfill: %d fetched", opts.label, n)
	}
	return func() { _ = store.Close() }, backfill
}

// chatHandler is the chat push callback: store the message, raise an alert
// when opts asks for alerts and the message is one, and log it.
func chatHandler(ing *mbox.Ingester, opts mboxOptions, logger *log.Logger) func(serverapi.ChatMessage) {
	var chmodWarned atomic.Bool
	return func(msg serverapi.ChatMessage) {
		ing.HandlePush(msg)
		if opts.alertPath != "" && isPersonaAlert(msg) {
			err := appendPersonaAlert(opts.alertPath, msg)
			switch {
			case errors.Is(err, errAlertChmod):
				// The alert is written; say once that the file stays loose.
				if chmodWarned.CompareAndSwap(false, true) {
					logger.Printf("warning: persona alert: %v (logged once)", err)
				}
			case err != nil:
				logger.Printf("warning: persona alert: %v", err)
			}
		}
		// Quoted: player text must not forge log lines or fleet-watch markers.
		logger.Printf("chat [%q] %q: %q", msg.Channel, msg.Sender, msg.Content)
	}
}
