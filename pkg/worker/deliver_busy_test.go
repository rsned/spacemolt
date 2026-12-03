package worker

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

// deliverBusyClient fails the first len(busy) FindRoute calls with the given
// errors, modelling a ship still finishing a jump when Deliver starts.
type deliverBusyClient struct {
	*deliverFakeClient
	busy []error
}

func (c *deliverBusyClient) FindRoute(ctx context.Context, target string) ([]game.RouteStep, error) {
	if len(c.busy) > 0 {
		err := c.busy[0]
		c.busy = c.busy[1:]
		c.calls = append(c.calls, "find_route:"+target)
		return nil, err
	}
	return c.deliverFakeClient.FindRoute(ctx, target)
}

// Live 2026-12-03: explorer-3's deliver failed instantly with "action
// pending: another action () is in progress" and, an hour later, "You are not
// in a system" (mid-jump). Both clear within a tick or two, so Deliver waits
// them out instead of failing the whole task for the hour.
func TestDeliverWaitsOutBusyShipBeforeTravel(t *testing.T) {
	for name, busyErr := range map[string]error{
		"action pending": errors.New("action pending: another action () is in progress"),
		"mid-jump":       errors.New("find_route failed: You are not in a system"),
	} {
		t.Run(name, func(t *testing.T) {
			kb := newDeliverTestKB(t)
			agentsDir := t.TempDir()
			writeDeliverCreds(t, agentsDir, "craftsman-3", "Artisan 'Ace' Anderson")

			client := &deliverBusyClient{
				deliverFakeClient: &deliverFakeClient{
					fakeClient:   &fakeClient{state: &game.State{Ship: game.Ship{CargoCapacity: 100}}},
					storageStock: map[string]float64{"pressure_seal": 10},
				},
				busy: []error{busyErr, busyErr, busyErr, busyErr, busyErr, busyErr, busyErr, busyErr}, // ~80s: longer than one jump
			}
			d := NewWorkerDispatch(client, kb, nil, io.Discard)
			d.AgentID = "craftsman-2"
			d.AgentsDir = agentsDir

			if err := d.Deliver(context.Background(), "pressure_seal", 5, "from_base", "to_base", "craftsman-3"); err != nil {
				t.Fatalf("Deliver with a briefly busy ship must succeed, got: %v", err)
			}
			if len(client.busy) != 0 {
				t.Fatalf("busy errors left unconsumed (%d): FindRoute never hit — test setup wrong", len(client.busy))
			}
			if len(client.giftCalls) != 1 {
				t.Fatalf("SendGift calls = %d, want 1", len(client.giftCalls))
			}
		})
	}
}

// A ship that stays busy past the retry budget still fails, so a genuinely
// stuck action surfaces instead of hanging the task.
func TestDeliverBusyShipGivesUpAfterRetries(t *testing.T) {
	kb := newDeliverTestKB(t)
	busy := make([]error, 50)
	for i := range busy {
		busy[i] = errors.New("action pending: another action (jump) is in progress")
	}
	client := &deliverBusyClient{
		deliverFakeClient: &deliverFakeClient{
			fakeClient:   &fakeClient{state: &game.State{Ship: game.Ship{CargoCapacity: 100}}},
			storageStock: map[string]float64{"pressure_seal": 10},
		},
		busy: busy,
	}
	d := NewWorkerDispatch(client, kb, nil, io.Discard)
	d.AgentID = "craftsman-2"
	d.AgentsDir = t.TempDir()

	if err := d.Deliver(context.Background(), "pressure_seal", 5, "from_base", "to_base", "self"); err == nil {
		t.Fatal("Deliver with a permanently busy ship must fail")
	}
}
