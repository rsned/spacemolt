package game

import (
	"context"
	"encoding/json"
	"fmt"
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
