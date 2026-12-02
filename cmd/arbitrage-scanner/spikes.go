package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/rsned/spacemolt/pkg/market"
)

// runSpikes runs one spike pass (alerts to stdout) and prints active spikes.
func runSpikes(args []string) error {
	cfg := defaultScanArgs()
	fs := flag.NewFlagSet("spikes", flag.ContinueOnError)
	fs.StringVar(&cfg.dbPath, "market-db-path", cfg.dbPath, "path to market SQLite database")
	addSpikeFlags(fs, &cfg) // --spike-alert-log is accepted but ignored: alerts go to stdout
	asJSON := fs.Bool("json", false, "print active spikes as a JSON array")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ctx := context.Background()
	c, err := market.Open(market.Config{DBPath: cfg.dbPath})
	if err != nil {
		return fmt.Errorf("open %s: %w", cfg.dbPath, err)
	}
	defer func() { _ = c.Close() }()

	pass := &market.SpikePass{AssetsPath: cfg.assetsPath, Opts: cfg.spike, AlertLog: os.Stdout}
	if *asJSON {
		pass.AlertLog = os.Stderr // keep stdout valid JSON
	}
	if _, err = pass.Run(ctx, c); err != nil {
		fmt.Fprintf(os.Stderr, "spike pass error: %v\n", err)
	}
	rows, err := c.ActiveSpikes(ctx)
	if err != nil {
		return fmt.Errorf("spikes: %w", err)
	}
	if *asJSON {
		if rows == nil {
			rows = []market.SpikeRow{}
		}
		return json.NewEncoder(os.Stdout).Encode(rows)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "KIND\tITEM\tSTATION\tBID\tDEPTH\tRATIO\tOPERATOR\tFLEET\tCONSIGN"); err != nil {
		return err
	}
	for _, r := range rows {
		ratio := "new"
		if r.Baseline > 0 {
			ratio = fmtPrice(float64(int64(r.Ratio))) + "x"
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%v\n",
			r.Kind, r.ItemID, r.StationID, fmtPrice(r.Bid), fmtPrice(r.Depth), ratio,
			fmtPrice(r.OperatorUnits), fmtPrice(r.FleetUnits), r.Consignable); err != nil {
			return err
		}
	}
	return w.Flush()
}
