package worker

import (
	"context"
	"errors"
	"testing"

	"github.com/rsned/spacemolt/pkg/huntdecide"
)

// engageFailFake refuses the first engagement of each creature in fail, as
// the server does when the quarry left between the read and the attack.
type engageFailFake struct {
	*sortieFake
	fail map[string]bool
}

func (f *engageFailFake) Hunt(ctx context.Context, creatureID string) error {
	if f.fail[creatureID] {
		delete(f.fail, creatureID)
		return errors.New("Target not found")
	}
	return f.sortieFake.Hunt(ctx, creatureID)
}

// A target choice whose engagement is refused still gets an outcome, so the
// dataset holds the picks that were wasted as well as the ones that fought.
func TestHuntRecordsAnOutcomeForAFailedEngage(t *testing.T) {
	e := sortieMissionEnv(t, 1, provLasers(1))
	e.fake.grounds = map[string][]huntCreature{sortieGround1: huntGrazers("g1", "g2")}
	e.deps.Client = &engageFailFake{sortieFake: e.fake, fail: map[string]bool{"g1": true, "g2": true}}
	e.pass(t)

	decs := map[any]map[string]any{}
	var failed []map[string]any
	for _, r := range e.records(t) {
		switch {
		case r["type"] == "decision" && r["kind"] == string(huntdecide.KindTarget):
			decs[r["seq"]] = r
		case r["type"] == "outcome" && r["phase"] == string(huntdecide.KindTarget):
			if data, _ := r["data"].(map[string]any); data["result"] == "engage_failed" {
				failed = append(failed, r)
			}
		}
	}
	if len(failed) == 0 {
		t.Fatalf("no engage_failed outcome recorded\n%s", e.out)
	}
	for _, r := range failed {
		data, _ := r["data"].(map[string]any)
		dec := decs[r["seq"]]
		if dec == nil || data["creature_id"] != dec["option_id"] {
			t.Errorf("outcome %v does not answer a target decision (%v)", r, dec)
		}
		if data["killed"] != false || data["error"] != "Target not found" || data["species"] == nil {
			t.Errorf("outcome data = %v, want not killed, the server's error and the species", data)
		}
	}
}
