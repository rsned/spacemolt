package dashboard

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Status describes one registered module for the ⚙ page.
type Status struct {
	ID, Title, Base string
	Enabled, Shown  bool
	Mounted         bool
	Err             string
	MountTook       time.Duration
}

// Launcher owns the module set, config and shell routes.
type Launcher struct {
	cfg     Config
	cfgPath string
	modules []Module
	home    http.Handler
	alerts  http.Handler

	mu      sync.Mutex
	mounted map[string]bool
	errs    map[string]string
	took    map[string]time.Duration
}

// NewLauncher builds a Launcher. It panics on a reserved or duplicate module id.
func NewLauncher(cfg Config, cfgPath string, modules []Module, home, alerts http.Handler) *Launcher {
	seen := map[string]bool{}
	for _, m := range modules {
		id := m.ID()
		if id == "" || strings.Contains(id, "/") || reservedIDs[id] {
			panic(fmt.Sprintf("dashboard: invalid or reserved module id %q", id))
		}
		if seen[id] {
			panic(fmt.Sprintf("dashboard: duplicate module id %q", id))
		}
		seen[id] = true
	}
	return &Launcher{
		cfg: cfg, cfgPath: cfgPath, modules: modules, home: home, alerts: alerts,
		mounted: map[string]bool{}, errs: map[string]string{}, took: map[string]time.Duration{},
	}
}

func baseOf(id string) string { return "/" + id + "/" }

// Handler mounts every enabled module and the shell routes. ctx is passed to
// each Mount so modules can stop background work.
func (l *Launcher) Handler(ctx context.Context) http.Handler {
	root := http.NewServeMux()
	l.shellRoutes(root)
	root.Handle("GET /{$}", l.home)
	root.Handle("GET /alerts", l.alerts)

	for _, m := range l.modules {
		id := m.ID()
		if !l.cfg.entry(id).Enabled {
			continue
		}
		base := baseOf(id)
		sub := http.NewServeMux()
		ent := l.cfg.entry(id)
		start := time.Now()
		err := safeMount(ctx, m, sub, ModuleConfig{Base: base, Settings: ent.Settings})
		took := time.Since(start)
		l.mu.Lock()
		l.took[id] = took
		if err != nil {
			l.errs[id] = err.Error()
			l.mu.Unlock()
			log.Printf("dashboard: module %s failed to mount: %v", id, err)
			continue
		}
		l.mounted[id] = true
		l.mu.Unlock()
		root.Handle(base, http.StripPrefix("/"+id, sub))
		root.HandleFunc("/"+id, func(w http.ResponseWriter, r *http.Request) {
			target := base
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
		})
	}
	return root
}

func safeMount(ctx context.Context, m Module, mux *http.ServeMux, cfg ModuleConfig) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mount panic: %v", r)
		}
	}()
	return m.Mount(ctx, mux, cfg)
}

// Close closes every mounted module.
func (l *Launcher) Close() error {
	l.mu.Lock()
	var mods []Module
	for _, m := range l.modules {
		if l.mounted[m.ID()] {
			mods = append(mods, m)
		}
	}
	l.mu.Unlock()
	var errs []error
	for _, m := range mods {
		if err := m.Close(); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", m.ID(), err))
		}
	}
	return errors.Join(errs...)
}

// Statuses reports every registered module in registry order.
func (l *Launcher) Statuses() []Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Status, 0, len(l.modules))
	for _, m := range l.modules {
		id := m.ID()
		ent := l.cfg.entry(id)
		out = append(out, Status{
			ID: id, Title: m.Title(), Base: baseOf(id),
			Enabled: ent.Enabled, Shown: ent.Shown,
			Mounted: l.mounted[id], Err: l.errs[id], MountTook: l.took[id],
		})
	}
	return out
}
