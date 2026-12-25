package game

import (
	"testing"

	"github.com/rsned/spacemolt/internal/protocol"
)

// The server is the authority on whether we are in a battle. Observed live on
// pirate-5, 2026-11-17: a hunt disengaged ("You have disengaged from battle."),
// the follow-up poll answered "No active battle. Use attack to engage a
// target.", and no battle_ended ever arrived for the fight we had left. The
// cached flag stayed true, every later `battle stance` was refused with "You
// are not in a battle.", and the hunter ended each pass before engaging.
func TestHandleResponse_BattleRefusalClearsInBattle(t *testing.T) {
	messages := []string{
		"You are not in a battle. Use attack to engage a target.",
		"No active battle. Use attack to engage a target.",
		"You have disengaged from battle.",
	}
	for _, typ := range []string{protocol.TypeError, protocol.TypeActionError} {
		for _, msg := range messages {
			c := NewClient("wss://test.example.com", "u", "t", nil)
			c.SetDebugLogging(false)
			c.mu.Lock()
			c.state.InBattle = true
			c.state.BattleState = &BattleState{IsParticipant: true}
			c.mu.Unlock()

			c.handleResponse(protocol.Response{Type: typ, Payload: map[string]any{"message": msg}})

			c.mu.Lock()
			if c.state.InBattle {
				t.Errorf("%s %q left InBattle set", typ, msg)
			}
			if c.state.BattleState.IsParticipant {
				t.Errorf("%s %q left BattleState.IsParticipant set", typ, msg)
			}
			c.mu.Unlock()
		}
	}
}

func TestHandleResponse_BattleRefusalByCodeClearsInBattle(t *testing.T) {
	c := NewClient("wss://test.example.com", "u", "t", nil)
	c.SetDebugLogging(false)
	c.mu.Lock()
	c.state.InBattle = true
	c.mu.Unlock()

	c.handleResponse(protocol.Response{Type: protocol.TypeError, Payload: map[string]any{"code": "not_in_battle"}})

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state.InBattle {
		t.Error("code not_in_battle left InBattle set")
	}
}

// An error that merely mentions a battle — the server refusing a command
// because we ARE in one — must not clear the flag.
func TestHandleResponse_InBattleErrorKeepsInBattle(t *testing.T) {
	c := NewClient("wss://test.example.com", "u", "t", nil)
	c.SetDebugLogging(false)
	c.mu.Lock()
	c.state.InBattle = true
	c.mu.Unlock()

	c.handleResponse(protocol.Response{
		Type:    protocol.TypeError,
		Payload: map[string]any{"code": "in_battle", "message": "You cannot dock while in a battle."},
	})

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.state.InBattle {
		t.Error("an in_battle refusal cleared InBattle")
	}
}

// A successful flee moves the ship to another POI (v0.767.0). Live 2026-12-24:
// miningbot_0031 got "You have disengaged from battle and broke away to
// Glenhaven Ice Belt." with no location_update push, kept CurrentPOI on the
// station it fled, skipped every travel as "already there", and retried a dock
// with no station under it every 40s. The POI is unknown after a break-away,
// so it is cleared: the next move travels instead of assuming arrival.
func TestHandleResponse_BreakAwayClearsCurrentPOI(t *testing.T) {
	for _, typ := range []string{protocol.TypeError, protocol.TypeActionError} {
		c := NewClient("wss://test.example.com", "u", "t", nil)
		c.SetDebugLogging(false)
		c.mu.Lock()
		c.state.InBattle = true
		c.state.CurrentPOI = "9934e3e748b6ac9ded0aa190e1ee2fcd"
		c.state.System.ShipPOI = "9934e3e748b6ac9ded0aa190e1ee2fcd"
		c.state.Player.CurrentPOI = "9934e3e748b6ac9ded0aa190e1ee2fcd"
		c.state.Doc = true
		c.mu.Unlock()

		c.handleResponse(protocol.Response{Type: typ, Payload: map[string]any{
			"message": "You have disengaged from battle and broke away to Glenhaven Ice Belt.",
		}})

		c.mu.Lock()
		if c.state.CurrentPOI != "" || c.state.System.ShipPOI != "" || c.state.Player.CurrentPOI != "" {
			t.Errorf("%s: POI still %q/%q/%q after break-away", typ, c.state.CurrentPOI, c.state.System.ShipPOI, c.state.Player.CurrentPOI)
		}
		if c.state.Doc {
			t.Errorf("%s: still docked after break-away", typ)
		}
		c.mu.Unlock()
	}

	// A plain disengage (no break-away) keeps the POI.
	c := NewClient("wss://test.example.com", "u", "t", nil)
	c.SetDebugLogging(false)
	c.mu.Lock()
	c.state.InBattle = true
	c.state.CurrentPOI = "here"
	c.mu.Unlock()
	c.handleResponse(protocol.Response{Type: protocol.TypeError, Payload: map[string]any{"message": "You have disengaged from battle."}})
	c.mu.Lock()
	if c.state.CurrentPOI != "here" {
		t.Errorf("plain disengage cleared CurrentPOI")
	}
	c.mu.Unlock()
}
