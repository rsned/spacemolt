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

// BulkStorageTransfer sends ONE deposit_items or withdraw_items (command)
// carrying an items array, so every line moves in a single action instead of
// one action per tick. extra holds the optional source/target selectors (for
// example target "faction", or a player name for a gift); nil means the
// defaults (deposit: cargo -> own storage; withdraw: own storage -> cargo).
//
// The reply reports each line separately. The returned error covers the whole
// request (rejected, timed out, unreadable reply); per-line failures come back
// as results with Success false. Bulk replies carry no top-level item_id, so
// the client's per-item cargo bookkeeping cannot follow them: a cargo refresh
// runs afterwards to keep state in step.
func (c *Client) BulkStorageTransfer(ctx context.Context, command string, items []StorageItem, extra map[string]any) ([]serverapi.BulkStorageItemResult, error) {
	if command != "deposit_items" && command != "withdraw_items" {
		return nil, fmt.Errorf("bulk storage transfer: unsupported command %q", command)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("%s: no items to transfer", command)
	}
	payload := map[string]any{"items": items}
	for k, v := range extra {
		payload[k] = v
	}
	msg := protocol.Message{
		Type:      command,
		Payload:   payload,
		Timestamp: time.Now().UnixMilli(),
	}
	h, err := c.Submit(ctx, msg, WithTimeout(SleepTick*3))
	if err != nil {
		return nil, err
	}
	resp, err := c.await(ctx, h)
	if err != nil {
		if bulkItemsRejected(err) {
			// The WebSocket API (12-18) rejects items[] with
			// "invalid_payload: Unknown parameter(s): items"; only the v2 HTTP
			// API documents it. Move the lines one call each instead.
			c.debugLogger.Printf("%s: items[] rejected (%v); falling back to one call per item", command, err)
			return c.storageTransferEach(ctx, command, items, extra), nil
		}
		return nil, err
	}
	if rerr := c.GetCargo(ctx); rerr != nil {
		c.debugLogger.Printf("%s: cargo refresh after bulk transfer failed: %v", command, rerr)
	}
	return parseBulkStorageResults(command, resp.Payload)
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

// bulkItemsRejected reports whether err is the server refusing the items[]
// parameter itself, as opposed to a failure of the transfer.
func bulkItemsRejected(err error) bool {
	msg := err.Error()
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
