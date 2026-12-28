package pnl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecordedReadings(t *testing.T) {
	dir := t.TempDir()
	write := func(station string, lines ...string) {
		t.Helper()
		d := filepath.Join(dir, station)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "events.jsonl"), []byte(strings.Join(lines, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	big := strings.Repeat("x", 2<<20) // a reply larger than any scanner line limit
	write("alpha",
		`{"observed_utc":"2026-11-08T22:21:52Z","agent_id":"c1","command":"faction_info","raw":{"id":"F1","is_member":true,"treasury":7454391,"charter":"`+big+`"}}`,
		`{"observed_utc":"2026-11-08T22:21:06Z","agent_id":"m0","command":"faction_deposit_credits","args":["2000000"],"raw":{"result":{"faction_credits":7458241}}}`,
		`{"observed_utc":"2026-11-09T00:00:00Z","agent_id":"c1","command":"faction_info","raw":{"id":"F9","is_member":false,"treasury":5}}`,
		`{"observed_utc":"2026-11-09T00:00:01Z","agent_id":"stranger","command":"faction_withdraw_credits","raw":{"result":{"faction_credits":1}}}`,
		`{"observed_utc":"2026-11-09T00:00:02Z","agent_id":"c1","command":"faction_info","raw":{"id":"F1","is_member":true}}`,
		`not json "faction_info"`,
		`{"observed_utc":"2026-11-09T00:00:03Z","agent_id":"c1","command":"get_status","raw":{"treasury":9}}`,
	)
	write("beta",
		`{"observed_utc":"2026-11-02T19:54:20Z","agent_id":"c1","command":"buy_ship_license","raw":{"result":{"faction_credits_left":1000171}}}`,
		`{"observed_utc":"2026-11-23T08:19:00Z","agent_id":"c1","command":"faction_withdraw_credits","raw":{"result":{"faction_credits":0}}}`,
	)

	got, err := RecordedReadings(dir, map[string]string{"c1": "F1", "m0": "F1"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Reading{
		{"F1", time.Date(2026, 11, 2, 19, 54, 20, 0, time.UTC), 1000171},
		{"F1", time.Date(2026, 11, 8, 22, 21, 6, 0, time.UTC), 7458241},
		{"F1", time.Date(2026, 11, 8, 22, 21, 52, 0, time.UTC), 7454391},
		{"F1", time.Date(2026, 11, 23, 8, 19, 0, 0, time.UTC), 0},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d readings %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("reading %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRecordedReadingsMissingDir(t *testing.T) {
	got, err := RecordedReadings(filepath.Join(t.TempDir(), "nope"), nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want no readings and no error", got, err)
	}
}
