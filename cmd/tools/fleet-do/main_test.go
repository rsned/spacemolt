package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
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

func fakeRunning(t *testing.T, running bool) {
	t.Helper()
	old := workerRunning
	workerRunning = func(string) bool { return running }
	t.Cleanup(func() { workerRunning = old })
}

func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	f()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)
	return buf.String()
}

func seedAgent(t *testing.T, tasks []worker.ScheduledTask) (root, sched string) {
	t.Helper()
	root = t.TempDir()
	dir := filepath.Join(root, "agents", "a1")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	sched = filepath.Join(dir, "schedule.json")
	if err := writeTasks(sched, tasks); err != nil {
		t.Fatal(err)
	}
	return root, sched
}

func TestEvery_AppendsRecurringTask(t *testing.T) {
	fakeRunning(t, true)
	root, sched := seedAgent(t, []worker.ScheduledTask{{ID: 4, Frequency: "daily", Command: "capture_storage"}})
	var code int
	out := captureStdout(t, func() { code = runEvery(root, "a1", "capture_cargo", "hourly") })
	if code != 0 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(out, "added") {
		t.Fatalf("output %q lacks added", out)
	}
	got, err := readTasks(sched)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].ID != 5 || got[1].Frequency != "hourly" || got[1].Command != "capture_cargo" || got[1].LastRun.IsZero() {
		t.Fatalf("tasks = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(root, "agents", "a1", "task-outcomes.json")); !os.IsNotExist(err) {
		t.Fatal("task-outcomes.json must not be touched")
	}
}

func TestEvery_AlreadyCoveredIsNoop(t *testing.T) {
	fakeRunning(t, true)
	root, sched := seedAgent(t, []worker.ScheduledTask{{ID: 1, Frequency: "ten_minutely", Command: "capture_cargo"}})
	before, _ := os.ReadFile(sched)
	var code int
	out := captureStdout(t, func() { code = runEvery(root, "a1", "capture_cargo", "hourly") })
	after, _ := os.ReadFile(sched)
	if code != 0 || !strings.Contains(out, "already covered") || !bytes.Equal(before, after) {
		t.Fatalf("code=%d out=%q changed=%v", code, out, !bytes.Equal(before, after))
	}
}

func TestEvery_RefusesNotRunningAndBadCommand(t *testing.T) {
	root, sched := seedAgent(t, nil)
	fakeRunning(t, false)
	if code := runEvery(root, "a1", "capture_cargo", "hourly"); code != 2 {
		t.Fatalf("not running: code %d", code)
	}
	fakeRunning(t, true)
	if code := runEvery(root, "a1", "no_such_verb", "hourly"); code != 2 {
		t.Fatalf("bad command: code %d", code)
	}
	if code := runEvery(root, "a1", "capture_cargo", "bogus"); code != 2 {
		t.Fatalf("bad frequency: code %d", code)
	}
	if got, _ := readTasks(sched); len(got) != 0 {
		t.Fatalf("tasks = %+v", got)
	}
}
