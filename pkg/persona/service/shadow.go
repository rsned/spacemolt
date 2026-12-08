package service

import (
	"bufio"
	"context"
	"encoding/json"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/persona/budget"
	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/guard"
	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/presence"
	"github.com/rsned/spacemolt/pkg/persona/render"
	"github.com/rsned/spacemolt/pkg/persona/spec"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

// This file is the per-trigger shadow pipeline: choose a contract, gate on
// the shadow engagement ledger, render, route to the models, guard and judge
// each answer, re-check the pilot's location, and log one Decision per tier.
// Nothing here sends anything to the game.

const (
	replyMaxTokens  = 150
	choiceMaxTokens = 200
	// judgePromptTokens sizes the insult judge's reserve with
	// guard.JudgeMaxTokens: its fixed instructions are roughly 120 tokens
	// plus the line itself.
	judgePromptTokens = 120
	// recentLines is how many of the pilot's would-send lines the similarity
	// guard compares against; historyDays bounds how far back they are read.
	recentLines = 50
	historyDays = 7

	choiceNone   = "none"
	restAtPrefix = "rest_at:"
	killChannel  = "faction"
)

// Violation tokens added by the service on top of guard.CheckReply's rules.
const (
	violationContract = "contract"
	violationInsult   = string(guard.VerdictInsult)
	// violationJudgeError: the judge was called but failed or gave no
	// usable verdict. Fails closed, counted apart from insults.
	violationJudgeError = string(guard.VerdictJudgeError)
	// violationJudgeUnavailable: no judge could be called (no Claude model,
	// no price, budget refused).
	violationJudgeUnavailable = "judge_unavailable"
)

// plan is how one trigger will be put to the models.
type plan struct {
	contract   render.Contract
	examples   []string // the persona's example lines, for the guard's opening check
	source     string   // the rendered prompt, for the guard's figure check
	candidates []string
	trigger    string // render trigger text (outside text is sanitised by render)
	channel    string // reply contract: where the line would go
	speech     bool   // a reply line: gated and recorded in the engagement ledger
	ambient    bool
	sender     string // hashed outside sender being answered, "" if none
	senderName string // outside sender's display name, for OutsideTarget
	outside    []string
	rec        declog.TriggerRec
	// reach is how far the pilot may have moved and still be heard where
	// the trigger happened; sys and poi are where it happened, as game ids.
	reach    reach
	sys, poi string
	// Shadow echo (echo.go): synthetic marks a fleet reply or an opener;
	// fleet marks a reply to another of our pilots, whose line sat at
	// depth in its exchange.
	synthetic bool
	fleet     bool
	depth     int
}

// reach is the part of the pilot's location a line's audience depends on.
type reach int

const (
	reachPOI      reach = iota // the same system and POI (local chat, moves)
	reachSystem                // the same system (system chat)
	reachAnywhere              // no location test (faction, private)
)

// Location drop reasons.
const (
	dropMoved = "moved"
	// dropNoLocationIDs: the pilot's presence lacks the ids the test needs
	// (an enrolled worker on an older binary). Fails closed.
	dropNoLocationIDs = "no_location_ids"
	// dropUnlocated: the chat row lacks the ids the test needs (a row
	// stored by a history backfill carries no location stamp). Fails closed.
	dropUnlocated = "unlocated_chat"
)

// channelReach maps a reply channel to its reach. Unknown channels get the
// strictest test.
func channelReach(channel string) reach {
	switch channel {
	case "system":
		return reachSystem
	case "faction", "private":
		return reachAnywhere
	}
	return reachPOI
}

// locationDrop reports why a line for (sys, poi) with reach r must not count
// as said by a pilot whose presence is cur, or "" when it may. Any id the
// test needs and does not have fails closed.
func locationDrop(r reach, sys, poi string, cur presence.Presence) string {
	if r == reachAnywhere {
		return ""
	}
	needPOI := r == reachPOI
	switch {
	case cur.SystemID == "" || (needPOI && cur.POIID == ""):
		return dropNoLocationIDs
	case sys == "" || (needPOI && poi == ""):
		return dropUnlocated
	case cur.SystemID != sys || (needPOI && cur.POIID != poi):
		return dropMoved
	}
	return ""
}

func (s *service) runShadow(ctx context.Context, t wake.Trigger, now time.Time) {
	p := s.personas[t.Pilot]
	if p == nil || !p.Enabled {
		s.tally.drop(t.Pilot, "no_persona")
		return
	}
	pres, ok := s.pres[t.Pilot]
	if !ok {
		s.tally.drop(t.Pilot, "no_presence")
		return
	}
	pl, drop := s.plan(t, p, pres)
	if drop != "" {
		s.tally.drop(t.Pilot, drop)
		return
	}
	// Status.System is a display name and is never compared: plan carries
	// game ids only.
	if reason := locationDrop(pl.reach, pl.sys, pl.poi, pres); reason != "" {
		s.tally.drop(t.Pilot, reason)
		return
	}

	hist := s.history(t.Pilot, now)
	if pl.speech {
		cp := p.Policy.Speech[pl.channel]
		if ok, err := s.d.Ledger.AllowChannel(t.Pilot, pl.channel, cp.MaxPerDay, now); !ok {
			if err != nil {
				s.logf("persona: channel cap: %v", err)
			}
			s.tally.drop(t.Pilot, "channel_day")
			return
		}
		if t.Kind == wake.KindOpener && hist.openers >= s.cfg.Echo.OpenerPerDay {
			s.tally.drop(t.Pilot, "opener_day")
			return
		}
		depth := hist.depth[pl.sender] + 1
		if pl.fleet {
			depth = pl.depth + 1
		}
		if ok, token := s.d.Ledger.Allow(t.Pilot, pl.sender, depth, pl.ambient, now); !ok {
			s.tally.drop(t.Pilot, token)
			return
		}
	}

	sit := s.situation(t.Pilot, pres)
	memLines, memLog := s.recallForShadow(t, pl, sit.Present, pres.SystemID, now)
	for _, l := range memLines {
		sit.Memory = append(sit.Memory, l.Text)
	}
	if tl := s.cfg.TradeLeads; tl.Enabled && p.Archetype == "merchant" && pl.speech && slices.Contains(tl.Channels, pl.channel) {
		leads, lerr := tradeLeads(s.d.MarketDB, pres.SystemID, now, tl.Max)
		if lerr != nil {
			s.logOnce("leads", "persona: trade leads: %v", lerr)
		}
		sit.Trade = leads
	}
	in := RequestInput{
		Persona:    *p,
		Crew:       s.crew(p),
		Doctrine:   s.doctrine(p),
		Situation:  sit,
		Trigger:    pl.trigger,
		Candidates: pl.candidates,
		Contract:   pl.contract,
		Seed:       seed(t.Pilot, now),
		NameFor:    s.nameFor,
		Recent:     hist.recent,
	}
	prompt, req, err := BuildRequest(in)
	// Memory never silences a pilot: over budget, drop memory lines from
	// the end until the prompt fits or none are left.
	for err != nil && prompt.Tokens > render.MaxTokens && len(in.Situation.Memory) > 0 {
		k := len(in.Situation.Memory) - 1
		in.Situation.Memory, memLines, memLog = in.Situation.Memory[:k], memLines[:k], memLog[:k]
		s.logOnce("memory:budget", "persona: %s: memory lines dropped to fit the %d-token prompt budget", t.Pilot, render.MaxTokens)
		prompt, req, err = BuildRequest(in)
	}
	// Remembered names of outside players join the guard's outside names.
	for _, n := range outsideNames(memLines) {
		if !slices.Contains(pl.outside, n) {
			pl.outside = append(pl.outside, n)
		}
	}
	pl.examples = p.Prompt.Examples
	pl.source = prompt.System + "\n" + prompt.User
	if err != nil {
		s.logOnce("render:"+t.Pilot, "persona: %v", err)
		s.tally.drop(t.Pilot, "render")
		return
	}
	results := s.d.Router.Run(ctx, t.Pilot, req, now)

	// Re-check location after the calls: a pilot who jumped meanwhile must
	// not be logged as "would send" for the old place.
	locDrop := ""
	if pl.reach != reachAnywhere {
		if cur, err := presence.Read(filepath.Join(s.d.agentsDir(), t.Pilot)); err != nil {
			locDrop = "no_presence"
		} else {
			locDrop = locationDrop(pl.reach, pl.sys, pl.poi, cur)
		}
	}

	maxWords := p.Policy.MaxWords
	if maxWords <= 0 {
		maxWords = 30
	}
	ps := s.tally.pilot(t.Pilot)
	for i, res := range results {
		acting := i == 0
		d := declog.Decision{
			ID: declog.NewID(now), At: now, Pilot: t.Pilot, Trigger: pl.rec,
			Tier: res.Tier, Model: s.modelName(res, acting), Shadow: true,
			Contract: string(pl.contract), PromptTokens: prompt.Tokens,
			InputTokens: res.Resp.InputTokens, OutputTokens: res.Resp.OutputTokens,
			CostUSD: res.CostUSD, LatencyMS: res.Resp.Latency.Milliseconds(),
			Channel: pl.channel, Synthetic: pl.synthetic,
			Memory: slices.Clone(memLog),
		}
		ok := s.evaluate(ctx, &d, res, pl, hist.recent, maxWords, acting, now)
		switch {
		case !ok:
		case locDrop != "":
			d.DropReason = locDrop
		case acting && (pl.contract == render.ContractReply || d.Choice != choiceNone):
			d.WouldSend = true
		}
		ps.SpendToday += d.CostUSD
		if d.DropReason != "" {
			s.tally.drop(t.Pilot, res.Tier+":"+d.DropReason)
		}
		if d.WouldSend {
			if pl.contract == render.ContractChoice {
				ps.MovesToday++
			} else {
				ps.WouldSendToday++
			}
			if pl.speech {
				if err := s.d.Ledger.Record(t.Pilot, pl.channel, pl.sender, pl.ambient, now); err != nil {
					s.logf("persona: record shadow line: %v", err)
				}
				s.queueEcho(d, pl)
			}
		}
		if err := s.log(t.Pilot).Append(now, d); err != nil {
			s.logf("persona: %s: append decision: %v", t.Pilot, err)
		}
	}
}

// evaluate fills the Decision's output, choice, violations and drop reason
// from one tier's result, running the insult judge on an acting-tier reply
// that passed CheckReply. It reports whether the answer is clean.
func (s *service) evaluate(ctx context.Context, d *declog.Decision, res budget.Result, pl plan, recent []string, maxWords int, acting bool, now time.Time) bool {
	switch {
	case res.Skipped != "":
		d.DropReason = res.Skipped
		return false
	case res.Err != nil:
		s.logf("persona: %s %s call: %v", d.Pilot, res.Tier, res.Err)
		d.DropReason = "model_error"
		return false
	}
	if pl.contract == render.ContractChoice {
		thought, choice, err := model.ParseChoice(res.Resp.Text, pl.candidates)
		d.Output = res.Resp.Text
		if err != nil {
			d.Violations = []string{violationContract}
			d.DropReason = "guard"
			return false
		}
		d.Output, d.Choice = thought, choice
		return true
	}
	line, err := model.ParseReply(res.Resp.Text, maxWords)
	if err != nil {
		d.Output = res.Resp.Text
		d.Violations = []string{violationContract}
		d.DropReason = "guard"
		return false
	}
	d.Output = line
	for _, v := range guard.CheckReply(line, ReplyGuardContext(s.cfg, GuardInput{
		Channel: pl.channel, OutsideTarget: pl.senderName, OutsideNames: pl.outside, Recent: recent,
		Examples: pl.examples, Source: pl.source,
	})) {
		d.Violations = append(d.Violations, v.Rule)
	}
	// Local-tier lines are never candidates to send, so they are not judged.
	if len(d.Violations) == 0 && acting {
		v, cost := s.judge(ctx, d.Pilot, line, now)
		d.CostUSD += cost
		if v != "" {
			d.Violations = append(d.Violations, v)
		}
	}
	if len(d.Violations) > 0 {
		d.DropReason = "guard"
		// The judge runs only on an otherwise clean line, so a judge
		// failure is the sole violation: count it under its own reason.
		if v := d.Violations[0]; len(d.Violations) == 1 && (v == violationJudgeError || v == violationJudgeUnavailable) {
			d.DropReason = v
		}
		return false
	}
	return true
}

// judge runs the insult judge on line through the Claude model, reserving
// and settling its spend under tier "claude" for pilot. It returns "" when
// the line is clean, "insult", "judge_error" (the call failed or the answer
// had no verdict) or "judge_unavailable" (no call could be made) — the last
// two fail closed — and the settled cost.
func (s *service) judge(ctx context.Context, pilot, line string, now time.Time) (string, float64) {
	r := s.d.Router
	m := r.Acting[model.TierClaude]
	if m == nil || r.Ledger == nil {
		return violationJudgeUnavailable, 0
	}
	price, ok := r.Price[m.Name()]
	if !ok {
		return violationJudgeUnavailable, 0
	}
	est := price.Cost(spec.EstimateTokens(line)+judgePromptTokens, guard.JudgeMaxTokens)
	id, ok, err := r.Ledger.Reserve(model.TierClaude, pilot, est, now)
	if err != nil || !ok {
		return violationJudgeUnavailable, 0
	}
	mm := &meteredModel{Model: m}
	verdict, jerr := guard.NewClaudeJudge(mm).Verdict(ctx, line)
	cost, release := budget.SettleAmount(price, est, mm.resp, mm.err)
	if !mm.called {
		cost, release = 0, true
	}
	if release {
		cost = 0
		if err := r.Ledger.Release(id); err != nil {
			s.logf("persona: release judge reservation: %v", err)
		}
	} else if err := r.Ledger.Settle(id, cost); err != nil {
		s.logf("persona: settle judge reservation: %v", err)
	}
	switch verdict {
	case guard.VerdictClean:
		return "", cost
	case guard.VerdictInsult:
		return violationInsult, cost
	}
	s.logf("persona: %s judge: %v", pilot, jerr)
	return violationJudgeError, cost
}

// meteredModel remembers the last response so the judge's usage can be
// settled (the Judge interface returns only a verdict).
type meteredModel struct {
	model.Model
	resp   model.Response
	err    error
	called bool
}

func (m *meteredModel) Complete(ctx context.Context, r model.Request) (model.Response, error) {
	resp, err := m.Model.Complete(ctx, r)
	m.resp, m.err, m.called = resp, err, true
	return resp, err
}

// plan chooses the contract for a trigger, or returns a drop reason.
func (s *service) plan(t wake.Trigger, p *spec.Persona, pres presence.Presence) (plan, string) {
	rec := declog.TriggerRec{Kind: string(t.Kind), System: t.System, POI: t.POI}
	switch t.Kind {
	case wake.KindAddressed, wake.KindAmbient:
		return s.chatPlan(t, p, rec)
	case wake.KindHeartbeat, wake.KindArrival:
		st := pres.Status
		switch {
		case !st.Docked:
			return plan{}, "not_docked"
		case onHunt(st.StandingBehavior, st.Activity):
			return plan{}, "on_hunt"
		case pres.POIID == "":
			return plan{}, "no_station"
		}
		poiName := poiDisplayName(st.POI, pres.POIID)
		text := HeartbeatTriggerText(poiName)
		if t.Kind == wake.KindArrival {
			text = ArrivalTriggerText(st.System, poiName)
		}
		// Where the trigger happened; a trigger without ids is judged
		// where the pilot is now.
		sys, poi := t.System, t.POI
		if sys == "" {
			sys, poi = pres.SystemID, pres.POIID
		}
		return plan{
			contract:   render.ContractChoice,
			candidates: []string{choiceNone, restAtPrefix + pres.POIID},
			trigger:    text, rec: rec,
			reach: reachPOI, sys: sys, poi: poi,
		}, ""
	case wake.KindKill:
		if !p.Policy.Speech[killChannel].On {
			return plan{}, "channel"
		}
		return plan{
			contract: render.ContractReply, channel: killChannel, speech: true,
			trigger: KillTriggerText(t.Event),
			rec:     rec,
			reach:   channelReach(killChannel), sys: t.System, poi: t.POI,
		}, ""
	case wake.KindFleet:
		return s.fleetPlan(t, p, rec)
	case wake.KindOpener:
		return s.openerPlan(t, p, rec, pres)
	}
	return plan{}, "unsupported_" + string(t.Kind)
}

// chatPlan builds a reply plan for outside chat. Addressed chat answers the
// last message naming the pilot; ambient chat answers the last message only
// when its content touches the pilot's topics or relationships.
func (s *service) chatPlan(t wake.Trigger, p *spec.Persona, rec declog.TriggerRec) (plan, string) {
	if len(t.Messages) == 0 {
		return plan{}, "empty"
	}
	name, aka := s.names(t.Pilot)
	target := t.Messages[len(t.Messages)-1]
	ambient := t.Kind == wake.KindAmbient
	if !ambient {
		for _, m := range t.Messages {
			if wake.Addresses(m.Content, name, aka) {
				target = m
			}
		}
	} else if !s.onTopic(p, t.Messages) {
		return plan{}, "off_topic"
	}
	pl := plan{
		contract: render.ContractReply, channel: target.Channel, speech: true,
		ambient: ambient, sender: s.d.Hasher.ID(target.SenderID), senderName: target.Sender,
		reach: channelReach(target.Channel), sys: target.SystemID, poi: target.POIID,
	}
	rec.Omitted = t.Omitted
	for _, m := range t.Messages {
		h := s.d.Hasher.ID(m.SenderID)
		if !slices.Contains(rec.OutsideIDs, h) {
			rec.OutsideIDs = append(rec.OutsideIDs, h)
		}
		if m.Sender != "" && !slices.Contains(pl.outside, m.Sender) {
			pl.outside = append(pl.outside, m.Sender)
		}
		rec.OutsideText = append(rec.OutsideText, m.Content)
	}
	pl.trigger = ChatTriggerText(t.Messages)
	pl.rec = rec
	return pl, ""
}

// stopwords are ignored when matching ambient chat to a persona's topics.
var stopwords = map[string]bool{
	"about": true, "after": true, "also": true, "been": true, "every": true, "from": true,
	"have": true, "into": true, "just": true, "like": true, "more": true, "never": true,
	"only": true, "over": true, "some": true, "than": true, "that": true, "their": true,
	"them": true, "then": true, "there": true, "they": true, "this": true, "were": true,
	"what": true, "when": true, "where": true, "which": true, "while": true, "with": true,
	"would": true, "your": true,
}

func keywords(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if len([]rune(w)) >= 4 && !stopwords[w] {
			out = append(out, w)
		}
	}
	return out
}

