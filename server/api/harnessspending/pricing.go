// Package harnessspending records what each Chat assistant turn costs and limits it per user
// (openspec assistant-spending-limits).
package harnessspending

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// How a turn's cost was worked out.
const (
	SourcePriced       = "priced"       // tokens × the price defined for the assistant and model on the Price Management page
	SourceReported     = "reported"     // no price is defined; the assistant said what the turn cost
	SourceSubscription = "subscription" // usage covered by a subscription, with no per-turn charge
	SourceUnpriced     = "unpriced"     // neither: recorded as 0
)

// Usage is a turn's token counts.
type Usage struct{ Input, Output, CacheRead, CacheWrite int64 }

func (u Usage) any() bool { return u.Input+u.Output+u.CacheRead+u.CacheWrite > 0 }

// Price is the price of one assistant model, in dollars per million tokens.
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
}

// inputIncludesCached says whether an assistant's input token count already contains its cache-read
// tokens (Codex, as OpenAI counts) or leaves them out (Claude Code, as Anthropic counts).
func inputIncludesCached(assistant string) bool {
	return strings.EqualFold(strings.TrimSpace(assistant), "codex")
}

// PriceTable looks prices up by assistant and model, ignoring case. A live table reloads its prices
// from their source when they are older than the time to live, so that an edit on the Price
// Management page takes effect without a restart.
type PriceTable struct {
	mu       sync.Mutex
	prices   map[string]Price
	load     func(ctx context.Context) ([]Price, error)
	ttl      time.Duration
	loadedAt time.Time
	logger   ApiTypes.JimoLogger
	warned   sync.Map // models already warned about
}

func priceKey(assistant, model string) string {
	return strings.ToLower(strings.TrimSpace(assistant)) + "\x00" + strings.ToLower(strings.TrimSpace(model))
}

func index(prices []Price) map[string]Price {
	m := make(map[string]Price, len(prices))
	for _, p := range prices {
		m[priceKey(p.Assistant, p.Model)] = p
	}
	return m
}

// NewPriceTable keeps the given prices.
func NewPriceTable(prices []Price) *PriceTable { return &PriceTable{prices: index(prices)} }

// NewLivePriceTable reads its prices from load and again when they are older than ttl. When a
// reload fails the previous prices stay in use and the failure is logged.
func NewLivePriceTable(load func(ctx context.Context) ([]Price, error), ttl time.Duration, logger ApiTypes.JimoLogger) *PriceTable {
	return &PriceTable{prices: map[string]Price{}, load: load, ttl: ttl, logger: logger}
}

func (t *PriceTable) lookup(assistant, model string) (Price, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.load != nil && (t.loadedAt.IsZero() || time.Since(t.loadedAt) > t.ttl) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		prices, err := t.load(ctx)
		cancel()
		if err != nil {
			if t.logger != nil {
				t.logger.Error("assistant prices could not be read; the previous prices stay in use", "loc", "MID-20261201-88", "error", err.Error())
			}
		} else {
			t.prices = index(prices)
		}
		t.loadedAt = time.Now() // do not retry on every turn when the source is down
	}
	p, ok := t.prices[priceKey(assistant, model)]
	return p, ok
}

// Cost is the cost of a turn and how it was worked out. When a price is defined for the assistant
// and model it is applied to the turn's tokens, so that a price an administrator keeps is what counts;
// otherwise a cost the assistant reported is used; with neither the cost is 0 and the source
// unpriced (a turn with no tokens at all and no reported cost costs nothing and is not unpriced).
func (t *PriceTable) Cost(assistant, model string, u Usage, reported float64) (float64, string) {
	if p, ok := t.lookup(assistant, model); ok && u.any() {
		input := u.Input
		if inputIncludesCached(assistant) {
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
	if reported > 0 {
		return reported, SourceReported
	}
	if !u.any() {
		return 0, SourcePriced
	}
	return 0, SourceUnpriced
}

// firstWarning reports true once for each model, so a missing price is logged once.
func (t *PriceTable) firstWarning(assistant, model string) bool {
	_, seen := t.warned.LoadOrStore(priceKey(assistant, model), true)
	return !seen
}
