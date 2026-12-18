package game

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func dockedClientWithCargo(cargo ...CargoItem) *Client {
	c := NewClient("wss://test.example.com", "testuser", "testtoken", nil)
	c.SetDebugLogging(false)
	c.state.Doc = true
	c.state.Ship.Cargo = cargo
	return c
}

// deposit_all / faction_deposit_all send every cargo line in ONE bulk request,
// at its current whole-unit quantity.
func TestDepositAllWith_OneBulkRequestForEveryCargoLine(t *testing.T) {
	c := dockedClientWithCargo(
		CargoItem{ItemID: "control_node", Quantity: 400},
		CargoItem{ItemID: "steel_plate", Quantity: 12},
		CargoItem{ItemID: "dust", Quantity: 0.4}, // under one unit: not sent
	)
	calls := 0
	var sent []StorageItem
	err := c.depositAllWith(context.Background(), "faction_deposit_all", "faction storage",
		func(_ context.Context, items []StorageItem) ([]serverapi.BulkStorageItemResult, error) {
			calls++
			sent = items
			out := make([]serverapi.BulkStorageItemResult, len(items))
			for i, it := range items {
				out[i] = serverapi.BulkStorageItemResult{ItemID: it.ItemID, Quantity: it.Quantity, Success: true}
			}
			return out, nil
		})
	if err != nil {
		t.Fatalf("depositAllWith: %v", err)
	}
	if calls != 1 {
		t.Errorf("bulk requests = %d, want 1", calls)
	}
	want := []StorageItem{{ItemID: "control_node", Quantity: 400}, {ItemID: "steel_plate", Quantity: 12}}
	if !slices.Equal(sent, want) {
		t.Errorf("sent %v, want %v", sent, want)
	}
}

func TestDepositAllWith_PerLineFailureIsReported(t *testing.T) {
	c := dockedClientWithCargo(CargoItem{ItemID: "a", Quantity: 1}, CargoItem{ItemID: "b", Quantity: 2})
	err := c.depositAllWith(context.Background(), "deposit_all", "storage",
		func(_ context.Context, items []StorageItem) ([]serverapi.BulkStorageItemResult, error) {
			return []serverapi.BulkStorageItemResult{
				{ItemID: "a", Quantity: 1, Success: true},
				{ItemID: "b", Quantity: 2, Success: false, Error: "storage_full"},
			}, nil
		})
	if err == nil || !strings.Contains(err.Error(), "1 out of 2") {
		t.Fatalf("err = %v, want a 1-out-of-2 failure", err)
	}
}

func TestDepositAllWith_EmptyCargoIsGoalReached(t *testing.T) {
	c := dockedClientWithCargo()
	err := c.depositAllWith(context.Background(), "deposit_all", "storage",
		func(context.Context, []StorageItem) ([]serverapi.BulkStorageItemResult, error) {
			t.Fatal("no request expected for an empty hold")
			return nil, nil
		})
	var gr *GoalReachedError
	if !errors.As(err, &gr) || gr.Code != "empty_cargo" {
		t.Fatalf("err = %v, want GoalReachedError empty_cargo", err)
	}
}

func TestParseBulkStorageResults_FlatAndWrapped(t *testing.T) {
	results := []any{
		map[string]any{"item_id": "iron_ore", "quantity": float64(50), "success": true},
		map[string]any{"item_id": "gold_ore", "quantity": float64(5), "success": false, "error": "not_found"},
	}
	flat := map[string]any{"action": "deposit_items", "requested": float64(2), "succeeded": float64(1), "failed": float64(1), "results": results}
	wrapped := map[string]any{"command": "deposit_items", "result": flat, "tick": float64(7)}
	for name, payload := range map[string]map[string]any{"flat": flat, "wrapped": wrapped} {
		got, err := parseBulkStorageResults("deposit_items", payload)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(got) != 2 || !got[0].Success || got[1].Success || got[1].Error != "not_found" || got[0].Quantity != 50 {
			t.Errorf("%s: got %+v", name, got)
		}
	}
}

func TestParseBulkStorageResults_SingleItemReplyIsAnError(t *testing.T) {
	_, err := parseBulkStorageResults("deposit_items", map[string]any{"action": "deposit_items", "item_id": "x", "quantity": float64(1)})
	if err == nil {
		t.Fatal("want an error for a reply without results")
	}
}

func TestBulkItemsRejected(t *testing.T) {
	rejected := errors.New("faction_deposit_all: invalid_payload: Unknown parameter(s): items. Valid parameters: item_id, quantity")
	if !bulkItemsRejected(rejected) {
		t.Error("server rejection of items[] not recognised")
	}
	if bulkItemsRejected(errors.New("not_docked: you must be docked")) {
		t.Error("an ordinary failure was treated as an items[] rejection")
	}
}

// The bulk form is its own "storage" action (verified live 12-18); items[] on
// deposit_items/withdraw_items is rejected by the WebSocket API.
func TestBulkStorageMessage_StorageActionWithItems(t *testing.T) {
	items := []StorageItem{{ItemID: "iron_ore", Quantity: 50}, {ItemID: "copper_ore", Quantity: 20}}
	cases := []struct {
		command, action string
		extra           map[string]any
	}{
		{"deposit_items", "deposit", map[string]any{"target": "faction"}},
		{"withdraw_items", "withdraw", nil},
	}
	for _, tc := range cases {
		msg, err := bulkStorageMessage(tc.command, items, tc.extra)
		if err != nil {
			t.Fatalf("%s: %v", tc.command, err)
		}
		if msg.Type != "storage" {
			t.Errorf("%s: type = %q, want storage", tc.command, msg.Type)
		}
		p := msg.Payload
		if p["action"] != tc.action {
			t.Errorf("%s: action = %v, want %s", tc.command, p["action"], tc.action)
		}
		if got, _ := p["items"].([]StorageItem); !slices.Equal(got, items) {
			t.Errorf("%s: items = %v", tc.command, p["items"])
		}
		for k, v := range tc.extra {
			if p[k] != v {
				t.Errorf("%s: %s = %v, want %v", tc.command, k, p[k], v)
			}
		}
	}
	if _, err := bulkStorageMessage("send_gift", items, nil); err == nil {
		t.Error("unsupported command accepted")
	}
	if _, err := bulkStorageMessage("deposit_items", nil, nil); err == nil {
		t.Error("empty item list accepted")
	}
}
