package budget

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/spec"
)

var t0 = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

func newLedger(t *testing.T, cfg LedgerConfig) *Ledger {
	t.Helper()
	l, err := OpenLedger(filepath.Join(t.TempDir(), "spend.db"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestCostHaiku55(t *testing.T) {
	p := DefaultPrices()["claude-haiku-5-5"]
	if got := p.Cost(1000, 200); !near(got, 0.0002) {
		t.Fatalf("cost = %v", got)
	}
}

func TestAllowanceRollover(t *testing.T) {
	l := newLedger(t, DefaultLedgerConfig())
	_, a, err := l.Today("claude", t0)
	if err != nil || !near(a, 3.20) {
		t.Fatalf("allowance = %v, %v", a, err)
	}
}

func TestAllowanceRolloverNotDoubleCounted(t *testing.T) {
	cfg := DefaultLedgerConfig()
	cfg.PerPilotDailyUSD = 0
	l := newLedger(t, cfg)
	// Day D spends the whole 3.20 pool; next day must not re-grant it.
	if _, ok, _ := l.Reserve("claude", "p", 3.20, t0); !ok {
		t.Fatal("reserve refused")
	}
	_, a, _ := l.Today("claude", t0.AddDate(0, 0, 1))
	if !near(a, 0.80) {
		t.Fatalf("next day allowance = %v, want 0.80", a)
	}
}

func TestAbsentTierHasNoAllowance(t *testing.T) {
	l := newLedger(t, DefaultLedgerConfig())
	if _, ok, err := l.Reserve("other", "p", 0.01, t0); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestPerPilotCeiling(t *testing.T) {
	l := newLedger(t, DefaultLedgerConfig())
	if _, ok, _ := l.Reserve("claude", "a", 0.25, t0); !ok {
		t.Fatal("first refused")
	}
	if _, ok, _ := l.Reserve("gemini", "a", 0.01, t0); ok {
		t.Fatal("pilot over ceiling across tiers should be refused")
	}
	if _, ok, _ := l.Reserve("claude", "b", 0.25, t0); !ok {
		t.Fatal("other pilot refused")
	}
	if _, ok, _ := l.Reserve("claude", "a", 0.01, t0.AddDate(0, 0, 1)); !ok {
		t.Fatal("ceiling should reset next day")
	}
}

func TestReserveConcurrentNeverOverspends(t *testing.T) {
	cfg := DefaultLedgerConfig()
	cfg.RolloverDays = 0
	cfg.PerPilotDailyUSD = 0
	l := newLedger(t, cfg)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, got, err := l.Reserve("claude", "p"+string(rune('a'+i)), 0.05, t0)
			if err != nil {
				t.Error(err)
			}
			if got {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 16 {
		t.Fatalf("succeeded = %d, want 16", ok.Load())
	}
}

func TestSettleReleaseErrors(t *testing.T) {
	l := newLedger(t, DefaultLedgerConfig())
	if l.Settle(99, 1) == nil || l.Release(99) == nil {
		t.Fatal("unknown id should error")
	}
	id, _, _ := l.Reserve("claude", "p", 0.1, t0)
	if err := l.Settle(id, 0.2); err != nil { // overspend recorded
		t.Fatal(err)
	}
	if s, _, _ := l.Today("claude", t0); !near(s, 0.2) {
		t.Fatalf("spent = %v", s)
	}
	if l.Settle(id, 0.1) == nil || l.Release(id) == nil {
		t.Fatal("closed reservation should error")
	}
}

func TestStaleReservationRecoveredAsSpent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spend.db")
	cfg := DefaultLedgerConfig()
	l, err := openLedger(path, cfg, func() time.Time { return t0 })
	if err != nil {
		t.Fatal(err)
	}
	stale, _, _ := l.Reserve("claude", "p", 0.10, t0.Add(-11*time.Minute))
	fresh, _, _ := l.Reserve("claude", "p", 0.05, t0.Add(-1*time.Minute))
	_ = l.Close()
	l, err = openLedger(path, cfg, func() time.Time { return t0 })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	if err := l.Release(stale); err == nil {
		t.Fatal("stale reservation should be closed (settled)")
	}
	if err := l.Release(fresh); err != nil {
		t.Fatalf("fresh reservation should stay open: %v", err)
	}
	if s, _, _ := l.Today("claude", t0); !near(s, 0.10) {
		t.Fatalf("spent = %v, want stale amount kept", s)
	}
}

type fake struct {
	name, tier string
	resp       model.Response
	err        error
	calls      atomic.Int32
}

func (f *fake) Name() string { return f.name }
func (f *fake) Tier() string { return f.tier }
func (f *fake) Complete(context.Context, model.Request) (model.Response, error) {
	f.calls.Add(1)
	return f.resp, f.err
}

var req = model.Request{System: "sys", User: "user", MaxTokens: 100}

func prices() map[string]Price {
	p := DefaultPrices()
	p["gem"] = Price{InPerMTok: 0.1, OutPerMTok: 0.5}
	return p
}

func router(t *testing.T, shadow bool) (Router, *fake, *fake, *fake) {
	cl := &fake{name: "claude-haiku-5-5", tier: "claude", resp: model.Response{InputTokens: 1000, OutputTokens: 200}}
	ge := &fake{name: "gem", tier: "gemini", resp: model.Response{InputTokens: 10, OutputTokens: 10}}
	lo := &fake{name: "local", tier: "local", resp: model.Response{Text: "hi"}}
	return Router{
		Acting:     map[string]model.Model{"claude": cl, "gemini": ge},
		ActingTier: func(p string) string { return map[string]string{"prophet-1": "claude", "prophet-2": "gemini"}[p] },
		Local:      lo,
		Ledger:     newLedger(t, DefaultLedgerConfig()),
		Price:      prices(),
		Shadow:     shadow,
	}, cl, ge, lo
}

func TestRouterSettlesActualUsage(t *testing.T) {
	r, _, _, _ := router(t, true)
	res := r.Run(context.Background(), "prophet-1", req, t0)
	if len(res) != 2 || res[0].Tier != "claude" || res[1].Tier != "local" {
		t.Fatalf("results = %+v", res)
	}
	if !near(res[0].CostUSD, 0.0002) {
		t.Fatalf("cost = %v", res[0].CostUSD)
	}
	if s, _, _ := r.Ledger.Today("claude", t0); !near(s, 0.0002) {
		t.Fatalf("ledger spent = %v", s)
	}
}

func TestRouterSkipsActingWhenBudgetExhausted(t *testing.T) {
	r, cl, _, lo := router(t, true)
	r.Ledger.cfg.DailyUSD["claude"] = 0
	res := r.Run(context.Background(), "prophet-1", req, t0)
	if res[0].Skipped != "budget" || cl.calls.Load() != 0 {
		t.Fatalf("acting = %+v", res[0])
	}
	if lo.calls.Load() != 1 || res[1].Skipped != "" {
		t.Fatal("local should still run")
	}
}

func TestRouterPerPilotActingTier(t *testing.T) {
	r, cl, ge, _ := router(t, true)
	r.Run(context.Background(), "prophet-1", req, t0)
	r.Run(context.Background(), "prophet-2", req, t0)
	if cl.calls.Load() != 1 || ge.calls.Load() != 1 {
		t.Fatalf("claude=%d gemini=%d", cl.calls.Load(), ge.calls.Load())
	}
	if s, _, _ := r.Ledger.Today("gemini", t0); s <= 0 {
		t.Fatal("gemini tier not charged")
	}
}

func TestTierAllowancesIndependent(t *testing.T) {
	l := newLedger(t, LedgerConfig{DailyUSD: map[string]float64{"claude": 0.8, "gemini": 0.8}})
	if _, ok, _ := l.Reserve("gemini", "p", 0.8, t0); !ok {
		t.Fatal("gemini reserve refused")
	}
	if _, ok, _ := l.Reserve("gemini", "p", 0.01, t0); ok {
		t.Fatal("gemini should be exhausted")
	}
	if _, ok, _ := l.Reserve("claude", "p", 0.5, t0); !ok {
		t.Fatal("claude blocked by gemini")
	}
}

func TestRouterUsageWithErrorIsSettled(t *testing.T) {
	r, cl, _, _ := router(t, false)
	cl.err = errors.New("blocked")
	res := r.Run(context.Background(), "prophet-1", req, t0)
	if len(res) != 1 || res[0].Err == nil || !near(res[0].CostUSD, 0.0002) {
		t.Fatalf("res = %+v", res)
	}
	if s, _, _ := r.Ledger.Today("claude", t0); !near(s, 0.0002) {
		t.Fatalf("spent = %v", s)
	}
}

func TestRouterZeroUsageErrorIsReleased(t *testing.T) {
	r, cl, _, lo := router(t, true)
	cl.err = errors.New("http 529: overloaded")
	cl.resp = model.Response{}
	res := r.Run(context.Background(), "prophet-1", req, t0)
	if res[0].Err == nil || res[0].CostUSD != 0 {
		t.Fatalf("res = %+v", res[0])
	}
	if s, _, _ := r.Ledger.Today("claude", t0); s != 0 {
		t.Fatalf("spent = %v, want 0", s)
	}
	if lo.calls.Load() != 1 {
		t.Fatal("local must run despite acting error")
	}
}

func TestRouterMissingPriceSkips(t *testing.T) {
	r, _, ge, _ := router(t, false)
	delete(r.Price, "gem")
	res := r.Run(context.Background(), "prophet-2", req, t0)
	if res[0].Skipped != "no_price" || ge.calls.Load() != 0 {
		t.Fatalf("res = %+v", res[0])
	}
}

func TestRouterNoModel(t *testing.T) {
	r, _, _, _ := router(t, false)
	if res := r.Run(context.Background(), "unknown", req, t0); res[0].Skipped != "no_model" {
		t.Fatalf("res = %+v", res[0])
	}
	r.ActingTier = nil
	if res := r.Run(context.Background(), "prophet-1", req, t0); res[0].Skipped != "no_model" {
		t.Fatalf("nil ActingTier: %+v", res[0])
	}
}

func TestRouterNonShadowActingOnly(t *testing.T) {
	r, _, _, lo := router(t, false)
	if res := r.Run(context.Background(), "prophet-1", req, t0); len(res) != 1 || lo.calls.Load() != 0 {
		t.Fatalf("res = %+v", res)
	}
}

func TestRouterPilotCeilingDoesNotBlockOthers(t *testing.T) {
	r, _, _, _ := router(t, false)
	r.Ledger.cfg.PerPilotDailyUSD = 0.0003
	big := model.Request{System: "s", User: "u", MaxTokens: 1000} // est 0.0005 > ceiling
	if res := r.Run(context.Background(), "prophet-1", big, t0); res[0].Skipped != "budget" {
		t.Fatalf("pilot over ceiling: %+v", res[0])
	}
	if res := r.Run(context.Background(), "prophet-1", req, t0); res[0].Skipped != "" {
		t.Fatalf("small request: %+v", res[0])
	}
	// another pilot, same tier, still succeeds
	r.ActingTier = func(string) string { return "claude" }
	if res := r.Run(context.Background(), "prophet-9", req, t0); res[0].Skipped != "" {
		t.Fatalf("other pilot: %+v", res[0])
	}
}


// estimate is what runActing reserves for req on the Haiku price.
func estimate() float64 {
	return DefaultPrices()["claude-haiku-5-5"].Cost(spec.EstimateTokens(req.System+req.User), req.MaxTokens)
}

// A successful call that reports no usage still cost something: settle at
// the reservation's estimate, never at $0.
func TestRouterZeroUsageSuccessSettlesAtEstimate(t *testing.T) {
	r, cl, _, _ := router(t, false)
	cl.resp = model.Response{Text: "hi"}
	res := r.Run(context.Background(), "prophet-1", req, t0)
	if res[0].Err != nil || !near(res[0].CostUSD, estimate()) || estimate() <= 0 {
		t.Fatalf("res = %+v, want cost %v", res[0], estimate())
	}
	if s, _, _ := r.Ledger.Today("claude", t0); !near(s, estimate()) {
		t.Fatalf("spent = %v, want %v", s, estimate())
	}
}

// A client-side timeout may have been billed: settle at the estimate.
func TestRouterTimeoutSettlesAtEstimate(t *testing.T) {
	r, cl, _, _ := router(t, false)
	cl.resp = model.Response{}
	cl.err = fmt.Errorf("claude: send request: %w", context.DeadlineExceeded)
	res := r.Run(context.Background(), "prophet-1", req, t0)
	if res[0].Err == nil || !near(res[0].CostUSD, estimate()) {
		t.Fatalf("res = %+v, want cost %v", res[0], estimate())
	}
	if s, _, _ := r.Ledger.Today("claude", t0); !near(s, estimate()) {
		t.Fatalf("spent = %v, want %v", s, estimate())
	}
}
