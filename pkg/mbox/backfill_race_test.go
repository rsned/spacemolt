package mbox

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/internal/protocol"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

// testSinkKey carries the reply sink through the fake client's context, in
// place of game.WithResultSink's unexported key.
type testSinkKey struct{}

// racingClient answers get_chat_history like game.Client does: the reply
// goes to the caller's sink (matched by request id), and the shared _last
// slot is then clobbered by another command's reply that landed before
// Backfill read it.
type racingClient struct {
	page []serverapi.ChatMessage
	sent bool
	last []byte
}

func (c *racingClient) GetChatHistory(ctx context.Context, channel string, _ map[string]any) error {
	msgs := []serverapi.ChatMessage{}
	if !c.sent {
		msgs, c.sent = c.page, true
	}
	payload := map[string]any{"action": "get_chat_history", "channel": channel, "messages": msgs}
	if sink, ok := ctx.Value(testSinkKey{}).(*protocol.Response); ok {
		*sink = protocol.Response{Type: "ok", Payload: payload}
	}
	// A concurrent role command's reply overwrites _last.
	c.last, _ = json.Marshal(map[string]any{"action": "mine", "quantity": 3})
	return nil
}

func (c *racingClient) GetRawJSON(string) []byte { return c.last }

// A role command replying between the history reply and Backfill's read must
// not cost the page: Backfill reads its own request's reply, not _last.
func TestBackfillReadsOwnReplyNotLast(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ing := NewIngester(s)
	ing.withSink = func(ctx context.Context, sink *protocol.Response) context.Context {
		return context.WithValue(ctx, testSinkKey{}, sink)
	}

	base := time.Now().UTC().Truncate(time.Second)
	fc := &racingClient{}
	for i := range 5 {
		fc.page = append(fc.page, makeMsg(fmt.Sprintf("r-%d", i), "local", base.Add(-time.Duration(i)*time.Minute)))
	}
	rep, err := ing.Backfill(context.Background(), fc, BackfillOptions{Channels: []string{"local"}, MaxPerChannel: 100})
	if err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	if got := rep.Channels["local"].Fetched; got != 5 {
		t.Errorf("Fetched = %d, want 5 (page lost to a clobbered _last)", got)
	}
}
