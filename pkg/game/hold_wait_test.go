package game

import (
	"context"
	"testing"
	"time"

	"github.com/rsned/spacemolt/internal/protocol"
)

// A customs scrambler holds the ship ~3 ticks; a jump sent at the start of the
// hold is acked "pending" and only runs the tick after the hold ends (~40s),
// past SleepActionStartTimeout. Live 12-18 at The Levy: the client reported
// "timeout waiting for initial response" and the ship jumped anyway, so the
// worker turned back. While the ship is held, the wait must keep going.
func TestWaitForInitialResponse_HeldShipExtendsDeadline(t *testing.T) {
	c := NewClient("wss://test.example.com", "testuser", "testtoken", nil)
	c.state.ActiveHold = &ActiveHold{HolderName: "[CUSTOMS] Levy Tariff Line", Source: "customs", At: time.Now()}

	go func() {
		time.Sleep(300 * time.Millisecond) // well past the 50ms timeout
		c.recvFrame(protocol.Response{Type: protocol.TypeOK, Payload: map[string]any{"action": "jump", "arrival_tick": float64(9)}})
	}()

	resp, err := c.waitForInitialResponse(context.Background(), 50*time.Millisecond)
	if err != nil {
		t.Fatalf("held ship: got %v, want the jump's response", err)
	}
	if resp.Payload["action"] != "jump" {
		t.Errorf("resp = %+v, want the jump ack", resp.Payload)
	}
}

// A hold older than HoldStaleAfter no longer counts, so the wait times out as
// before instead of hanging on a missed end push.
func TestWaitForInitialResponse_StaleHoldStillTimesOut(t *testing.T) {
	c := NewClient("wss://test.example.com", "testuser", "testtoken", nil)
	c.state.ActiveHold = &ActiveHold{Source: "customs", At: time.Now().Add(-HoldStaleAfter - time.Second)}

	start := time.Now()
	_, err := c.waitForInitialResponse(context.Background(), 50*time.Millisecond)
	if err == nil {
		t.Fatal("want a timeout with a stale hold")
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("waited %v, want about the 50ms timeout", waited)
	}
}
