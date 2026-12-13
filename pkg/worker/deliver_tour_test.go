package worker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game"
)

type tourFixture struct {
	d        *WorkerDispatch
	client   *deliverFakeClient
	manifest string
}

func newTour(t *testing.T, state *game.State, stops ...TourStop) tourFixture {
	t.Helper()
	agents := t.TempDir()
	for _, s := range stops {
		writeDeliverCreds(t, agents, s.Recipient, s.Recipient+"-name")
	}
	state.Ship.CargoCapacity = 1900
	state.Ship.Cargo = []game.CargoItem{{ItemID: "advanced_drone_bay", Quantity: 10}, {ItemID: "mining_drone", Quantity: 50}}
	client := &deliverFakeClient{fakeClient: &fakeClient{state: state}, storageStock: map[string]float64{}}
	d := NewWorkerDispatch(client, newDeliverTestKB(t), nil, io.Discard)
	d.AgentID = "courier"
	d.AgentsDir = agents
	d.TourRecipientSystem = func(string) (string, error) { return "to_sys", nil }

	raw, err := json.Marshal(stops)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tour.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	return tourFixture{d, client, path}
}

func fitStop(recipient string) TourStop {
	return TourStop{StationID: "to_base", System: "to_sys", Recipient: recipient,
		Items: map[string]int{"advanced_drone_bay": 1, "mining_drone": 5}}
}

func giftedTo(c *deliverFakeClient) []string {
	out := make([]string, 0, len(c.giftCalls))
	for _, g := range c.giftCalls {
		out = append(out, g["recipient"].(string)+":"+g["item_id"].(string))
	}

	return out
}

func TestDeliverTourGiftsInOrder(t *testing.T) {
	f := newTour(t, &game.State{}, fitStop("bot-a"), fitStop("bot-b"))

	if err := f.d.DeliverTour(context.Background(), f.manifest); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(giftedTo(f.client), " ")
	want := "bot-a-name:advanced_drone_bay bot-a-name:mining_drone bot-b-name:advanced_drone_bay bot-b-name:mining_drone"
	if got != want {
		t.Fatalf("got %s", got)
	}
}

// A second gift cannot be taken back, so a stop that died between its two items
// resumes on the item it had not sent.
func TestDeliverTourResumeSkipsFinishedStops(t *testing.T) {
	f := newTour(t, &game.State{}, fitStop("bot-a"), fitStop("bot-b"))
	done := "bot-a\tadvanced_drone_bay\tdone\nbot-a\tmining_drone\tdone\nbot-b\tadvanced_drone_bay\tdone\n"
	if err := os.WriteFile(f.manifest+".progress", []byte(done), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := f.d.DeliverTour(context.Background(), f.manifest); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(giftedTo(f.client), " "); got != "bot-b-name:mining_drone" {
		t.Fatalf("got %s", got)
	}
}

func TestDeliverTourStopsWhenRecipientMoved(t *testing.T) {
	f := newTour(t, &game.State{}, fitStop("bot-a"))
	f.d.TourRecipientSystem = func(string) (string, error) { return "elsewhere", nil }

	err := f.d.DeliverTour(context.Background(), f.manifest)
	if err == nil || !strings.Contains(err.Error(), "bot-a") {
		t.Fatalf("want an error naming the bot, got %v", err)
	}
	if len(f.client.giftCalls) != 0 {
		t.Fatalf("no gift to a moved bot: %v", giftedTo(f.client))
	}
}

func TestDeliverTourStrongholdNeedsUnlock(t *testing.T) {
	stop := fitStop("bot-a")
	stop.Stronghold = true
	f := newTour(t, &game.State{}, fitStop("bot-b"), stop)

	if err := f.d.DeliverTour(context.Background(), f.manifest); err == nil {
		t.Fatal("a locked courier must refuse a stronghold tour")
	}
	if len(f.client.calls) != 0 || len(f.client.giftCalls) != 0 {
		t.Fatalf("refused before any action: %v", f.client.calls)
	}
}

func TestDeliverTourShortCargoStops(t *testing.T) {
	stop := fitStop("bot-a")
	stop.Items["mining_drone"] = 500
	f := newTour(t, &game.State{}, stop)

	if err := f.d.DeliverTour(context.Background(), f.manifest); err == nil {
		t.Fatal("short cargo must stop the tour")
	}
	if len(f.client.giftCalls) != 0 {
		t.Fatalf("no partial gift: %v", giftedTo(f.client))
	}
}

// A worker that died after sending a gift but before recording it leaves a
// pending line. Sending again could double a gift that cannot be taken back.
func TestDeliverTourPendingGiftHaltsForOperator(t *testing.T) {
	f := newTour(t, &game.State{}, fitStop("bot-a"))
	if err := os.WriteFile(f.manifest+".progress", []byte("bot-a\tadvanced_drone_bay\tpending\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := f.d.DeliverTour(context.Background(), f.manifest)
	if err == nil || !strings.Contains(err.Error(), "bot-a") || !strings.Contains(err.Error(), "advanced_drone_bay") {
		t.Fatalf("want a halt naming the gift, got %v", err)
	}
	if len(f.client.giftCalls) != 0 {
		t.Fatalf("no gift past a pending line: %v", giftedTo(f.client))
	}
}

// Travel fails often and sends nothing, so it must stay freely retryable.
func TestDeliverTourTravelFailureLeavesNothingPending(t *testing.T) {
	f := newTour(t, &game.State{}, fitStop("bot-a"))
	f.client.routeErr = errors.New("You are not in a system")

	if err := f.d.DeliverTour(context.Background(), f.manifest); err == nil {
		t.Fatal("want the travel error")
	}
	if raw, err := os.ReadFile(f.manifest + ".progress"); err == nil && strings.Contains(string(raw), "pending") {
		t.Fatalf("travel failure left a pending gift: %q", raw)
	}
}

// A hub bot hands parts to visitors from its own storage. The gift lands at the
// hub in the visitor's storage, so the visitor can be anywhere.
func TestDeliverTourFromStorageGiftsInPlace(t *testing.T) {
	stop := fitStop("bot-a")
	stop.FromStation = "from_base"
	stop.StationID = "from_base"
	f := newTour(t, &game.State{}, stop)
	f.client.state.Ship.Cargo = nil
	f.client.storageStock = map[string]float64{"advanced_drone_bay": 1, "mining_drone": 5}
	f.d.TourRecipientSystem = func(string) (string, error) { return "elsewhere", nil }

	if err := f.d.DeliverTour(context.Background(), f.manifest); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(giftedTo(f.client), " ")
	if got != "bot-a-name:advanced_drone_bay bot-a-name:mining_drone" {
		t.Fatalf("got %s", got)
	}
	// Same station: storage-to-storage, never through the hold (operator 12-12).
	if strings.Contains(strings.Join(f.client.calls, " "), "withdraw:") {
		t.Fatalf("parts must be gifted from storage, not withdrawn into cargo: %v", f.client.calls)
	}
	for _, g := range f.client.giftCalls {
		if g["source"] != "storage" {
			t.Fatalf("gift %v: want source=storage", g)
		}
	}
}
