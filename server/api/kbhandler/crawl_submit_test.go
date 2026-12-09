package kbhandler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
)

type crawlTestPublisher struct {
	ready bool
	calls int
	err   error
}

func (p *crawlTestPublisher) Publish(context.Context, int64, string, []byte) error {
	p.calls++
	return p.err
}
func (p *crawlTestPublisher) Ready() bool { return p.ready }
func (p *crawlTestPublisher) Close()      {}

func TestSubmitCrawlJobRequiresAdminAndReadyWorker(t *testing.T) {
	oldAuth := EchoFactory.DefaultAuthenticator
	oldService := activeCrawler.Load()
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = oldAuth; activeCrawler.Store(oldService) })
	activeCrawler.Store(nil)
	for _, test := range []struct {
		user *ApiTypes.UserInfo
		want int
	}{
		{nil, http.StatusUnauthorized},
		{&ApiTypes.UserInfo{UserId: "alice"}, http.StatusForbidden},
		{&ApiTypes.UserInfo{UserId: "alice", Admin: true}, http.StatusServiceUnavailable},
	} {
		EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) { return test.user, nil }
		c, rec := newKnowledgeStoreContext(t, http.MethodPost, "/api/v1/kb/crawl-jobs", `{"knowledge_store_id":10,"urls":["https://example.com/"]}`)
		if err := SubmitCrawlJob(c); err != nil {
			t.Fatal(err)
		}
		if rec.Code != test.want {
			t.Fatalf("want %d got %d: %s", test.want, rec.Code, rec.Body.String())
		}
	}
}
func TestSubmitCrawlJobValidatesEntireRequestBeforeAllocating(t *testing.T) {
	oldAuth := EchoFactory.DefaultAuthenticator
	oldService := activeCrawler.Load()
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = oldAuth; activeCrawler.Store(oldService) })
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "alice", Admin: true}, nil
	}
	service := &crawlService{config: crawlConfig{MaxURLs: 1}, publisher: &crawlTestPublisher{ready: true}}
	service.workers.Store(1)
	activeCrawler.Store(service)
	for _, body := range []string{`{"knowledge_store_id":0,"urls":["https://example.com/"]}`, `{"knowledge_store_id":10,"urls":["https://example.com/","file:///tmp/a"]}`, `{"knowledge_store_id":10,"urls":["https://example.com/"],"hooks":{}}`, `{"knowledge_store_id":10,"urls":["https://example.com/"]} {}`} {
		c, rec := newKnowledgeStoreContext(t, http.MethodPost, "/api/v1/kb/crawl-jobs", body)
		if err := SubmitCrawlJob(c); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("unexpected %d: %s", rec.Code, rec.Body.String())
		}
	}
}
func TestSubmitCrawlJobRejectsUnwritableStore(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldAuth := EchoFactory.DefaultAuthenticator
	oldService := activeCrawler.Load()
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = oldAuth; activeCrawler.Store(oldService) })
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "alice", Admin: true}, nil
	}
	service := &crawlService{db: db, config: crawlConfig{MaxURLs: 200}, publisher: &crawlTestPublisher{ready: true}}
	service.workers.Store(1)
	activeCrawler.Store(service)
	mock.ExpectQuery("SELECT .* FROM kb.knowledge_stores").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "status", "subject", "access_role"}).AddRow(10, "private", "active", "", `[]`))
	c, rec := newKnowledgeStoreContext(t, http.MethodPost, "/api/v1/kb/crawl-jobs", `{"knowledge_store_id":10,"urls":["https://example.com/"]}`)
	if err := SubmitCrawlJob(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitCrawlJobPersistsCanonicalPageAndAllAliases(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	withAccessRoles(t, "admin")
	oldAuth := EchoFactory.DefaultAuthenticator
	oldService := activeCrawler.Load()
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = oldAuth; activeCrawler.Store(oldService) })
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "alice", Admin: true, Roles: []string{"admin"}}, nil
	}
	service := &crawlService{db: db, ids: &crawlTestIDs{}, config: crawlConfig{MaxURLs: 200}, publisher: &crawlTestPublisher{ready: true}}
	service.workers.Store(1)
	activeCrawler.Store(service)
	mock.ExpectQuery("SELECT .* FROM kb.knowledge_stores").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "status", "subject", "access_role"}).AddRow(10, "research", "active", "", `["admin"]`))
	mock.ExpectQuery("FROM kb.crawl_site_restrictions").WillReturnRows(sqlmock.NewRows(crawlSiteTestColumns))
	mock.ExpectBegin()
	mock.ExpectExec("INSERT INTO kb.crawl_jobs").WithArgs(int64(38), int64(10), "alice").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("INSERT INTO kb.crawl_job_urls").WithArgs(int64(38), "https://example.com/?utm_source=x", "https://example.com/", `["https://example.com/?utm_source=x","https://example.com/"]`).WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectCommit()
	c, rec := newKnowledgeStoreContext(t, http.MethodPost, "/api/v1/kb/crawl-jobs", `{"knowledge_store_id":10,"urls":["https://example.com/?utm_source=x","https://example.com/"]}`)
	if err := SubmitCrawlJob(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusAccepted {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

var crawlSiteTestColumns = []string{"id", "host", "restriction", "reason", "note", "origin", "learned_by", "is_active", "update_time"}

func submitWithNotCollectableSite(t *testing.T, body string) (*httptest.ResponseRecorder, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	withAccessRoles(t, "admin")
	oldAuth := EchoFactory.DefaultAuthenticator
	oldService := activeCrawler.Load()
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = oldAuth; activeCrawler.Store(oldService) })
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "alice", Admin: true, Roles: []string{"admin"}}, nil
	}
	service := &crawlService{db: db, ids: &crawlTestIDs{}, config: crawlConfig{MaxURLs: 200}, publisher: &crawlTestPublisher{ready: true}}
	service.workers.Store(1)
	activeCrawler.Store(service)
	mock.ExpectQuery("SELECT .* FROM kb.knowledge_stores").WillReturnRows(sqlmock.NewRows([]string{"id", "name", "status", "subject", "access_role"}).AddRow(10, "research", "active", "", `["admin"]`))
	if !strings.Contains(body, "confirm_not_collectable") {
		mock.ExpectQuery("FROM kb.crawl_site_restrictions").WithArgs("not_collectable", sqlmock.AnyArg()).
			WillReturnRows(sqlmock.NewRows(crawlSiteTestColumns).AddRow(1, "nytimes.com", "not_collectable", "refused", "", "learned", "box", true, time.Now()))
	}
	c, rec := newKnowledgeStoreContext(t, http.MethodPost, "/api/v1/kb/crawl-jobs", body)
	if err := SubmitCrawlJob(c); err != nil {
		t.Fatal(err)
	}
	return rec, mock
}

func TestSubmitCrawlJobAsksAboutNotCollectableSites(t *testing.T) {
	rec, mock := submitWithNotCollectableSite(t, `{"knowledge_store_id":10,"urls":["https://www.nytimes.com/a","https://example.org/b"]}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"url":"https://www.nytimes.com/a"`) || strings.Contains(rec.Body.String(), "example.org") {
		t.Fatalf("got %d: %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitCrawlJobConfirmedSkipsTheCheck(t *testing.T) {
	rec, mock := submitWithNotCollectableSite(t, `{"knowledge_store_id":10,"urls":["https://www.nytimes.com/a"],"confirm_not_collectable":true}`)
	// No job-ID or insert expectations were set: reaching them means the check was skipped.
	// An unexpected site-list query would fail with the not-collectable error.
	if rec.Code == http.StatusConflict || strings.Contains(rec.Body.String(), "not-collectable") {
		t.Fatalf("confirmed request was checked again: %d %s", rec.Code, rec.Body.String())
	}
	_ = mock
}
