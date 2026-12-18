package harnessspending

import (
	"context"
	"math"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

// memStore is Store in memory.
type memStore struct {
	turns    []Turn
	limits   map[string]Limit // user|scope
	def      *Limit
	limitsBy map[string]string
}

func newMem() *memStore { return &memStore{limits: map[string]Limit{}, limitsBy: map[string]string{}} }

func (m *memStore) RecordTurn(_ context.Context, t Turn) error {
	m.turns = append(m.turns, t)
	return nil
}
func (m *memStore) Rows(_ context.Context, user, mode, assistant string, since time.Time) ([]SpendRow, error) {
	var out []SpendRow
	for _, t := range m.turns {
		if t.User == user && t.AccountMode == mode && !t.EndedAt.Before(since) {
			if mode == ModeOwn && t.CredentialKind == KindSubscription {
				continue
			}
			if assistant != "" && t.Assistant != assistant {
				continue
			}
			out = append(out, SpendRow{At: t.EndedAt, CostUSD: t.CostUSD, Unpriced: t.CostSource == SourceUnpriced})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}
func limitKey(user, scope, assistant string) string { return user + "|" + scope + "|" + assistant }
func (m *memStore) Limit(_ context.Context, user, scope, assistant string) (*Limit, error) {
	if l, ok := m.limits[limitKey(user, scope, assistant)]; ok {
		return &l, nil
	}
	return nil, nil
}
func (m *memStore) SetLimit(_ context.Context, user, scope, assistant string, l Limit, by string) error {
	k := limitKey(user, scope, assistant)
	m.limits[k], m.limitsBy[k] = l, by
	return nil
}
func (m *memStore) DeleteLimit(_ context.Context, user, scope, assistant string) error {
	delete(m.limits, limitKey(user, scope, assistant))
	return nil
}
func (m *memStore) Default(context.Context) (*Limit, error) { return m.def, nil }
func (m *memStore) SetDefault(_ context.Context, l Limit, _ string) error {
	m.def = &l
	return nil
}
func (m *memStore) Totals(_ context.Context, five, week time.Time) ([]UserTotal, error) {
	agg := map[string]*UserTotal{}
	for _, t := range m.turns {
		if t.EndedAt.Before(week) {
			continue
		}
		if t.AccountMode == ModeOwn && t.CredentialKind == KindSubscription {
			continue
		}
		k := t.User + "|" + t.AccountMode
		a := agg[k]
		if a == nil {
			a = &UserTotal{User: t.User, Mode: t.AccountMode}
			agg[k] = a
		}
		a.WeeklyUSD += t.CostUSD
		if !t.EndedAt.Before(five) {
			a.FiveHourUSD += t.CostUSD
		}
		if t.CostSource == SourceUnpriced {
			a.UnpricedWeek++
		}
	}
	var out []UserTotal
	for _, a := range agg {
		out = append(out, *a)
	}
	return out, nil
}
func (m *memStore) Limits(context.Context) ([]UserLimit, error) {
	var out []UserLimit
	for k, l := range m.limits {
		parts := strings.SplitN(k, "|", 3)
		out = append(out, UserLimit{User: parts[0], Scope: parts[1], Assistant: parts[2], Limit: l, UpdatedBy: m.limitsBy[k]})
	}
	return out, nil
}

var epoch = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func fixture(prices ...Price) (*Service, *memStore, *time.Time) {
	store, now := newMem(), epoch
	s := NewService(store, NewPriceTable(prices), loggerutil.CreateDefaultLogger("20261201-910")).
		WithAssistants([]string{"claude-code", "codex", "gemini"})
	s.Now = func() time.Time { return now }
	return s, store, &now
}

func f(v float64) *float64 { return &v }

func spend(store *memStore, user, mode string, cost float64, ago time.Duration) {
	store.turns = append(store.turns, Turn{User: user, Assistant: "claude-code", AccountMode: mode, CredentialKind: KindAPIKey, CostUSD: cost, CostSource: SourceReported, EndedAt: epoch.Add(-ago)})
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestCostPricedReportedUnpriced(t *testing.T) {
	table := NewPriceTable([]Price{
		{Assistant: "codex", Model: "m1", InputPerMillion: 2, CachedInputPerMillion: 0.5, OutputPerMillion: 8},
		{Assistant: "claude-code", Model: "c1", InputPerMillion: 3, CachedInputPerMillion: 0.3, OutputPerMillion: 15, CacheWritePerMillion: 3.75},
	})
	// the spec's example: 1,000,000 input and 100,000 output at $2 and $8 = $2.80
	if c, src := table.Cost("codex", "m1", Usage{Input: 1_000_000, Output: 100_000}, 0); !near(c, 2.80) || src != SourcePriced {
		t.Fatalf("priced: %v %s", c, src)
	}
	// a defined price is what counts, even when the assistant reported a cost
	if c, src := table.Cost("codex", "m1", Usage{Input: 1_000_000}, 99); !near(c, 2) || src != SourcePriced {
		t.Fatalf("price beats the reported cost: %v %s", c, src)
	}
	// Codex's input count includes the cached tokens: 600k of the 1M are cached at $0.50, the rest at $2
	if c, _ := table.Cost("codex", "m1", Usage{Input: 1_000_000, CacheRead: 600_000}, 0); !near(c, 0.4*2+0.6*0.5) {
		t.Fatalf("codex cached split: %v", c)
	}
	// Claude Code's input count leaves the cached tokens out: they are added, and cache writes have their own price
	if c, _ := table.Cost("claude-code", "c1", Usage{Input: 1_000_000, CacheRead: 600_000, CacheWrite: 100_000, Output: 10_000}, 0); !near(c, 3+0.6*0.3+0.1*3.75+0.01*15) {
		t.Fatalf("claude cached: %v", c)
	}
	// model case and spaces do not matter
	if _, src := table.Cost(" Codex ", " M1 ", Usage{Input: 1}, 0); src != SourcePriced {
		t.Fatal("lookup should ignore case")
	}
	// no price: the reported cost; no price and none reported: cost 0, unpriced
	if c, src := table.Cost("codex", "unknown", Usage{Input: 5}, 0.12); !near(c, 0.12) || src != SourceReported {
		t.Fatalf("reported: %v %s", c, src)
	}
	if c, src := table.Cost("codex", "unknown", Usage{Input: 5}, 0); c != 0 || src != SourceUnpriced {
		t.Fatalf("unpriced: %v %s", c, src)
	}
	// a turn with no tokens: a price has nothing to apply to, so the reported cost counts; with neither it is free, not unpriced
	if c, src := table.Cost("codex", "m1", Usage{}, 0.3); !near(c, 0.3) || src != SourceReported {
		t.Fatalf("no tokens: %v %s", c, src)
	}
	if _, src := table.Cost("codex", "unknown", Usage{}, 0); src == SourceUnpriced {
		t.Fatal("a turn with no tokens is not unpriced")
	}
	// cache writes use the input price when no write price is set
	plain := NewPriceTable([]Price{{Assistant: "a", Model: "m", InputPerMillion: 3, OutputPerMillion: 15}})
	if c, _ := plain.Cost("a", "m", Usage{Input: 1_000_000, CacheWrite: 1_000_000}, 0); !near(c, 6) {
		t.Fatalf("cache write default: %v", c)
	}
}

func TestLivePriceTableFollowsEditsAndSurvivesFailures(t *testing.T) {
	price := 2.0
	fail := false
	calls := 0
	table := NewLivePriceTable(func(context.Context) ([]Price, error) {
		calls++
		if fail {
			return nil, context.DeadlineExceeded
		}
		return []Price{{Assistant: "codex", Model: "m1", InputPerMillion: price}}, nil
	}, 0, loggerutil.CreateDefaultLogger("20261201-911"))
	if c, _ := table.Cost("codex", "m1", Usage{Input: 1_000_000}, 0); !near(c, 2) {
		t.Fatalf("first read: %v", c)
	}
	price = 5 // an edit on the Price Management page
	if c, _ := table.Cost("codex", "m1", Usage{Input: 1_000_000}, 0); !near(c, 5) {
		t.Fatalf("after the edit: %v (loader called %d times)", c, calls)
	}
	fail = true // the source is down: the last prices stay in use
	if c, src := table.Cost("codex", "m1", Usage{Input: 1_000_000}, 0); !near(c, 5) || src != SourcePriced {
		t.Fatalf("source down: %v %s", c, src)
	}
	// a long time to live reads once
	calls = 0
	slow := NewLivePriceTable(func(context.Context) ([]Price, error) { calls++; return nil, nil }, time.Hour, nil)
	slow.Cost("a", "m", Usage{Input: 1}, 0)
	slow.Cost("a", "m", Usage{Input: 1}, 0)
	if calls != 1 {
		t.Fatalf("loader called %d times within the time to live", calls)
	}
}

func TestRecordStoresPricedAndUnpricedTurns(t *testing.T) {
	s, store, _ := fixture(Price{Assistant: "codex", Model: "m1", InputPerMillion: 2, OutputPerMillion: 8})
	s.Record(context.Background(), harnessfrontend.SpendRecord{User: "u", Assistant: "codex", Model: "m1", AccountMode: "system", Input: 1_000_000, Output: 100_000})
	s.Record(context.Background(), harnessfrontend.SpendRecord{User: "u", Assistant: "codex", Model: "nope", AccountMode: "own", CredentialKind: "api_key", Input: 10})
	if len(store.turns) != 2 || !near(store.turns[0].CostUSD, 2.80) || store.turns[0].CostSource != SourcePriced {
		t.Fatalf("turns: %+v", store.turns)
	}
	if store.turns[1].CostSource != SourceUnpriced || store.turns[1].CredentialKind != "api_key" || !store.turns[1].EndedAt.Equal(epoch) {
		t.Fatalf("unpriced turn: %+v", store.turns[1])
	}
}

func TestOwnSubscriptionsHaveNoPerTurnCostAndIgnoreLimits(t *testing.T) {
	s, store, _ := fixture(
		Price{Assistant: "gemini", Model: "agy:test", InputPerMillion: 10},
		Price{Assistant: "claude-code", Model: "c1", InputPerMillion: 10},
		Price{Assistant: "codex", Model: "x1", InputPerMillion: 10},
	)
	ctx := context.Background()
	for _, assistant := range []string{"gemini", "claude-code", "codex"} {
		s.Record(ctx, harnessfrontend.SpendRecord{User: "u", Assistant: assistant, Model: "m", AccountMode: "own", CredentialKind: "subscription", Input: 1000000, ReportedCostUSD: 5})
	}
	s.Record(ctx, harnessfrontend.SpendRecord{User: "u", Assistant: "gemini", Model: "agy:test", AccountMode: "own", CredentialKind: "api_key", Input: 1000000})
	if len(store.turns) != 4 {
		t.Fatalf("turns: %+v", store.turns)
	}
	for i := 0; i < 3; i++ {
		if store.turns[i].CostSource != SourceSubscription || store.turns[i].CostUSD != 0 {
			t.Fatalf("subscription turn %d should be 0/subscription: %+v", i, store.turns[i])
		}
	}
	if store.turns[3].CostSource != SourcePriced || store.turns[3].CostUSD != 10 {
		t.Fatalf("api_key turn: %+v", store.turns[3])
	}
	// Even with a $0 limit on claude-code, an own subscription turn is never blocked.
	_ = s.SetOwnLimit(ctx, "u", "claude-code", Limit{FiveHourUSD: f(0)})
	if stop, err := s.Check(ctx, "u", ModeOwn, KindSubscription, "claude-code"); err != nil || stop != nil {
		t.Fatalf("own subscription should not be stopped: %v %v", stop, err)
	}
}

func TestWindowEdgesAndSpending(t *testing.T) {
	s, store, _ := fixture()
	spend(store, "u", "system", 1, 6*time.Hour)
	spend(store, "u", "system", 2, 4*time.Hour)
	spend(store, "u", "system", 3, 1*time.Hour)
	spend(store, "u", "own", 40, time.Hour) // claude-code own api_key
	got, err := s.SpendingOf(context.Background(), "u")
	if err != nil || !near(got.Shared.FiveHour.UsedUSD, 5) || !near(got.Shared.Weekly.UsedUSD, 6) {
		t.Fatalf("spending: %+v %v", got, err)
	}
	if got.Shared.Editable || len(got.OwnAccounts) != 3 || !got.OwnAccounts[0].Editable || !near(got.OwnAccounts[0].FiveHour.UsedUSD, 40) || got.OwnAccounts[1].FiveHour.UsedUSD != 0 {
		t.Fatalf("own accounts: %+v", got.OwnAccounts)
	}
}

func TestCheckSharedLimitStopsWithTimeToResume(t *testing.T) {
	s, store, _ := fixture()
	store.def = &Limit{FiveHourUSD: f(5), WeeklyUSD: f(20)}
	spend(store, "u", "system", 2.40, 4*time.Hour) // ages out at 12:00 - 4h + 5h = 13:00
	spend(store, "u", "system", 2.40, time.Hour)
	stop, err := s.Check(context.Background(), "u", "system", "", "claude-code")
	if err != nil || stop != nil {
		t.Fatalf("4.80 of 5.00 is under the limit: %v %v", stop, err)
	}
	spend(store, "u", "system", 0.30, 30*time.Minute) // now 5.10
	stop, err = s.Check(context.Background(), "u", "system", "", "claude-code")
	if err != nil || stop == nil || stop.Code != CodeSharedFiveHour {
		t.Fatalf("expected a shared 5-hour stop: %v %v", stop, err)
	}
	for _, want := range []string{"shared-key 5-hour spending limit", "$5.10 of $5.00", "last 5 hours", "2026-12-02 13:00 UTC", "not sent on another account", "(MID-"} {
		if !strings.Contains(stop.Message, want) {
			t.Fatalf("message lacks %q: %s", want, stop.Message)
		}
	}
}

func TestCheckOverrideDefaultNoLimitAndScopes(t *testing.T) {
	s, store, _ := fixture()
	ctx := context.Background()
	spend(store, "u", "system", 30, time.Hour)
	// no default, no override: nothing is stopped
	if stop, _ := s.Check(ctx, "u", "system", "", "claude-code"); stop != nil {
		t.Fatalf("no limit set: %v", stop)
	}
	store.def = &Limit{WeeklyUSD: f(20)}
	if stop, _ := s.Check(ctx, "u", "system", "", "claude-code"); stop == nil || stop.Code != CodeSharedWeekly {
		t.Fatalf("default weekly $20 with $30 spent: %v", stop)
	}
	// an override beats the default, and a different user keeps the default
	_ = s.SetSharedOverride(ctx, "u", Limit{WeeklyUSD: f(50)}, "admin1")
	if stop, _ := s.Check(ctx, "u", "system", "", "claude-code"); stop != nil {
		t.Fatalf("override $50: %v", stop)
	}
	spend(store, "v", "system", 30, time.Hour)
	if stop, _ := s.Check(ctx, "v", "system", "", "claude-code"); stop == nil {
		t.Fatal("another user keeps the default")
	}
	// own-account spending does not count against the shared key
	spend(store, "w", "own", 99, time.Hour)
	if stop, _ := s.Check(ctx, "w", "system", "", "claude-code"); stop != nil {
		t.Fatalf("own spending on the shared key: %v", stop)
	}
	// own limits are per-assistant, count own api_key turns only, and ignore the system account
	_ = s.SetOwnLimit(ctx, "w", "claude-code", Limit{FiveHourUSD: f(2)})
	if stop, _ := s.Check(ctx, "w", "own", KindAPIKey, "claude-code"); stop == nil || stop.Code != CodeOwnFiveHour || !strings.Contains(stop.Message, "own-account (claude-code) 5-hour") {
		t.Fatalf("own limit: %v", stop)
	}
	if stop, _ := s.Check(ctx, "w", "own", KindAPIKey, "codex"); stop != nil {
		t.Fatalf("codex should not be blocked by claude-code limit: %v", stop)
	}
	if stop, _ := s.Check(ctx, "w", "system", "", "claude-code"); stop != nil {
		t.Fatalf("system turn must ignore own limits: %v", stop)
	}
}

func TestLimitValidationAndClearing(t *testing.T) {
	s, store, _ := fixture()
	ctx := context.Background()
	if err := s.SetOwnLimit(ctx, "u", "unknown", Limit{FiveHourUSD: f(1)}); err != ErrUnknownAssistant {
		t.Fatalf("unknown assistant accepted: %v", err)
	}
	for _, bad := range []float64{-1, math.NaN(), math.Inf(1), 2e7} {
		if err := s.SetOwnLimit(ctx, "u", "claude-code", Limit{FiveHourUSD: f(bad)}); err != ErrBadLimit {
			t.Fatalf("limit %v accepted: %v", bad, err)
		}
	}
	if err := s.SetOwnLimit(ctx, "u", "claude-code", Limit{FiveHourUSD: f(1.234), WeeklyUSD: f(0)}); err != nil {
		t.Fatal(err)
	}
	if l := store.limits[limitKey("u", ScopeOwn, "claude-code")]; !near(*l.FiveHourUSD, 1.23) || *l.WeeklyUSD != 0 {
		t.Fatalf("stored %v %v", *l.FiveHourUSD, *l.WeeklyUSD)
	}
	if store.limitsBy[limitKey("u", ScopeOwn, "claude-code")] != "u" {
		t.Fatal("an own limit is set by the user")
	}
	// a limit of 0 blocks every api_key turn; clearing both removes the row
	spend(store, "u", "own", 0, time.Minute)
	if stop, _ := s.Check(ctx, "u", "own", KindAPIKey, "claude-code"); stop == nil {
		t.Fatal("a $0 limit blocks")
	}
	_ = s.SetOwnLimit(ctx, "u", "claude-code", Limit{})
	if _, there := store.limits[limitKey("u", ScopeOwn, "claude-code")]; there {
		t.Fatal("clearing should remove the limit")
	}
}

func TestAdminViewListsSpendingLimitsAndUnpriced(t *testing.T) {
	s, store, _ := fixture()
	ctx := context.Background()
	store.def = &Limit{FiveHourUSD: f(5), WeeklyUSD: f(20)}
	spend(store, "u1", "system", 3, time.Hour)
	spend(store, "u1", "own", 1, 10*time.Hour)
	store.turns = append(store.turns, Turn{User: "u2", AccountMode: "system", CostSource: SourceUnpriced, EndedAt: epoch.Add(-time.Hour)})
	_ = s.SetSharedOverride(ctx, "u2", Limit{WeeklyUSD: f(50)}, "admin1")
	_ = s.SetOwnLimit(ctx, "u1", "claude-code", Limit{FiveHourUSD: f(2)})
	view, err := s.Admin(ctx, func(id string) (string, string) { return "Name " + id, id + "@x.test" })
	if err != nil || len(view.Users) != 2 || view.Default == nil {
		t.Fatalf("view: %+v %v", view, err)
	}
	u1, u2 := view.Users[0], view.Users[1] // highest weekly shared spending first
	if u1.UserID != "u1" || !near(u1.SharedWeeklyUSD, 3) || !near(u1.OwnWeeklyUSD, 1) || len(u1.OwnLimits) != 1 || u1.Name != "Name u1" {
		t.Fatalf("u1: %+v", u1)
	}
	if u2.UnpricedTurns != 1 || u2.SharedOverride == nil || !near(*u2.SharedEffective.WeeklyUSD, 50) || !near(*u2.SharedEffective.FiveHourUSD, 5) {
		t.Fatalf("u2: %+v", u2)
	}
}
