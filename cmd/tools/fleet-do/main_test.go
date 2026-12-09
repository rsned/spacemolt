package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/worker"
)

func TestNextIDSkipsOutcomeKeys(t *testing.T) {
	tasks := []worker.ScheduledTask{{ID: 3}, {ID: 7}}
	outs := map[string]outcome{"task:12": {}, "idle:refuel": {}, "behaviour:x": {}}
	if got := nextID(tasks, outs); got != 13 {
		t.Fatalf("nextID = %d, want 13 (past the old task:12 outcome)", got)
	}
}

func TestRemoveTaskKeepsOthers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schedule.json")
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	in := []worker.ScheduledTask{
		{ID: 1, Frequency: "hourly", Command: "capture_profile", CreatedAt: now},
		{ID: 2, Frequency: "daily", Command: "deliver x 1 a b c", CreatedAt: now},
		{ID: 3, Frequency: "daily", Command: "capture_storage", CreatedAt: now},
	}
	if err := writeTasks(path, in); err != nil {
		t.Fatal(err)
	}
	if err := removeTask(path, 2); err != nil {
		t.Fatal(err)
	}
	got, err := readTasks(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != 1 || got[1].ID != 3 {
		t.Fatalf("after remove: %+v", got)
	}
	if _, err := os.Stat(path + ".fleet-do.tmp"); !os.IsNotExist(err) {
		t.Fatal("temp file left behind")
	}
}

func TestWaitOutcomeIgnoresOlderRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task-outcomes.json")
	start := time.Now().UTC()
	old := `{"task:5":{"key":"task:5","status":"ok","at":"` + start.Add(-time.Hour).Format(time.RFC3339Nano) + `"}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := waitOutcome(path, "task:5", start, 0); err == nil {
		t.Fatal("an outcome older than the task must not count")
	}
	fresh := `{"task:5":{"key":"task:5","status":"failed","reason":"nope","at":"` + start.Add(time.Second).Format(time.RFC3339Nano) + `"}}`
	if err := os.WriteFile(path, []byte(fresh), 0o600); err != nil {
		t.Fatal(err)
	}
	o, err := waitOutcome(path, "task:5", start, time.Second)
	if err != nil || o.Status != "failed" || o.Reason != "nope" {
		t.Fatalf("got %+v, %v", o, err)
	}
}
