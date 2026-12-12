package dashboard

import (
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"gopkg.in/yaml.v3"
)

// cfgMu guards every Config mutation and every config file write.
var cfgMu sync.Mutex

// ModuleEntry is one module's config section.
type ModuleEntry struct {
	Enabled bool
	Shown   bool
	// Settings holds the remaining keys, decoded by the module itself.
	Settings yaml.Node

	// setEnabled/setShown record that the yaml section named the key, so
	// LoadConfig can give an unnamed key the module's default.
	setEnabled, setShown bool
}

// Config is the launcher configuration (data/dashboard.yaml).
type Config struct {
	Addr    string                 `yaml:"addr"`
	Modules map[string]ModuleEntry `yaml:"modules"`
}

// UnmarshalYAML splits enabled/shown from the module's own settings.
func (e *ModuleEntry) UnmarshalYAML(n *yaml.Node) error {
	e.Enabled, e.Shown = true, true
	e.Settings = yaml.Node{}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("module section must be a mapping (line %d)", n.Line)
	}
	rest := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		switch k.Value {
		case "enabled":
			if err := v.Decode(&e.Enabled); err != nil {
				return err
			}
			e.setEnabled = true
		case "shown":
			if err := v.Decode(&e.Shown); err != nil {
				return err
			}
			e.setShown = true
		default:
			rest.Content = append(rest.Content, k, v)
		}
	}
	if len(rest.Content) > 0 {
		e.Settings = *rest
	}
	return nil
}

// MarshalYAML writes enabled and shown followed by the module's settings.
func (e ModuleEntry) MarshalYAML() (any, error) {
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	add := func(k string, v bool) {
		m.Content = append(m.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprint(v)})
	}
	add("enabled", e.Enabled)
	add("shown", e.Shown)
	if e.Settings.Kind == yaml.MappingNode {
		m.Content = append(m.Content, e.Settings.Content...)
	}
	return m, nil
}

// DefaultConfig builds the default Config for modules. Each module may
// implement DefaultSettingser; "enabled" and "shown" keys default to true.
func DefaultConfig(addr string, modules []Module) Config {
	cfg := Config{Addr: addr, Modules: map[string]ModuleEntry{}}
	for _, m := range modules {
		ent := ModuleEntry{Enabled: true, Shown: true}
		if ds, ok := m.(DefaultSettingser); ok {
			rest := map[string]any{}
			for k, v := range ds.DefaultSettings() {
				switch k {
				case "enabled":
					if b, ok := v.(bool); ok {
						ent.Enabled = b
					}
				case "shown":
					if b, ok := v.(bool); ok {
						ent.Shown = b
					}
				default:
					rest[k] = v
				}
			}
			if len(rest) > 0 {
				var n yaml.Node
				if err := n.Encode(rest); err == nil {
					ent.Settings = n
				}
			}
		}
		cfg.Modules[m.ID()] = ent
	}
	return cfg
}

// LoadConfig reads path. A missing file yields defaults, which are written
// once. A corrupt file yields defaults and an error and is left untouched.
// Modules known to defaults but absent from the file get their defaults.
func LoadConfig(path string, defaults func() Config) (cfg Config, wroteDefaults bool, err error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	data, rerr := os.ReadFile(path)
	if errors.Is(rerr, os.ErrNotExist) {
		cfg = defaults()
		if werr := writeConfigLocked(path, cfg); werr != nil {
			return cfg, false, werr
		}
		return cfg, true, nil
	}
	if rerr != nil {
		return defaults(), false, rerr
	}
	if uerr := yaml.Unmarshal(data, &cfg); uerr != nil {
		return defaults(), false, fmt.Errorf("parse %s: %w", path, uerr)
	}
	def := defaults()
	if cfg.Addr == "" {
		cfg.Addr = def.Addr
	}
	if cfg.Modules == nil {
		cfg.Modules = map[string]ModuleEntry{}
	}
	for id, ent := range def.Modules {
		have, ok := cfg.Modules[id]
		if !ok {
			cfg.Modules[id] = ent
			continue
		}
		// A section that does not say enabled/shown takes the module default
		// (market and craft default to disabled).
		if !have.setEnabled {
			have.Enabled = ent.Enabled
		}
		if !have.setShown {
			have.Shown = ent.Shown
		}
		cfg.Modules[id] = have
	}
	for id := range cfg.Modules {
		if _, ok := def.Modules[id]; !ok {
			log.Printf("dashboard: config module %q is not a known module; ignored", id)
		}
	}
	return cfg, false, nil
}

// ErrUnknownModule is returned by SetShown for an id not in the config.
var ErrUnknownModule = errors.New("unknown module")

// SetShown updates a module's shown flag in memory and persists the file.
func (c *Config) SetShown(path, id string, shown bool) error {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	ent, ok := c.Modules[id]
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownModule, id)
	}
	ent.Shown = shown
	if path != "" {
		// Persist first, from a copy, so a failed write leaves memory (and
		// the ⚙ page) matching the file.
		next := Config{Addr: c.Addr, Modules: make(map[string]ModuleEntry, len(c.Modules))}
		maps.Copy(next.Modules, c.Modules)
		next.Modules[id] = ent
		if err := writeConfigLocked(path, next); err != nil {
			return err
		}
	}
	c.Modules[id] = ent
	return nil
}

// entry returns a module's entry under the lock; missing means enabled+shown.
func (c *Config) entry(id string) ModuleEntry {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	if ent, ok := c.Modules[id]; ok {
		return ent
	}
	return ModuleEntry{Enabled: true, Shown: true}
}

// writeConfigLocked writes atomically (temp file + rename). Caller holds cfgMu.
func writeConfigLocked(path string, cfg Config) error {
	out, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
		return mkErr
	}
	tmp, err := os.CreateTemp(dir, ".dashboard-*.yaml")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(out); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
