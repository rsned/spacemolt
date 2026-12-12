// Package dashboard is the launcher that hosts the fleet dashboards as
// in-process modules under path prefixes, behind one shared nav shell.
package dashboard

import (
	"context"
	"net/http"

	"gopkg.in/yaml.v3"
)

// Module is one dashboard hosted by the launcher.
type Module interface {
	// ID is the path prefix and config key, e.g. "lines".
	ID() string
	// Title is the nav label.
	Title() string
	// FullBleed modules get a floating menu button instead of the nav bar.
	FullBleed() bool
	// Mount registers routes on mux. The launcher strips the prefix, so the
	// module sees "/" as its root. It must return quickly; background work
	// should run until ctx is cancelled.
	Mount(ctx context.Context, mux *http.ServeMux, cfg ModuleConfig) error
	// Close releases databases and stops tickers.
	Close() error
}

// DefaultSettingser is optionally implemented by modules to supply their
// default config section. The keys "enabled" and "shown" (bool, default true)
// are honored by DefaultConfig; the remaining keys become the module's settings.
type DefaultSettingser interface {
	DefaultSettings() map[string]any
}

// ModuleConfig is handed to Mount.
type ModuleConfig struct {
	// Base is the module's path prefix, always with leading and trailing slash.
	Base string
	// Settings is the module's config section minus enabled/shown.
	Settings yaml.Node
}

// ModuleSettings is the launcher-owned part of a module's config section.
type ModuleSettings struct{ Enabled, Shown bool }

// reservedIDs may not be used as module ids.
var reservedIDs = map[string]bool{
	"modules": true,
	"alerts":  true,
	"_shell":  true,
	"healthz": true,
}
