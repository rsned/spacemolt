package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var pst = time.FixedZone("PST", -8*3600)

// writeFixtureSortie appends one ended sortie (provision, target with a kill,
// return) to dir/pirate-5/hunt-decisions/2026-12-01.jsonl.
func writeFixtureSortie(t *testing.T, dir, id string, start time.Time) {
	t.Helper()
	at := func(d time.Duration) string { return start.Add(d).Format(time.RFC3339Nano) }
	state := func(kills int) string {
		return fmt.Sprintf(`{"agent_id":"pirate-5","ship_class":"gauntlet","hull":285,"max_hull":285,"weapons":[],"ammo":[{"ammo_type":"autocannon","item_id":"standard_rounds_box","aboard":2}],"sortie":{"kills":%d}}`, kills)
	}
	lines := []string{
		fmt.Sprintf(`{"type":"decision","at":%q,"kind":"provision","sortie_id":%q,"seq":1,"state":%s,"options":[{"id":"reloads_1","features":{"reloads_per_weapon":1}},{"id":"reloads_2","features":{"reloads_per_weapon":2}}],"option_id":"reloads_2","rule_option_id":"reloads_2","source":"rule","epsilon":0}`, at(0), id, state(0)),
		fmt.Sprintf(`{"type":"outcome","at":%q,"sortie_id":%q,"seq":1,"phase":"provision","data":{"armed":true,"credits_paid":0}}`, at(time.Second), id),
		fmt.Sprintf(`{"type":"sortie_start","at":%q,"sortie_id":%q,"state":%s}`, at(2*time.Second), id, state(0)),
		fmt.Sprintf(`{"type":"decision","at":%q,"kind":"target","sortie_id":%q,"seq":2,"state":%s,"options":[{"id":"crt_a","features":{"admissible":true,"species":"belt_grazer","hull":60}}],"option_id":"crt_a","rule_option_id":"crt_a","source":"rule","epsilon":0}`, at(time.Minute), id, state(0)),
		fmt.Sprintf(`{"type":"outcome","at":%q,"sortie_id":%q,"seq":2,"phase":"target","data":{"killed":true,"ticks":3,"hull_before":285,"hull_after":285,"max_hull":285,"ship_lost":false}}`, at(2*time.Minute), id),
		fmt.Sprintf(`{"type":"decision","at":%q,"kind":"return","sortie_id":%q,"seq":3,"state":%s,"options":[{"id":"continue","features":{}},{"id":"rearm","features":{}}],"option_id":"continue","rule_option_id":"continue","source":"rule","epsilon":0}`, at(3*time.Minute), id, state(1)),
		fmt.Sprintf(`{"type":"sortie_end","at":%q,"sortie_id":%q,"result":"no_quarry","state":%s}`, at(10*time.Minute), id, state(1)),
	}
	p := filepath.Join(dir, "pirate-5", "hunt-decisions")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(p, "2026-12-01.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck
	if _, err := f.WriteString(strings.Join(lines, "\n") + "\n"); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (agents string, now time.Time) {
	t.Helper()
	agents = t.TempDir()
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, pst)
	for i := range 10 {
		writeFixtureSortie(t, agents, fmt.Sprintf("s%02d", i), start.Add(time.Duration(i)*time.Hour))
	}
	return agents, start.Add(24 * time.Hour)
}

func lines(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// sortieFiles maps "sortie/seq" to the split file its example is in.
func sortieFiles(t *testing.T, out string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, name := range splitFiles {
		for _, l := range lines(t, filepath.Join(out, name+".jsonl")) {
			var ex struct {
				Meta struct {
					SortieID string `json:"sortie_id"`
					Seq      int    `json:"seq"`
				} `json:"meta"`
			}
			if err := json.Unmarshal([]byte(l), &ex); err != nil {
				t.Fatal(err)
			}
			got[fmt.Sprintf("%s/%d", ex.Meta.SortieID, ex.Meta.Seq)] = name
		}
	}
	return got
}

func TestRunWritesProvisionalDataset(t *testing.T) {
	agents, now := fixture(t)
	out := t.TempDir()
	var stdout bytes.Buffer
	if err := run([]string{"--agents-dir", agents, "--out", out}, &stdout, now); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"scored.jsonl", "train.jsonl", "validation.jsonl", "test.jsonl", "post_freeze.jsonl", "coverage.txt", "coverage.json"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "manifest.json")); err == nil {
		t.Error("a provisional run must not write a manifest")
	}
	if !strings.HasPrefix(stdout.String(), "PROVISIONAL") {
		t.Errorf("stdout = %s", stdout.String())
	}
	n := len(lines(t, filepath.Join(out, "train.jsonl"))) + len(lines(t, filepath.Join(out, "validation.jsonl"))) + len(lines(t, filepath.Join(out, "test.jsonl")))
	if n != 30 || len(lines(t, filepath.Join(out, "scored.jsonl"))) != 30 {
		t.Errorf("examples = %d, want 30", n)
	}
	if got := len(lines(t, filepath.Join(out, "test.jsonl"))); got != 6 {
		t.Errorf("test examples = %d, want 6 (the last 2 of 10 sorties)", got)
	}
	if strings.Contains(strings.Join(lines(t, filepath.Join(out, "scored.jsonl")), ""), `"state"`) {
		t.Error("scored.jsonl carries the state")
	}
}

