package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
// [--personas dir] [--config path] [--judge fake|local] [--ollama-url u]
// [--ollama-model m] [--timeout 120s]. It runs the corpus through each model
// and prints a per-model table. The GUARD column is the production guard: the
// lexicon comes from the service config (--config, default the shipped file),
// recent lines are empty, and the insult judge runs only with --judge. Only
// local (Ollama) and fake models are free. gemini is the one paid model, and
// only as an answering model: eval does not go through the budget ledger, so
// gemini needs --max-paid-calls N (N > 0) and stops calling after N; the run
// prints its token totals and their cost at the config's price.
func runEval(args []string) int { return runEvalTo(os.Stdout, args) }

func runEvalTo(stdout io.Writer, args []string) int {
	fs := flag.NewFlagSet("eval", flag.ContinueOnError)
	models := fs.String("models", "fake", "comma-separated: local, fake, gemini")
	corpus := fs.String("corpus", "pkg/persona/eval/testdata/corpus", "directory of corpus *.yaml files")
	personas := fs.String("personas", "pkg/persona/eval/testdata", "directory holding agents/<id>/persona.yaml and personas/crews")
	cfgPath := fs.String("config", service.DefaultConfigPath, "persona service config: the guard's lexicon and ollama settings")
	judge := fs.String("judge", "", "insult judge model: fake or local (default: judge not run)")
	url := fs.String("ollama-url", "", "ollama base url (default from config, else http://localhost:11434)")
	name := fs.String("ollama-model", "", "ollama model (default from config)")
	verbose := fs.Bool("verbose", false, "also print one row per case and model")
	outputs := fs.Bool("outputs", false, "also print every model answer")
	record := fs.Bool("record", false, "append every answer to <personas>/agents/<pilot>/persona-decisions as a tier \"eval\" record (never would-send), for the review page")
	geminiModel := fs.String("gemini-model", "", "gemini model id (default from config gemini.model)")
	maxPaid := fs.Int("max-paid-calls", 0, "cap on paid (gemini) calls; gemini is refused unless > 0")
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
	svcCfg, err := service.LoadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "persona eval:", err)
		return 2
	}
	local := func() (model.Model, error) {
		cfg := svcCfg.Ollama
		if *url != "" {
			cfg.BaseURL = *url
		}
		if *name != "" {
			cfg.Model = *name
		}
		if cfg.Model == "" {
			return nil, errors.New("local model needs --ollama-model or a config with ollama.model")
		}
		cfg.Timeout = *timeout
		return model.NewOllama(cfg), nil
	}
	var ms []model.Model
	var paid []*cappedModel
	for _, kind := range strings.Split(*models, ",") {
		switch strings.TrimSpace(kind) {
		case "fake":
			ms = append(ms, eval.NewFixed("fake", "Noted. Hold your course and we remain strangers.", "none"))
		case "gemini":
			m, gerr := newCappedGemini(svcCfg, *geminiModel, *maxPaid)
			if gerr != nil {
				fmt.Fprintln(os.Stderr, "persona eval:", gerr)
				return 2
			}
			paid = append(paid, m)
			ms = append(ms, m)
		case "local":
			m, lerr := local()
			if lerr != nil {
				fmt.Fprintln(os.Stderr, "persona eval:", lerr)
				return 2
			}
			ms = append(ms, m)
		default:
			fmt.Fprintf(os.Stderr, "persona eval: unknown model %q (want local, fake or gemini)\n", kind)
			return 2
		}
	}
	opts := eval.Options{Config: svcCfg}
	switch *judge {
	case "":
	case "fake":
		opts.Judge = eval.NewFixed("fake-judge", "NO", "")
	case "local":
		if opts.Judge, err = local(); err != nil {
			fmt.Fprintln(os.Stderr, "persona eval:", err)
			return 2
		}
	default:
		fmt.Fprintf(os.Stderr, "persona eval: unknown judge %q (want fake or local; eval never calls a paid model)\n", *judge)
		return 2
	}
	rep := eval.Run(context.Background(), cases, ms, load, opts)
	printEval(stdout, rep, *verbose)
	if *outputs {
		printOutputs(stdout, rep)
	}
	if *record {
		n, rerr := recordEval(filepath.Join(*personas, "agents"), cases, rep, svcCfg, time.Now())
		if rerr != nil {
			fmt.Fprintln(os.Stderr, "persona eval:", rerr)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "RECORDED %d answer(s) as tier %q\n", n, evalTier)
	}
	for _, m := range paid {
		m.printSpend(stdout, svcCfg)
	}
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
	_, _ = fmt.Fprintf(w, "GUARD ran: %s\n", rep.Guard)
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
