package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/rsned/spacemolt/pkg/game"
	"github.com/rsned/spacemolt/pkg/game/serverapi"
	"github.com/rsned/spacemolt/pkg/knowledge"
)

// recordWreckSightings writes every wreck in the last get_wrecks reply to the
// KB's wreck_sightings table, the list the tow worker reads. It mirrors the
// hunt worker's huntRecordWrecks: a carcass with nothing left on it is marked
// taken, everything else is open. Returns the number of wrecks written. Never
// fails the caller: a problem is printed and the reply is left unrecorded.
func recordWreckSightings(ctx context.Context, client game.GameClient, kb knowledge.Base, agentID string, out io.Writer) int {
	store, ok := kb.(knowledge.WreckSightingStore)
	if !ok || client == nil {
		return 0
	}
	raw := client.GetRawJSON("wrecks")
	if len(raw) == 0 {
		return 0
	}
	var resp serverapi.GetWrecksResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		fmt.Fprintf(out, "  (wrecks not parsed for wreck sightings: %v)\n", err) //nolint:errcheck
		return 0
	}
	if len(resp.Wrecks) == 0 {
		return 0
	}
	systemID, poiID, tick := "", "", int64(0)
	if st := client.GetState(); st != nil {
		systemID, poiID, tick = st.System.ID, st.CurrentPOI, st.CurrentTick
	}
	now := time.Now()
	rows := make([]knowledge.WreckSighting, 0, len(resp.Wrecks))
	for _, w := range resp.Wrecks {
		row := knowledge.WreckSightingFromAPI(w, agentID, tick, now)
		// get_wrecks lists the wrecks where the ship is, so the ship's own
		// position stands in for a field the server left blank.
		if row.SystemID == "" {
			row.SystemID = systemID
		}
		if row.POIID == "" {
			row.POIID = poiID
		}
		if len(w.Cargo) == 0 && w.Type == wreckTypeCreature {
			row.Status = "taken"
		}
		rows = append(rows, row)
	}
	if err := store.UpsertWreckSightings(ctx, rows); err != nil {
		fmt.Fprintf(out, "  (wreck sightings not recorded: %v)\n", err) //nolint:errcheck
		return 0
	}
	return len(rows)
}

// markEmptiedWreckTaken marks a wreck loot_all has just emptied as taken, so
// the tow list does not send anyone after it. A ship wreck stays open: its
// hull and modules are still worth a tow.
func markEmptiedWreckTaken(ctx context.Context, kb knowledge.Base, resp serverapi.GetWrecksResponse, wreckID string, out io.Writer) {
	store, ok := kb.(knowledge.WreckSightingStore)
	if !ok {
		return
	}
	for _, w := range resp.Wrecks {
		if w.ID != wreckID {
			continue
		}
		if w.Type == wreckTypeShip {
			return
		}
		if err := store.MarkWreckSighting(ctx, wreckID, "taken"); err != nil {
			fmt.Fprintf(out, "  (wreck %s not marked taken: %v)\n", wreckID, err) //nolint:errcheck
		}
		return
	}
}
