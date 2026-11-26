//go:build live

// Live check of the session index against running gateways and the development
// database. Credentials come from the environment (mise) and libpq's PG*
// variables, never from the command line:
//
//	cd ChenWeb && mise exec -- go test -tags live -run TestLive -v ./server/api/harnesssessions/
//
// HARNESS_SESSIONS_LIVE_DSN overrides the connection string (default
// "dbname=miner sslmode=disable"). The test writes rows for the harnesses it
// finds, as the real sync does; it never deletes anything.
package harnesssessions

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	_ "github.com/lib/pq"
)

func liveSyncer(t *testing.T) (*Syncer, *sql.DB, []string) {
	t.Helper()
	registry := harnessfrontend.NewRegistry()
	var names []string
	for _, g := range []struct{ name, prefix string }{{"claude-code", "CLAUDE_CODE"}, {"codex", "CODEX"}, {"deepseek-harness", "DEEPSEEK_HARNESS"}, {"pi", "PI_HARNESS"}} {
		url, secret := os.Getenv(g.prefix+"_GATEWAY_URL"), os.Getenv(g.prefix+"_GATEWAY_SECRET")
		if url == "" || secret == "" {
			continue
		}
		if err := registry.Add(harnessfrontend.NewHost(g.name, url, secret, nil)); err != nil {
			t.Fatal(err)
		}
		names = append(names, g.name)
	}
	if len(names) == 0 {
		t.Skip("no harness gateway is configured in the environment")
	}
	dsn := os.Getenv("HARNESS_SESSIONS_LIVE_DSN")
	if dsn == "" {
		dsn = "dbname=miner sslmode=disable"
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.Ping(); err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	return NewSyncer(db, registry, 90), db, names
}

func TestLiveSyncSearchAndIncremental(t *testing.T) {
	s, db, names := liveSyncer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	reachable := 0
	for _, name := range names {
		if err := s.SyncHarness(ctx, name); err != nil {
			t.Logf("%s: not synced: %v", name, err)
			continue
		}
		reachable++
		st := s.Status()
		for _, h := range st {
			if h.Harness == name {
				t.Logf("%s: listed=%d synced=%d failed=%d", name, h.Listed, h.Synced, h.Failed)
			}
		}
	}
	if reachable == 0 {
		t.Skip("no gateway answered")
	}

	// Second pass: nothing changed, so nothing is read again.
	for _, name := range names {
		before := time.Now()
		if err := s.SyncHarness(ctx, name); err != nil {
			continue
		}
		for _, h := range s.Status() {
			if h.Harness == name && h.Synced > 1 {
				t.Errorf("%s: second sync re-read %d sessions (took %v)", name, h.Synced, time.Since(before))
			}
		}
	}

	// Search for a word from a synced title, through the real BM25 query.
	var harness, id, title string
	err := db.QueryRowContext(ctx, `
		SELECT harness_name, session_id, title FROM kb.harness_sessions
		WHERE harness_name = ANY($1) AND title <> '' ORDER BY synced_at DESC NULLS LAST LIMIT 1`, "{"+strings.Join(names, ",")+"}").Scan(&harness, &id, &title)
	if err != nil {
		t.Fatalf("no synced session with a title: %v", err)
	}
	words := strings.Fields(title)
	if len(words) == 0 {
		t.Skip("title has no words")
	}
	statement, args := buildList(ListParams{Query: words[0], Limit: 50})
	rows, err := db.QueryContext(ctx, statement, args...)
	if err != nil {
		t.Fatalf("search %q: %v", words[0], err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var r SessionRow
		var snippet string
		var index, total int
		if err := rows.Scan(&r.Harness, &r.SessionID, &r.Title, &r.FirstPrompt, &r.Provider, &r.Model, &r.Directory,
			&r.Turns, &r.MessageCount, &r.Updated, &r.SyncedAt, &r.Truncated, &total, &snippet, &index); err != nil {
			t.Fatal(err)
		}
		found = found || (r.Harness == harness && r.SessionID == id)
	}
	if !found {
		t.Fatalf("searching %q did not return its own session %s/%s (%q)", words[0], harness, id, title)
	}
	t.Logf("search %q found session %s/%s", words[0], harness, id)
}
