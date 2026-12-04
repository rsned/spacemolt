package mbox

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/internal/protocol"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func TestMigration5AddsLocation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	_, err = s.Ingest(Message{
		ID: "loc-1", Channel: "local", SenderID: "p1", Sender: "A", Content: "hi",
		TimestampUTC: time.Now().UTC(), Source: "push", SystemID: "beid", POIID: "p1",
	})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}
	got, err := s.Get("loc-1")
	if err != nil || got == nil {
		t.Fatalf("Get: %v, %v", got, err)
	}
	if got.SystemID != "beid" || got.POIID != "p1" {
		t.Fatalf("location = %q/%q, want beid/p1", got.SystemID, got.POIID)
	}
	var v int
	if err := s.db.QueryRow("SELECT MAX(version) FROM schema_version").Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != 5 {
		t.Fatalf("schema_version max = %d, want 5", v)
	}
}

func TestSinceOrdersByIngestedAt(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	t0 := time.Now().UTC().Add(-time.Minute)
	for _, id := range []string{"a", "b", "c"} {
		if _, err = s.Ingest(Message{ID: id, Channel: "local", SenderID: "p", Sender: "P", Content: id, TimestampUTC: t0, Source: "push"}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	got, err := s.Since(t0, 10)
	if err != nil {
		t.Fatalf("Since: %v", err)
	}
	if len(got) != 3 || got[0].ID != "a" || got[1].ID != "b" || got[2].ID != "c" {
		t.Fatalf("Since(t0) = %v, want a,b,c", messageIDs(got))
	}
	got, err = s.Since(got[1].IngestedAt, 10)
	if err != nil {
		t.Fatalf("Since: %v", err)
	}
	if len(got) != 1 || got[0].ID != "c" {
		t.Fatalf("Since(second) = %v, want c", messageIDs(got))
	}
}

func messageIDs(ms []Message) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.ID
	}
	return out
}

func TestOpenReadOnlyRejectsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mbox.db")
	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = w.Close() }()
	if _, err = w.Ingest(Message{ID: "x", Channel: "local", SenderID: "p", Sender: "P", Content: "hi", TimestampUTC: time.Now().UTC(), Source: "push"}); err != nil {
		t.Fatal(err)
	}

	r, err := OpenReadOnly(path)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer func() { _ = r.Close() }()
	if _, err = r.Ingest(Message{ID: "y", Channel: "local", SenderID: "p", Sender: "P", Content: "no", TimestampUTC: time.Now().UTC(), Source: "push"}); err == nil {
		t.Fatal("Ingest on read-only store succeeded, want error")
	}
	got, err := r.Since(time.Time{}, 10)
	if err != nil {
		t.Fatalf("Since: %v", err)
	}
	if len(got) != 1 || got[0].ID != "x" {
		t.Fatalf("Since = %v, want [x]", messageIDs(got))
	}
}

func TestOpenReadOnlyRejectsOldSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mbox.db")
	w, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := w.db.Exec("DELETE FROM schema_version WHERE version = 5"); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	if _, err := OpenReadOnly(path); err == nil {
		t.Fatal("OpenReadOnly on schema v4 succeeded, want error")
	}
}

func TestDSNSetsBusyTimeout(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	var ms int
	if err := s.db.QueryRow("PRAGMA busy_timeout").Scan(&ms); err != nil {
		t.Fatal(err)
	}
	if ms != 5000 {
		t.Fatalf("busy_timeout = %d, want 5000", ms)
	}
}

func TestIngesterStampsLocation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	ing := NewIngester(s)
	ing.SetLocator(func() (string, string) { return "sys-a", "poi-b" })
	ing.HandlePush(serverapi.ChatMessage{
		ID: "loc-push", Channel: "local", SenderID: "p", Sender: "P", Content: "hi",
		TimestampUTC: time.Now().UTC().Format(time.RFC3339),
	})
	got, err := s.Get("loc-push")
	if err != nil || got == nil {
		t.Fatalf("Get: %v, %v", got, err)
	}
	if got.SystemID != "sys-a" || got.POIID != "poi-b" {
		t.Fatalf("location = %q/%q, want sys-a/poi-b", got.SystemID, got.POIID)
	}
}

// A backfill replays history from wherever it was said; the ship's current
// location says nothing about it, so backfilled rows carry no stamp.
func TestBackfillDoesNotStampLocation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ing := NewIngester(s)
	ing.SetLocator(func() (string, string) { return "sys-now", "poi-now" })
	ing.withSink = func(ctx context.Context, sink *protocol.Response) context.Context {
		return context.WithValue(ctx, testSinkKey{}, sink)
	}
	fc := &racingClient{page: []serverapi.ChatMessage{makeMsg("old-1", "local", time.Now().UTC().Add(-3*time.Hour))}}
	if _, err = ing.Backfill(context.Background(), fc, BackfillOptions{Channels: []string{"local"}, MaxPerChannel: 10}); err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	got, err := s.Get("old-1")
	if err != nil || got == nil {
		t.Fatalf("Get: %v, %v", got, err)
	}
	if got.SystemID != "" || got.POIID != "" || got.Source != "backfill" {
		t.Fatalf("backfilled row = %q/%q source %q, want no location and source backfill", got.SystemID, got.POIID, got.Source)
	}
}

func TestPolledHistoryNotStamped(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()
	ing := NewIngester(s)
	ing.SetLocator(func() (string, string) { return "sys-now", "poi-now" })
	ing.HandlePolled(serverapi.ChatMessage{ID: "polled-1", Channel: "system", SenderID: "p", Sender: "P", Content: "hi",
		TimestampUTC: time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)})
	got, err := s.Get("polled-1")
	if err != nil || got == nil {
		t.Fatalf("Get: %v, %v", got, err)
	}
	if got.SystemID != "" || got.POIID != "" {
		t.Fatalf("polled row stamped %q/%q", got.SystemID, got.POIID)
	}
}
