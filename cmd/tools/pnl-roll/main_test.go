package main

import (
	"testing"
	"time"
)

func TestNextRun(t *testing.T) {
	for _, tc := range []struct{ now, want string }{
		{"2026-12-28T00:00:00Z", "2026-12-28T03:00:00Z"},
		{"2026-12-28T03:00:00Z", "2026-12-29T03:00:00Z"},
		{"2026-12-28T02:59:59Z", "2026-12-28T03:00:00Z"},
		{"2026-12-31T23:00:00Z", "2027-01-01T03:00:00Z"},
		{"2026-12-28T00:10:00-08:00", "2026-12-29T03:00:00Z"}, // 08:10 UTC
	} {
		now, _ := time.Parse(time.RFC3339, tc.now)
		want, _ := time.Parse(time.RFC3339, tc.want)
		if got := nextRun(now); !got.Equal(want) {
			t.Errorf("nextRun(%s) = %s, want %s", tc.now, got, tc.want)
		}
	}
}
