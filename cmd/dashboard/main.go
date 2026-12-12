// Command dashboard serves every fleet dashboard as a module on one port.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rsned/spacemolt/pkg/dashboard"
)

// registry lists every known module, in nav order. Later tasks append here.
func registry() []dashboard.Module { return nil }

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

	home := textHandler("home")
	alerts := textHandler("alerts")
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

func textHandler(s string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(s))
	})
}
