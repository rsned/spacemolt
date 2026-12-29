package pnl

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"time"
)

const dayLayout = "2006-01-02"

// trailingDays is how many days before the last rolled day are redone on an
// incremental roll at least, so events logged late still land in the ledger.
const trailingDays = 2

// freezeLag is how long after a week ends it is frozen (FreezeDue).
const freezeLag = 48 * time.Hour

// fleetOther is the fleet of an agent missing from RollOptions.FleetOf.
const fleetOther = "other"

// isPlayerBaseID reports whether id looks like a player-built base: 32
// lowercase hex characters. Our agents also build public facilities at empire
// stations (word ids such as voss_redoubt_station), which are not ours.
func isPlayerBaseID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// RollOptions configures LoadWorld and Roll.
type RollOptions struct {
	FleetOf     map[string]string // agent id -> fleet, from balances.FleetsFromDir
	OwnStations map[string]string // config override, merged over the derived map
	// StationRecords is the directory of station record sets
	// (<dir>/<station>/events.jsonl) read for past treasury readings; "" skips.
	StationRecords string
	Now            time.Time
}

// RollResult reports what a roll did. From and To are the first and last day
// rolled ("" when nothing was rolled).
type RollResult struct {
	Days         int
	From, To     string
	Unclassified int
}

// LoadWorld builds the Classify context from the assets database.
func LoadWorld(ctx context.Context, assets *sql.DB, opt RollOptions) (World, error) {
	w := World{Actors: map[string]Actor{}, ByUsername: map[string]string{}, OwnStations: map[string]string{}}
	addActor := func(pid, agentID, faction string) {
		if agentID == "" {
			agentID = pid
		}
		fleet, ok := opt.FleetOf[agentID]
		if !ok || fleet == "" {
			fleet = fleetOther
		}
		w.Actors[pid] = Actor{PlayerID: pid, AgentID: agentID, FactionID: faction, Fleet: fleet}
	}
	addName := func(name, pid string) {
		if name != "" {
			w.ByUsername[name] = pid
		}
	}

	if err := queryEach(ctx, assets, `SELECT a.player_id, a.agent_id, a.username,
  COALESCE(p.username, ''), COALESCE(p.faction_id, '')
FROM agents a LEFT JOIN agent_profile p ON p.player_id = a.player_id`, func(r *sql.Rows) error {
		var pid, agentID, name, profName, faction string
		if err := r.Scan(&pid, &agentID, &name, &profName, &faction); err != nil {
			return err
		}
		addActor(pid, agentID, faction)
		addName(name, pid)
		addName(profName, pid)
		return nil
	}); err != nil {
		return w, fmt.Errorf("load agents: %w", err)
	}

	if err := queryEach(ctx, assets, `SELECT player_id, username, faction_id FROM agent_profile
WHERE player_id NOT IN (SELECT player_id FROM agents)`, func(r *sql.Rows) error {
		var pid, name, faction string
		if err := r.Scan(&pid, &name, &faction); err != nil {
			return err
		}
		addActor(pid, "", faction)
		addName(name, pid)
		return nil
	}); err != nil {
		return w, fmt.Errorf("load agent profiles: %w", err)
	}

	players, err := eventPlayers(ctx, assets, "", "")
	if err != nil {
		return w, fmt.Errorf("load event players: %w", err)
	}
	for _, pid := range players {
		if _, ok := w.Actors[pid]; !ok {
			addActor(pid, "", "")
		}
	}

	if err := queryEach(ctx, assets, `SELECT player_id, data_json FROM action_log_events
WHERE event_type IN ('faction.facility_built', 'faction.facility_upgraded') ORDER BY created_at`, func(r *sql.Rows) error {
		var pid, dataJSON string
		if err := r.Scan(&pid, &dataJSON); err != nil {
			return err
		}
		data, _ := decodeData(dataJSON) // a malformed event names no station
		if base, faction := data["base_id"], w.Actors[pid].FactionID; isPlayerBaseID(base) && faction != "" {
			w.OwnStations[base] = faction
		}
		return nil
	}); err != nil {
		return w, fmt.Errorf("load own stations: %w", err)
	}
	for base, faction := range opt.OwnStations {
		w.OwnStations[base] = faction
	}
	return w, nil
}

