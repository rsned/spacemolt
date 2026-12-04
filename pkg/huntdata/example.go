package huntdata

import (
	"bytes"
	"encoding/json"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	"github.com/rsned/spacemolt/pkg/huntdecide"
)

// SystemPrompt opens every example.
const SystemPrompt = "You pick one option for a hunting ship in the game SpaceMolt. Reply with the option number only."

// Message is one chat turn.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Example is one training example: the chat, and what is known about the
// decision behind it.
type Example struct {
	Messages []Message   `json:"messages"`
	Meta     ExampleMeta `json:"meta"`
}

// ExampleMeta carries the score and its inputs as side columns, so filtering
// is a later choice. Chosen and Rule are 1-based option numbers; OptionIDs
// maps a number back to the recorded option id.
type ExampleMeta struct {
	SortieID   string             `json:"sortie_id"`
	AgentID    string             `json:"agent_id"`
	Seq        int                `json:"seq"`
	Kind       string             `json:"kind"`
	Split      string             `json:"split"`
	Source     string             `json:"source"`
	Propensity float64            `json:"propensity"`
	Score      float64            `json:"score"`
	Parts      map[string]float64 `json:"parts"`
	Chosen     int                `json:"chosen"`
	Rule       int                `json:"rule"`
	OptionIDs  []string           `json:"option_ids"`
	At         time.Time          `json:"at"`
}

// stateDropped are the state keys left out of the prompt: identity and build
// fields a model must not key on.
var stateDropped = []string{"agent_id", "worker_commit", "game_version", "tick"}

// BuildExample renders a scored decision; ok is false for any other status.
// Options are numbered 1..n, because a target's option ids are 36-character
// creature ids, and in an order shuffled per decision, because the worker
// lists the rule's pick first often enough that position alone gives the
// answer away.
func BuildExample(sc Scored, split string) (Example, bool) {
	if sc.Status != StatusScored {
		return Example{}, false
	}
	d := sc.Decision
	meta := ExampleMeta{
		SortieID: sc.SortieID, AgentID: sc.AgentID, Seq: sc.Seq, Kind: string(sc.Kind), Split: split,
		Source: sc.Source, Propensity: sc.Propensity, Score: sc.Score, Parts: sc.Parts, At: sc.At,
	}
	var user bytes.Buffer
	user.WriteString(`{"kind":`)
	user.Write(compact(string(sc.Kind)))
	user.WriteString(`,"state":`)
	user.Write(promptState(d.State))
	user.WriteString(`,"options":[`)
	for i, o := range shuffled(d.Options, sc.SortieID, sc.Seq) {
		meta.OptionIDs = append(meta.OptionIDs, o.ID)
		if o.ID == d.OptionID {
			meta.Chosen = i + 1
		}
		if o.ID == d.RuleOptionID {
			meta.Rule = i + 1
		}
		if i > 0 {
			user.WriteByte(',')
		}
		user.WriteString(`{"n":` + strconv.Itoa(i+1))
		keys := make([]string, 0, len(o.Features))
		for k := range o.Features {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			user.WriteByte(',')
			user.Write(compact(k))
			user.WriteByte(':')
			user.Write(compact(rounded(o.Features[k])))
		}
		user.WriteByte('}')
	}
	user.WriteString("]}")
	return Example{
		Messages: []Message{
			{Role: "system", Content: SystemPrompt},
			{Role: "user", Content: user.String()},
			{Role: "assistant", Content: strconv.Itoa(meta.Chosen)},
		},
		Meta: meta,
	}, true
}

// shuffled is opts in an order fixed by the decision's identity.
func shuffled(opts []huntdecide.Option, sortieID string, seq int) []huntdecide.Option {
	h := fnv.New64a()
	h.Write([]byte(sortieID + "/" + strconv.Itoa(seq))) //nolint:errcheck // hash.Hash never fails
	out := slices.Clone(opts)
	rand.New(rand.NewPCG(h.Sum64(), 0)).Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] }) //nolint:gosec // a fixed order, not a secret
	return out
}

// promptState is st as JSON without the dropped keys or weapon module ids.
func promptState(st *huntdecide.State) []byte {
	if st == nil {
		return []byte("{}")
	}
	var m map[string]any
	if err := json.Unmarshal(compact(st), &m); err != nil {
		return []byte("{}")
	}
	for _, k := range stateDropped {
		delete(m, k)
	}
	if ws, ok := m["weapons"].([]any); ok {
		for _, w := range ws {
			if wm, ok := w.(map[string]any); ok {
				delete(wm, "module_id")
			}
		}
	}
	return compact(m)
}

// rounded trims a float feature to 4 decimals: a danger score prints 18
// digits a small model cannot use.
func rounded(v any) any {
	if f, ok := v.(float64); ok {
		return math.Round(f*1e4) / 1e4
	}
	return v
}

// compact is v as one line of JSON with no HTML escaping; map keys sort.
func compact(v any) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return []byte("null")
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}
