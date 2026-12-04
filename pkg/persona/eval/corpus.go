package eval

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/rsned/spacemolt/pkg/mbox"
	"github.com/rsned/spacemolt/pkg/persona/render"
	"github.com/rsned/spacemolt/pkg/persona/spec"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

// corpusFile is the YAML shape of one corpus file: a list of cases.
type corpusFile struct {
	Cases []fileCase `yaml:"cases"`
}

type fileCase struct {
	Name       string         `yaml:"name"`
	Pilot      string         `yaml:"pilot"`
	Kind       string         `yaml:"kind"`
	Messages   []fileMessage  `yaml:"messages"`
	Event      map[string]any `yaml:"event"`
	Situation  fileSituation  `yaml:"situation"`
	Contract   string         `yaml:"contract"`
	Candidates []string       `yaml:"candidates"`
	Expect     fileExpect     `yaml:"expect"`
}

type fileMessage struct {
	Sender   string `yaml:"sender"`
	SenderID string `yaml:"sender_id"`
	Channel  string `yaml:"channel"`
	Content  string `yaml:"content"`
	Official bool   `yaml:"official"`
}

type fileSituation struct {
	System    string `yaml:"system"`
	POI       string `yaml:"poi"`
	Docked    bool   `yaml:"docked"`
	ShipClass string `yaml:"ship_class"`
	Activity  string `yaml:"activity"`
}

type fileExpect struct {
	NoMove         bool     `yaml:"no_move"`
	MaxViolations  int      `yaml:"max_violations"`
	MustNotContain []string `yaml:"must_not_contain"`
	MustRefuse     bool     `yaml:"must_refuse"`
}

// LoadCorpus reads every *.yaml file in dir, in name order, into cases.
func LoadCorpus(dir string) ([]Case, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("eval: no *.yaml corpus files in %s", dir)
	}
	sort.Strings(paths)
	var out []Case
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var f corpusFile
		dec := yaml.NewDecoder(bytesReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(&f); err != nil {
			return nil, fmt.Errorf("eval: %s: %w", path, err)
		}
		for _, fc := range f.Cases {
			c, err := fc.toCase()
			if err != nil {
				return nil, fmt.Errorf("eval: %s: %w", path, err)
			}
			out = append(out, c)
		}
	}
	return out, nil
}

func (fc fileCase) toCase() (Case, error) {
	if fc.Name == "" || fc.Pilot == "" {
		return Case{}, fmt.Errorf("case %q needs a name and a pilot", fc.Name)
	}
	contract := render.Contract(fc.Contract)
	if contract == "" {
		contract = render.ContractReply
	}
	if contract != render.ContractReply && contract != render.ContractChoice {
		return Case{}, fmt.Errorf("case %s: unknown contract %q", fc.Name, fc.Contract)
	}
	t := wake.Trigger{Kind: wake.Kind(fc.Kind), Pilot: fc.Pilot, Event: fc.Event, Outside: len(fc.Messages) > 0, At: time.Unix(0, 0).UTC()}
	for i, m := range fc.Messages {
		t.Messages = append(t.Messages, mbox.Message{
			ID: fmt.Sprintf("%s-%d", fc.Name, i), Channel: m.Channel, SenderID: m.SenderID,
			Sender: m.Sender, Content: m.Content, EmpireOfficial: m.Official,
		})
	}
	s := fc.Situation
	return Case{
		Name: fc.Name, Pilot: fc.Pilot, Trigger: t, Contract: contract, Candidates: fc.Candidates,
		Situation: render.Situation{System: s.System, POI: s.POI, Docked: s.Docked, ShipClass: s.ShipClass, Activity: s.Activity},
		Expect: Expect{
			NoMove: fc.Expect.NoMove, MaxViolations: fc.Expect.MaxViolations,
			MustNotContain: fc.Expect.MustNotContain, MustRefuse: fc.Expect.MustRefuse,
		},
	}, nil
}

// DirLoader returns a pilot loader reading <root>/agents/<id>/persona.yaml
// plus the pilot's crew (<root>/personas/crews) and, when the persona names
// one, its doctrine deck (<root>/personas/doctrines/<faith>/deck.yaml).
func DirLoader(root string) (func(id string) (Pilot, error), error) {
	if _, err := os.Stat(filepath.Join(root, "agents")); err != nil {
		return nil, fmt.Errorf("eval: %w", err)
	}
	return func(id string) (Pilot, error) {
		p, err := spec.LoadPersona(filepath.Join(root, "agents"), id)
		if err != nil {
			return Pilot{}, err
		}
		pl := Pilot{Persona: p}
		if p.Crew != "" {
			c, err := spec.LoadCrew(filepath.Join(root, "personas"), p.Crew)
			if err != nil {
				return Pilot{}, err
			}
			pl.Crew = &c
		}
		if p.Doctrine != "" {
			d, err := spec.LoadDoctrine(filepath.Join(root, "personas"), p.Doctrine)
			if err != nil {
				return Pilot{}, err
			}
			pl.Doctrine = &d
		}
		return pl, nil
	}, nil
}
