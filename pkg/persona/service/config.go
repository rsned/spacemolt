// Package service runs the persona layer's loop. In this plan it never sends
// anything to the game: count mode tallies what would wake each pilot's
// persona, and shadow mode also asks the models what they would say and logs
// it to the decision log.
package service

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/rsned/spacemolt/pkg/persona/budget"
	"github.com/rsned/spacemolt/pkg/persona/guard"
	"github.com/rsned/spacemolt/pkg/persona/memory"
	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/wake"
)

// Modes.
const (
	ModeCount  = "count"
	ModeShadow = "shadow"
)

// DefaultConfigPath is the shipped config, relative to the repo root.
const DefaultConfigPath = "data/personas/config.yaml"

// Config is the service configuration.
type Config struct {
	Mode          string
	Tick          time.Duration
	Coalesce      time.Duration
	Heartbeat     time.Duration
	Claude        model.ClaudeConfig
	Gemini        model.GeminiConfig
	Acting        map[string]string
	Ollama        model.OllamaConfig
	Prices        map[string]budget.Price
	Ledger        budget.LedgerConfig
	Caps          guard.Caps
	Filter        wake.FilterConfig
	Lexicon       []string
	KnowledgeDB   string
	StatusPath    string
	LogRetainDays int
	Echo          EchoConfig
	TradeLeads    TradeLeadsConfig
	Memory        MemoryConfig
}

// MemoryConfig puts remembered events about the people present into a
// pilot's shadow prompt (from <root>/personas/memory.db).
type MemoryConfig struct {
	Enabled bool
	// MaxLines is how many remembered lines a prompt carries (1..5).
	MaxLines int
	// Since ignores events before it; zero = no cutoff.
	Since   time.Time
	Windows memory.Windows
	Stage   StageConfig
}

// StageConfig switches on the shadow-only stager: each tick, a docked pirate
// may stage a toll encounter with a merchant docked at the same POI. Staged
// events are read only in shadow mode.
type StageConfig struct {
	Enabled bool
	// PerDay caps each pirate's staged encounters per UTC day.
	PerDay int
	// Toll is the amount recorded for a staged toll_paid.
	Toll    int
	Weights memory.StageWeights
}

// EchoConfig switches on the shadow-only simulation that lets enrolled pilots
// hear each other: a would-send line is offered to the pilots who could have
// heard it, at most one of whom answers, and each pilot may say a scripted
// opening line now and then. Nothing is sent to the game either way.
type EchoConfig struct {
	Enabled bool
	// OpenerPerDay caps a pilot's would-send openers per UTC day; 0 = none.
	OpenerPerDay int
	// OpenerEvery is the time between a pilot's opener attempts.
	OpenerEvery time.Duration
}

// TradeLeadsConfig puts real, current trade leads from the market database
// into a merchant's reply prompt, so the prices it quotes are true ones (the
// guard's figure rule drops any other number).
type TradeLeadsConfig struct {
	Enabled bool
	// Max is how many leads a prompt carries.
	Max int
	// Channels are the reply channels that get leads. Public channels are
	// allowed (operator, 2026-12-08): market data is visible to every
	// player, and what wins a listing is a nearby empty hold, not the tip.
	Channels []string
}

// DefaultConfig returns the built-in defaults. StatusPath and KnowledgeDB
// are left empty: ResolvePaths places them under the data directory.
func DefaultConfig() Config {
	return Config{
		Mode:          ModeCount,
		Tick:          30 * time.Second,
		Coalesce:      4 * time.Minute,
		Heartbeat:     3 * time.Hour,
		Claude:        model.ClaudeConfig{Model: "claude-haiku-5-5"},
		Acting:        map[string]string{"default": model.TierClaude},
		Ollama:        model.OllamaConfig{BaseURL: "http://localhost:11434"},
		Prices:        budget.DefaultPrices(),
		Ledger:        budget.DefaultLedgerConfig(),
		Caps:          guard.DefaultCaps(),
		LogRetainDays: 90,
		Echo:          EchoConfig{OpenerPerDay: 2, OpenerEvery: 45 * time.Minute},
		TradeLeads:    TradeLeadsConfig{Max: 2, Channels: []string{"faction", "local", "system"}},
		Memory: MemoryConfig{
			MaxLines: 3,
			Windows:  memory.DefaultWindows(),
			Stage:    StageConfig{PerDay: 1, Toll: 1000, Weights: memory.DefaultStageWeights()},
		},
	}
}

