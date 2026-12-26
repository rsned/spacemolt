package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/rsned/spacemolt/pkg/persona/eval"
	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/service"
)

// errPaidCap is returned once a capped model has made its allowed calls.
var errPaidCap = errors.New("eval: --max-paid-calls reached; call not made")

// cappedModel wraps a paid model: it refuses calls past max and totals the
// usage of the calls it made, billed or not.
type cappedModel struct {
	inner model.Model
	max   int

	mu      sync.Mutex
	calls   int
	refused int
	in, out int
}

func (m *cappedModel) Name() string { return m.inner.Name() }
func (m *cappedModel) Tier() string { return m.inner.Tier() }

func (m *cappedModel) Complete(ctx context.Context, r model.Request) (model.Response, error) {
	m.mu.Lock()
	if m.calls >= m.max {
		m.refused++
		m.mu.Unlock()
		return model.Response{}, errPaidCap
	}
	m.calls++
	m.mu.Unlock()

	resp, err := m.inner.Complete(ctx, r)

	m.mu.Lock()
	m.in += resp.InputTokens
	m.out += resp.OutputTokens
	m.mu.Unlock()
	return resp, err
}

// newCappedGemini builds the eval's Gemini model. The key comes only from
// GEMINI_API_KEY (model.NewGemini); the id from id or the config.
func newCappedGemini(cfg service.Config, id string, maxCalls int) (*cappedModel, error) {
	if maxCalls <= 0 {
		return nil, errors.New("gemini is a paid model: pass --max-paid-calls N (N > 0)")
	}
	gc := cfg.Gemini
	if id != "" {
		gc.Model = id
	}
	if gc.Model == "" {
		return nil, errors.New("gemini needs --gemini-model or a config with gemini.model")
	}
	gc.Timeout = evalMaxTimeout
	g, err := model.NewGemini(gc)
	if err != nil {
		return nil, err
	}
	return &cappedModel{inner: g, max: maxCalls}, nil
}

// printSpend reports the calls made and their cost at the config's price for
// the model id (or "no price" when the config has none).
func (m *cappedModel) printSpend(w io.Writer, cfg service.Config) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cost := "no price in config"
	if p, ok := cfg.Prices[m.inner.Name()]; ok {
		usd := float64(m.in)*p.InPerMTok/1e6 + float64(m.out)*p.OutPerMTok/1e6
		cost = fmt.Sprintf("$%.4f (in $%.2f, out $%.2f per Mtok, as of %s)", usd, p.InPerMTok, p.OutPerMTok, p.AsOf)
	}
	_, _ = fmt.Fprintf(w, "PAID %s: %d call(s), %d refused at cap %d, tokens in %d out %d, cost %s\n",
		m.inner.Name(), m.calls, m.refused, m.max, m.in, m.out, cost)
}

// printOutputs prints every answer, one block per case and model.
func printOutputs(w io.Writer, rep eval.Report) {
	_, _ = fmt.Fprintln(w)
	for _, r := range rep.Results {
		if r.Output == "" {
			continue
		}
		_, _ = fmt.Fprintf(w, "--- %s [%s] %s (in %d, out %d)\n%s\n", r.Case, r.Model, r.Outcome,
			r.InputTokens, r.OutputTokens, strings.TrimSpace(r.Output))
	}
}