// Roll classifies the action log into the ledger, one UTC day at a time,
// through yesterday. The first run (or a RulesVersion change) rolls from the
// earliest event; later runs redo the days from trailingFrom.
func Roll(ctx context.Context, assets *sql.DB, st *Store, opt RollOptions) (RollResult, error) {
	var res RollResult
	if opt.Now.IsZero() {
		opt.Now = time.Now()
	}
	today := opt.Now.UTC().Truncate(24 * time.Hour)
	to := today.AddDate(0, 0, -1).Format(dayLayout)

	state, err := st.State(ctx)
	if err != nil {
		return res, err
	}
	w, err := LoadWorld(ctx, assets, opt)
	if err != nil {
		return res, err
	}

	// A faction log still being walked back from the present gains rows on
	// days already rolled, so any growth while one is behind redoes the lot.
	logRows, behind, err := factionLogProgress(ctx, assets)
	if err != nil {
		return res, err
	}
	backfilled := behind && logRows != state.FactionLogRows

	from := "" // full range: start at the earliest event
	if state.LastDay != "" && state.RulesVersion == RulesVersion && !backfilled {
		if _, err := time.Parse(dayLayout, state.LastDay); err != nil {
			return res, fmt.Errorf("roll state last_day %q: %w", state.LastDay, err)
		}
		from = trailingFrom(state.LastDay, opt.Now)
	}

	if from == "" || from <= to {
		if err := rollRange(ctx, assets, st, w, from, to, &res); err != nil {
			return res, err
		}
	}
	if err := rollTrades(ctx, assets, st, w, to); err != nil {
		return res, err
	}
	if err := addReadings(ctx, assets, st); err != nil {
		return res, err
	}
	if opt.StationRecords != "" {
		if err := addRecordedReadings(ctx, st, w, opt.StationRecords); err != nil {
			return res, err
		}
	}
	lastDay := state.LastDay
	if res.To != "" {
		lastDay = res.To
	}
	if err := st.SetState(ctx, State{LastDay: lastDay, RulesVersion: RulesVersion, FirstRun: opt.Now, FactionLogRows: logRows}); err != nil {
		return res, err
	}
	return res, nil
}

// trailingFrom is the first day an incremental roll redoes: lastDay less
// trailingDays, or the Monday of the oldest week not yet due to freeze at now
// if that is earlier, so an event logged up to about nine days late still
// lands before its week is frozen.
func trailingFrom(lastDay string, now time.Time) string {
	last, err := time.Parse(dayLayout, lastDay)
	if err != nil {
		return lastDay
	}
	from := last.AddDate(0, 0, -trailingDays)
	// A week is due at its Monday + 7 days + freezeLag; the oldest week not
	// yet due starts the Monday after the week holding now - 7d - freezeLag.
	if open := WeekStart(now.Add(-7*24*time.Hour-freezeLag)).AddDate(0, 0, 7); open.Before(from) {
		from = open
	}
	return from.Format(dayLayout)
}

// rawEvent is one action-log row as read.
type rawEvent struct {
	pid, typ, createdAt, dataJSON string
	id                            int64
}

