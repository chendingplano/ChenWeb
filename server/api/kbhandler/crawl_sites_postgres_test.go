package kbhandler

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

// Run only against two explicitly disposable databases: PGDATABASE (a
// deployment) and CRAWL_TEST_HUB_DB (the data-sync hub), both crawler_test_*.
func crawlSitesTestDB(t *testing.T, name string) *sql.DB {
	t.Helper()
	if !strings.HasPrefix(name, "crawler_test_") {
		t.Fatal("refusing non-disposable database")
	}
	db, err := sql.Open("postgres", "sslmode=disable dbname="+name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `DROP SCHEMA IF EXISTS kb CASCADE; CREATE SCHEMA kb;`); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"20260915000003_create_kb_data_sync_state.sql", "20261208000001_create_crawl_site_lists.sql"} {
		contents, err := os.ReadFile(filepath.Join("../../../project_migrations", file))
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(string(contents), "-- +goose Down")
		if _, err := db.ExecContext(ctx, parts[0]); err != nil {
			t.Fatalf("%s up: %v", file, err)
		}
		if file == "20261208000001_create_crawl_site_lists.sql" {
			if _, err := db.ExecContext(ctx, parts[1]); err != nil {
				t.Fatalf("%s down: %v", file, err)
			}
			if _, err := db.ExecContext(ctx, parts[0]); err != nil {
				t.Fatalf("%s up again: %v", file, err)
			}
		}
	}
	return db
}

type crawlSiteState struct {
	reason, origin  string
	active, pending bool
}

