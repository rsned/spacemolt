package guard

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/rsned/spacemolt/pkg/persona/spec"
)

// The shipped persona content lives in the repository's data directory. A
// line the guard would block is a content defect: these tests run every
// example and voice line through CheckReply with the shipped lexicon.
const contentRoot = "../../../data"

var contentCohort = []string{"pirate-1", "pirate-2", "pirate-3", "pirate-4", "pirate-5", "prophet-1", "prophet-2",
	"trader-1", "trader-3", "trader-4", "trader-5", "trader-6"}

// voiceFile is the shape of data/personas/voice/<pilot>.yaml.
type voiceFile struct {
	Pilot    string `yaml:"pilot"`
	Name     string `yaml:"name"`
	MaxWords int    `yaml:"max_words"`
	Good     []string
	Bad      []struct {
		Line string `yaml:"line"`
		Why  string `yaml:"why"`
	}
}

func contentDirs(t *testing.T) (agentsDir, personasDir string) {
	t.Helper()
	agentsDir = filepath.Join(contentRoot, "agents")
	personasDir = filepath.Join(contentRoot, "personas")
	if _, err := os.Stat(filepath.Join(personasDir, "voice")); errors.Is(err, fs.ErrNotExist) {
		t.Skip("no persona content in the data directory")
	}
	return agentsDir, personasDir
}

func loadStrict(t *testing.T, path string, out any) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func shippedLexicon(t *testing.T, personasDir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(personasDir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Lexicon []string `yaml:"lexicon"`
	}
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Lexicon) == 0 {
		t.Fatal("config.yaml has an empty lexicon")
	}
	return cfg.Lexicon
}

// checkSpoken requires a line a pilot may say to pass every CheckReply rule
// on system chat (the strictest channel) and to fit the pilot's word cap.
func checkSpoken(t *testing.T, where, line string, maxWords int, lexicon []string) {
	t.Helper()
	if vs := CheckReply(line, ReplyCtx{Channel: "system", Lexicon: lexicon}); len(vs) > 0 {
		t.Errorf("%s: guard blocks %q: %v", where, line, vs)
	}
	if n := len(strings.Fields(line)); n > maxWords {
		t.Errorf("%s: %d words, max %d: %q", where, n, maxWords, line)
	}
}

func TestShippedCohortLinesPassGuard(t *testing.T) {
	agentsDir, personasDir := contentDirs(t)
	lexicon := shippedLexicon(t, personasDir)
	for _, id := range contentCohort {
		t.Run(id, func(t *testing.T) {
			p, err := spec.LoadPersona(agentsDir, id)
			if err != nil {
				t.Fatal(err)
			}
			if p.Enabled {
				t.Errorf("persona ships enabled; enabling is the operator's act")
			}
			if strings.TrimSpace(p.Prompt.Cover) == "" {
				t.Errorf("persona has no cover line")
			}
			for _, ex := range p.Prompt.Examples {
				checkSpoken(t, "example", ex, p.Policy.MaxWords, lexicon)
			}

			var v voiceFile
			loadStrict(t, filepath.Join(personasDir, "voice", id+".yaml"), &v)
			if v.Pilot != id || v.Name != p.Prompt.Name || v.MaxWords != p.Policy.MaxWords {
				t.Errorf("voice header %q/%q/%d does not match persona %q/%q/%d",
					v.Pilot, v.Name, v.MaxWords, id, p.Prompt.Name, p.Policy.MaxWords)
			}
			if n := len(v.Good); n < 10 || n > 15 {
				t.Errorf("%d good voice lines, want 10-15", n)
			}
			if n := len(v.Bad); n != 5 {
				t.Errorf("%d bad voice lines, want 5", n)
			}
			for _, g := range v.Good {
				checkSpoken(t, "voice good", g, p.Policy.MaxWords, lexicon)
				if slices.Contains(p.Prompt.Examples, g) {
					t.Errorf("voice good line is also a prompt example (must be held out): %q", g)
				}
			}
			// Bad lines are bad for voice, length, fiction or targeting, never
			// for obscenity or shouting.
			for _, b := range v.Bad {
				if strings.TrimSpace(b.Why) == "" {
					t.Errorf("bad line without a reason: %q", b.Line)
				}
				if profaneWord(b.Line, nil) || hasShout(b.Line) {
					t.Errorf("bad line is profane or shouts: %q", b.Line)
				}
			}
		})
	}
}

// Crew cards and doctrine decks are rendered into every prompt; they must
// carry no profanity and no lexicon term the pilots are barred from saying.
func TestShippedCardsAndDecksAreClean(t *testing.T) {
	_, personasDir := contentDirs(t)
	lexicon := shippedLexicon(t, personasDir)
	clean := func(where, text string) {
		t.Helper()
		for _, v := range CheckReply(text, ReplyCtx{Channel: "faction", Lexicon: lexicon}) {
			if v.Rule != "length" {
				t.Errorf("%s: %v in %q", where, v, text)
			}
		}
	}
	agentsDir := filepath.Join(contentRoot, "agents")
	for _, id := range contentCohort {
		p, err := spec.LoadPersona(agentsDir, id)
		if err != nil {
			t.Fatal(err)
		}
		pp := p.Prompt
		fields := append([]string{pp.Name, pp.Ship, pp.Role, pp.Origin, pp.Cover}, pp.AKA...)
		for _, list := range [][]string{pp.Voice, pp.Catchphrases, pp.Wants, pp.Hates, pp.Code, pp.Topics} {
			fields = append(fields, list...)
		}
		for _, rel := range p.Relationships {
			fields = append(fields, rel)
		}
		for _, f := range fields {
			if f != "" {
				clean(id+" prompt", f)
			}
		}
	}
	for _, crew := range []string{"blackbeard", "spark", "architects"} {
		c, err := spec.LoadCrew(personasDir, crew)
		if err != nil {
			t.Fatal(err)
		}
		clean("crew "+crew, c.Card)
		for _, r := range c.Rivals {
			clean("crew "+crew+" rival", r)
		}
	}
	for _, faith := range []string{"spark", "architects"} {
		d, err := spec.LoadDoctrine(personasDir, faith)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(d.Cards); n < 18 || n > 24 {
			t.Errorf("doctrine %s has %d cards, want 18-24", faith, n)
		}
		for _, card := range d.Cards {
			clean("doctrine "+faith, card)
		}
	}
}
