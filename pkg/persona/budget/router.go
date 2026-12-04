package budget

import (
	"context"
	"errors"
	"time"

	"github.com/rsned/spacemolt/pkg/persona/model"
	"github.com/rsned/spacemolt/pkg/persona/spec"
)

// Skip reasons carried in Result.Skipped.
const (
	SkipBudget  = "budget"
	SkipNoModel = "no_model"
	SkipNoPrice = "no_price"
)

// Result is one tier's outcome for a Run.
type Result struct {
	Tier    string
	Resp    model.Response
	Err     error
	CostUSD float64 // settled actual cost
	Skipped string
}

// Router sends a request to a pilot's acting tier (budget permitting) and,
// in shadow mode, to the free local model. It never retries.
type Router struct {
	Acting     map[string]model.Model // by tier: "claude", "gemini"
	ActingTier func(pilot string) string
	Local      model.Model
	Ledger     *Ledger
	Price      map[string]Price // by model id
	Shadow     bool
}

// Run returns results in stable order: acting tier first, then local (shadow
// only). An error in one never prevents the other.
func (r Router) Run(ctx context.Context, pilot string, req model.Request, now time.Time) []Result {
	out := []Result{r.runActing(ctx, pilot, req, now)}
	if r.Shadow {
		out = append(out, r.runLocal(ctx, req))
	}
	return out
}

func (r Router) runActing(ctx context.Context, pilot string, req model.Request, now time.Time) Result {
	tier := ""
	if r.ActingTier != nil {
		tier = r.ActingTier(pilot)
	}
	m := r.Acting[tier]
	if tier == "" || m == nil {
		return Result{Tier: tier, Skipped: SkipNoModel}
	}
	price, ok := r.Price[m.Name()]
	if !ok {
		return Result{Tier: tier, Skipped: SkipNoPrice}
	}
	est := price.Cost(spec.EstimateTokens(req.System+req.User), req.MaxTokens)
	id, ok, err := r.Ledger.Reserve(tier, pilot, est, now)
	if err != nil {
		return Result{Tier: tier, Err: err} // fail closed
	}
	if !ok {
		return Result{Tier: tier, Skipped: SkipBudget}
	}
	resp, callErr := m.Complete(ctx, req)
	res := Result{Tier: tier, Resp: resp, Err: callErr}
	cost, release := SettleAmount(price, est, resp, callErr)
	if release {
		if err := r.Ledger.Release(id); err != nil {
			res.Err = errors.Join(callErr, err)
		}
		return res
	}
	res.CostUSD = cost
	if err := r.Ledger.Settle(id, res.CostUSD); err != nil {
		res.Err = errors.Join(callErr, err)
	}
	return res
}

// SettleAmount decides what a finished paid call costs, given its price, the
// reservation's estimate, and what the call returned. Reported usage is
// charged at the price. With no usage reported: a call that failed outright
// (not a timeout) is released; a success, or a client-side timeout the
// provider may still have billed, is charged the estimate.
func SettleAmount(price Price, est float64, resp model.Response, callErr error) (cost float64, release bool) {
	if resp.InputTokens != 0 || resp.OutputTokens != 0 {
		return price.Cost(resp.InputTokens, resp.OutputTokens), false
	}
	if callErr != nil && !model.IsTimeout(callErr) {
		return 0, true
	}
	return est, false
}

func (r Router) runLocal(ctx context.Context, req model.Request) Result {
	if r.Local == nil {
		return Result{Tier: model.TierLocal, Skipped: SkipNoModel}
	}
	resp, err := r.Local.Complete(ctx, req)
	return Result{Tier: model.TierLocal, Resp: resp, Err: err}
}