func readCrawlSite(t *testing.T, db *sql.DB, host, restriction string) (crawlSiteState, bool) {
	t.Helper()
	var s crawlSiteState
	err := db.QueryRow(`SELECT reason, origin, is_active, pending_push FROM kb.crawl_site_restrictions WHERE host=$1 AND restriction=$2`, host, restriction).Scan(&s.reason, &s.origin, &s.active, &s.pending)
	if err == sql.ErrNoRows {
		return s, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return s, true
}

func TestCrawlSitesPostgres(t *testing.T) {
	if os.Getenv("CRAWL_TEST_DB") != "1" {
		t.Skip("set CRAWL_TEST_DB=1 with PGDATABASE and CRAWL_TEST_HUB_DB naming disposable crawler_test_* databases")
	}
	ctx := context.Background()
	deployment := crawlSitesTestDB(t, os.Getenv("PGDATABASE"))
	hub := crawlSitesTestDB(t, os.Getenv("CRAWL_TEST_HUB_DB"))
	sites := &sqlCrawlSites{db: deployment, learnedBy: "box"}

	// Blocked in China: nothing is learned until the China networks are loaded.
	sites.LearnBlockedInChina(ctx, "www.blocked.example", []string{"93.184.216.34"})
	if _, ok := readCrawlSite(t, deployment, "blocked.example", crawlBlockedInChina); ok {
		t.Fatal("learned without China networks")
	}
	apnic := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("apnic|CN|ipv4|1.0.1.0|256|20110414|allocated\napnic|CN|ipv6|2400:da00::|32|20110407|allocated\n"))
	}))
	defer apnic.Close()
	if err := refreshChinaNetworks(ctx, deployment, apnic.Client(), apnic.URL); err != nil {
		t.Fatal(err)
	}
	sites.LearnBlockedInChina(ctx, "shop.example.com", []string{"1.0.1.7"})
	sites.LearnBlockedInChina(ctx, "v6.example.com", []string{"2400:da00::1"})
	sites.LearnBlockedInChina(ctx, "example.com.cn", []string{"93.184.216.34"})
	sites.LearnBlockedInChina(ctx, "www.blocked.example", []string{"203.0.113.9", "93.184.216.34"})
	for _, host := range []string{"shop.example.com", "v6.example.com", "example.com.cn"} {
		if _, ok := readCrawlSite(t, deployment, host, crawlBlockedInChina); ok {
			t.Errorf("site in China learned: %s", host)
		}
	}
	if s, ok := readCrawlSite(t, deployment, "blocked.example", crawlBlockedInChina); !ok || !s.active || !s.pending || s.origin != "learned" {
		t.Fatalf("blocked site not learned: %#v %v", s, ok)
	}
	if !sites.BlockedInChina(ctx, "blocked.example") || sites.BlockedInChina(ctx, "other.example") {
		t.Fatal("blocked list lookup is wrong")
	}

	// Not collectable: learned, cleared by a success; an administrator entry stays.
	sites.LearnNotCollectable(ctx, "www.nytimes.com", "refused")
	if s, ok := readCrawlSite(t, deployment, "nytimes.com", crawlNotCollectable); !ok || !s.active {
		t.Fatal("refusing site not learned")
	}
	matches, err := notCollectableMatches(ctx, deployment, []crawlURL{{Canonical: "https://nytimes.com/a", Aliases: []string{"https://nytimes.com/a"}}, {Canonical: "https://example.org/", Aliases: []string{"https://example.org/"}}})
	if err != nil || len(matches) != 1 || matches[0].URL != "https://nytimes.com/a" || matches[0].Reason != "refused" {
		t.Fatalf("matches=%#v err=%v", matches, err)
	}
	sites.ClearNotCollectable(ctx, "nytimes.com")
	if s, _ := readCrawlSite(t, deployment, "nytimes.com", crawlNotCollectable); s.active {
		t.Fatal("success did not clear the learned entry")
	}
	if _, err := deployment.Exec(`INSERT INTO kb.crawl_site_restrictions (host, restriction, reason, origin, is_active, pending_push) VALUES ('legal.example', 'not_collectable', 'legal', 'admin', TRUE, TRUE),
		('off.example', 'blocked_in_china', 'admin', 'admin', FALSE, TRUE)`); err != nil {
		t.Fatal(err)
	}
	sites.ClearNotCollectable(ctx, "legal.example")
	sites.LearnBlockedInChina(ctx, "off.example", []string{"93.184.216.34"})
	if s, _ := readCrawlSite(t, deployment, "legal.example", crawlNotCollectable); !s.active {
		t.Fatal("administrator entry was cleared")
	}
	if s, _ := readCrawlSite(t, deployment, "off.example", crawlBlockedInChina); s.active {
		t.Fatal("learning overrode an administrator's switch-off")
	}

	// Exchange with the hub.
	t.Setenv("DATA_SYNC_SHARED_SECRET", "hub-secret")
	oldDB := ApiTypes.ProjectDBHandle
	ApiTypes.ProjectDBHandle = hub
	t.Cleanup(func() { ApiTypes.ProjectDBHandle = oldDB })
	e := echo.New()
	e.POST(crawlSiteExchangePath, HandleCrawlSiteExchange)
	hubServer := httptest.NewServer(e)
	defer hubServer.Close()
	if _, err := exchangeCrawlSites(ctx, deployment, hubServer.Client(), hubServer.URL, "wrong-secret"); err == nil {
		t.Fatal("hub accepted a wrong secret")
	}
	// A row learned on the hub before the deployment's first exchange.
	hubSites := &sqlCrawlSites{db: hub, learnedBy: "hub"}
	hubSites.LearnNotCollectable(ctx, "reuters.com", "robots")
	if _, err := exchangeCrawlSites(ctx, deployment, hubServer.Client(), hubServer.URL, "hub-secret"); err != nil {
		t.Fatal(err)
	}
	if s, ok := readCrawlSite(t, hub, "blocked.example", crawlBlockedInChina); !ok || !s.active {
		t.Fatal("hub did not receive the learned entry")
	}
	if s, ok := readCrawlSite(t, deployment, "reuters.com", crawlNotCollectable); !ok || !s.active || s.pending {
		t.Fatalf("deployment did not receive the hub's entry: %#v %v", s, ok)
	}
	var pending int
	deployment.QueryRow(`SELECT COUNT(*) FROM kb.crawl_site_restrictions WHERE pending_push`).Scan(&pending)
	if pending != 0 {
		t.Fatalf("%d rows still marked for sending", pending)
	}

	// A newer change on the hub (an administrator switches the entry off) wins.
	time.Sleep(10 * time.Millisecond)
	if _, err := hub.Exec(`UPDATE kb.crawl_site_restrictions SET is_active=FALSE, origin='admin', update_time=NOW(), sync_time=NOW() WHERE host='blocked.example'`); err != nil {
		t.Fatal(err)
	}
	// An older change sent by a deployment does not.
	if _, err := deployment.Exec(`UPDATE kb.crawl_site_restrictions SET reason='robots', update_time=NOW() - INTERVAL '1 day', pending_push=TRUE WHERE host='reuters.com'`); err != nil {
		t.Fatal(err)
	}
	if _, err := exchangeCrawlSites(ctx, deployment, hubServer.Client(), hubServer.URL, "hub-secret"); err != nil {
		t.Fatal(err)
	}
	if s, _ := readCrawlSite(t, deployment, "blocked.example", crawlBlockedInChina); s.active || s.origin != "admin" {
		t.Fatalf("newer hub change did not reach the deployment: %#v", s)
	}
	if sites.BlockedInChina(ctx, "blocked.example") {
		t.Fatal("switched-off entry still routes to the fallback")
	}
	var lastError sql.NullString
	var cursor sql.NullString
	deployment.QueryRow(`SELECT last_cursor::text, last_error FROM kb.data_sync_state WHERE sync_item_id=$1`, crawlSiteSyncItem).Scan(&cursor, &lastError)
	if !cursor.Valid || lastError.Valid {
		t.Fatalf("cursor=%v error=%v", cursor, lastError)
	}
}