// eachEvent calls fn for every event with created_at in [from, upper), in
// (created_at, player_id, event_id) order. A full roll (from "") reads the
// log in one ordered scan. An incremental roll reads each player's events in
// the range through idx_action_log_events_player and merges them, so it never
// scans the whole table.
func eachEvent(ctx context.Context, assets *sql.DB, from, upper string, fn func(rawEvent) error) error {
	if from == "" {
		rows, err := assets.QueryContext(ctx, `SELECT player_id, event_type, created_at, data_json, event_id FROM action_log_events
WHERE created_at >= ? AND created_at < ? ORDER BY created_at, player_id, event_id`, from, upper)
		if err != nil {
			return fmt.Errorf("read action log: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var e rawEvent
			if err := rows.Scan(&e.pid, &e.typ, &e.createdAt, &e.dataJSON, &e.id); err != nil {
				return err
			}
			if err := fn(e); err != nil {
				return err
			}
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read action log: %w", err)
		}
		return nil
	}
	players, err := eventPlayers(ctx, assets, from, upper)
	if err != nil {
		return fmt.Errorf("read action log players: %w", err)
	}
	var evs []rawEvent
	for _, pid := range players {
		if err := playerEvents(ctx, assets, pid, from, upper, func(e rawEvent) { evs = append(evs, e) }); err != nil {
			return fmt.Errorf("read action log of %s: %w", pid, err)
		}
	}
	slices.SortFunc(evs, func(a, b rawEvent) int {
		return cmp.Or(cmp.Compare(a.createdAt, b.createdAt), cmp.Compare(a.pid, b.pid), cmp.Compare(a.id, b.id))
	})
	for _, e := range evs {
		if err := fn(e); err != nil {
			return err
		}
	}
	return nil
}

// playerEvents reads one player's events with created_at in [from, upper).
func playerEvents(ctx context.Context, assets *sql.DB, pid, from, upper string, fn func(rawEvent)) error {
	rows, err := assets.QueryContext(ctx, `SELECT player_id, event_type, created_at, data_json, event_id FROM action_log_events
WHERE player_id = ? AND created_at >= ? AND created_at < ?`, pid, from, upper)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e rawEvent
		if err := rows.Scan(&e.pid, &e.typ, &e.createdAt, &e.dataJSON, &e.id); err != nil {
			return err
		}
		fn(e)
	}
	return rows.Err()
}

// eventPlayers returns the players with events with created_at in
// [from, upper) (every player with events when upper is ""). It hops from one
// player to the next through idx_action_log_events_player and probes each
// one's range there, so it reads one index entry per player, not the table.
func eventPlayers(ctx context.Context, assets *sql.DB, from, upper string) ([]string, error) {
	var out []string
	err := queryEach(ctx, assets, `WITH RECURSIVE p(id) AS (
  SELECT MIN(player_id) FROM action_log_events
  UNION ALL
  SELECT (SELECT MIN(player_id) FROM action_log_events WHERE player_id > p.id) FROM p WHERE p.id IS NOT NULL)
SELECT id FROM p WHERE id IS NOT NULL AND (? = '' OR EXISTS (SELECT 1 FROM action_log_events e
  WHERE e.player_id = p.id AND e.created_at >= ? AND e.created_at < ?))`, func(r *sql.Rows) error {
		var pid string
		if err := r.Scan(&pid); err != nil {
			return err
		}
		out = append(out, pid)
		return nil
	}, upper, from, upper)
	return out, err
}

// rollRange reads every event from from ("" = the beginning) through to in
// (created_at, player_id, event_id) order (eachEvent), and replaces each day
// in the store as soon as its last event has been read. Days without events
// are replaced with nothing.
func rollRange(ctx context.Context, assets *sql.DB, st *Store, w World, from, to string, res *RollResult) error {
	end, err := time.Parse(dayLayout, to)
	if err != nil {
		return err
	}
	upper := end.AddDate(0, 0, 1).Format(dayLayout)
	closing, first, err := closingBalances(ctx, assets, from, to)
	if err != nil {
		return err
	}

	factionDays, err := factionEntries(ctx, assets, w, from, upper)
	if err != nil {
		return err
	}

	var acc *dayAcc
	newAcc := func(day string) *dayAcc {
		a := newDayAcc(day, w)
		a.cash = closing[day]
		a.faction = factionDays[day]
		return a
	}
	// advance flushes days until acc is the accumulator for day.
	advance := func(day string) error {
		for acc != nil && acc.day < day {
			if err := acc.flush(ctx, st, res); err != nil {
				return err
			}
			next, _ := time.Parse(dayLayout, acc.day)
			acc = newAcc(next.AddDate(0, 0, 1).Format(dayLayout))
		}
		if acc == nil {
			acc = newAcc(day)
		}
		return nil
	}
	if from != "" {
		if err := advance(from); err != nil {
			return err
		}
	}
	if err := eachEvent(ctx, assets, from, upper, func(e rawEvent) error {
		at, placed := eventTime(e.createdAt)
		day := at.Format(dayLayout)
		if !placed || day > to || (acc != nil && day < acc.day) {
			return nil
		}
		data, err := decodeData(e.dataJSON)
		if err != nil {
			data = map[string]string{}
		}
		if acc == nil && first != "" && first < day {
			// A full roll starts at the earliest closing balance when that comes first.
			if err := advance(first); err != nil {
				return err
			}
		}
		if err := advance(day); err != nil {
			return err
		}
		acc.add(Event{PlayerID: e.pid, Type: e.typ, At: at, Data: data}, res)
		return nil
	}); err != nil {
		return err
	}
	if acc == nil {
		return nil // full range with no events
	}
	if err := advance(to); err != nil {
		return err
	}
	return acc.flush(ctx, st, res)
}

