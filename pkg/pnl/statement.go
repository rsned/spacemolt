package pnl

// Statement builder: folds ledger rows into the weekly statement (global or
// one faction), the daily run-rate figures and the trend series.
//
// Eliminations. The global view drops every internal row and every transfer.
// A faction view drops an internal row whose counterparty faction is the
// scope's own ("" is the No faction group: every internal row names one of
// our agents or factions on the other side, so an empty counterparty faction
// means a no-faction agent, never "unknown"). Internal rows with another of
// our factions stay: station income as "Inter-faction income", the payer's
// side as "Inter-faction costs", transfers below net profit. A sale between
// two of our agents in different factions is the seller's inter-faction
// income and the buyer's inter-faction cost.
//
// One-sided internal rows. Elimination assumes both legs of an internal
// movement were logged. When one side was not (the_banker's log is not
// captured, so only the receiving side of its gifts exists), the eliminated
// rows of the scope do not net to zero; a captured view shows the remainder
// as InternalUnmatched, "Internal transfers, other side not logged", instead
// of leaving it in Unexplained.

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Scope selects the rows of a statement. All=true is the global view;
// otherwise one faction, "" = No faction.
type Scope struct {
	All       bool   `json:"all"`
	FactionID string `json:"faction_id"`
}

// Config holds the business-line settings.
type Config struct {
	TradingFleets []string          // default: haul, mb
	CostCenters   []string          // default: mining, crft-mining, craft, route
	FleetNames    map[string]string // display names; default: the fleet key
	FactionTags   map[string]string // faction id -> tag, for frozen file names and titles (FactionTags)
}

var (
	defaultTradingFleets = []string{"haul", "mb"}
	defaultCostCenters   = []string{"mining", "crft-mining", "craft", "route"}
)

// Line is one statement line.
type Line struct {
	Key    string  `json:"key"`
	Label  string  `json:"label"`
	Amount float64 `json:"amount"`
	Events int     `json:"events"`
	// Agents is how many agents' wallets the line's rows came from, so a
	// line can be read per agent (0 for a treasury-only or derived line).
	Agents int `json:"agents"`
}

// BusinessLine is one fleet's contribution, or the "Shared costs" line.
type BusinessLine struct {
	Fleet      string  `json:"fleet"`
	Label      string  `json:"label"`
	CostCenter bool    `json:"cost_center"`
	Revenue    float64 `json:"revenue"`
	Costs      float64 `json:"costs"`
	Net        float64 `json:"net"`
	Agents     int     `json:"agents"`
}

// ProductionLine is the units of one item produced in the range.
type ProductionLine struct {
	Kind   string  `json:"kind"`
	ItemID string  `json:"item_id"`
	Units  float64 `json:"units"`
}

// MemoLine is one purchases-avoided estimate; it is never in a total.
type MemoLine struct {
	Label    string   `json:"label"`
	Units    float64  `json:"units"`
	Estimate *float64 `json:"estimate"` // nil when no price is known: the page shows units only
	Basis    string   `json:"basis"`
}

