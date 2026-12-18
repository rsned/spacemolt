package mbox

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
)

func noiseStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func chat(id, channel, sender string) serverapi.ChatMessage {
	return serverapi.ChatMessage{ID: id, Channel: channel, SenderID: "sid-" + sender, Sender: sender,
		Content: "x", TimestampUTC: time.Now().UTC().Format(time.RFC3339)}
}

func stored(t *testing.T, s *Store, id string) bool {
	t.Helper()
	m, err := s.Get(id)
	return err == nil && m != nil
}

// Customs scans and our own fleet's broadcasts on system/local are never
// stored (operator 12-18: 147k customs rows across 268 mailboxes). Private
// and faction mail from the same senders is always kept.
func TestIngestDropsCustomsAndOwnFleetBroadcasts(t *testing.T) {
	s := noiseStore(t)
	ing := NewIngester(s)
	ing.SetOwnSenders([]string{"marketbot_home"})

	cases := []struct {
		msg  serverapi.ChatMessage
		keep bool
	}{
		{chat("c1", "system", "[CUSTOMS] Federation Customs - Levy Tariff Line"), false},
		{chat("c2", "local", "[CUSTOMS] Pact Border - Rampart Watch"), false},
		{chat("o1", "system", "marketbot_home"), false},
		{chat("o2", "local", "marketbot_home"), false},
		{chat("p1", "private", "[CUSTOMS] Federation Customs - Levy Tariff Line"), true},
		{chat("p2", "private", "marketbot_home"), true},
		{chat("f1", "faction", "marketbot_home"), true},
		{chat("u1", "system", "Unknown source"), true},
		{chat("x1", "system", "Scotty"), true},
		{chat("x2", "system", "[POLICE] Rim Ranger I - Starfall Salvage Station"), true},
	}
	for _, c := range cases {
		ing.HandlePush(c.msg)
	}
	for _, c := range cases {
		if got := stored(t, s, c.msg.ID); got != c.keep {
			t.Errorf("%s %s/%q stored=%v, want %v", c.msg.ID, c.msg.Channel, c.msg.Sender, got, c.keep)
		}
	}
}

// Backfilled history goes through the same filter.
func TestBackfillDropsCustoms(t *testing.T) {
	s := noiseStore(t)
	ing := NewIngester(s)
	ing.SetOwnSenders([]string{"marketbot_home"})
	fc := newFakeClient()
	fc.addPage("system", []serverapi.ChatMessage{
		chat("b1", "system", "[CUSTOMS] Collective Transit - Eastern Aperture"),
		chat("b2", "system", "marketbot_home"),
		chat("b3", "system", "Unknown source"),
	})
	if _, err := ing.Backfill(context.Background(), fc, BackfillOptions{Channels: []string{"system"}, MaxPerChannel: 10}); err != nil {
		t.Fatal(err)
	}
	if stored(t, s, "b1") || stored(t, s, "b2") || !stored(t, s, "b3") {
		t.Fatalf("stored b1=%v b2=%v b3=%v, want false false true", stored(t, s, "b1"), stored(t, s, "b2"), stored(t, s, "b3"))
	}
}

// FleetUsernames reads every agent's in-game username.
func TestFleetUsernames(t *testing.T) {
	dir := t.TempDir()
	for agent, body := range map[string]string{
		"marketbot_home": `{"username":"marketbot_home","password":"p"}`,
		"trucker-117":    `{"username":"u_mother_trucker_117"}`,
		"broken":         `not json`,
	} {
		if err := os.MkdirAll(filepath.Join(dir, agent), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, agent, "credentials.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]bool{}
	for _, n := range FleetUsernames(dir) {
		got[n] = true
	}
	if len(got) != 2 || !got["marketbot_home"] || !got["u_mother_trucker_117"] {
		t.Fatalf("FleetUsernames = %v", got)
	}
}

// A page of nothing but customs chatter must not end the crawl: the older
// page behind it is still reached.
func TestBackfillCrawlsPastAllNoisePage(t *testing.T) {
	s := noiseStore(t)
	ing := NewIngester(s)
	now := time.Now().UTC()
	at := func(m serverapi.ChatMessage, ago time.Duration) serverapi.ChatMessage {
		m.TimestampUTC = now.Add(-ago).Format(time.RFC3339)
		return m
	}
	fc := newFakeClient()
	fc.addPage("system", []serverapi.ChatMessage{
		at(chat("n1", "system", "[CUSTOMS] A"), time.Minute),
		at(chat("n2", "system", "[CUSTOMS] B"), 2*time.Minute),
	})
	fc.addPage("system", []serverapi.ChatMessage{at(chat("keep", "system", "Unknown source"), time.Hour)})
	if _, err := ing.Backfill(context.Background(), fc, BackfillOptions{Channels: []string{"system"}, MaxPerChannel: 10}); err != nil {
		t.Fatal(err)
	}
	if !stored(t, s, "keep") || stored(t, s, "n1") {
		t.Fatalf("keep=%v n1=%v, want true false", stored(t, s, "keep"), stored(t, s, "n1"))
	}
}