// onTopic reports keyword overlap between the messages and the pilot's
// topics, relationship notes and the names of the people they relate to.
func (s *service) onTopic(p *spec.Persona, msgs []mbox.Message) bool {
	vocab := map[string]bool{}
	add := func(text string) {
		for _, w := range keywords(text) {
			vocab[w] = true
		}
	}
	for _, t := range p.Prompt.Topics {
		add(t)
	}
	for id, note := range p.Relationships {
		add(note)
		add(s.nameFor(id))
	}
	for _, m := range msgs {
		for _, w := range keywords(m.Content) {
			if vocab[w] {
				return true
			}
		}
	}
	return false
}

func onHunt(behavior, activity string) bool {
	return strings.Contains(strings.ToLower(behavior), "hunt") ||
		strings.Contains(strings.ToLower(activity), "hunt")
}

// poiDisplayName returns the status's POI as a place name, or "" when it is
// only the POI's id (the worker reports the id there today): an id is never
// shown to the model as a name, and no name is invented.
func poiDisplayName(statusPOI, poiID string) string {
	if statusPOI == "" || statusPOI == poiID {
		return ""
	}
	return statusPOI
}

func (s *service) nameFor(agentID string) string {
	if s.d.Identity == nil {
		return ""
	}
	return s.d.Identity.NameFor(agentID)
}