// Statement is the profit-and-loss statement of one scope over [From, To).
type Statement struct {
	Scope              Scope    `json:"scope"`
	WeekID             string   `json:"week_id"` // "" for a non-week range
	From               string   `json:"from"`    // day
	To                 string   `json:"to"`      // day, exclusive
	Provisional        bool     `json:"provisional"`
	Notes              []string `json:"notes"`
	Revenue            []Line   `json:"revenue"`
	CostOfGoods        []Line   `json:"cost_of_goods"`
	Operating          []Line   `json:"operating"`
	Taxes              []Line   `json:"taxes"`
	Capital            []Line   `json:"capital"`
	Transfers          []Line   `json:"transfers"` // below net profit; faction views only
	TotalRevenue       float64  `json:"total_revenue"`
	GrossProfit        float64  `json:"gross_profit"`
	TotalOperating     float64  `json:"total_operating"`
	TotalTaxes         float64  `json:"total_taxes"`
	NetProfit          float64  `json:"net_profit"`
	TotalCapital       float64  `json:"total_capital"`
	InterFactionIncome float64  `json:"inter_faction_income"` // faction views only
	InterFactionCosts  float64  `json:"inter_faction_costs"`  // faction views only
	OpeningCash        float64  `json:"opening_cash"`
	ClosingCash        float64  `json:"closing_cash"`
	CashChange         float64  `json:"cash_change"`
	// TreasuryTiming is the logged treasury events in each captured faction's
	// reading window (R0.At, R1.At] less its treasury rows dated [From, To):
	// NetProfit + TotalCapital + transfers + TreasuryTiming + InternalUnmatched
	// + Unexplained = CashChange.
	TreasuryTiming float64 `json:"treasury_timing"`
	// InternalUnmatched is the net of the internal rows the view eliminated,
	// which is non-zero only when one side of an internal movement was not
	// logged. Set only when the treasury is captured.
	InternalUnmatched float64 `json:"internal_unmatched"`
	Unexplained       float64 `json:"unexplained"`
	// WalletRowsNet is the sum of the scope's wallet-account rows before any
	// elimination. When the treasury is not captured it is what explains cash:
	// WalletRowsNet + Unexplained = CashChange.
	WalletRowsNet    float64          `json:"wallet_rows_net"`
	TreasuryCaptured bool             `json:"treasury_captured"` // false: treasury left out of cash, note shown
	Lines            []BusinessLine   `json:"lines"`             // fleets, then one "Shared costs" line
	Production       []ProductionLine `json:"production"`
	Memo             []MemoLine       `json:"memo"` // filled by Memo; nil here
	// Trading splits the trading turnover (resold, own stock, kept); filled
	// by Trades, nil here and when the scope did not trade. In no total.
	Trading       *TradeBreakdown `json:"trading,omitempty"`
	MissingAgents []string        `json:"missing_agents"`
	Unclassified  int             `json:"unclassified"`
}

// RunRate is one day's recurring figures, or an average of days.
type RunRate struct {
	Income           float64 `json:"income"`
	Costs            float64 `json:"costs"`
	CostsBeforeTaxes float64 `json:"costs_before_taxes"`
	Net              float64 `json:"net"`
	CoveredPct       float64 `json:"covered_pct"`
	NetPerHour       float64 `json:"net_per_hour"`
	IncomeEvents     int     `json:"income_events"`
	CostEvents       int     `json:"cost_events"`
}

// TrendPoint is one week or day of the trend graph.
type TrendPoint struct {
	Start   string  `json:"start"`
	Revenue float64 `json:"revenue"`
	Costs   float64 `json:"costs"`
	Net     float64 `json:"net"`
	Capital float64 `json:"capital"`
}

// Line keys that are not buckets.
const (
	keyGoodsBought        = "goods_bought"
	keyInterFactionIncome = "inter_faction_income"
	keyInterFactionCosts  = "inter_faction_costs"
	keyTreasuryResidual   = "treasury_residual"
	keyTransferPrefix     = "transfer_"
)

const (
	noteTreasuryNotCaptured = "Treasury: not yet captured (no readings bracketing the period for %s)"
	labelSharedCosts        = "Shared costs"
	labelNoFaction          = "No faction"
)

var lineLabels = map[string]string{
	BucketSales:           "Trading sales",
	BucketMissions:        "Missions",
	BucketShipping:        "Shipping payouts",
	BucketFares:           "Passenger fares",
	BucketStationIncome:   "Station rent and fees earned",
	BucketOtherIncome:     "Other income",
	keyInterFactionIncome: "Inter-faction income",
	BucketPurchases:       "Goods bought for resale",
	keyGoodsBought:        "Goods and materials bought",
	BucketFuel:            "Fuel",
	BucketJobFees:         "Facility job fees",
	BucketServiceFees:     "Service fees",
	BucketRent:            "Rent",
	BucketFacilityLabor:   "Facility labor",
	BucketRepairs:         "Repairs",
	BucketOtherCost:       "Other costs",
	keyInterFactionCosts:  "Inter-faction costs",
	keyTreasuryResidual:   "Treasury, net of unlogged items",
	BucketTaxFuel:         "Fuel tax",
	BucketTaxSales:        "Sales tax",
	BucketTaxProperty:     "Property tax",
	BucketTaxIncome:       "Income tax",
	BucketCapexFacilities: "Facility builds and upgrades",
	BucketCapexShips:      "Ships and licences",
}

type section int

const (
	secNone section = iota
	secRevenue
	secCostOfGoods
	secOperating
	secTaxes
	secCapital
	secTransfers
)

