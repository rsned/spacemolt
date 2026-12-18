package game

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rsned/spacemolt/internal/protocol"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// StorageItem is one {item_id, quantity} line of a bulk storage transfer.
type StorageItem struct {
	ItemID   string `json:"item_id"`
	Quantity int    `json:"quantity"`
}

// BulkStorageTransfer moves every line in ONE "storage" action (action
// "deposit" or "withdraw", plus an items array) instead of one action per tick.
// command names the per-item equivalent, deposit_items or withdraw_items, which
// the fallback uses. extra holds the optional selectors; nil means the
// defaults (deposit: cargo -> own storage; withdraw: own storage -> cargo).
//
// Selector meanings, verified live 12-18 (the v1 docs only mention the form):
//   - deposit: target "self" (default), "faction", a player name (a gift), or
//     station:<id>; source "cargo" (default) or "storage".
//   - withdraw: target is the storage to pull FROM, "self" (default) or
//     "faction"; items land in cargo. Setting source instead makes it a
//     storage-to-storage move: source "faction" with no target moves faction
//     storage into PERSONAL storage, not cargo.
//
// The reply reports each line separately. The returned error covers the whole
// request (rejected, timed out, unreadable reply); per-line failures come back
// as results with Success false. Bulk replies carry no top-level item_id, so
// the client's per-item cargo bookkeeping cannot follow them: a cargo refresh
// runs afterwards to keep state in step.
func (c *Client) BulkStorageTransfer(ctx context.Context, command string, items []StorageItem, extra map[string]any) ([]serverapi.BulkStorageItemResult, error) {
	msg, err := bulkStorageMessage(command, items, extra)
	if err != nil {
		return nil, err
	}
	h, err := c.Submit(ctx, msg, WithTimeout(SleepTick*3))
	if err != nil {
		return nil, err
	}
	resp, err := c.await(ctx, h)
	if err != nil {
		if bulkItemsRejected(err) {
			// Should the server ever stop accepting the bulk "storage" form,
			// move the lines one deposit_items/withdraw_items call each.
			c.debugLogger.Printf("%s: bulk storage rejected (%v); falling back to one call per item", command, err)
			return c.storageTransferEach(ctx, command, items, extra), nil
		}
		return nil, err
	}
	if rerr := c.GetCargo(ctx); rerr != nil {
		c.debugLogger.Printf("%s: cargo refresh after bulk transfer failed: %v", command, rerr)
	}
	return parseBulkStorageResults(command, resp.Payload)
}

// bulkStorageMessage builds the "storage" action carrying items for command
// (deposit_items or withdraw_items).
func bulkStorageMessage(command string, items []StorageItem, extra map[string]any) (protocol.Message, error) {
	var action string
	switch command {
	case "deposit_items":
		action = "deposit"
	case "withdraw_items":
		action = "withdraw"
	default:
		return protocol.Message{}, fmt.Errorf("bulk storage transfer: unsupported command %q", command)
	}
	if len(items) == 0 {
		return protocol.Message{}, fmt.Errorf("%s: no items to transfer", command)
	}
	payload := map[string]any{"items": items}
	for k, v := range extra {
		payload[k] = v
	}
	payload["action"] = action
	return protocol.Message{
		Type:      "storage",
		Payload:   payload,
		Timestamp: time.Now().UnixMilli(),
	}, nil
}

// parseBulkStorageResults reads the per-line results from a bulk storage
// reply, which arrives either flat or wrapped as an action_result
// {"command":...,"result":{...}}.
func parseBulkStorageResults(command string, payload map[string]any) ([]serverapi.BulkStorageItemResult, error) {
	body := payload
	if inner, ok := payload["result"].(map[string]any); ok {
		body = inner
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("%s: encode reply: %w", command, err)
	}
	var out serverapi.BulkStorageResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("%s: parse bulk reply: %w", command, err)
	}
	if out.Results == nil {
		return nil, fmt.Errorf("%s: bulk reply has no per-item results: %s", command, raw)
	}
	return out.Results, nil
}

// bulkItemsRejected reports whether err is the server refusing the bulk form
// itself (unknown command, or the items parameter), as opposed to a failure of
// the transfer.
func bulkItemsRejected(err error) bool {
	msg := err.Error()
	if strings.Contains(msg, "unknown_command") || strings.Contains(msg, "Unknown command") {
		return true
	}
	return strings.Contains(msg, "invalid_payload") && strings.Contains(msg, "items")
}

// storageTransferEach moves items one deposit_items/withdraw_items per line,
// a tick apart, and reports each line's outcome in the bulk result shape.
func (c *Client) storageTransferEach(ctx context.Context, command string, items []StorageItem, extra map[string]any) []serverapi.BulkStorageItemResult {
	out := make([]serverapi.BulkStorageItemResult, 0, len(items))
	for i, it := range items {
		if i > 0 {
			select {
			case <-ctx.Done():
				return out
			case <-time.After(SleepShort):
			}
		}
		payload := map[string]any{"item_id": it.ItemID, "quantity": it.Quantity}
		for k, v := range extra {
			payload[k] = v
		}
		var err error
		if command == "deposit_items" {
			err = c.DepositItemsPayload(ctx, payload)
		} else {
			err = c.WithdrawItemsPayload(ctx, payload)
		}
		r := serverapi.BulkStorageItemResult{ItemID: it.ItemID, Quantity: it.Quantity, Success: err == nil}
		if err != nil {
			r.Error = err.Error()
		}
		out = append(out, r)
	}
	if err := c.GetCargo(ctx); err != nil {
		c.debugLogger.Printf("%s: cargo refresh after per-item transfer failed: %v", command, err)
	}
	return out
}