func (s *service) crew(p *spec.Persona) *spec.Crew {
	if p.Crew == "" {
		return nil
	}
	c, err := spec.LoadCrew(s.d.personasDir(), p.Crew)
	if err != nil {
		s.logOnce("crew:"+p.Crew, "persona: crew %s: %v", p.Crew, err)
		return nil
	}
	return &c
}

func (s *service) doctrine(p *spec.Persona) *spec.Doctrine {
	if p.Doctrine == "" {
		return nil
	}
	d, err := spec.LoadDoctrine(s.d.personasDir(), p.Doctrine)
	if err != nil {
		s.logOnce("doctrine:"+p.Doctrine, "persona: doctrine %s: %v", p.Doctrine, err)
		return nil
	}
	return &d
}

// situation describes the pilot from its presence file (our own worker's
// data). Present lists the other live pilots in the same system. render
// sanitises these fields (they can carry player-chosen station names).
func (s *service) situation(pilot string, pres presence.Presence) render.Situation {
	st := pres.Status
	sit := render.Situation{
		System: st.System, POI: st.POI, Docked: st.Docked,
		ShipClass: st.ShipClass, Activity: st.Activity,
	}
	for id, o := range s.pres {
		if id != pilot && o.Status.System != "" && o.Status.System == st.System {
			sit.Present = append(sit.Present, id)
		}
	}
	sort.Strings(sit.Present)
	return sit
}