// lineOrder fixes the order of each section's lines; transfers sort by key.
var lineOrder = map[section][]string{
	secRevenue:     {BucketSales, BucketMissions, BucketShipping, BucketFares, BucketStationIncome, BucketOtherIncome, keyInterFactionIncome},
	secCostOfGoods: {BucketPurchases},
	secOperating: {keyGoodsBought, BucketFuel, BucketJobFees, BucketServiceFees, BucketRent, BucketFacilityLabor, BucketRepairs,
		BucketOtherCost, keyInterFactionCosts, keyTreasuryResidual},
	secTaxes:   {BucketTaxFuel, BucketTaxSales, BucketTaxProperty, BucketTaxIncome},
	secCapital: {BucketCapexFacilities, BucketCapexShips},
}

var bucketSection = map[string]section{
	BucketSales: secRevenue, BucketMissions: secRevenue, BucketShipping: secRevenue, BucketFares: secRevenue,
	BucketOtherIncome: secRevenue, BucketStationIncome: secRevenue,
	BucketFuel: secOperating, BucketJobFees: secOperating, BucketServiceFees: secOperating,
	BucketRent: secOperating, BucketFacilityLabor: secOperating, BucketRepairs: secOperating, BucketOtherCost: secOperating,
	BucketTaxFuel: secTaxes, BucketTaxSales: secTaxes, BucketTaxProperty: secTaxes, BucketTaxIncome: secTaxes,
	BucketCapexFacilities: secCapital, BucketCapexShips: secCapital,
}

// WeekStart returns Monday 00:00 UTC of t's week.
func WeekStart(t time.Time) time.Time {
	t = t.UTC()
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7))
}

// WeekID returns the ISO week id of t, such as "2026-W52".
func WeekID(t time.Time) string {
	y, w := t.UTC().ISOWeek()
	return fmt.Sprintf("%04d-W%02d", y, w)
}

// ParseWeekID returns the Monday 00:00 UTC that starts the ISO week id.
func ParseWeekID(id string) (time.Time, error) {
	ys, ws, ok := strings.Cut(id, "-W")
	y, yerr := strconv.Atoi(ys)
	w, werr := strconv.Atoi(ws)
	if !ok || yerr != nil || werr != nil || len(ys) != 4 || len(ws) != 2 || w < 1 || w > 53 {
		return time.Time{}, fmt.Errorf("bad week id %q: want YYYY-Www", id)
	}
	mon := WeekStart(time.Date(y, 1, 4, 0, 0, 0, 0, time.UTC)).AddDate(0, 0, 7*(w-1))
	if WeekID(mon) != id {
		return time.Time{}, fmt.Errorf("bad week id %q: %d has no week %d", id, y, w)
	}
	return mon, nil
}

