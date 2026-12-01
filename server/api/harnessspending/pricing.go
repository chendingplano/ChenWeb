// Package harnessspending records what each Chat assistant turn costs and limits it per user
// (openspec assistant-spending-limits).
package harnessspending

import (
	"strings"
	"sync"
)

// How a turn's cost was worked out.
const (
	SourceReported = "reported" // the assistant said what the turn cost
	SourcePriced   = "priced"   // worked out from the turn's tokens and a configured price
	SourceUnpriced = "unpriced" // no cost and no price: recorded as 0
)

// Usage is a turn's token counts.
type Usage struct{ Input, Output, CacheRead, CacheWrite int64 }

func (u Usage) any() bool { return u.Input+u.Output+u.CacheRead+u.CacheWrite > 0 }

// Price is the price of one assistant model, in dollars per million tokens, from configuration.
type Price struct {
	Assistant string
	Model     string
	// InputPerMillion prices input tokens. CachedInputPerMillion prices cache-read tokens; 0 means
	// the input price. OutputPerMillion prices output tokens. CacheWritePerMillion prices
	// cache-write tokens; 0 means the input price.
	InputPerMillion       float64
	CachedInputPerMillion float64
	OutputPerMillion      float64
	CacheWritePerMillion  float64
	// InputIncludesCached says that the input count already contains the cache-read tokens (true
	// for Codex): then only the rest of the input is priced at the input price.
	InputIncludesCached bool
}

// PriceTable looks prices up by assistant and model, ignoring case.
type PriceTable struct {
	prices map[string]Price
	warned sync.Map // models already warned about
}

func priceKey(assistant, model string) string {
	return strings.ToLower(strings.TrimSpace(assistant)) + "\x00" + strings.ToLower(strings.TrimSpace(model))
}

// NewPriceTable keeps the given prices.
func NewPriceTable(prices []Price) *PriceTable {
	t := &PriceTable{prices: make(map[string]Price, len(prices))}
	for _, p := range prices {
		t.prices[priceKey(p.Assistant, p.Model)] = p
	}
	return t
}

// Cost is the cost of a turn and how it was worked out. A reported cost above zero is used as it
// is; otherwise the configured price of the model is applied to the tokens; with no price the cost
// is 0 and the source unpriced (a turn with no tokens at all costs nothing and is not unpriced).
func (t *PriceTable) Cost(assistant, model string, u Usage, reported float64) (float64, string) {
	if reported > 0 {
		return reported, SourceReported
	}
	if !u.any() {
		return 0, SourcePriced
	}
	p, ok := t.prices[priceKey(assistant, model)]
	if !ok {
		return 0, SourceUnpriced
	}
	input := u.Input
	if p.InputIncludesCached {
		input = max(0, input-u.CacheRead)
	}
	cached, cacheWrite := p.CachedInputPerMillion, p.CacheWritePerMillion
	if cached == 0 {
		cached = p.InputPerMillion
	}
	if cacheWrite == 0 {
		cacheWrite = p.InputPerMillion
	}
	total := float64(input)*p.InputPerMillion + float64(u.CacheRead)*cached + float64(u.Output)*p.OutputPerMillion + float64(u.CacheWrite)*cacheWrite
	return total / 1e6, SourcePriced
}

// firstWarning reports true once for each model, so a missing price is logged once.
func (t *PriceTable) firstWarning(assistant, model string) bool {
	_, seen := t.warned.LoadOrStore(priceKey(assistant, model), true)
	return !seen
}