// ActingTier returns the acting tier for pilot: its own entry in Acting, else
// the "default" entry, else "claude".
func (c Config) ActingTier(pilot string) string {
	if t := c.Acting[pilot]; t != "" {
		return t
	}
	if t := c.Acting["default"]; t != "" {
		return t
	}
	return model.TierClaude
}

// fileConfig is the YAML shape of config.yaml.
type fileConfig struct {
	Mode          string               `yaml:"mode"`
	Tick          time.Duration        `yaml:"tick"`
	Coalesce      time.Duration        `yaml:"coalesce"`
	Heartbeat     time.Duration        `yaml:"heartbeat"`
	KnowledgeDB   string               `yaml:"knowledge_db"`
	StatusPath    string               `yaml:"status_path"`
	LogRetainDays int                  `yaml:"log_retain_days"`
	Acting        map[string]string    `yaml:"acting"`
	Claude        fileAPIModel         `yaml:"claude"`
	Gemini        fileAPIModel         `yaml:"gemini"`
	Ollama        fileOllama           `yaml:"ollama"`
	Prices        map[string]filePrice `yaml:"prices"`
	Ledger        fileLedger           `yaml:"ledger"`
	Caps          fileCaps             `yaml:"caps"`
	Filter        fileFilter           `yaml:"filter"`
	Lexicon       []string             `yaml:"lexicon"`
	Echo          fileEcho             `yaml:"echo"`
	TradeLeads    fileTradeLeads       `yaml:"trade_leads"`
	Memory        fileMemory           `yaml:"memory"`
}

type fileMemory struct {
	Enabled  bool        `yaml:"enabled"`
	MaxLines int         `yaml:"max_lines"`
	Since    string      `yaml:"since"` // RFC 3339; "" = no cutoff
	Windows  fileWindows `yaml:"windows"`
	Stage    fileStage   `yaml:"stage"`
}

type fileWindows struct {
	Specific        time.Duration `yaml:"specific"`
	SpecificRefused time.Duration `yaml:"specific_refused"`
	Pattern         time.Duration `yaml:"pattern"`
	CoreDetail      time.Duration `yaml:"core_detail"`
	CoreKeep        time.Duration `yaml:"core_keep"`
}

type fileStage struct {
	Enabled bool        `yaml:"enabled"`
	PerDay  int         `yaml:"per_day"`
	Toll    int         `yaml:"toll"`
	Weights fileWeights `yaml:"weights"`
}

type fileWeights struct {
	Paid         float64 `yaml:"paid"`
	Refused      float64 `yaml:"refused"`
	RefusedFired float64 `yaml:"refused_fired"`
}

type fileTradeLeads struct {
	Enabled  bool     `yaml:"enabled"`
	Max      int      `yaml:"max"`
	Channels []string `yaml:"channels"`
}

type fileEcho struct {
	Enabled      bool          `yaml:"enabled"`
	OpenerPerDay int           `yaml:"opener_per_day"`
	OpenerEvery  time.Duration `yaml:"opener_every"`
}

type fileAPIModel struct {
	Model   string        `yaml:"model"`
	BaseURL string        `yaml:"base_url"`
	Timeout time.Duration `yaml:"timeout"`
}

