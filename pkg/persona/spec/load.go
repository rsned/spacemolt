package spec

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

func loadYAML(path string, out any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	// KnownFields makes a misspelled or unknown key a load error.
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// LoadPersona reads <agentsDir>/<id>/persona.yaml.
func LoadPersona(agentsDir, id string) (Persona, error) {
	var p Persona
	err := loadYAML(filepath.Join(agentsDir, id, "persona.yaml"), &p)
	return p, err
}

// LoadCrew reads <root>/crews/<id>.yaml.
func LoadCrew(root, id string) (Crew, error) {
	var c Crew
	err := loadYAML(filepath.Join(root, "crews", id+".yaml"), &c)
	return c, err
}

// LoadArchetypes reads <root>/archetypes.yaml.
func LoadArchetypes(root string) (map[string]Archetype, error) {
	var a map[string]Archetype
	err := loadYAML(filepath.Join(root, "archetypes.yaml"), &a)
	return a, err
}

// LoadDoctrine reads <root>/doctrines/<faith>/deck.yaml.
func LoadDoctrine(root, faith string) (Doctrine, error) {
	var d Doctrine
	err := loadYAML(filepath.Join(root, "doctrines", faith, "deck.yaml"), &d)
	return d, err
}
