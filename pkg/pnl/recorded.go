package pnl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// Treasury readings older than the faction_profile capture survive only in the
// station record sets: play_as --record-dir appends every command and its raw
// reply to <dir>/<station>/events.jsonl. Three replies state the treasury:
// faction_info (the member's own faction), a credit deposit or withdrawal, and
// a ship licence bought from the treasury. A record's observed_utc is stamped
// after the reply, about three seconds after the server logs the event, so the
// balance already includes the movement that produced it.

// recordedEvent is the part of one events.jsonl line a reading needs.
type recordedEvent struct {
	ObservedUTC string `json:"observed_utc"`
	AgentID     string `json:"agent_id"`
	Command     string `json:"command"`
	Raw         struct {
		ID       string   `json:"id"`
		IsMember bool     `json:"is_member"`
		Treasury *float64 `json:"treasury"`
		Result   struct {
			FactionCredits     *float64 `json:"faction_credits"`
			FactionCreditsLeft *float64 `json:"faction_credits_left"`
		} `json:"result"`
	} `json:"raw"`
}

// recordedCommands are the commands whose replies carry a treasury balance;
// a line naming none of them is skipped without decoding.
var recordedCommands = [][]byte{
	[]byte(`"faction_info"`), []byte(`"faction_deposit_credits"`),
	[]byte(`"faction_withdraw_credits"`), []byte(`"buy_ship_license"`),
}

// RecordedReadings returns the treasury readings found in dir/*/events.jsonl,
// sorted by time. factionOf maps an agent id to its faction; a deposit,
// withdrawal or licence reply names no faction, so one from an agent it does
// not know is skipped. Lines that do not decode are skipped.
func RecordedReadings(dir string, factionOf map[string]string) ([]Reading, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*", "events.jsonl"))
	if err != nil {
		return nil, err
	}
	var rs []Reading
	for _, f := range files {
		got, err := recordedFile(f, factionOf)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f, err)
		}
		rs = append(rs, got...)
	}
	sort.SliceStable(rs, func(i, j int) bool { return rs[i].At.Before(rs[j].At) })
	return rs, nil
}

func recordedFile(path string, factionOf map[string]string) (rs []Reading, err error) {
	fh, err := os.Open(path) //nolint:gosec // operator-supplied record directory
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, fh.Close()) }()

	br := bufio.NewReaderSize(fh, 1<<20)
	for {
		line, rerr := br.ReadBytes('\n') // raw replies run to megabytes; no line limit
		if r, ok := recordedReading(line, factionOf); ok {
			rs = append(rs, r)
		}
		if errors.Is(rerr, io.EOF) {
			return rs, nil
		}
		if rerr != nil {
			return nil, rerr
		}
	}
}

func recordedReading(line []byte, factionOf map[string]string) (Reading, bool) {
	named := false
	for _, c := range recordedCommands {
		if bytes.Contains(line, c) {
			named = true
			break
		}
	}
	if !named {
		return Reading{}, false
	}
	var e recordedEvent
	if json.Unmarshal(line, &e) != nil {
		return Reading{}, false
	}
	at, err := parseEventTime(e.ObservedUTC)
	if err != nil {
		return Reading{}, false
	}
	switch e.Command {
	case "faction_info":
		// Another faction's profile is viewable too; only a member's view of
		// its own faction is a reading of that treasury.
		if e.Raw.Treasury == nil || e.Raw.ID == "" || !e.Raw.IsMember {
			return Reading{}, false
		}
		return Reading{FactionID: e.Raw.ID, At: at, Balance: *e.Raw.Treasury}, true
	case "faction_deposit_credits", "faction_withdraw_credits", "buy_ship_license":
		bal := e.Raw.Result.FactionCredits
		if bal == nil {
			bal = e.Raw.Result.FactionCreditsLeft
		}
		fac := factionOf[e.AgentID]
		if bal == nil || fac == "" {
			return Reading{}, false
		}
		return Reading{FactionID: fac, At: at, Balance: *bal}, true
	}
	return Reading{}, false
}

// addRecordedReadings stores the readings of the station record sets under dir.
func addRecordedReadings(ctx context.Context, st *Store, w World, dir string) error {
	factionOf := make(map[string]string, len(w.Actors))
	for _, a := range w.Actors {
		if a.AgentID != "" && a.FactionID != "" {
			factionOf[a.AgentID] = a.FactionID
		}
	}
	rs, err := RecordedReadings(dir, factionOf)
	if err != nil {
		return fmt.Errorf("recorded treasury readings: %w", err)
	}
	return st.AddReadings(ctx, rs)
}