// closingBalances reads the session.daily_balance readings that close the
// days from ("" = the beginning) through to: player id -> balance, by day. A
// reading dated D is logged at the start of D, after the whole of D-1, so it
// is D-1's closing balance; to's closing is read from the day after to. The
// latest reading of a date wins. first is the earliest day found.
func closingBalances(ctx context.Context, assets *sql.DB, from, to string) (map[string]map[string]cashReading, string, error) {
	end, err := time.Parse(dayLayout, to)
	if err != nil {
		return nil, "", err
	}
	out := map[string]map[string]cashReading{}
	first := ""
	rows, err := assets.QueryContext(ctx, `SELECT player_id, created_at, data_json FROM action_log_events
WHERE event_type = 'session.daily_balance' AND created_at >= ? AND created_at < ?`,
		from, end.AddDate(0, 0, 2).Format(dayLayout))
	if err != nil {
		return nil, "", fmt.Errorf("read daily balances: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var pid, createdAt, dataJSON string
		if err := rows.Scan(&pid, &createdAt, &dataJSON); err != nil {
			return nil, "", err
		}
		at, terr := parseEventTime(createdAt)
		data, derr := decodeData(dataJSON)
		date, perr := time.Parse(dayLayout, data["date"])
		bal, berr := strconv.ParseFloat(data["balance"], 64)
		if terr != nil || derr != nil || perr != nil || berr != nil {
			continue // a reading without a time, date or balance closes no day
		}
		day := date.AddDate(0, 0, -1).Format(dayLayout)
		if day < from || day > to {
			continue
		}
		m := out[day]
		if m == nil {
			m = map[string]cashReading{}
			out[day] = m
		}
		if prev, ok := m[pid]; !ok || !at.Before(prev.at) {
			m[pid] = cashReading{at: at, balance: bal}
		}
		if first == "" || day < first {
			first = day
		}
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("read daily balances: %w", err)
	}
	return out, first, nil
}

// eventTime parses an event's created_at; ok is false for an unparseable
// timestamp, which cannot be placed on a day.
func eventTime(s string) (at time.Time, ok bool) {
	at, err := parseEventTime(s)
	return at, err == nil
}

func parseEventTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse("2006-01-02 15:04:05", s)
	}
	return t.UTC(), err
}

type rowKey struct{ player, account, bucket, counterparty, cpFaction, faction string }

type prodKey struct{ player, kind, item string }

type cashReading struct {
	at      time.Time
	balance float64
}

// dayAcc aggregates one day's events.
type dayAcc struct {
	day      string
	w        World
	rows     map[rowKey]*Row
	prod     map[prodKey]*ProdRow
	treasury []TreasuryEvent
	cash     map[string]cashReading // the day's closing balances, from closingBalances
	taxSeen  map[string]bool        // SalesTaxOrderKey values already booked
	costs    map[string][]*payment  // station payments by player, for pairing with mirrors
	mirrors  []Event                // faction.station_revenue events, booked at flush unless paired
	fills    []Event                // exchange fills in log order, booked at flush (settleFills)
	faction  []factionEntry         // the day's faction-log entries, booked at flush
}

// payment is a station payment that can absorb one faction.station_revenue
// record of the same money.
type payment struct {
	at     time.Time
	amount float64
	used   bool
}

