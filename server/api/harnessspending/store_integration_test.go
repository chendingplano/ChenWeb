package harnessspending

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

// TestPGStoreAgainstPostgres runs the store on the real tables. It runs only with
// SPENDING_TEST_PG=1 and the database given by the standard PG* variables; it makes rows for users
// of its own and removes them, and it saves and restores the shared key's default limit.
func TestPGStoreAgainstPostgres(t *testing.T) {
	if os.Getenv("SPENDING_TEST_PG") != "1" {
		t.Skip("SPENDING_TEST_PG=1 not set")
	}
	db, err := sql.Open("postgres", "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	user, other := "it-user-"+hex.EncodeToString(b), "it-other-"+hex.EncodeToString(b)
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM kb.assistant_turns WHERE user_id IN ($1,$2)`, user, other)
		_, _ = db.Exec(`DELETE FROM kb.assistant_limits WHERE user_id IN ($1,$2)`, user, other)
	})
	store := &PGStore{DB: func() *sql.DB { return db }}
	oldDefault, err := store.Default(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if oldDefault == nil {
			_, _ = db.Exec(`DELETE FROM kb.assistant_limit_defaults`)
		} else {
			_ = store.SetDefault(ctx, *oldDefault, "it-restore")
		}
	})

	now := time.Now().UTC()
	turn := func(u, mode, kind string, cost float64, source string, ago time.Duration) Turn {
		return Turn{User: u, Assistant: "claude-code", Model: "m", SessionID: "s", Status: "completed", AccountMode: mode, CredentialKind: kind,
			Usage: Usage{Input: 10, Output: 2}, CostUSD: cost, CostSource: source, EndedAt: now.Add(-ago)}
	}
	for _, tn := range []Turn{
		turn(user, "system", "", 1.5, SourceReported, 6*time.Hour),
		turn(user, "system", "", 2.25, SourcePriced, time.Hour),
		turn(user, "own", "subscription", 9, SourceReported, time.Hour),
		turn(user, "own", "api_key", 0, SourceUnpriced, 2*time.Hour),
		turn(other, "system", "", 7, SourceReported, time.Hour),
	} {
		if err := store.RecordTurn(ctx, tn); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := store.Rows(ctx, user, "system", "", now.Add(-Week))
	if err != nil || len(rows) != 2 || rows[0].CostUSD != 1.5 || rows[1].CostUSD != 2.25 || rows[0].At.After(rows[1].At) {
		t.Fatalf("rows: %+v %v", rows, err)
	}
	if own, _ := store.Rows(ctx, user, "own", "claude-code", now.Add(-Week)); len(own) != 1 || !own[0].Unpriced {
		t.Fatalf("own rows should exclude subscription and include api_key unpriced turn: %+v", own)
	}
	totals, err := store.Totals(ctx, now.Add(-FiveHours), now.Add(-Week))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]UserTotal{}
	for _, tot := range totals {
		found[tot.User+"|"+tot.Mode] = tot
	}
	if s := found[user+"|system"]; s.FiveHourUSD != 2.25 || s.WeeklyUSD != 3.75 {
		t.Fatalf("system totals: %+v", s)
	}
	if o := found[user+"|own"]; o.UnpricedWeek != 1 || o.WeeklyUSD != 0 {
		t.Fatalf("own totals: %+v", o)
	}

	// limits: set, read back, replace, delete; the default; NULL windows stay NULL
	five := 4.5
	if err := store.SetLimit(ctx, user, ScopeOwn, "claude-code", Limit{FiveHourUSD: &five}, user); err != nil {
		t.Fatal(err)
	}
	l, err := store.Limit(ctx, user, ScopeOwn, "claude-code")
	if err != nil || l == nil || *l.FiveHourUSD != 4.5 || l.WeeklyUSD != nil {
		t.Fatalf("limit: %+v %v", l, err)
	}
	if none, _ := store.Limit(ctx, user, ScopeShared, ""); none != nil {
		t.Fatalf("no shared override was set: %+v", none)
	}
	week := 20.0
	if err := store.SetLimit(ctx, user, ScopeOwn, "claude-code", Limit{WeeklyUSD: &week}, user); err != nil {
		t.Fatal(err)
	}
	if l, _ = store.Limit(ctx, user, ScopeOwn, "claude-code"); l.FiveHourUSD != nil || *l.WeeklyUSD != 20 {
		t.Fatalf("replaced: %+v", l)
	}
	if err := store.SetDefault(ctx, Limit{FiveHourUSD: &five, WeeklyUSD: &week}, "it-admin"); err != nil {
		t.Fatal(err)
	}
	if d, _ := store.Default(ctx); d == nil || *d.FiveHourUSD != 4.5 || *d.WeeklyUSD != 20 {
		t.Fatalf("default: %+v", d)
	}
	all, err := store.Limits(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var seen bool
	for _, ul := range all {
		seen = seen || ul.User == user && ul.Scope == ScopeOwn && ul.Assistant == "claude-code" && ul.UpdatedBy == user
	}
	if !seen {
		t.Fatal("Limits should list the stored limit with who set it")
	}
	if err := store.DeleteLimit(ctx, user, ScopeOwn, "claude-code"); err != nil {
		t.Fatal(err)
	}
	if gone, _ := store.Limit(ctx, user, ScopeOwn, "claude-code"); gone != nil {
		t.Fatal("limit should be deleted")
	}
	// the table's own checks refuse a bad scope or a negative limit
	neg := -1.0
	if err := store.SetLimit(ctx, user, ScopeOwn, "claude-code", Limit{FiveHourUSD: &neg}, user); err == nil {
		t.Fatal("a negative limit must be refused by the table")
	}
}
