// Package craft is the dashboard module serving the live craft-plan view:
// each dispatched plan's DAG as a mermaid flowchart plus a progress table. It
// re-reads every *.state.json in the plans directory on each request.
package craft

import (
	"context"
	"embed"
	"fmt"
	"log"
	"net/http"

	"github.com/rsned/spacemolt/pkg/craftdash"
	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/overmind/plans"
)

//go:embed assets/mermaid.min.js
var assetsFS embed.FS

// options are the module's settings; the defaults are the old craft-dashboard
// flag defaults.
type options struct {
	PlansDir string `yaml:"plans_dir"` // directory of *.state.json plan-run files
	Refresh  int    `yaml:"refresh"`   // auto-refresh interval in seconds (0 disables)
}

func defaultOptions() options {
	return options{PlansDir: "data/overmind/craft-plans", Refresh: 30}
}

// Module is the craft-plan dashboard as a launcher module.
type Module struct{ opt options }

// New returns the craft module.
func New() dashboard.Module { return &Module{opt: defaultOptions()} }

// ID implements dashboard.Module.
func (*Module) ID() string { return "craft" }

// Title implements dashboard.Module.
func (*Module) Title() string { return "Craft plans" }

// FullBleed implements dashboard.Module.
func (*Module) FullBleed() bool { return false }

// DefaultSettings implements dashboard.DefaultSettingser. The module is off
// until the operator enables it.
func (*Module) DefaultSettings() map[string]any {
	d := defaultOptions()
	return map[string]any{"enabled": false, "plans_dir": d.PlansDir, "refresh": d.Refresh}
}

// Mount registers the page and the mermaid asset. It holds no resources.
func (m *Module) Mount(_ context.Context, mux *http.ServeMux, cfg dashboard.ModuleConfig) error {
	opt := m.opt
	if cfg.Settings.Kind != 0 {
		if err := cfg.Settings.Decode(&opt); err != nil {
			return fmt.Errorf("craft: settings: %w", err)
		}
	}
	mux.Handle("/assets/", http.FileServer(http.FS(assetsFS)))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		runs, errs := plans.LoadAllRuns(opt.PlansDir)
		for _, e := range errs {
			log.Printf("craft: load error: %v", e)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if _, err := w.Write(craftdash.PageWithErrors(runs, errs, opt.Refresh)); err != nil {
			log.Printf("craft: write response: %v", err)
		}
	})
	return nil
}

// Close implements dashboard.Module; there is nothing to release.
func (*Module) Close() error { return nil }