type fileOllama struct {
	BaseURL   string        `yaml:"base_url"`
	Model     string        `yaml:"model"`
	KeepAlive string        `yaml:"keep_alive"`
	NumCtx    int           `yaml:"num_ctx"`
	Timeout   time.Duration `yaml:"timeout"`
	Think     bool          `yaml:"think"`
	UseFormat bool          `yaml:"use_format"`
}

type filePrice struct {
	InPerMTok  float64 `yaml:"in_per_mtok"`
	OutPerMTok float64 `yaml:"out_per_mtok"`
	AsOf       string  `yaml:"as_of"`
}

type fileLedger struct {
	DailyUSD         map[string]float64 `yaml:"daily_usd"`
	RolloverDays     int                `yaml:"rollover_days"`
	PerPilotDailyUSD float64            `yaml:"per_pilot_daily_usd"`
}

type fileCaps struct {
	PerPilotDay     int           `yaml:"per_pilot_day"`
	PerPilotHour    int           `yaml:"per_pilot_hour"`
	MinGap          time.Duration `yaml:"min_gap"`
	FleetDay        int           `yaml:"fleet_day"`
	PerSenderDay    int           `yaml:"per_sender_day"`
	MaxDepth        int           `yaml:"max_depth"`
	AmbientPerPilot int           `yaml:"ambient_per_pilot"`
}

type fileFilter struct {
	NPCSenderPatterns []string `yaml:"npc_sender_patterns"`
	AdPatterns        []string `yaml:"ad_patterns"`
}

func toFile(c Config) fileConfig {
	f := fileConfig{
		Mode: c.Mode, Tick: c.Tick, Coalesce: c.Coalesce, Heartbeat: c.Heartbeat,
		KnowledgeDB: c.KnowledgeDB, StatusPath: c.StatusPath, LogRetainDays: c.LogRetainDays,
		Acting:     map[string]string{},
		Claude:     fileAPIModel{Model: c.Claude.Model, BaseURL: c.Claude.BaseURL, Timeout: c.Claude.Timeout},
		Gemini:     fileAPIModel{Model: c.Gemini.Model, BaseURL: c.Gemini.BaseURL, Timeout: c.Gemini.Timeout},
		Ollama:     fileOllama{BaseURL: c.Ollama.BaseURL, Model: c.Ollama.Model, KeepAlive: c.Ollama.KeepAlive, NumCtx: c.Ollama.NumCtx, Timeout: c.Ollama.Timeout, Think: c.Ollama.Profile.Think, UseFormat: c.Ollama.Profile.UseFormat},
		Prices:     map[string]filePrice{},
		Ledger:     fileLedger{DailyUSD: map[string]float64{}, RolloverDays: c.Ledger.RolloverDays, PerPilotDailyUSD: c.Ledger.PerPilotDailyUSD},
		Caps:       fileCaps(c.Caps),
		Filter:     fileFilter{NPCSenderPatterns: c.Filter.NPCSenderPatterns, AdPatterns: c.Filter.AdPatterns},
		Lexicon:    c.Lexicon,
		Echo:       fileEcho(c.Echo),
		TradeLeads: fileTradeLeads(c.TradeLeads),
		Memory: fileMemory{
			Enabled: c.Memory.Enabled, MaxLines: c.Memory.MaxLines,
			Windows: fileWindows(c.Memory.Windows),
			Stage: fileStage{
				Enabled: c.Memory.Stage.Enabled, PerDay: c.Memory.Stage.PerDay, Toll: c.Memory.Stage.Toll,
				Weights: fileWeights(c.Memory.Stage.Weights),
			},
		},
	}
	if !c.Memory.Since.IsZero() {
		f.Memory.Since = c.Memory.Since.Format(time.RFC3339)
	}
	for k, v := range c.Acting {
		f.Acting[k] = v
	}
	for k, v := range c.Prices {
		f.Prices[k] = filePrice{InPerMTok: v.InPerMTok, OutPerMTok: v.OutPerMTok, AsOf: v.AsOf}
	}
	for k, v := range c.Ledger.DailyUSD {
		f.Ledger.DailyUSD[k] = v
	}
	return f
}