func (s *service) modelName(res budget.Result, acting bool) string {
	if res.Resp.Model != "" {
		return res.Resp.Model
	}
	if acting {
		if m := s.d.Router.Acting[res.Tier]; m != nil {
			return m.Name()
		}
		return ""
	}
	if s.d.Router.Local != nil {
		return s.d.Router.Local.Name()
	}
	return ""
}

func (s *service) log(pilot string) *declog.Log {
	l := s.logs[pilot]
	if l == nil {
		l = declog.NewLog(filepath.Join(s.d.agentsDir(), pilot))
		s.logs[pilot] = l
	}
	return l
}

func seed(pilot string, now time.Time) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(pilot))
	return h.Sum64() ^ uint64(now.UnixNano())
}

// history is what the pilot's decision log says it would already have sent.
type history struct {
	recent []string       // reply lines, oldest first, at most recentLines
	depth  map[string]int // today's exchanges per hashed outside sender
	// openers is today's would-send scripted openers.
	openers int
}

// history reads the last historyDays of the pilot's decision log.
func (s *service) history(pilot string, now time.Time) history {
	h := history{depth: map[string]int{}}
	dir := filepath.Join(s.d.agentsDir(), pilot, declog.DecisionsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return h
	}
	today := dayOf(now)
	oldest := dayOf(now.AddDate(0, 0, -historyDays))
	var names []string
	for _, e := range entries {
		day, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if ok && !e.IsDir() && day >= oldest && day <= today {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		s.readHistoryFile(filepath.Join(dir, name), strings.TrimSuffix(name, ".jsonl") == today, &h)
	}
	if len(h.recent) > recentLines {
		h.recent = h.recent[len(h.recent)-recentLines:]
	}
	return h
}

func (s *service) readHistoryFile(path string, today bool, h *history) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		var d declog.Decision
		if json.Unmarshal(sc.Bytes(), &d) != nil || d.Type != "decision" ||
			!d.WouldSend || d.Contract != string(render.ContractReply) || d.Output == "" {
			continue
		}
		h.recent = append(h.recent, d.Output)
		if today && d.Trigger.Kind == string(wake.KindOpener) {
			h.openers++
		}
		if today {
			for _, id := range d.Trigger.OutsideIDs {
				h.depth[id]++
			}
		}
	}
}
