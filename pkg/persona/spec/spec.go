// Package spec defines the persona file schema, its loaders and the lint rules.
package spec

// Persona is one pilot's persona.yaml.
type Persona struct {
	ID        string `yaml:"id"`
	Enabled   bool   `yaml:"enabled"`
	Archetype string `yaml:"archetype"`
	Crew      string `yaml:"crew"`
	// Doctrine optionally names a faith whose deck
	// (<personas root>/doctrines/<faith>/deck.yaml) is rendered for the pilot.
	Doctrine      string            `yaml:"doctrine"`
	Prompt        Prompt            `yaml:"prompt"`
	Relationships map[string]string `yaml:"relationships"`
	Policy        Policy            `yaml:"policy"`
}

// Prompt is the section rendered into every model call.
type Prompt struct {
	Name         string   `yaml:"name"`
	AKA          []string `yaml:"aka"`
	Pronouns     string   `yaml:"pronouns"`
	Ship         string   `yaml:"ship"`
	Role         string   `yaml:"role"`
	Origin       string   `yaml:"origin"`
	Cover        string   `yaml:"cover"`
	Voice        []string `yaml:"voice"`
	Examples     []string `yaml:"examples"`
	Catchphrases []string `yaml:"catchphrases"`
	Wants        []string `yaml:"wants"`
	Hates        []string `yaml:"hates"`
	Code         []string `yaml:"code"`
	Topics       []string `yaml:"topics"`
}

// Policy is read by code and never rendered.
type Policy struct {
	MoveWeights map[string]float64       `yaml:"move_weights"`
	Speech      map[string]ChannelPolicy `yaml:"speech"`
	MaxWords    int                      `yaml:"max_words"`
	Never       []string                 `yaml:"never"`
}

// ChannelPolicy limits speech on one channel. MaxPostsPerDay applies to the forum.
type ChannelPolicy struct {
	On             bool `yaml:"on"`
	MaxPerDay      int  `yaml:"max_per_day"`
	MaxPostsPerDay int  `yaml:"max_posts_per_day"`
}

// Crew is data/personas/crews/<id>.yaml.
type Crew struct {
	ID      string   `yaml:"id"`
	Name    string   `yaml:"name"`
	Faction string   `yaml:"faction"`
	Members []string `yaml:"members"`
	Card    string   `yaml:"card"`
	Rivals  []string `yaml:"rivals"`
}

// Archetype is one entry of data/personas/archetypes.yaml.
type Archetype struct {
	Moves          []string           `yaml:"moves"`
	DefaultWeights map[string]float64 `yaml:"default_weights"`
}

// Doctrine is data/personas/doctrines/<faith>/deck.yaml.
type Doctrine struct {
	Faith string   `yaml:"faith"`
	Cards []string `yaml:"cards"`
}
