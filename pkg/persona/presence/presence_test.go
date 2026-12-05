package presence

import (
	"sync"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/overmind/control"
)

func TestWriteReadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := Presence{
		AgentID:      "pirate-2",
		PID:          1234,
		WrittenAt:    time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
		Commit:       "abc123",
		Dirty:        true,
		Paused:       true,
		Capabilities: []string{CapChatIngest},
		Status:       control.Status{System: "sol", Docked: true, Hull: 90},
	}
	if err := Write(dir, want); err != nil {
		t.Fatalf("Write: %v", err)
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if !got.WrittenAt.Equal(want.WrittenAt) {
		t.Errorf("WrittenAt = %v, want %v", got.WrittenAt, want.WrittenAt)
	}
	got.WrittenAt = want.WrittenAt
	if got.AgentID != want.AgentID || got.PID != want.PID || got.Commit != want.Commit ||
		got.Dirty != want.Dirty || got.Paused != want.Paused ||
		len(got.Capabilities) != 1 || got.Capabilities[0] != CapChatIngest ||
		got.Status.System != "sol" || !got.Status.Docked || got.Status.Hull != 90 {
		t.Fatalf("round trip mismatch: got %+v want %+v", got, want)
	}
}

func TestReadMissing(t *testing.T) {
	if _, err := Read(t.TempDir()); err == nil {
		t.Fatal("expected error reading missing presence file")
	}
}

func TestWriteIsAtomic(t *testing.T) {
	dir := t.TempDir()
	if err := Write(dir, Presence{AgentID: "a", PID: 1}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	errs := make(chan error, 1000)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			select {
			case <-stop:
				return
			default:
			}
			if _, err := Read(dir); err != nil {
				select {
				case errs <- err:
				default:
				}
			}
		}
	}()
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p := Presence{AgentID: "a", PID: i, Capabilities: []string{CapChatIngest, "x", "y", "z"}}
			if err := Write(dir, p); err != nil {
				select {
				case errs <- err:
				default:
				}
			}
		}()
	}
	wg.Wait()
	close(stop)
	<-readerDone
	close(errs)
	for err := range errs {
		t.Errorf("concurrent op failed: %v", err)
	}
}
