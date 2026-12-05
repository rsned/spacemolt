// Package budget keeps paid model calls inside a hard daily budget: a price
// table, a sqlite spend ledger that reserves before each call and settles
// from billed tokens, and a router that picks the tier per pilot.
package budget

// Price is a model's per-million-token price in USD.
type Price struct {
	InPerMTok, OutPerMTok float64
	AsOf                  string
}

// Cost is the USD cost of in input and out output tokens.
func (p Price) Cost(in, out int) float64 {
	return (float64(in)*p.InPerMTok + float64(out)*p.OutPerMTok) / 1e6
}

// DefaultPrices seeds the table. No Gemini price is seeded: the operator
// supplies it in config before go-live, and a model with no price row is
// never called.
func DefaultPrices() map[string]Price {
	return map[string]Price{
		"claude-haiku-5-5": {InPerMTok: 0.10, OutPerMTok: 0.50, AsOf: "2026-11-03"},
	}
}