func fromFile(f fileConfig) (Config, error) {
	c := Config{
		Mode: f.Mode, Tick: f.Tick, Coalesce: f.Coalesce, Heartbeat: f.Heartbeat,
		KnowledgeDB: f.KnowledgeDB, StatusPath: f.StatusPath, LogRetainDays: f.LogRetainDays,
		Acting: f.Acting,
		Claude: model.ClaudeConfig{Model: f.Claude.Model, BaseURL: f.Claude.BaseURL, Timeout: f.Claude.Timeout},
		Gemini: model.GeminiConfig{Model: f.Gemini.Model, BaseURL: f.Gemini.BaseURL, Timeout: f.Gemini.Timeout},
		Ollama: model.OllamaConfig{
			BaseURL: f.Ollama.BaseURL, Model: f.Ollama.Model, KeepAlive: f.Ollama.KeepAlive,
			NumCtx: f.Ollama.NumCtx, Timeout: f.Ollama.Timeout,
			Profile: model.Profile{Think: f.Ollama.Think, UseFormat: f.Ollama.UseFormat},
		},
		Prices:     map[string]budget.Price{},
		Ledger:     budget.LedgerConfig{DailyUSD: f.Ledger.DailyUSD, RolloverDays: f.Ledger.RolloverDays, PerPilotDailyUSD: f.Ledger.PerPilotDailyUSD},
		Caps:       guard.Caps(f.Caps),
		Filter:     wake.FilterConfig{NPCSenderPatterns: f.Filter.NPCSenderPatterns, AdPatterns: f.Filter.AdPatterns},
		Lexicon:    f.Lexicon,
		Echo:       EchoConfig(f.Echo),
		TradeLeads: TradeLeadsConfig(f.TradeLeads),
		Memory: MemoryConfig{
			Enabled: f.Memory.Enabled, MaxLines: f.Memory.MaxLines,
			Windows: memory.Windows(f.Memory.Windows),
			Stage: StageConfig{
				Enabled: f.Memory.Stage.Enabled, PerDay: f.Memory.Stage.PerDay, Toll: f.Memory.Stage.Toll,
				Weights: memory.StageWeights(f.Memory.Stage.Weights),
			},
		},
	}
	for k, v := range f.Prices {
		c.Prices[k] = budget.Price{InPerMTok: v.InPerMTok, OutPerMTok: v.OutPerMTok, AsOf: v.AsOf}
	}
	if f.Memory.Since != "" {
		since, err := time.Parse(time.RFC3339, f.Memory.Since)
		if err != nil {
			return Config{}, fmt.Errorf("persona config: memory.since %q is not RFC 3339: %w", f.Memory.Since, err)
		}
		c.Memory.Since = since
	}
	return c, nil
}

// LoadConfig reads the YAML config at path over DefaultConfig. A key that is
// absent keeps its default; an unknown key is an error. Map entries (acting,
// prices, ledger.daily_usd) are merged into the defaults.
func LoadConfig(path string) (Config, error) {
	f := toFile(DefaultConfig())
	fh, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("persona config: %w", err)
	}
	defer func() { _ = fh.Close() }()
	dec := yaml.NewDecoder(fh)
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, fmt.Errorf("persona config %s: %w", path, err)
	}
	c, ferr := fromFile(f)
	if ferr != nil {
		return Config{}, ferr
	}
	return c, c.Validate()
}

