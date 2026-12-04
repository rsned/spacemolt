// Command hunt-dataset turns the hunt fleet's decision records into a
// training dataset: decisions scored against their outcomes, chat-format
// examples split by sortie into train, validation and test, and a coverage
// report.
//
//	hunt-dataset                 # provisional split, nothing frozen
//	hunt-dataset --freeze        # fix the split in <out>/manifest.json
//
// Until a manifest exists the split is recomputed on every run (the last
// fifth of sorties by start time is test). --freeze writes the manifest once
// every decision kind has huntdata.FreezeFloor explored, scored decisions;
// after that no earlier sortie changes split, and sorties that end later go
// to post_freeze.jsonl.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/rsned/spacemolt/pkg/huntdata"
)

// splitFiles are the splits that get an example file, written even when empty.
var splitFiles = []string{huntdata.SplitTrain, huntdata.SplitValidation, huntdata.SplitTest, huntdata.SplitPostFreeze}

func main() {
	if err := run(os.Args[1:], os.Stdout, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "hunt-dataset:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer, now time.Time) error {
	fs := flag.NewFlagSet("hunt-dataset", flag.ContinueOnError)
	agentsDir := fs.String("agents-dir", "data/agents", "Directory holding <agent>/hunt-decisions/*.jsonl")
	outDir := fs.String("out", "data/hunt-dataset", "Directory the dataset files are written to")
	freeze := fs.Bool("freeze", false, "Fix the train/validation/test split in <out>/manifest.json")
	force := fs.Bool("force", false, "With --freeze: freeze even below the explored-decision floor")
	if err := fs.Parse(args); err != nil {
		return err
	}

	sorties, stats, err := huntdata.ReadSorties(*agentsDir, huntdata.Cutoff)
	if err != nil {
		return err
	}
	var scored []huntdata.Scored
	for _, s := range sorties {
		scored = append(scored, huntdata.ScoreSortie(s)...)
	}

	manifestPath := filepath.Join(*outDir, "manifest.json")
	m, frozen, err := huntdata.LoadManifest(manifestPath)
	if err != nil {
		return fmt.Errorf("%s: %w", manifestPath, err)
	}
	if err = os.MkdirAll(*outDir, 0o755); err != nil { //nolint:gosec // dataset files are not secret
		return err
	}
	switch {
	case *freeze && frozen:
		return fmt.Errorf("%s already exists (frozen %s): the split is fixed", manifestPath, m.FrozenAt.Format(time.RFC3339))
	case *freeze:
		m = huntdata.NewManifest(sorties, now)
		if cov := huntdata.BuildCoverage(sorties, scored, m, stats); !cov.ReadyToFreeze && !*force {
			return fmt.Errorf("not freezing: each kind needs %d explored, scored decisions (short by %v); --force overrides",
				huntdata.FreezeFloor, cov.ShortOf)
		}
		if err = m.Save(manifestPath); err != nil {
			return err
		}
		frozen = true
	case !frozen:
		m = huntdata.NewManifest(sorties, now)
		m.Provisional = true
	}

	splitOf := make(map[string]string, len(sorties))
	for _, s := range sorties {
		splitOf[s.ID] = m.Split(s)
	}
	examples := map[string][]any{}
	scoredRows := make([]any, 0, len(scored))
	for _, sc := range scored {
		scoredRows = append(scoredRows, sc)
		split := splitOf[sc.SortieID]
		if split == huntdata.SplitNone {
			continue
		}
		if ex, ok := huntdata.BuildExample(sc, split); ok {
			examples[split] = append(examples[split], ex)
		}
	}
	if err = writeJSONL(filepath.Join(*outDir, "scored.jsonl"), scoredRows); err != nil {
		return err
	}
	for _, split := range splitFiles {
		if err = writeJSONL(filepath.Join(*outDir, split+".jsonl"), examples[split]); err != nil {
			return err
		}
	}

	cov := huntdata.BuildCoverage(sorties, scored, m, stats)
	header := "PROVISIONAL (no manifest; run with --freeze when ready)"
	if frozen {
		header = fmt.Sprintf("FROZEN %s (test from %s)", m.FrozenAt.Format(time.RFC3339), m.TestFrom.Format(time.RFC3339))
	}
	text := header + "\n" + cov.Text()
	if err = os.WriteFile(filepath.Join(*outDir, "coverage.txt"), []byte(text), 0o644); err != nil { //nolint:gosec // not secret
		return err
	}
	covJSON, err := json.MarshalIndent(cov, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(*outDir, "coverage.json"), append(covJSON, '\n'), 0o644); err != nil { //nolint:gosec // not secret
		return err
	}
	_, err = io.WriteString(stdout, text)
	return err
}

// writeJSONL replaces path with one JSON line per row.
func writeJSONL(path string, rows []any) (err error) {
	f, err := os.Create(path) //nolint:gosec // operator-supplied output directory
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, r := range rows {
		if err := enc.Encode(r); err != nil {
			return err
		}
	}
	return w.Flush()
}
