// Command pnl-roll keeps the profit-and-loss ledger: it rolls the action log
// into data/pnl.db and freezes each week's statements (JSON plus printable
// HTML) once the week has been over for 48 hours.
//
// It only reads data/assets.db, data/market.db and the knowledge DB, all
// opened read-only; it writes the pnl db and the statements directory.
//
//	pnl-roll --once                  roll and freeze, then exit
//	pnl-roll --watch                 roll now, then every day at 03:00 UTC
//	pnl-roll --once --refreeze 2026-W52   rewrite one frozen week
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"
	_ "modernc.org/sqlite"

	"github.com/rsned/spacemolt/pkg/dashboard/balances"
	"github.com/rsned/spacemolt/pkg/pnl"
)

// rollAt is the time of day (UTC) of the daily roll: late enough that the
// previous day is complete and most session.daily_balance readings, which
// close it and are logged over the first hours of the day, are in.
const rollAt = 3 * time.Hour

// fileConfig is the optional --config yaml.
type fileConfig struct {
	TradingFleets []string          `yaml:"trading_fleets"`
	CostCenters   []string          `yaml:"cost_centers"`
	FleetNames    map[string]string `yaml:"fleet_names"`
	OwnStations   map[string]string `yaml:"own_stations"` // base id -> faction id
}

type options struct {
	assetsDB, marketDB, kbDB, pnlDB string
	fleetDir, statements            string
	stationRecords                  string
	cfg                             fileConfig
}

func main() {
	var o options
	flag.StringVar(&o.assetsDB, "assets-db", "data/assets.db", "Path to assets.db (opened read-only)")
	flag.StringVar(&o.marketDB, "market-db", "data/market.db", `Path to market.db for memo fuel prices, read-only ("" skips)`)
	flag.StringVar(&o.kbDB, "kb-db", "data/spacemolt-knowledge.db", `Path to the knowledge DB for memo material prices, read-only ("" skips)`)
	flag.StringVar(&o.pnlDB, "pnl-db", "data/pnl.db", "Path to the pnl ledger (created if missing)")
	flag.StringVar(&o.fleetDir, "fleet-dir", "data/overmind", "Directory of *-fleet.yaml files (agent -> fleet)")
	flag.StringVar(&o.statements, "statements", "data/pnl/statements", "Directory for frozen weekly statements")
	flag.StringVar(&o.stationRecords, "station-records", "data/stations", `Directory of station record sets read for past treasury readings ("" skips)`)
	configPath := flag.String("config", "", "Optional yaml: trading_fleets, cost_centers, fleet_names, own_stations")
	once := flag.Bool("once", false, "Roll and freeze once, then exit (the default)")
	watch := flag.Bool("watch", false, "Roll now, then every day at 03:00 UTC until SIGINT/SIGTERM")
	refreeze := flag.String("refreeze", "", "Week id (YYYY-Www) to freeze again, replacing its files")
	flag.Parse()

	logger := log.New(os.Stdout, "[pnl-roll] ", log.LstdFlags)
	if *once && *watch {
		logger.Fatal("--once and --watch are exclusive")
	}
	if *refreeze != "" {
		if _, err := pnl.ParseWeekID(*refreeze); err != nil {
			logger.Fatal(err)
		}
	}
	if *configPath != "" {
		b, err := os.ReadFile(*configPath)
		if err != nil {
			logger.Fatalf("config: %v", err)
		}
		if err := yaml.Unmarshal(b, &o.cfg); err != nil {
			logger.Fatalf("config %s: %v", *configPath, err)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger, o, *refreeze); err != nil {
		logger.Printf("roll failed: %v", err)
		if !*watch {
			stop()
			os.Exit(1)
		}
	}
	if !*watch {
		return
	}
	for {
		now := time.Now()
		timer := time.NewTimer(nextRun(now).Sub(now))
		select {
		case <-ctx.Done():
			timer.Stop()
			logger.Printf("signal received, shutting down")
			return
		case <-timer.C:
		}
		if err := run(ctx, logger, o, ""); err != nil {
			if ctx.Err() != nil {
				logger.Printf("signal received, shutting down")
				return
			}
			logger.Printf("roll failed: %v", err)
		}
	}
}

// nextRun returns the first 03:00 UTC strictly after now.
func nextRun(now time.Time) time.Time {
	now = now.UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Add(rollAt)
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// run rolls the ledger and freezes the weeks that are due, logging one line.
func run(ctx context.Context, logger *log.Logger, o options, refreeze string) (err error) {
	start := time.Now()
	assets, err := openRO(o.assetsDB)
	if err != nil {
		return fmt.Errorf("open %s: %w", o.assetsDB, err)
	}
	defer func() { err = errors.Join(err, assets.Close()) }()
	var market, kb *sql.DB
	if o.marketDB != "" {
		if market, err = openRO(o.marketDB); err != nil {
			return fmt.Errorf("open %s: %w", o.marketDB, err)
		}
		defer func() { err = errors.Join(err, market.Close()) }()
	}
	if o.kbDB != "" {
		if kb, err = openRO(o.kbDB); err != nil {
			return fmt.Errorf("open %s: %w", o.kbDB, err)
		}
		defer func() { err = errors.Join(err, kb.Close()) }()
	}
	if dir := filepath.Dir(o.pnlDB); dir != "" {
		if err = os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	st, err := pnl.Open(o.pnlDB)
	if err != nil {
		return fmt.Errorf("open %s: %w", o.pnlDB, err)
	}
	defer func() { err = errors.Join(err, st.Close()) }()

	now := time.Now()
	res, err := pnl.Roll(ctx, assets, st, pnl.RollOptions{
		FleetOf:        balances.FleetsFromDir(o.fleetDir),
		OwnStations:    o.cfg.OwnStations,
		StationRecords: o.stationRecords,
		Now:            now,
	})
	if err != nil {
		return fmt.Errorf("roll: %w", err)
	}
	tags, err := pnl.FactionTags(ctx, assets)
	if err != nil {
		return err
	}
	cfg := pnl.Config{TradingFleets: o.cfg.TradingFleets, CostCenters: o.cfg.CostCenters,
		FleetNames: o.cfg.FleetNames, FactionTags: tags}
	frozen, err := pnl.FreezeDue(ctx, st, cfg, market, kb, o.statements, now, refreeze)
	if err != nil {
		return err
	}
	rng := "nothing"
	if res.Days > 0 {
		rng = res.From + ".." + res.To
	}
	logger.Printf("rolled %d day(s) %s, %d unclassified, froze %d week(s) %v, took %s",
		res.Days, rng, res.Unclassified, len(frozen), frozen, time.Since(start).Round(time.Second))
	return nil
}

// openRO opens an existing SQLite file read-only by absolute path.
func openRO(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}