func newDayAcc(day string, w World) *dayAcc {
	return &dayAcc{day: day, w: w, rows: map[rowKey]*Row{}, prod: map[prodKey]*ProdRow{},
		taxSeen: map[string]bool{}, costs: map[string][]*payment{}}
}

func (d *dayAcc) actor(pid string) Actor {
	if a, ok := d.w.Actors[pid]; ok {
		return a
	}
	return Actor{PlayerID: pid, AgentID: pid, Fleet: fleetOther}
}

func (d *dayAcc) add(ev Event, res *RollResult) {
	if _, _, ok := ExchangeFillKey(ev); ok {
		d.fills = append(d.fills, ev)
		return
	}
	if d.notePayment(ev) {
		return
	}
	d.book(ev, "", res)
}

// settleFills pairs the day's exchange fills between two of our agents and
// books every fill in log order. Within one ExchangeFillKey, each seller fill
// in log order takes the first unused buyer fill of another player; both
// players must be in the World. Paired legs book as internal
// (MarkInternalFill) with the other agent's faction; an unpaired fill stays
// external. Pairing never crosses midnight, so a day's rows depend on that
// day alone.
func (d *dayAcc) settleFills(res *RollResult) {
	other := make([]string, len(d.fills)) // the other leg's player, by index
	buyers := map[string][]int{}
	for i, ev := range d.fills {
		if key, seller, _ := ExchangeFillKey(ev); !seller {
			buyers[key] = append(buyers[key], i)
		}
	}
	for i, ev := range d.fills {
		key, seller, _ := ExchangeFillKey(ev)
		if _, ours := d.w.Actors[ev.PlayerID]; !seller || !ours {
			continue
		}
		for _, j := range buyers[key] {
			bp := d.fills[j].PlayerID
			if _, ours := d.w.Actors[bp]; other[j] == "" && bp != ev.PlayerID && ours {
				other[i], other[j] = bp, ev.PlayerID
				break
			}
		}
	}
	for i, ev := range d.fills {
		d.book(ev, other[i], res)
	}
	d.fills = nil
}

// notePayment records a station payment for pairing (it is still booked) or
// holds a station_revenue record; it returns true for the held record.
func (d *dayAcc) notePayment(ev Event) bool {
	amount, mirror, ok := StationPayment(ev)
	switch {
	case !ok:
		return false
	case mirror:
		d.mirrors = append(d.mirrors, ev)
		return true
	}
	d.costs[ev.PlayerID] = append(d.costs[ev.PlayerID], &payment{at: ev.At, amount: amount})
	return false
}

// settleMirrors pairs the day's station_revenue records with its station
// payments, per player and in time order: each record takes the earliest
// unused payment of an equal amount within one second of it, and a record
// left without one is booked as the payment itself. Payments are always
// booked. Pairing never crosses midnight, so a day's rows depend on that day
// alone; a record and its payment on either side of midnight are both booked
// (rare, and tens of credits).
func (d *dayAcc) settleMirrors(res *RollResult) {
	sort.SliceStable(d.mirrors, func(i, j int) bool { return d.mirrors[i].At.Before(d.mirrors[j].At) })
	for _, ps := range d.costs {
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].at.Before(ps[j].at) })
	}
	for _, ev := range d.mirrors {
		if !d.pair(ev) {
			d.book(ev, "", res)
		}
	}
	d.mirrors = nil
}

// pair marks the earliest unused payment of ev's player with ev's amount
// within one second of ev, and reports whether there was one.
func (d *dayAcc) pair(ev Event) bool {
	amount, _, _ := StationPayment(ev)
	for _, p := range d.costs[ev.PlayerID] {
		if dt := p.at.Sub(ev.At); !p.used && p.amount == amount && dt >= -time.Second && dt <= time.Second {
			p.used = true
			return true
		}
	}
	return false
}