// Validate checks the values the loop depends on. Paths are not checked:
// unset ones are filled by ResolvePaths.
func (c Config) Validate() error {
	switch {
	case c.Mode != ModeCount && c.Mode != ModeShadow:
		return fmt.Errorf("persona config: mode %q, want %q or %q", c.Mode, ModeCount, ModeShadow)
	case c.Tick <= 0, c.Coalesce <= 0, c.Heartbeat <= 0:
		return errors.New("persona config: tick, coalesce and heartbeat must be positive")
	case c.LogRetainDays <= 0:
		return errors.New("persona config: log_retain_days must be positive")
	case c.Echo.OpenerPerDay < 0:
		return errors.New("persona config: echo.opener_per_day must not be negative")
	case c.Echo.Enabled && c.Echo.OpenerPerDay > 0 && c.Echo.OpenerEvery <= 0:
		return errors.New("persona config: echo.opener_every must be positive when openers are on")
	}
	if err := guard.ValidateLexicon(c.Lexicon); err != nil {
		return fmt.Errorf("persona config: %w", err)
	}
	if err := c.Memory.validate(); err != nil {
		return err
	}
	return c.validateAmounts()
}

// validate checks the memory and stager settings.
func (m MemoryConfig) validate() error {
	w := m.Windows
	switch {
	case m.Enabled && (m.MaxLines < 1 || m.MaxLines > 5):
		return fmt.Errorf("persona config: memory.max_lines = %d, want 1..5", m.MaxLines)
	case w.Specific <= 0, w.SpecificRefused <= 0, w.Pattern <= 0, w.CoreDetail <= 0, w.CoreKeep <= 0:
		return errors.New("persona config: memory.windows must all be positive")
	case w.Specific > w.Pattern:
		return errors.New("persona config: memory.windows.specific must not exceed pattern")
	case w.CoreDetail > w.CoreKeep:
		return errors.New("persona config: memory.windows.core_detail must not exceed core_keep")
	case m.Stage.Enabled && !m.Enabled:
		return errors.New("persona config: memory.stage.enabled needs memory.enabled")
	case m.Stage.PerDay < 0:
		return errors.New("persona config: memory.stage.per_day must not be negative")
	case m.Stage.Toll < 0:
		return errors.New("persona config: memory.stage.toll must not be negative")
	}
	sw := m.Stage.Weights
	for _, v := range []float64{sw.Paid, sw.Refused, sw.RefusedFired} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("persona config: memory.stage.weights: %v, want finite and >= 0", sw)
		}
	}
	if m.Stage.Enabled && sw.Paid+sw.Refused+sw.RefusedFired == 0 {
		return errors.New("persona config: memory.stage.weights are all zero")
	}
	return nil
}

// validateAmounts rejects a price or spend allowance that is negative, NaN
// or infinite: the budget arithmetic would silently misbehave on any of them.
func (c Config) validateAmounts() error {
	bad := func(v float64) bool { return v < 0 || math.IsNaN(v) || math.IsInf(v, 0) }
	for _, id := range slices.Sorted(maps.Keys(c.Prices)) {
		if p := c.Prices[id]; bad(p.InPerMTok) || bad(p.OutPerMTok) {
			return fmt.Errorf("persona config: prices.%s: in %v / out %v per MTok, want finite and >= 0", id, p.InPerMTok, p.OutPerMTok)
		}
	}
	for _, tier := range slices.Sorted(maps.Keys(c.Ledger.DailyUSD)) {
		if v := c.Ledger.DailyUSD[tier]; bad(v) {
			return fmt.Errorf("persona config: ledger.daily_usd.%s = %v, want finite and >= 0", tier, v)
		}
	}
	if v := c.Ledger.PerPilotDailyUSD; bad(v) {
		return fmt.Errorf("persona config: ledger.per_pilot_daily_usd = %v, want finite and >= 0", v)
	}
	return nil
}

// ResolvePaths fills the unset paths under the data directory root:
// StatusPath <root>/personas/persona-status.json and KnowledgeDB
// <root>/spacemolt-knowledge.db. Paths set in the config are kept as given.
func (c Config) ResolvePaths(root string) Config {
	if c.StatusPath == "" {
		c.StatusPath = filepath.Join(root, "personas", "persona-status.json")
	}
	if c.KnowledgeDB == "" {
		c.KnowledgeDB = filepath.Join(root, "spacemolt-knowledge.db")
	}
	return c
}
