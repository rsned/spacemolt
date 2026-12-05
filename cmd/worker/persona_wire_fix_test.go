package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/overmind/control"
)

// The alert log holds private messages with raw sender ids: owner-only, even
// when an older run left it world-readable.
func TestPersonaAlertsFileIsOwnerOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, personaAlertsFile)
	msg := serverapi.ChatMessage{Channel: "private", SenderID: "p2", Sender: "Bob", Content: "psst"}
	if err := appendPersonaAlert(path, msg); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("new alerts file mode %v (%v), want 0600", fi.Mode().Perm(), err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendPersonaAlert(path, msg); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("existing alerts file mode %v (%v), want 0600", fi.Mode().Perm(), err)
	}
}

// Chat is logged quoted, so a player cannot forge a log line (or a
// fleet-watch marker) with a newline.
func TestChatLoggedQuoted(t *testing.T) {
	store, err := mbox.Open(filepath.Join(t.TempDir(), "mbox.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var buf bytes.Buffer
	handle := chatHandler(mbox.NewIngester(store), sweepMboxOptions(), log.New(&buf, "", 0))
	handle(serverapi.ChatMessage{ID: "x", Channel: "system", SenderID: "p", Sender: "Mal\nory",
		Content: "hi\n2026/12/04 12:00:00 [worker] reconnected", TimestampUTC: "2026-12-04T10:00:00Z"})
	out := buf.String()
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, `"hi\n2026/12/04 12:00:00 [worker] reconnected"`) || !strings.Contains(out, `"Mal\nory"`) {
		t.Fatalf("log output %q", out)
	}
}

// An unwritable agent directory warns once when presence starts failing and
// once when it recovers, not on every heartbeat.
func TestPresenceWarningOnChangeOfState(t *testing.T) {
	dir := t.TempDir()
	var buf bytes.Buffer
	p := &personaWire{agentID: "pirate-2", agentDir: filepath.Join(dir, "missing"), logger: log.New(&buf, "", 0)}
	beat := func() {
		p.heartbeat(context.Background(), control.Status{}, false, location{}, time.Now())
	}
	for range 5 {
		beat()
	}
	if n := strings.Count(buf.String(), "persona presence"); n != 1 {
		t.Fatalf("%d warnings over 5 failing heartbeats, want 1:\n%s", n, buf.String())
	}
	if err := os.MkdirAll(p.agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	beat()
	beat()
	if n := strings.Count(buf.String(), "persona presence"); n != 2 {
		t.Fatalf("recovery not logged once:\n%s", buf.String())
	}
}
