// Package enroll loads the persona-layer allowlist of agents that may speak
// in character.
package enroll

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"gopkg.in/yaml.v3"
)

// DefaultPath is where the enrollment file lives, relative to the repo root.
const DefaultPath = "data/personas/enrolled.yaml"

// Denylist names agents that are never enrolled, even if listed in the file.
var Denylist = []string{"craftsman-1", "the_banker"}

// Enrollment is the set of pilots enrolled in the persona layer.
type Enrollment struct {
	Pilots []string `yaml:"pilots"`
}

// Load reads the enrollment file at path. A missing file yields an empty
// enrollment and no error.
func Load(path string) (Enrollment, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Enrollment{}, nil
		}
		return Enrollment{}, fmt.Errorf("read enrollment %s: %w", path, err)
	}
	var e Enrollment
	if err := yaml.Unmarshal(b, &e); err != nil {
		return Enrollment{}, fmt.Errorf("parse enrollment %s: %w", path, err)
	}
	return e, nil
}

// Has reports whether agentID is enrolled. Denylisted agents are never enrolled.
func (e Enrollment) Has(agentID string) bool {
	if slices.Contains(Denylist, agentID) {
		return false
	}
	return slices.Contains(e.Pilots, agentID)
}
