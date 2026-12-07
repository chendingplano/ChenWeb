package kbhandler

import (
	"database/sql"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
)

func TestListCrawlJobsRequiresAuthentication(t *testing.T) {
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) { return nil, nil }
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
	c, rec := newKnowledgeStoreContext(t, http.MethodGet, "/api/v1/kb/crawl-jobs", "")
	if err := ListCrawlJobs(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestGetCrawlJobOwnerScope(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldDB, oldAuth := ApiTypes.ProjectDBHandle, EchoFactory.DefaultAuthenticator
	ApiTypes.ProjectDBHandle = db
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "alice"}, nil
	}
	t.Cleanup(func() { ApiTypes.ProjectDBHandle, EchoFactory.DefaultAuthenticator = oldDB, oldAuth })
	mock.ExpectQuery("FROM kb.crawl_jobs WHERE id = \\$1 AND user_id = \\$2").WithArgs(int64(123), "alice").WillReturnError(sql.ErrNoRows)
	c, rec := newKnowledgeStoreContext(t, http.MethodGet, "/api/v1/kb/crawl-jobs/123", "")
	c.SetParamNames("id")
	c.SetParamValues("123")
	if err := GetCrawlJob(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGetCrawlJobReturnsURLsAndCounts(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldDB, oldAuth := ApiTypes.ProjectDBHandle, EchoFactory.DefaultAuthenticator
	ApiTypes.ProjectDBHandle = db
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "alice"}, nil
	}
	t.Cleanup(func() { ApiTypes.ProjectDBHandle, EchoFactory.DefaultAuthenticator = oldDB, oldAuth })
	mock.ExpectQuery("FROM kb.crawl_jobs WHERE id = \\$1 AND user_id = \\$2").WithArgs(int64(123), "alice").WillReturnRows(sqlmock.NewRows([]string{"id", "knowledge_store_id", "status", "created_at", "completed_at"}).AddRow(123, 9, "completed", time.Now(), nil))
	mock.ExpectQuery("FROM kb.crawl_job_urls WHERE crawl_job_id = \\$1").WithArgs(int64(123)).WillReturnRows(sqlmock.NewRows([]string{"requested_url", "canonical_url", "state", "reason", "input_id", "requested_urls"}).AddRow("https://example.com", "https://example.com/", "collected", "", 42, `["https://example.com"]`).AddRow("https://example.org", "https://example.org/", "failed", "404", nil, `["https://example.org"]`))
	c, rec := newKnowledgeStoreContext(t, http.MethodGet, "/api/v1/kb/crawl-jobs/123", "")
	c.SetParamNames("id")
	c.SetParamValues("123")
	if err := GetCrawlJob(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"collected":1`) || !strings.Contains(rec.Body.String(), `"failed":1`) || !strings.Contains(rec.Body.String(), `"input_id":42`) {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestListCrawlJobsScopesToUser(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldDB, oldAuth := ApiTypes.ProjectDBHandle, EchoFactory.DefaultAuthenticator
	ApiTypes.ProjectDBHandle = db
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "alice"}, nil
	}
	t.Cleanup(func() { ApiTypes.ProjectDBHandle, EchoFactory.DefaultAuthenticator = oldDB, oldAuth })
	mock.ExpectQuery("FROM kb.crawl_jobs WHERE user_id = \\$1").WithArgs("alice").WillReturnRows(sqlmock.NewRows([]string{"id", "knowledge_store_id", "status", "created_at", "completed_at"}).AddRow(4, 9, "completed", time.Now(), nil))
	c, rec := newKnowledgeStoreContext(t, http.MethodGet, "/api/v1/kb/crawl-jobs", "")
	if err := ListCrawlJobs(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestCrawlConfigUnavailableWithoutWorker(t *testing.T) {
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) {
		return &ApiTypes.UserInfo{UserId: "alice", Admin: true}, nil
	}
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
	c, rec := newKnowledgeStoreContext(t, http.MethodGet, "/api/v1/kb/crawl-config", "")
	if err := GetCrawlConfig(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"available":false`) || !strings.Contains(rec.Body.String(), `"user_id":"alice"`) || !strings.Contains(rec.Body.String(), `"can_submit":true`) || !strings.Contains(rec.Body.String(), `"max_urls":200`) {
		t.Fatalf("unexpected configuration: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCrawlConfigRequiresAuthentication(t *testing.T) {
	old := EchoFactory.DefaultAuthenticator
	EchoFactory.DefaultAuthenticator = func(ApiTypes.RequestContext) (*ApiTypes.UserInfo, error) { return nil, nil }
	t.Cleanup(func() { EchoFactory.DefaultAuthenticator = old })
	c, rec := newKnowledgeStoreContext(t, http.MethodGet, "/api/v1/kb/crawl-config", "")
	if err := GetCrawlConfig(c); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d", rec.Code)
	}
}