// book classifies ev into the day's rows. counterpart, when set, is the
// player on the other side of an exchange fill between two of our agents.
func (d *dayAcc) book(ev Event, counterpart string, res *RollResult) {
	entries, outs, recognised := Classify(ev, d.w)
	if !recognised {
		res.Unclassified++
	}
	if counterpart != "" {
		entries = MarkInternalFill(entries, d.actor(counterpart).FactionID)
	}
	dropTax := false
	if key, ok := SalesTaxOrderKey(ev); ok {
		dropTax = d.taxSeen[key]
		d.taxSeen[key] = true
	}
	a := d.actor(ev.PlayerID)
	counted := map[rowKey]bool{}
	for _, en := range entries {
		if dropTax && en.Bucket == BucketTaxSales {
			dropTax = false // only the order's repeated tax entry goes
			continue
		}
		faction := a.FactionID
		if en.FactionID != "" {
			faction = en.FactionID
		}
		k := rowKey{ev.PlayerID, en.Account, en.Bucket, en.Counterparty, en.CounterpartyFaction, faction}
		r, ok := d.rows[k]
		if !ok {
			r = &Row{Day: d.day, PlayerID: ev.PlayerID, AgentID: a.AgentID, FactionID: faction, Fleet: a.Fleet,
				Account: en.Account, Bucket: en.Bucket, Counterparty: en.Counterparty, CounterpartyFaction: en.CounterpartyFaction}
			d.rows[k] = r
		}
		r.Amount += en.Amount
		if !counted[k] {
			counted[k] = true
			r.Events++
		}
		if en.Account == AccountTreasury && faction != "" {
			d.treasury = append(d.treasury, TreasuryEvent{FactionID: faction, At: ev.At, Amount: en.Amount})
		}
	}
	for _, o := range outs {
		k := prodKey{ev.PlayerID, o.Kind, o.ItemID}
		p, ok := d.prod[k]
		if !ok {
			p = &ProdRow{Day: d.day, PlayerID: ev.PlayerID, AgentID: a.AgentID, FactionID: a.FactionID, Fleet: a.Fleet,
				Kind: o.Kind, ItemID: o.ItemID}
			d.prod[k] = p
		}
		p.Units += o.Units
	}
}

// flush books the held exchange fills, settles the held station_revenue
// records and replaces the day in
// the store.
func (d *dayAcc) flush(ctx context.Context, st *Store, res *RollResult) error {
	d.settleFills(res)
	d.settleMirrors(res)
	d.bookFaction()
	data := DayData{Treasury: d.treasury, Cash: make(map[string]float64, len(d.cash))}
	for _, r := range d.rows {
		data.Rows = append(data.Rows, *r)
	}
	for _, p := range d.prod {
		data.Prod = append(data.Prod, *p)
	}
	for pid, c := range d.cash {
		data.Cash[pid] = c.balance
	}
	if err := st.ReplaceDay(ctx, d.day, data); err != nil {
		return fmt.Errorf("replace day %s: %w", d.day, err)
	}
	if res.From == "" {
		res.From = d.day
	}
	res.To = d.day
	res.Days++
	return nil
}

// addReadings stores the current treasury of every faction profile.
func addReadings(ctx context.Context, assets *sql.DB, st *Store) error {
	var rs []Reading
	if err := queryEach(ctx, assets, "SELECT faction_id, treasury, captured_at FROM faction_profile WHERE captured_at != ''", func(r *sql.Rows) error {
		var faction, capturedAt string
		var treasury float64
		if err := r.Scan(&faction, &treasury, &capturedAt); err != nil {
			return err
		}
		if at, perr := parseEventTime(capturedAt); perr == nil { // a reading with no usable time is skipped
			rs = append(rs, Reading{FactionID: faction, At: at, Balance: treasury})
		}
		return nil
	}); err != nil {
		return fmt.Errorf("read faction profiles: %w", err)
	}
	return st.AddReadings(ctx, rs)
}

// decodeData turns data_json into string values: strings as is, every other
// JSON value as its JSON text. null values are left out.
func decodeData(dataJSON string) (map[string]string, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(dataJSON), &raw); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		switch {
		case string(v) == "null":
		case len(v) > 0 && v[0] == '"':
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return nil, err
			}
			out[k] = s
		default:
			out[k] = string(v)
		}
	}
	return out, nil
}

// queryEach runs q with args and calls fn for every row.
func queryEach(ctx context.Context, db *sql.DB, q string, fn func(*sql.Rows) error, args ...any) error {
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
