package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/service"
)

func runCount(args []string) int  { return serve(service.ModeCount, args) }
func runShadow(args []string) int { return serve(service.ModeShadow, args) }

// serve implements: persona count|shadow [--config path] [--root data]. It
// ticks every cfg.Tick until SIGINT/SIGTERM, finishing the current tick
// before it exits. Nothing is ever sent to the game.
func serve(mode string, args []string) int {
	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	cfgPath := fs.String("config", service.DefaultConfigPath, "persona service config")
	root := fs.String("root", "data", "data directory (agents under <root>/agents, persona state under <root>/personas)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := service.LoadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "persona:", err)
		return 2
	}
	cfg.Mode = mode
	cfg = cfg.ResolvePaths(*root)
	logger := log.New(os.Stderr, "", log.LstdFlags)
	deps, closeDeps, err := service.Open(cfg, *root, logger.Printf)
	if err != nil {
		fmt.Fprintln(os.Stderr, "persona:", err)
		return 1
	}
	defer func() {
		if err := closeDeps(); err != nil {
			logger.Printf("persona: close: %v", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ticker := time.NewTicker(cfg.Tick)
	defer ticker.Stop()
	deps.Ticks = ticker.C
	logger.Printf("persona: %s mode, tick %s, root %s", mode, cfg.Tick, *root)
	if err := service.Run(ctx, cfg, deps); err != nil {
		fmt.Fprintln(os.Stderr, "persona:", err)
		return 1
	}
	logger.Printf("persona: stopped")
	return 0
}
