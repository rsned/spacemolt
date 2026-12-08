package service

import (
	"hash/fnv"
	"sort"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/declog"
	"github.com/rsned/spacemolt/pkg/persona/presence"
	"github.com/rsned/spacemolt/pkg/persona/render"
	"github.com/rsned/spacemolt/pkg/persona/spec"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

// This file is the shadow echo: a simulation, in shadow mode only, of our
// pilots hearing each other. The live game never shows it (own-fleet chat is
// filtered and shadow lines are never sent), so without it a shadow run has
// no exchanges between pilots to read.
//
// A would-send reply line is queued and, on the next tick, offered to the
// enrolled pilots who could have heard it on its channel. Code picks at most
// one of them to answer; the answer is an ordinary reply decision under the
// ordinary caps, and is itself echoed until the exchange reaches
// caps.max_depth. A scripted opener gives a pilot something to say first.
// Every decision this causes is logged with Synthetic set.

// fleetSenderPrefix marks a ledger sender id as one of our own pilots, so
// per_sender_day limits each pair of pilots like any other correspondent.
const fleetSenderPrefix = "fleet:"

// echo is one would-send line waiting to be heard.
type echo struct {
	speaker  string // agent id
	channel  string
	sys, poi string // where it was said, as game ids
	text     string
	id       string // the speaker's Decision id
	depth    int    // place in the exchange; 1 = the line that started it
}

func (s *service) echoOn() bool { return s.shadow() && s.cfg.Echo.Enabled }

// queueEcho queues the acting tier's would-send line d for the next tick.
// Private lines have no audience among our pilots and are not echoed.
func (s *service) queueEcho(d declog.Decision, pl plan) {
	if !s.echoOn() || pl.channel == "private" || d.Output == "" {
		return
	}
	s.echoes = append(s.echoes, echo{
		speaker: d.Pilot, channel: pl.channel, sys: pl.sys, poi: pl.poi,
		text: d.Output, id: d.ID, depth: pl.depth + 1,
	})
}

// hearers returns the live pilots other than speaker who have an enabled
// persona speaking on channel and would hear a line said on it at (sys, poi):
// the same station for local, the same system for system chat, the same crew
// for the faction channel (the crew stands in for the faction, whose real
// membership the service does not know). Sorted by id.
func (s *service) hearers(speaker, channel, sys, poi string, live map[string]bool) []string {
	sp := s.personas[speaker]
	var out []string
	for id, p := range s.personas {
		if id == speaker || !live[id] || p == nil || !p.Enabled || !p.Policy.Speech[channel].On {
			continue
		}
		switch channelReach(channel) {
		case reachAnywhere:
			if channel != "faction" || sp == nil || sp.Crew == "" || sp.Crew != p.Crew {
				continue
			}
		default:
			cur, ok := s.pres[id]
			if !ok || locationDrop(channelReach(channel), sys, poi, cur) != "" {
				continue
			}
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// fleetTriggers drains the queued echoes into at most one fleet trigger each.
func (s *service) fleetTriggers(live map[string]bool, now time.Time) []wake.Trigger {
	queued := s.echoes
	s.echoes = nil
	var out []wake.Trigger
	busy := map[string]bool{} // one answer per pilot per tick
	for _, e := range queued {
		if e.depth >= s.cfg.Caps.MaxDepth {
			s.tally.drop(e.speaker, "echo_depth")
			continue
		}
		who := s.responder(e, live, busy, now)
		if who == "" {
			s.tally.drop(e.speaker, "echo_unanswered")
			continue
		}
		busy[who] = true
		out = append(out, wake.Trigger{
			Kind: wake.KindFleet, Pilot: who, At: now, System: e.sys, POI: e.poi,
			Event: map[string]any{
				"speaker": e.speaker, "channel": e.channel, "text": e.text,
				"reply_to": e.id, "depth": e.depth,
			},
		})
	}
	return out
}

// responder picks who answers e, or "". A hearer qualifies when the line
// names them (score 3), when they have a relationship note about the speaker
// (2) or when the line touches their topics (1). The best-scoring hearer the
// engagement caps would allow wins; ties fall in an order fixed by the line's
// id, so a rerun picks the same pilot.
func (s *service) responder(e echo, live, busy map[string]bool, now time.Time) string {
	type cand struct {
		id    string
		score int
		tie   uint64
	}
	var cands []cand
	for _, id := range s.hearers(e.speaker, e.channel, e.sys, e.poi, live) {
		if busy[id] {
			continue
		}
		p := s.personas[id]
		name, aka := s.names(id)
		score := 0
		switch {
		case wake.Addresses(e.text, name, aka):
			score = 3
		case p.Relationships[e.speaker] != "":
			score = 2
		case s.touches(p, e.text):
			score = 1
		}
		if score == 0 {
			continue
		}
		h := fnv.New64a()
		_, _ = h.Write([]byte(e.id + "|" + id))
		cands = append(cands, cand{id, score, h.Sum64()})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].tie < cands[j].tie
	})
	for _, c := range cands {
		cp := s.personas[c.id].Policy.Speech[e.channel]
		if ok, _ := s.d.Ledger.AllowChannel(c.id, e.channel, cp.MaxPerDay, now); !ok {
			continue
		}
		if ok, _ := s.d.Ledger.Allow(c.id, fleetSenderPrefix+e.speaker, e.depth+1, false, now); ok {
			return c.id
		}
	}
	return ""
}

// touches reports keyword overlap between text and the pilot's topics.
func (s *service) touches(p *spec.Persona, text string) bool {
	vocab := map[string]bool{}
	for _, t := range p.Prompt.Topics {
		for _, w := range keywords(t) {
			vocab[w] = true
		}
	}
	for _, w := range keywords(text) {
		if vocab[w] {
			return true
		}
	}
	return false
}

// fleetPlan builds the reply plan for a fleet-echo trigger.
func (s *service) fleetPlan(t wake.Trigger, p *spec.Persona, rec declog.TriggerRec) (plan, string) {
	speaker, _ := t.Event["speaker"].(string)
	channel, _ := t.Event["channel"].(string)
	text, _ := t.Event["text"].(string)
	replyTo, _ := t.Event["reply_to"].(string)
	depth, _ := t.Event["depth"].(int)
	if speaker == "" || text == "" {
		return plan{}, "empty"
	}
	if !p.Policy.Speech[channel].On {
		return plan{}, "channel"
	}
	name, _ := s.names(speaker)
	if name == "" {
		name = speaker
	}
	rec.FleetSpeaker, rec.FleetText, rec.ReplyTo, rec.Depth = speaker, text, replyTo, depth
	return plan{
		contract: render.ContractReply, channel: channel, speech: true,
		sender:  fleetSenderPrefix + speaker,
		trigger: FleetTriggerText(name, channel, text), rec: rec,
		reach: channelReach(channel), sys: t.System, poi: t.POI,
		synthetic: true, fleet: true, depth: depth,
	}, ""
}

// openers emits a scripted-opener trigger for each live pilot whose opener
// time has come and who has someone in earshot. First attempts are spread
// across one OpenerEvery so the pilots do not all speak on the same tick.
func (s *service) openers(live map[string]bool, now time.Time) []wake.Trigger {
	every := s.cfg.Echo.OpenerEvery
	if s.cfg.Echo.OpenerPerDay <= 0 || every <= 0 {
		return nil
	}
	ids := make([]string, 0, len(live))
	for id := range live {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []wake.Trigger
	for i, id := range ids {
		next, ok := s.nextOpener[id]
		if !ok {
			s.nextOpener[id] = now.Add(every * time.Duration(i+1) / time.Duration(len(ids)+1))
			continue
		}
		if now.Before(next) {
			continue
		}
		s.nextOpener[id] = now.Add(every)
		p := s.personas[id]
		pres, okPres := s.pres[id]
		if p == nil || !p.Enabled || !okPres {
			continue
		}
		channel, heard := s.openerAudience(id, pres, live)
		if channel == "" {
			s.tally.drop(id, "opener_alone")
			continue
		}
		out = append(out, wake.Trigger{
			Kind: wake.KindOpener, Pilot: id, At: now, System: pres.SystemID, POI: pres.POIID,
			Event: map[string]any{"channel": channel, "in_earshot": heard},
		})
	}
	return out
}

// openerAudience picks the narrowest channel the pilot speaks on that has
// another of our pilots in earshot, and returns it with those pilots.
func (s *service) openerAudience(pilot string, pres presence.Presence, live map[string]bool) (string, []string) {
	p := s.personas[pilot]
	for _, ch := range []string{"local", "system", "faction"} {
		if !p.Policy.Speech[ch].On {
			continue
		}
		if heard := s.hearers(pilot, ch, pres.SystemID, pres.POIID, live); len(heard) > 0 {
			return ch, heard
		}
	}
	return "", nil
}

// openerPlan builds the reply plan for a scripted opener.
func (s *service) openerPlan(t wake.Trigger, p *spec.Persona, rec declog.TriggerRec, pres presence.Presence) (plan, string) {
	channel, _ := t.Event["channel"].(string)
	heard, _ := t.Event["in_earshot"].([]string)
	if !p.Policy.Speech[channel].On {
		return plan{}, "channel"
	}
	if onHunt(pres.Status.StandingBehavior, pres.Status.Activity) {
		return plan{}, "on_hunt"
	}
	names := make([]string, 0, len(heard))
	for _, id := range heard {
		if n, _ := s.names(id); n != "" {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return plan{}, "opener_alone"
	}
	return plan{
		contract: render.ContractReply, channel: channel, speech: true,
		trigger: OpenerTriggerText(channel, names), rec: rec,
		reach: channelReach(channel), sys: t.System, poi: t.POI,
		synthetic: true,
	}, ""
}