func TestRunFreezeRefusesBelowTheFloor(t *testing.T) {
	agents, now := fixture(t)
	out := t.TempDir()
	err := run([]string{"--agents-dir", agents, "--out", out, "--freeze"}, &bytes.Buffer{}, now)
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(filepath.Join(out, "manifest.json")); serr == nil {
		t.Error("manifest written despite the refusal")
	}
}

func TestRunFreezeForceThenStable(t *testing.T) {
	agents, now := fixture(t)
	out := t.TempDir()
	if err := run([]string{"--agents-dir", agents, "--out", out, "--freeze", "--force"}, &bytes.Buffer{}, now); err != nil {
		t.Fatal(err)
	}
	before := sortieFiles(t, out)
	if len(before) != 30 {
		t.Fatalf("examples = %d", len(before))
	}
	writeFixtureSortie(t, agents, "later", now.Add(time.Hour))
	var stdout bytes.Buffer
	if err := run([]string{"--agents-dir", agents, "--out", out}, &stdout, now.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stdout.String(), "FROZEN") {
		t.Errorf("stdout = %s", stdout.String())
	}
	after := sortieFiles(t, out)
	for k, v := range before {
		if after[k] != v {
			t.Errorf("%s moved from %s to %s", k, v, after[k])
		}
	}
	for seq := 1; seq <= 3; seq++ {
		if got := after[fmt.Sprintf("later/%d", seq)]; got != "post_freeze" {
			t.Errorf("later/%d in %q", seq, got)
		}
	}
}

func TestRunFreezeTwiceRefuses(t *testing.T) {
	agents, now := fixture(t)
	out := t.TempDir()
	args := []string{"--agents-dir", agents, "--out", out, "--freeze", "--force"}
	if err := run(args, &bytes.Buffer{}, now); err != nil {
		t.Fatal(err)
	}
	if err := run(args, &bytes.Buffer{}, now); err == nil {
		t.Fatal("a second freeze must be refused")
	}
}

func TestRunIsDeterministic(t *testing.T) {
	agents, now := fixture(t)
	a, b := t.TempDir(), t.TempDir()
	for _, out := range []string{a, b} {
		if err := run([]string{"--agents-dir", agents, "--out", out}, &bytes.Buffer{}, now); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		x, _ := os.ReadFile(filepath.Join(a, e.Name()))
		y, _ := os.ReadFile(filepath.Join(b, e.Name()))
		if !bytes.Equal(x, y) {
			t.Errorf("%s differs between runs", e.Name())
		}
	}
}
