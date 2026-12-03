// clerk-sync records each owned Clerk player's id in the matching agent's
// credentials.json. It is a one-shot operator tool; run with --dry-run first.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/rsned/spacemolt/pkg/game/clerk"
)

func main() {
	agents := flag.String("agents", "data/agents", "agents directory")
	dryRun := flag.Bool("dry-run", false, "report what would change without writing")
	flag.Parse()

	key, err := clerk.LoadKey()
	if err != nil {
		if errors.Is(err, clerk.ErrNoKey) {
			fmt.Fprintln(os.Stderr, "set SPACEMOLT_CLERK_API_KEY or ~/.config/spacemolt/clerk_api_key")
		} else {
			fmt.Fprintln(os.Stderr, "load clerk key:", err)
		}
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	src := clerk.NewSource(key)
	// Check the key first (GET /api/me) so a revoked key or a Clerk outage is
	// reported as such, instead of as a confusing "list players" failure.
	if meErr := src.Me(ctx); meErr != nil {
		fmt.Fprintln(os.Stderr, clerk.KeyCheckMessage(meErr))
		os.Exit(2)
	}
	players, err := src.ListPlayers(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "list players:", err)
		os.Exit(1)
	}

	var hidden []string
	for _, p := range players {
		if p.Hidden {
			hidden = append(hidden, p.Username)
		}
	}
	fmt.Printf("Players on account: %d (%d hidden)\n", len(players), len(hidden))
	for _, h := range hidden {
		fmt.Printf("  hidden: %s\n", h)
	}

	res, err := Sync(*agents, players, *dryRun)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sync:", err)
		os.Exit(1)
	}

	if *dryRun {
		fmt.Println("dry run: nothing written")
	}
	report("Written", res.Written)
	report("Unchanged", res.Unchanged)
	report("Unmatched", res.Unmatched)
	report("Orphans", res.Orphans)
	report("Ambiguous", res.Ambiguous)
	report("NotOwned (player_id not on this account; login falls back to password)", res.NotOwned)
	report("Renamed on server", res.Renamed)
	report("Skipped (empty or invalid credentials.json)", res.Skipped)
	if len(res.Ambiguous) > 0 {
		os.Exit(1)
	}
}

func report(label string, items []string) {
	fmt.Printf("%s: %d\n", label, len(items))
	// Written and Unchanged are the bulk case; listing them adds noise.
	if label == "Written" || label == "Unchanged" {
		return
	}
	for _, it := range items {
		fmt.Printf("  %s\n", it)
	}
}
