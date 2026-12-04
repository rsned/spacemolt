package huntdata

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"os"
	"time"
)

// Splits. A sortie is in exactly one, or in none while it has not ended.
const (
	SplitTrain      = "train"
	SplitValidation = "validation"
	SplitTest       = "test"
	SplitPostFreeze = "post_freeze"
	SplitNone       = ""
)

// Manifest fixes the split. Once saved, a sortie that ended before FrozenAt
// never changes split.
type Manifest struct {
	FrozenAt      time.Time `json:"frozen_at"`
	Cutoff        time.Time `json:"cutoff"`
	TestFrom      time.Time `json:"test_from"`
	ValidationMod int       `json:"validation_mod"`
	// Provisional marks a manifest computed for one run and not saved.
	Provisional bool `json:"provisional,omitempty"`
}

// NewManifest puts the last fifth of the ended sorties, by start time, in
// test. sorties must be in start order.
func NewManifest(sorties []Sortie, now time.Time) Manifest {
	m := Manifest{FrozenAt: now, Cutoff: Cutoff, TestFrom: now, ValidationMod: 10}
	var ended []Sortie
	for _, s := range sorties {
		if s.Ended {
			ended = append(ended, s)
		}
	}
	if i := len(ended) * 8 / 10; i < len(ended) {
		m.TestFrom = ended[i].Start
	}
	return m
}

// Split names the split s belongs to.
func (m Manifest) Split(s Sortie) string {
	switch {
	case !s.Ended:
		return SplitNone
	case !m.Provisional && s.End.After(m.FrozenAt):
		// Decided by the end: a sortie running at the freeze must not join
		// the frozen test set when it finishes.
		return SplitPostFreeze
	case !s.Start.Before(m.TestFrom):
		return SplitTest
	}
	h := fnv.New32a()
	h.Write([]byte(s.ID))                                              //nolint:errcheck // hash.Hash never fails
	if m.ValidationMod > 0 && h.Sum32()%uint32(m.ValidationMod) == 0 { //nolint:gosec // small positive modulus
		return SplitValidation
	}
	return SplitTrain
}

// LoadManifest reads a saved manifest; ok is false when path does not exist.
func LoadManifest(path string) (m Manifest, ok bool, err error) {
	b, err := os.ReadFile(path) //nolint:gosec // operator-supplied output directory
	if errors.Is(err, os.ErrNotExist) {
		return m, false, nil
	}
	if err != nil {
		return m, false, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, false, err
	}
	return m, true, nil
}

// Save writes the manifest to path.
func (m Manifest) Save(path string) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644) //nolint:gosec // dataset files are not secret
}
