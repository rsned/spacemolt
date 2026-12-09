// Command fleet-do runs one worker command on an agent whose worker is
// running, without taking the agent out of its fleet.
//
// It appends a one-off task to data/agents/<agent>/schedule.json. A running
// worker re-reads that file when its mtime moves and runs a task new to the
// file at once. fleet-do then waits for the task's row in task-outcomes.json,
// removes the task again and prints the result.
//
// Usage:
//
//	fleet-do [--root data] [--timeout 30m] <agent> <command> [args...]
//
// Examples:
//
//	fleet-do craftsman-2 deliver cargo_expander_iii 10 faction:<base> <base> miningbot_0100
//	fleet-do miningbot_0000 release hydrogen_gas <base> trucker-100 2000   (gifts all above 2000)
//	fleet-do craftsman-2 faction_withdraw modulated_mining_laser 4
//
// The command must be one the worker's schedule accepts (the curated set in
// pkg/worker). For an agent with no running worker, use play_as instead: the
// task would sit in the file until the worker next starts.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/worker"
)

// outcome is one row of an agent's task-outcomes.json.
type outcome struct {
	Key     string    `json:"key"`
	Command string    `json:"command"`
	Status  string    `json:"status"`
	Reason  string    `json:"reason,omitempty"`
	At      time.Time `json:"at"`
}

func main() {
	root := flag.String("root", "data", "Data root holding agents/<id>/")
	timeout := flag.Duration("timeout", 30*time.Minute, "How long to wait for the worker to run the task before removing it")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: fleet-do [--root data] [--timeout 30m] <agent> <command> [args...]\n") //nolint:errcheck
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() < 2 {
		flag.Usage()
		os.Exit(2)
	}
	agent := flag.Arg(0)
	command := strings.Join(flag.Args()[1:], " ")
	os.Exit(run(*root, agent, command, *timeout))
}

func run(root, agent, command string, timeout time.Duration) int {
	verb := strings.Fields(command)[0]
	if !(&worker.WorkerDispatch{}).Supports(verb) {
		fmt.Fprintf(os.Stderr, "fleet-do: %q is not a worker command (see the supported set in pkg/worker/dispatch.go)\n", verb)
		return 2
	}
	dir := filepath.Join(root, "agents", agent)
	schedPath := filepath.Join(dir, "schedule.json")
	outPath := filepath.Join(dir, "task-outcomes.json")
	if !workerRunning(agent) {
		fmt.Fprintf(os.Stderr, "fleet-do: no running worker for %s; use play_as instead\n", agent)
		return 2
	}

	tasks, err := readTasks(schedPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fleet-do: %v\n", err)
		return 1
	}
	outs, err := readOutcomes(outPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fleet-do: %v\n", err)
		return 1
	}
	id := nextID(tasks, outs)
	start := time.Now().UTC()
	// daily, so the task cannot fire a second time while we wait.
	tasks = append(tasks, worker.ScheduledTask{ID: id, Frequency: "daily", Command: command, CreatedAt: start})
	if err := writeTasks(schedPath, tasks); err != nil {
		fmt.Fprintf(os.Stderr, "fleet-do: %v\n", err)
		return 1
	}
	fmt.Printf("fleet-do: %s task #%d queued: %s\n", agent, id, command)

	key := "task:" + strconv.Itoa(id)
	res, waitErr := waitOutcome(outPath, key, start, timeout)
	if err := removeTask(schedPath, id); err != nil {
		fmt.Fprintf(os.Stderr, "fleet-do: remove task #%d: %v (remove it by hand)\n", id, err)
	}
	if waitErr != nil {
		fmt.Fprintf(os.Stderr, "fleet-do: %v; task #%d removed unrun\n", waitErr, id)
		return 1
	}
	fmt.Printf("fleet-do: %s task #%d %s", agent, id, res.Status)
	if res.Reason != "" {
		fmt.Printf(": %s", res.Reason)
	}
	fmt.Println()
	if res.Status != "ok" {
		return 1
	}
	return 0
}

// workerRunning reports whether a bin/worker process for agent is alive.
func workerRunning(agent string) bool {
	procs, err := filepath.Glob("/proc/[0-9]*/cmdline")
	if err != nil {
		return false
	}
	for _, p := range procs {
		raw, err := os.ReadFile(p) // #nosec G304 -- /proc cmdline glob
		if err != nil {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if len(args) < 3 || !strings.HasSuffix(args[0], "bin/worker") {
			continue
		}
		for i := 1; i+1 < len(args); i++ {
			if args[i] == "--agent" && args[i+1] == agent {
				return true
			}
		}
	}
	return false
}

func readTasks(path string) ([]worker.ScheduledTask, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- operator-named agent dir
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var tasks []worker.ScheduledTask
	if err := json.Unmarshal(raw, &tasks); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return tasks, nil
}

// writeTasks replaces path atomically, in the worker's own format.
func writeTasks(path string, tasks []worker.ScheduledTask) error {
	data, err := json.MarshalIndent(tasks, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal schedule: %w", err)
	}
	tmp := path + ".fleet-do.tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil { // #nosec G306 -- operator-readable like the worker's own file
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

func readOutcomes(path string) (map[string]outcome, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- operator-named agent dir
	if errors.Is(err, os.ErrNotExist) {
		return map[string]outcome{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	outs := map[string]outcome{}
	if err := json.Unmarshal(raw, &outs); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return outs, nil
}

// nextID is one past every id in the schedule AND every task:N outcome key,
// so a new task never inherits an old task's outcome row.
func nextID(tasks []worker.ScheduledTask, outs map[string]outcome) int {
	maxID := 0
	for _, t := range tasks {
		maxID = max(maxID, t.ID)
	}
	for k := range outs {
		if n, err := strconv.Atoi(strings.TrimPrefix(k, "task:")); err == nil && strings.HasPrefix(k, "task:") {
			maxID = max(maxID, n)
		}
	}
	return maxID + 1
}

// waitOutcome polls the outcomes file until key has a row stamped at or after
// start, or timeout passes.
func waitOutcome(path, key string, start time.Time, timeout time.Duration) (outcome, error) {
	deadline := time.Now().Add(timeout)
	for {
		if outs, err := readOutcomes(path); err == nil {
			if o, ok := outs[key]; ok && !o.At.Before(start) {
				return o, nil
			}
		}
		if !time.Now().Before(deadline) {
			return outcome{}, fmt.Errorf("no result for %s within %s", key, timeout)
		}
		time.Sleep(game.SleepMedium)
	}
}

// removeTask re-reads the schedule (the worker may have rewritten it) and
// drops task id.
func removeTask(path string, id int) error {
	tasks, err := readTasks(path)
	if err != nil {
		return err
	}
	kept := tasks[:0]
	for _, t := range tasks {
		if t.ID != id {
			kept = append(kept, t)
		}
	}
	return writeTasks(path, kept)
}
