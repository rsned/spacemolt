package worker

import (
	"errors"
	"testing"
)

// A skill_required refusal must not outlive the next mission completion:
// completions grant the XP that lifts the gate (looter, 2026-11-27: smuggling 2
// reached at 13:59, but the 13:36 courier refusal stayed "already attempted").
func TestSkillRefusalClearsOnCompletion(t *testing.T) {
	s := &missionRunState{}
	s.noteAcceptRefused("courier", errors.New("skill_required: Courier runs require smuggling level 2."))
	s.noteAcceptRefused("taken", errors.New("mission_taken: someone else took it"))
	if !s.wasAttempted("courier") || !s.wasAttempted("taken") {
		t.Fatal("both refusals must block re-selection until a completion")
	}
	s.noteCompletion()
	if s.wasAttempted("courier") {
		t.Error("skill refusal still blocks after a completion")
	}
	if !s.wasAttempted("taken") {
		t.Error("a non-skill refusal must stay durable for the session")
	}
}
