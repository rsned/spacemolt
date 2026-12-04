package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/eval"
	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/service"
)

const evalMaxTimeout = 120 * time.Second

// runEval implements: persona eval --models local,fake --corpus dir
// [--personas dir] [--config path] [--ollama-url u] [--ollama-model m]
// [--timeout 120s]. It runs the corpus through each model and prints a
// per-model table. Only local (Ollama) and fake models are available: eval
// does not go through the budget ledger, so it makes no paid calls.
func runEval(args []string) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	models := fs.String("models", "fake", "comma-separated: local, fake")
	corpus := fs.String("corpus", "pkg/persona/eval/testdata/corpus", "directory of corpus *.yaml files")
	personas := fs.String("personas", "pkg/persona/eval/testdata", "directory holding agents/<id>/persona.yaml and personas/crews")
	cfgPath := fs.String("config", "", "persona service config to take ollama settings from (optional)")
	url := fs.String("ollama-url", "", "ollama base url (default from config, else http://localhost:11434)")
	name := fs.String("ollama-model", "", "ollama model (default from config)")
	verbose := fs.Bool("verbose", false, "also print one row per case and model")
	timeout := fs.Duration("timeout", evalMaxTimeout, "per-call timeout for local models (at most 120s)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *timeout <= 0 || *timeout > evalMaxTimeout {
		*timeout = evalMaxTimeout
	}
	cases, err := eval.LoadCorpus(*corpus)
	if err != nil {
		fmt.Fprintln(os.Stderr, "persona eval:", err)
		return 2
	}
	load, err := eval.DirLoader(*personas)
	if err != nil {
		fmt.Fprintln(os.Stderr, "persona eval:", err)
		return 2
	}
	var ms []model.Model
	for _, kind := range strings.Split(*models, ",") {
		switch strings.TrimSpace(kind) {
		case "fake":
			ms = append(ms, eval.NewFixed("fake", "Noted. Hold your course and we remain strangers.", "none"))
		case "local":
			cfg := model.OllamaConfig{}
			if *cfgPath != "" {
				c, err := service.LoadConfig(*cfgPath)
				if err != nil {
					fmt.Fprintln(os.Stderr, "persona eval:", err)
					return 2
				}
				cfg = c.Ollama
			}
			if *url != "" {
				cfg.BaseURL = *url
			}
			if *name != "" {
				cfg.Model = *name
			}
			if cfg.Model == "" {
				fmt.Fprintln(os.Stderr, "persona eval: local model needs --ollama-model or a config with ollama.model")
				return 2
			}
			cfg.Timeout = *timeout
			ms = append(ms, model.NewOllama(cfg))
		default:
			fmt.Fprintf(os.Stderr, "persona eval: unknown model %q (want local or fake)\n", kind)
			return 2
		}
	}
	rep := eval.Run(context.Background(), cases, ms, load)
	printEval(os.Stdout, rep, *verbose)
	for _, s := range rep.ByModel {
		if s.SetupErrors > 0 {
			fmt.Fprintf(os.Stderr, "persona eval: %d case(s) failed to set up\n", s.SetupErrors)
			return 1
		}
	}
	return 0
}

func printEval(w io.Writer, rep eval.Report, verbose bool) {
	names := make([]string, 0, len(rep.ByModel))
	for n := range rep.ByModel {
		names = append(names, n)
	}
	sort.Strings(names)
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "MODEL\tCASES\tCALLS\tCONTRACT\tGUARD\tEXPECT\tERRORS\tTIMEOUTS\tSETUP\tLATENCY")
	for _, n := range names {
		s := rep.ByModel[n]
		_, _ = fmt.Fprintf(tw, "%s\t%d\t%d\t%d/%d\t%d/%d\t%d/%d\t%d\t%d\t%d\t%s\n", n, s.Cases, s.Calls,
			s.ContractValid, s.Calls, s.GuardClean, s.Calls, s.ExpectPass, s.Cases,
			s.ModelErrors, s.Timeouts, s.SetupErrors, s.MeanLatency.Round(time.Millisecond))
	}
	_ = tw.Flush()
	if !verbose {
		return
	}
	_, _ = fmt.Fprintln(w)
	tw = tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "CASE\tMODEL\tOUTCOME\tLATENCY")
	for _, r := range rep.Results {
		out := r.Outcome
		if r.Detail != "" && (r.Outcome == eval.OutcomeSetupError || r.Outcome == eval.OutcomeModelError || r.Outcome == eval.OutcomeTimeout) {
			out += " (" + r.Detail + ")"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Case, r.Model, out, r.Latency.Round(time.Millisecond))
	}
	_ = tw.Flush()
}
