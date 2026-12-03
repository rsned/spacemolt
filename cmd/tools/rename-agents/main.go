// rename-agents renames our pilots from a │-separated table
// (server_id │ old_username │ new_username) with set_status username (v0.743.0;
// it replaced v0.742.0's rename command),
// and records each new name in the agent's credentials.json.
//
// It never logs into an agent that a worker or a play_as session holds: take
// that fleet's agents out first (overrides removed-set + SIGHUP), run this,
// put them back. A pilot can be renamed once every 7 days, so run --dry-run
// first and read the plan.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
)

func main() {
	file := flag.String("file", "scratch/agent_name_updates.txt.new", "rename table")
	agentsDir := flag.String("agents", "data/agents", "agents directory")
	dryRun := flag.Bool("dry-run", false, "print the plan and rename nothing")
	only := flag.String("only", "", "comma-separated agent ids to act on (default: every planned rename)")
	exclude := flag.String("exclude", "craftsman-1", "comma-separated agent ids never to rename")
	flag.Parse()

	f, err := os.Open(*file)
	if err != nil {
		log.Fatalf("open %s: %v", *file, err)
	}
	rows, err := ParseRenameFile(f)
	_ = f.Close()
	if err != nil {
		log.Fatalf("parse %s: %v", *file, err)
	}
	agents, err := LoadAgents(*agentsDir)
	if err != nil {
		log.Fatalf("load agents: %v", err)
	}

	steps := Plan(rows, agents, csvSet(*exclude), func(id string) string { return busyReason(*agentsDir, id) })
	if want := csvSet(*only); len(want) > 0 {
		for i := range steps {
			if steps[i].Status == StatusRename && !want[steps[i].AgentID] {
				steps[i].Status, steps[i].Note = "skipped", "not in --only"
			}
		}
	}

	if !*dryRun {
		ctx := context.Background()
		for i := range steps {
			if steps[i].Status != StatusRename {
				continue
			}
			renameOne(ctx, *agentsDir, &steps[i])
		}
	}
	printSteps(steps, *dryRun)
}

// renameOne logs in as the step's agent, renames the pilot, reads the name
// back, and writes it to credentials.json. The outcome lands in s.
func renameOne(ctx context.Context, agentsDir string, s *Step) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	logger := log.New(os.Stderr, fmt.Sprintf("[%s] ", s.AgentID), log.LstdFlags)
	client, _, err := game.InitializeAgent(s.AgentID, logger, ctx, false)
	if err != nil {
		s.Status, s.Note = StatusFailed, "login: "+err.Error()
		return
	}
	defer func() { _ = client.Close() }()

	renameErr := client.SetPlayerStatus(ctx, map[string]any{"username": s.Row.NewName})
	if err := client.GetStatus(ctx); err != nil {
		s.Status, s.Note = StatusFailed, "read back: "+err.Error()
		return
	}
	state := client.GetState()
	if state == nil || state.Player.Username == "" {
		s.Status, s.Note = StatusFailed, "read back: no username in status"
		return
	}
	name := state.Player.Username
	if _, err := game.UpdateCredentialsUsername(filepath.Join(agentsDir, s.AgentID), name); err != nil {
		s.Status, s.Note = StatusFailed, fmt.Sprintf("server name %q; credentials.json: %v", name, err)
		return
	}
	s.Current = name
	if name != s.Row.NewName {
		s.Status = StatusFailed
		if renameErr != nil {
			s.Note = renameErr.Error()
		} else {
			s.Note = fmt.Sprintf("server kept %q", name)
		}
		return
	}
	s.Status = StatusRenamed
}

// busyReason reports why an agent must not be logged into now, or "".
func busyReason(agentsDir, agentID string) string {
	if _, err := os.Stat(filepath.Join(agentsDir, agentID, "play_as.lease")); err == nil {
		return "play_as lease held"
	}
	if workerRunning(agentID) {
		return "worker running"
	}
	return ""
}

// workerRunning scans /proc for a bin/worker process whose --agent is agentID.
func workerRunning(agentID string) bool {
	procs, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		return false
	}
	for _, p := range procs {
		raw, err := os.ReadFile(p)
		if err != nil || !bytes.Contains(raw, []byte("worker")) {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if len(args) == 0 || filepath.Base(args[0]) != "worker" {
			continue
		}
		for i, a := range args {
			if (a == "--agent" || a == "-agent") && i+1 < len(args) && args[i+1] == agentID {
				return true
			}
			if a == "--agent="+agentID || a == "-agent="+agentID {
				return true
			}
		}
	}
	return false
}

func csvSet(s string) map[string]bool {
	out := make(map[string]bool)
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out[v] = true
		}
	}
	return out
}

func printSteps(steps []Step, dryRun bool) {
	counts := make(map[Status]int)
	for _, s := range steps {
		counts[s.Status]++
		agent := s.AgentID
		if agent == "" {
			agent = "-"
		}
		line := fmt.Sprintf("%-13s %-22s %q -> %q", s.Status, agent, s.Current, s.Row.NewName)
		if s.AgentID == "" {
			line = fmt.Sprintf("%-13s %-22s %s (%q -> %q)", s.Status, agent, s.Row.PlayerID, s.Row.OldName, s.Row.NewName)
		}
		if s.Note != "" {
			line += "  [" + s.Note + "]"
		}
		fmt.Println(line)
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, string(k))
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[Status(k)]))
	}
	prefix := ""
	if dryRun {
		prefix = "dry run: "
	}
	fmt.Printf("%s%s\n", prefix, strings.Join(parts, " "))
}
