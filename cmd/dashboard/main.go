// Command dashboard serves every fleet dashboard as a module on one port.
package main

import (
	"context"
	"errors"
	"flag"
	"html"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/dashboard/craft"
	homepage "github.com/rsned/spacemolt/pkg/dashboard/home"
	"github.com/rsned/spacemolt/pkg/dashboard/lines"
	"github.com/rsned/spacemolt/pkg/dashboard/market"
	"github.com/rsned/spacemolt/pkg/dashboard/overmind"
	"github.com/rsned/spacemolt/pkg/dashboard/stations"
)

// registry lists every known module, in nav order. Later tasks append here.
func registry() []dashboard.Module {
	return []dashboard.Module{lines.New(), stations.New(), overmind.New(), market.New(), craft.New()}
}

// dashboardDefaults is the config written when none exists.
func dashboardDefaults() dashboard.Config { return dashboard.DefaultConfig(":8090", registry()) }

func main() {
	cfgPath := flag.String("config", "data/dashboard.yaml", "launcher config file")
	addrFlag := flag.String("addr", "", "listen address (overrides the config file)")
	flag.Parse()

	modules := registry()
	cfg, wrote, err := dashboard.LoadConfig(*cfgPath, func() dashboard.Config {
		return dashboard.DefaultConfig(":8090", modules)
	})
	if err != nil {
		log.Printf("dashboard: config %s: %v (using defaults, file untouched)", *cfgPath, err)
	}
	if wrote {
		log.Printf("dashboard: wrote default config to %s", *cfgPath)
	}
	addr := cfg.Addr
	if *addrFlag != "" {
		addr = *addrFlag
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	home, alerts, homeCloser, herr := homepage.New(homeSources())
	if herr != nil {
		log.Printf("dashboard: home page unavailable: %v", herr)
		home, alerts = errorHandler(herr), errorHandler(herr)
	} else {
		defer func() { _ = homeCloser.Close() }()
	}
	l := dashboard.NewLauncher(cfg, *cfgPath, modules, home, alerts)
	srv := &http.Server{Addr: addr, Handler: l.Handler(ctx), ReadHeaderTimeout: 10 * time.Second}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if serr := srv.Shutdown(sctx); serr != nil {
			log.Printf("dashboard: shutdown: %v", serr)
		}
	}()

	log.Printf("dashboard: listening on %s", addr)
	err = srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		<-shutdownDone // let in-flight requests drain before closing modules
		if cerr := l.Close(); cerr != nil {
			log.Printf("dashboard: close: %v", cerr)
		}
		return
	}
	log.Printf("dashboard: %v", err)
	stop()
	<-shutdownDone
	if cerr := l.Close(); cerr != nil {
		log.Printf("dashboard: close: %v", cerr)
	}
	os.Exit(1)
}

// homeSources holds the default data paths Home reads, relative to the
// directory the dashboard runs from.
func homeSources() homepage.Sources {
	return homepage.Sources{
		AssetsDB:    "data/assets.db",
		AgentsDir:   "data/agents",
		OvermindDir: "data/overmind",
		Catalog:     "data/game-api/latest/catalog_facilities.json",
		FactionID:   "e727c0e918d994c72db2978fe5b18edc", // CRFT
	}
}

// errorHandler is the Home fallback when its data cannot be opened. The
// launcher and its modules keep running.
func errorHandler(err error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8"><title>Home unavailable</title>` +
			`<script src="/_shell/nav.js"></script><body style="font:14px system-ui;background:#12151b;color:#d8dee9;padding:48px 16px">` +
			`<h1>Home unavailable</h1><p>` + html.EscapeString(err.Error()) + `</p>`))
	})
}
