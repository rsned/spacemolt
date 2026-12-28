// Command dashboard serves every fleet dashboard as a module on one port.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rsned/spacemolt/pkg/dashboard"
	"github.com/rsned/spacemolt/pkg/dashboard/balances"
	"github.com/rsned/spacemolt/pkg/dashboard/craft"
	homepage "github.com/rsned/spacemolt/pkg/dashboard/home"
	"github.com/rsned/spacemolt/pkg/dashboard/lines"
	"github.com/rsned/spacemolt/pkg/dashboard/market"
	"github.com/rsned/spacemolt/pkg/dashboard/overmind"
	"github.com/rsned/spacemolt/pkg/dashboard/pnl"
	"github.com/rsned/spacemolt/pkg/dashboard/resources"
	"github.com/rsned/spacemolt/pkg/dashboard/stations"
)

// registry lists every known module, in nav order.
func registry() []dashboard.Module {
	return []dashboard.Module{lines.New(), stations.New(), overmind.New(), market.New(), craft.New(), resources.New(), balances.New(), pnl.New()}
}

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

	build := func(ctx context.Context) (http.Handler, func() error) {
		home, alerts, homeCloser, herr := homepage.New(homeSources())
		if herr != nil {
			log.Printf("dashboard: home page unavailable: %v", herr)
			home, alerts = errorHandler(herr), errorHandler(herr)
		}
		l := dashboard.NewLauncher(cfg, *cfgPath, modules, home, alerts)
		h := l.Handler(ctx)
		return h, func() error {
			err := l.Close()
			if homeCloser != nil {
				err = errors.Join(err, homeCloser.Close())
			}
			return err
		}
	}
	if err := serve(ctx, addr, build); err != nil {
		log.Printf("dashboard: %v", err)
		stop()
		os.Exit(1)
	}
}

// listenError explains a failed Listen so the operator knows the fix.
func listenError(addr string, err error) error {
	return fmt.Errorf("cannot listen on %s: %w (is the address already in use? pick another with -addr or addr: in data/dashboard.yaml)", addr, err)
}

// serve binds addr FIRST, so a taken port fails before any module mounts or
// opens a database, then builds the handler and serves until ctx is done.
func serve(ctx context.Context, addr string, build func(context.Context) (http.Handler, func() error)) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return listenError(addr, err)
	}
	return serveOn(ctx, ln, build)
}

func serveOn(ctx context.Context, ln net.Listener, build func(context.Context) (http.Handler, func() error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	handler, closeAll := build(ctx)
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer scancel()
		if serr := srv.Shutdown(sctx); serr != nil {
			log.Printf("dashboard: shutdown: %v", serr)
		}
	}()

	log.Printf("dashboard: listening on %s", ln.Addr())
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
		<-shutdownDone // let in-flight requests drain before closing modules
	} else {
		cancel()
		<-shutdownDone
	}
	if cerr := closeAll(); cerr != nil {
		log.Printf("dashboard: close: %v", cerr)
	}
	return err
}

// dashboardDefaults is the config written when none exists.
func dashboardDefaults() dashboard.Config { return dashboard.DefaultConfig(":8090", registry()) }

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