// Factions returns the distinct faction ids in the ledger and the treasury
// readings, sorted; "" (No faction) is included when the ledger has it.
func Factions(ctx context.Context, st *Store) ([]string, error) {
	rows, err := st.db.QueryContext(ctx,
		"SELECT faction_id FROM ledger UNION SELECT faction_id FROM treasury ORDER BY faction_id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var f string
		if err := rows.Scan(&f); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// player is what the ledger says about one player.
type player struct {
	agent, faction string
	factionKnown   bool
	ownFaction     bool   // faction came from a wallet or production row (not a treasury override)
	firstDay       string // first day with a ledger, production or cash row
	activeInRange  bool
}

func (sc Scope) hasFaction(f string) bool { return sc.All || f == sc.FactionID }

func (sc Scope) hasPlayer(p *player) bool {
	return sc.All || (p.factionKnown && p.faction == sc.FactionID)
}

// Build folds the ledger rows of [from, to) into the statement of sc.
// Provisional and Memo are left for the caller.
func Build(ctx context.Context, st *Store, cfg Config, sc Scope, from, to time.Time) (Statement, error) {
	fromDay, toDay := from.UTC().Format(dayLayout), to.UTC().Format(dayLayout)
	s := Statement{Scope: sc, From: fromDay, To: toDay}
	if ws := WeekStart(from); ws.Equal(from.UTC()) && ws.AddDate(0, 0, 7).Equal(to.UTC()) {
		s.WeekID = WeekID(from)
	}

	rows, err := loadRows(ctx, st, fromDay, toDay)
	if err != nil {
		return s, err
	}
	players, err := loadPlayers(ctx, st, fromDay, toDay)
	if err != nil {
		return s, err
	}
	for _, r := range rows {
		if p := players[r.PlayerID]; p != nil {
			p.activeInRange = true
		}
	}

	f := newFolder(cfg, sc)
	// Cash reconciliation inputs, taken before any elimination: the scope's
	// wallet rows, and its treasury rows by faction.
	var walletRows, eliminated float64
	treasuryRows := map[string]float64{}
	for _, r := range rows {
		if !sc.hasFaction(r.FactionID) {
			continue
		}
		f.add(r)
		if f.eliminates(r) {
			eliminated += r.Amount
		}
		if r.Account == AccountTreasury {
			treasuryRows[r.FactionID] += r.Amount
		} else {
			walletRows += r.Amount
		}
	}

	tr, err := treasury(ctx, st, sc, from, to, treasuryRows)
	if err != nil {
		return s, err
	}
	if tr.captured {
		if len(tr.balances) > 0 {
			f.addResidual(tr.residual)
		}
	} else {
		tags := make([]string, 0, len(tr.uncaptured))
		for _, fac := range tr.uncaptured {
			tag := cfg.FactionTags[fac]
			if tag == "" {
				tag = fac
			}
			tags = append(tags, tag)
		}
		sort.Strings(tags)
		s.Notes = append(s.Notes, fmt.Sprintf(noteTreasuryNotCaptured, strings.Join(tags, ", ")))
	}
	f.finish(&s)
	s.TreasuryCaptured = tr.captured

	// Cash: the scope's players, plus the treasuries when captured.
	opening, err := cashAsOf(ctx, st, fromDay)
	if err != nil {
		return s, err
	}
	closing, err := cashAsOf(ctx, st, toDay)
	if err != nil {
		return s, err
	}
	for pid, p := range players {
		if sc.hasPlayer(p) {
			s.OpeningCash += opening[pid]
			s.ClosingCash += closing[pid]
		}
	}
	// Captured: cash includes the treasuries from R0 to R1, and TreasuryTiming
	// moves the treasury rows from days [from, to) to the reading window
	// (R0.At, R1.At]. Uncaptured: cash is the wallets alone, explained by every
	// wallet row of the scope, eliminated ones included (the wallet leg of a
	// deposit or own-station payment whose treasury leg is out of cash).
	s.WalletRowsNet = walletRows
	explained := walletRows
	if tr.captured {
		for fac, b := range tr.balances {
			s.OpeningCash += b.opening
			s.ClosingCash += b.closing
			s.TreasuryTiming += b.logged - treasuryRows[fac]
		}
		var transfers float64
		for _, l := range s.Transfers {
			transfers += l.Amount
		}
		s.InternalUnmatched = eliminated
		explained = s.NetProfit + s.TotalCapital + transfers + s.TreasuryTiming + s.InternalUnmatched
	}
	s.CashChange = s.ClosingCash - s.OpeningCash
	s.Unexplained = s.CashChange - explained

	prod, err := loadProduction(ctx, st, sc, fromDay, toDay)
	if err != nil {
		return s, err
	}
	s.Production = prod

	for pid, p := range players {
		if sc.hasPlayer(p) && p.firstDay < fromDay && !p.activeInRange && !IsFactionPlayer(pid) {
			s.MissingAgents = append(s.MissingAgents, p.agent)
		}
	}
	sort.Strings(s.MissingAgents)
	return s, nil
}

// folder accumulates the rows of one scope.
type folder struct {
	cfg          Config
	sc           Scope
	lines        map[section]map[string]*Line
	fleets       map[string]*BusinessLine
	fleetAgents  map[string]map[string]bool
	lineAgents   map[*Line]map[string]bool
	shared       BusinessLine
	interIncome  float64
	interCosts   float64
	unclassified int
}

func newFolder(cfg Config, sc Scope) *folder {
	if len(cfg.TradingFleets) == 0 {
		cfg.TradingFleets = defaultTradingFleets
	}
	if len(cfg.CostCenters) == 0 {
		cfg.CostCenters = defaultCostCenters
	}
	return &folder{cfg: cfg, sc: sc, lines: map[section]map[string]*Line{}, fleets: map[string]*BusinessLine{},
		fleetAgents: map[string]map[string]bool{}, lineAgents: map[*Line]map[string]bool{},
		shared: BusinessLine{Label: labelSharedCosts}}
}

// eliminates reports whether the folder's scope eliminates r: an internal row
// (or transfer) whose other side is in the scope.
func (f *folder) eliminates(r Row) bool {
	return r.Bucket != BucketUnclassified && (r.Counterparty == CounterpartyInternal || r.Bucket == BucketTransfer) &&
		(f.sc.All || r.CounterpartyFaction == f.sc.FactionID)
}

// place returns the section and line key of a row in the folder's scope;
// secNone means the row is eliminated or carries no money.
func (f *folder) place(r Row) (section, string) {
	if r.Bucket == BucketUnclassified || f.eliminates(r) {
		return secNone, ""
	}
	if r.Counterparty == CounterpartyInternal || r.Bucket == BucketTransfer {
		switch r.Bucket {
		case BucketTransfer:
			return secTransfers, keyTransferPrefix + r.CounterpartyFaction
		case BucketStationIncome, BucketSales:
			return secRevenue, keyInterFactionIncome
		default:
			return secOperating, keyInterFactionCosts
		}
	}
	if r.Bucket == BucketPurchases {
		if slices.Contains(f.cfg.TradingFleets, r.Fleet) {
			return secCostOfGoods, BucketPurchases
		}
		return secOperating, keyGoodsBought
	}
	if sec, ok := bucketSection[r.Bucket]; ok {
		return sec, r.Bucket
	}
	if r.Amount >= 0 { // a bucket this builder does not know
		return secRevenue, BucketOtherIncome
	}
	return secOperating, BucketOtherCost
}

func (f *folder) line(sec section, key string) *Line {
	m := f.lines[sec]
	if m == nil {
		m = map[string]*Line{}
		f.lines[sec] = m
	}
	l := m[key]
	if l == nil {
		l = &Line{Key: key, Label: lineLabels[key]}
		if strings.HasPrefix(key, keyTransferPrefix) {
			other := strings.TrimPrefix(key, keyTransferPrefix)
			if other == "" {
				other = labelNoFaction
			}
			l.Label = "Transfers with " + other
		}
		m[key] = l
	}
	return l
}

func (f *folder) add(r Row) {
	if r.Bucket == BucketUnclassified {
		f.unclassified += r.Events
	}
	sec, key := f.place(r)
	if sec == secNone {
		return
	}
	l := f.line(sec, key)
	l.Amount += r.Amount
	l.Events += r.Events
	if r.Account == AccountWallet && r.Amount != 0 {
		if f.lineAgents[l] == nil {
			f.lineAgents[l] = map[string]bool{}
		}
		f.lineAgents[l][r.AgentID] = true
	}
	switch key {
	case keyInterFactionIncome:
		f.interIncome += r.Amount
	case keyInterFactionCosts:
		f.interCosts += r.Amount
	}
	if sec == secCapital || sec == secTransfers {
		return
	}
	bl := &f.shared
	if r.Account == AccountWallet && r.Bucket != BucketTaxProperty && r.Bucket != BucketTaxIncome {
		bl = f.fleets[r.Fleet]
		if bl == nil {
			label := r.Fleet
			if n, ok := f.cfg.FleetNames[r.Fleet]; ok && n != "" {
				label = n
			}
			bl = &BusinessLine{Fleet: r.Fleet, Label: label, CostCenter: slices.Contains(f.cfg.CostCenters, r.Fleet)}
			f.fleets[r.Fleet] = bl
			f.fleetAgents[r.Fleet] = map[string]bool{}
		}
		f.fleetAgents[r.Fleet][r.AgentID] = true
	}
	if sec == secRevenue {
		bl.Revenue += r.Amount
	} else {
		bl.Costs += r.Amount
	}
}

func (f *folder) addResidual(amount float64) {
	f.line(secOperating, keyTreasuryResidual).Amount += amount
	f.shared.Costs += amount
}

func (f *folder) finish(s *Statement) {
	collect := func(sec section) ([]Line, float64) {
		m := f.lines[sec]
		keys := lineOrder[sec]
		if sec == secTransfers {
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
		}
		var out []Line
		var total float64
		for _, k := range keys {
			if l, ok := m[k]; ok {
				l.Agents = len(f.lineAgents[l])
				out = append(out, *l)
				total += l.Amount
			}
		}
		return out, total
	}
	var cogs float64
	s.Revenue, s.TotalRevenue = collect(secRevenue)
	s.CostOfGoods, cogs = collect(secCostOfGoods)
	s.Operating, s.TotalOperating = collect(secOperating)
	s.Taxes, s.TotalTaxes = collect(secTaxes)
	s.Capital, s.TotalCapital = collect(secCapital)
	s.Transfers, _ = collect(secTransfers)
	s.GrossProfit = s.TotalRevenue + cogs
	s.NetProfit = s.GrossProfit + s.TotalOperating + s.TotalTaxes
	s.InterFactionIncome, s.InterFactionCosts = f.interIncome, f.interCosts
	s.Unclassified = f.unclassified

	for fleet, bl := range f.fleets {
		bl.Net = bl.Revenue + bl.Costs
		bl.Agents = len(f.fleetAgents[fleet])
		s.Lines = append(s.Lines, *bl)
	}
	sort.Slice(s.Lines, func(i, j int) bool {
		if s.Lines[i].Net != s.Lines[j].Net {
			return s.Lines[i].Net > s.Lines[j].Net
		}
		return s.Lines[i].Fleet < s.Lines[j].Fleet
	})
	f.shared.Net = f.shared.Revenue + f.shared.Costs
	s.Lines = append(s.Lines, f.shared)
}

// queryArgs runs q with args and calls fn for every row.
func queryArgs(ctx context.Context, st *Store, q string, fn func(*sql.Rows) error, args ...any) error {
	rows, err := st.db.QueryContext(ctx, q, args...)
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

func loadRows(ctx context.Context, st *Store, from, to string) ([]Row, error) {
	var out []Row
	err := queryArgs(ctx, st, `SELECT day, player_id, agent_id, faction_id, fleet, account, bucket, counterparty,
  counterparty_faction, amount, events FROM ledger WHERE day >= ? AND day < ?`, func(r *sql.Rows) error {
		var x Row
		if err := r.Scan(&x.Day, &x.PlayerID, &x.AgentID, &x.FactionID, &x.Fleet, &x.Account, &x.Bucket,
			&x.Counterparty, &x.CounterpartyFaction, &x.Amount, &x.Events); err != nil {
			return err
		}
		out = append(out, x)
		return nil
	}, from, to)
	if err != nil {
		return nil, fmt.Errorf("read ledger: %w", err)
	}
	return out, nil
}

// loadPlayers reads every player's agent id, faction and first day from the
// whole ledger, production and cash history. A player's faction comes from
// its wallet or production rows; a treasury row (whose faction may be an
// override) is used only when nothing else names one. A player seen only in
// the cash table has no known faction and belongs to the global view alone.
func loadPlayers(ctx context.Context, st *Store, from, to string) (map[string]*player, error) {
	out := map[string]*player{}
	get := func(pid string) *player {
		p := out[pid]
		if p == nil {
			p = &player{agent: pid}
			out[pid] = p
		}
		return p
	}
	note := func(pid, agent, faction, first string, own bool) {
		p := get(pid)
		if agent != "" {
			p.agent = agent
		}
		if !p.ownFaction && (own || !p.factionKnown) {
			p.faction, p.factionKnown, p.ownFaction = faction, true, own
		}
		if p.firstDay == "" || first < p.firstDay {
			p.firstDay = first
		}
	}
	err := queryArgs(ctx, st, `SELECT player_id, agent_id, faction_id, account = ?, MIN(day) FROM ledger
GROUP BY player_id, agent_id, faction_id, account = ?`, func(r *sql.Rows) error {
		var pid, agent, faction, first string
		var treasuryRow bool
		if err := r.Scan(&pid, &agent, &faction, &treasuryRow, &first); err != nil {
			return err
		}
		note(pid, agent, faction, first, !treasuryRow)
		return nil
	}, AccountTreasury, AccountTreasury)
	if err != nil {
		return nil, fmt.Errorf("read ledger players: %w", err)
	}
	err = queryArgs(ctx, st, `SELECT player_id, agent_id, faction_id, MIN(day) FROM production
GROUP BY player_id, agent_id, faction_id`, func(r *sql.Rows) error {
		var pid, agent, faction, first string
		if serr := r.Scan(&pid, &agent, &faction, &first); serr != nil {
			return serr
		}
		note(pid, agent, faction, first, true)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read production players: %w", err)
	}
	err = queryArgs(ctx, st, `SELECT player_id, MIN(day), MAX(day >= ? AND day < ?) FROM cash GROUP BY player_id`,
		func(r *sql.Rows) error {
			var pid, first string
			var inRange bool
			if serr := r.Scan(&pid, &first, &inRange); serr != nil {
				return serr
			}
			p := get(pid)
			if p.firstDay == "" || first < p.firstDay {
				p.firstDay = first
			}
			p.activeInRange = p.activeInRange || inRange
			return nil
		}, from, to)
	if err != nil {
		return nil, fmt.Errorf("read cash players: %w", err)
	}
	return out, nil
}

// cashAsOf returns each player's balance at the start of day: its cash row of
// the day before, or its latest earlier row.
func cashAsOf(ctx context.Context, st *Store, day string) (map[string]float64, error) {
	out := map[string]float64{}
	// SQLite takes the bare column balance from the row holding MAX(day).
	err := queryArgs(ctx, st, "SELECT player_id, balance, MAX(day) FROM cash WHERE day < ? GROUP BY player_id",
		func(r *sql.Rows) error {
			var pid, last string
			var bal float64
			if err := r.Scan(&pid, &bal, &last); err != nil {
				return err
			}
			out[pid] = bal
			return nil
		}, day)
	if err != nil {
		return nil, fmt.Errorf("read cash: %w", err)
	}
	return out, nil
}

// treasuryBalance is one captured faction's treasury over the statement:
// the opening reading R0 (latest at or before from), the closing reading R1
// (latest before to), and the logged treasury events in (R0.At, R1.At].
type treasuryBalance struct {
	opening, closing float64
	logged           float64
}

// treasuryView is the treasury side of one statement.
type treasuryView struct {
	captured   bool
	uncaptured []string // the factions whose readings do not bracket the range, when not captured
	residual   float64
	balances   map[string]treasuryBalance // by faction; filled only when captured
}

// treasury computes the reading-based treasury figures of scope sc over
// [from, to). The factions considered are those in sc with a treasury reading
// at any time, plus those with treasury-account ledger rows in the range (the
// keys of rowFactions).
//
// Each such faction needs an opening reading R0, the latest at or before
// from, and a closing reading R1, the latest before to that is at or after
// from. The scope is captured only when every faction has both; otherwise
// uncaptured lists the factions that lack them. A scope with neither readings
// nor treasury rows (the No faction group) is captured with no treasury.
//
// For a captured faction, residual is R1 - R0 less the treasury events logged
// in (R0.At, R1.At]: the treasury movement no event accounts for. A reading
// exactly at from serves as R0 only.
func treasury(ctx context.Context, st *Store, sc Scope, from, to time.Time, rowFactions map[string]float64) (treasuryView, error) {
	tv := treasuryView{captured: true, balances: map[string]treasuryBalance{}}
	readings := map[string][]Reading{}
	err := queryArgs(ctx, st, "SELECT faction_id, captured_at, balance FROM treasury ORDER BY faction_id, captured_at",
		func(r *sql.Rows) error {
			var x Reading
			var when string
			if err := r.Scan(&x.FactionID, &when, &x.Balance); err != nil {
				return err
			}
			t, err := time.Parse(time.RFC3339, when)
			if err != nil {
				return fmt.Errorf("treasury reading %s %q: %w", x.FactionID, when, err)
			}
			x.At = t
			if sc.hasFaction(x.FactionID) {
				readings[x.FactionID] = append(readings[x.FactionID], x)
			}
			return nil
		})
	if err != nil {
		return tv, fmt.Errorf("read treasury readings: %w", err)
	}

	for fac := range rowFactions {
		if _, ok := readings[fac]; !ok { // treasury rows but never a reading
			tv.uncaptured = append(tv.uncaptured, fac)
		}
	}

	type window struct{ r0, r1 Reading }
	windows := map[string]window{}
	lower := to
	for fac, rs := range readings {
		var w window
		var before, in bool
		for _, r := range rs {
			if !r.At.After(from) {
				before, w.r0 = true, r
			}
			if r.At.Before(to) {
				w.r1 = r
				in = in || !r.At.Before(from)
			}
		}
		if !before || !in {
			tv.uncaptured = append(tv.uncaptured, fac)
			continue
		}
		windows[fac] = w
		if w.r0.At.Before(lower) {
			lower = w.r0.At
		}
	}
	if len(tv.uncaptured) > 0 {
		tv.captured, tv.balances = false, nil
		return tv, nil
	}
	if len(windows) == 0 {
		return tv, nil
	}

	logged := map[string]float64{}
	err = queryArgs(ctx, st, "SELECT faction_id, at, amount FROM treasury_events WHERE at > ? AND at < ?",
		func(r *sql.Rows) error {
			var fac, when string
			var amount float64
			if serr := r.Scan(&fac, &when, &amount); serr != nil {
				return serr
			}
			t, perr := time.Parse(time.RFC3339, when)
			if perr != nil {
				return fmt.Errorf("treasury event %s %q: %w", fac, when, perr)
			}
			if w, ok := windows[fac]; ok && t.After(w.r0.At) && !t.After(w.r1.At) {
				logged[fac] += amount
			}
			return nil
		}, fmtTime(lower), fmtTime(to))
	if err != nil {
		return tv, fmt.Errorf("read treasury events: %w", err)
	}
	for fac, w := range windows {
		tv.balances[fac] = treasuryBalance{opening: w.r0.Balance, closing: w.r1.Balance, logged: logged[fac]}
		tv.residual += w.r1.Balance - w.r0.Balance - logged[fac]
	}
	return tv, nil
}

// loadProduction sums the scope's production by kind and item, sorted by kind
// then by units, largest first.
func loadProduction(ctx context.Context, st *Store, sc Scope, from, to string) ([]ProductionLine, error) {
	var out []ProductionLine
	err := queryArgs(ctx, st, `SELECT kind, item_id, SUM(units) FROM production
WHERE day >= ? AND day < ? AND (? OR faction_id = ?) GROUP BY kind, item_id`, func(r *sql.Rows) error {
		var p ProductionLine
		if err := r.Scan(&p.Kind, &p.ItemID, &p.Units); err != nil {
			return err
		}
		out = append(out, p)
		return nil
	}, from, to, sc.All, sc.FactionID)
	if err != nil {
		return nil, fmt.Errorf("read production: %w", err)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].Units != out[j].Units {
			return out[i].Units > out[j].Units
		}
		return out[i].ItemID < out[j].ItemID
	})
	return out, nil
}

// RunRates returns the recurring figures of lastDay and the average of the
// seven days ending on it. Recurring is the statement's external revenue against its
// cost of goods, operating costs and taxes, after the scope's eliminations;
// capital and transfers are left out.
func RunRates(ctx context.Context, st *Store, sc Scope, lastDay time.Time) (day, avg7 RunRate, err error) {
	start := lastDay.UTC().Truncate(24 * time.Hour)
	end := start.AddDate(0, 0, 1)
	s, err := Build(ctx, st, Config{}, sc, start, end)
	if err != nil {
		return day, avg7, err
	}
	day = runRate(s, 1)
	s, err = Build(ctx, st, Config{}, sc, end.AddDate(0, 0, -7), end)
	if err != nil {
		return day, avg7, err
	}
	return day, runRate(s, 7), nil
}

func runRate(s Statement, days int) RunRate {
	n := float64(days)
	var r RunRate
	var incomeEvents, costEvents int
	for _, l := range s.Revenue {
		if l.Key == keyInterFactionIncome {
			continue // income is external revenue only
		}
		r.Income += l.Amount
		incomeEvents += l.Events
	}
	var taxes float64
	for _, ls := range [][]Line{s.CostOfGoods, s.Operating, s.Taxes} {
		for _, l := range ls {
			r.Costs += l.Amount
			costEvents += l.Events
		}
	}
	for _, l := range s.Taxes {
		taxes += l.Amount
	}
	r.Income /= n
	r.Costs /= n
	r.CostsBeforeTaxes = r.Costs - taxes/n
	r.Net = r.Income + r.Costs
	if r.Costs != 0 {
		r.CoveredPct = r.Income / -r.Costs * 100
	}
	r.NetPerHour = r.Net / 24
	r.IncomeEvents = int(math.Round(float64(incomeEvents) / n))
	r.CostEvents = int(math.Round(float64(costEvents) / n))
	return r
}

// Trend returns points of the scope's statement, oldest first: Monday weeks
// ending with the last week complete by the end of lastDay, or days ending
// with lastDay.
func Trend(ctx context.Context, st *Store, sc Scope, weekly bool, points int, lastDay time.Time) ([]TrendPoint, error) {
	if points <= 0 {
		return nil, nil
	}
	end := lastDay.UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
	step := 1
	if weekly {
		end, step = WeekStart(end), 7
	}
	out := make([]TrendPoint, 0, points)
	for i := points; i >= 1; i-- {
		to := end.AddDate(0, 0, -step*(i-1))
		from := to.AddDate(0, 0, -step)
		s, err := Build(ctx, st, Config{}, sc, from, to)
		if err != nil {
			return nil, err
		}
		out = append(out, TrendPoint{Start: s.From, Revenue: s.TotalRevenue,
			Costs: s.NetProfit - s.TotalRevenue, Net: s.NetProfit, Capital: s.TotalCapital})
	}
	return out, nil
}
