package worker

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func errandDeps(t *testing.T, f *bankFake, body string) (HuntDeps, string) {
	t.Helper()
	deps := bankDeps(t, f)
	deps.AgentsDir, deps.AgentID = t.TempDir(), "pirate-x"
	dir := filepath.Join(deps.AgentsDir, deps.AgentID)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, huntErrandFile)
	if body != "" {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return deps, path
}

const errandBody = `{"system":"first_step","poi":"first_step_memorial_station"}`

func TestHuntErrandFliesToTheStationAndKeepsTheFile(t *testing.T) {
	t.Parallel()
	f := &bankFake{state: bankDockedAt("home_poi", nil)}
	deps, path := errandDeps(t, f, errandBody)
	var flown []string
	fly := func(_ context.Context, _ HuntDeps, _ io.Writer, home bool, sys, poi string) error {
		if home {
			t.Error("an errand leg must not carry the home waiver")
		}
		flown = append(flown, sys+"/"+poi)
		return nil
	}
	if !huntRunErrand(context.Background(), deps, io.Discard, "pirate-x", fly) {
		t.Error("left = false, want true: the pass ends once the hunter flies")
	}
	if len(flown) != 1 || flown[0] != "first_step/first_step_memorial_station" {
		t.Errorf("flown = %v", flown)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("errand file gone before arrival: %v", err)
	}
}

func TestHuntErrandDoneOnceDockedThere(t *testing.T) {
	t.Parallel()
	f := &bankFake{state: bankDockedAt("first_step_memorial_station", nil)}
	deps, path := errandDeps(t, f, errandBody)
	fly := func(context.Context, HuntDeps, io.Writer, bool, string, string) error {
		t.Error("must not fly when already docked at the errand station")
		return nil
	}
	if huntRunErrand(context.Background(), deps, io.Discard, "pirate-x", fly) {
		t.Error("left = true, want false: the pass goes on at the station")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("errand file still there: %v", err)
	}
}

func TestHuntErrandGivesUpAfterFailedLegs(t *testing.T) {
	t.Parallel()
	f := &bankFake{state: bankDockedAt("home_poi", nil)}
	deps, path := errandDeps(t, f, errandBody)
	flights := 0
	fly := func(context.Context, HuntDeps, io.Writer, bool, string, string) error {
		flights++
		return errors.New("no policed route")
	}
	for range huntErrandMaxAttempts + 2 {
		huntRunErrand(context.Background(), deps, io.Discard, "pirate-x", fly)
	}
	if flights != huntErrandMaxAttempts {
		t.Errorf("flights = %d, want %d", flights, huntErrandMaxAttempts)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("errand file still there after giving up: %v", err)
	}
}

func TestHuntErrandNoFileIsNothing(t *testing.T) {
	t.Parallel()
	f := &bankFake{state: bankDockedAt("home_poi", nil)}
	deps, _ := errandDeps(t, f, "")
	if huntRunErrand(context.Background(), deps, io.Discard, "pirate-x", nil) {
		t.Error("left = true with no errand")
	}
}
