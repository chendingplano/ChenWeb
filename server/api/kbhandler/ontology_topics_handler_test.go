package kbhandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

func newTopicTestContext(method, path, termID, body string) (echo.Context, *httptest.ResponseRecorder) {
	e := echo.New()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	if termID != "" {
		c.SetParamNames("term_id")
		c.SetParamValues(termID)
	}
	return c, rec
}

func TestOntologyTopicsAuthAndCuratorPermissions(t *testing.T) {
	t.Run("unauthenticated list returns 401", func(t *testing.T) {
		restore := installProposalAuth(t, nil)
		defer restore()

		c, rec := newTopicTestContext(http.MethodGet, "/api/v1/kb/ontology/topics", "", "")
		if err := ListOntologyTopics(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-curator cannot direct approve on create", func(t *testing.T) {
		restore := installProposalAuth(t, &ApiTypes.UserInfo{UserName: "member@example.com", Roles: []string{"reader"}})
		defer restore()

		c, rec := newTopicTestContext(http.MethodPost, "/api/v1/kb/ontology/topics", "", `{"label":"Income Tax","direct_approve":true}`)
		if err := CreateOntologyTopic(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-curator cannot approve topic", func(t *testing.T) {
		restore := installProposalAuth(t, &ApiTypes.UserInfo{UserName: "member@example.com", Roles: []string{"reader"}})
		defer restore()

		c, rec := newTopicTestContext(http.MethodPost, "/api/v1/kb/ontology/topics/topic:demo:1/approve", "topic:demo:1", `{}`)
		if err := ApproveOntologyTopic(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-curator cannot merge topic", func(t *testing.T) {
		restore := installProposalAuth(t, &ApiTypes.UserInfo{UserName: "member@example.com", Roles: []string{"reader"}})
		defer restore()

		c, rec := newTopicTestContext(http.MethodPost, "/api/v1/kb/ontology/topics/topic:demo:1/merge", "topic:demo:1", `{"target_term_id":"topic:demo:2"}`)
		if err := MergeOntologyTopic(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-curator cannot reject topic", func(t *testing.T) {
		restore := installProposalAuth(t, &ApiTypes.UserInfo{UserName: "member@example.com", Roles: []string{"reader"}})
		defer restore()

		c, rec := newTopicTestContext(http.MethodPost, "/api/v1/kb/ontology/topics/topic:demo:1/reject", "topic:demo:1", `{"reason":"noise"}`)
		if err := RejectOntologyTopic(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("curator role helper recognizes admin and curator roles", func(t *testing.T) {
		if !isTopicCurator(&ApiTypes.UserInfo{Admin: true}) {
			t.Fatal("expected Admin=true to be curator")
		}
		if !isTopicCurator(&ApiTypes.UserInfo{Roles: []string{"ontology_curator"}}) {
			t.Fatal("expected ontology_curator role to be curator")
		}
		if !isTopicCurator(&ApiTypes.UserInfo{Roles: []string{"k_engineer"}}) {
			t.Fatal("expected k_engineer role to be curator")
		}
		if isTopicCurator(&ApiTypes.UserInfo{Roles: []string{"reader"}}) {
			t.Fatal("expected reader role NOT to be curator")
		}
	})

	t.Run("ontologyRequestContext attaches authenticated user_id for LLM usage attribution", func(t *testing.T) {
		c, _ := newTopicTestContext(http.MethodPut, "/api/v1/kb/ontology/topics/topic:demo:1", "topic:demo:1", `{}`)
		ctx := ontologyRequestContext(c, &ApiTypes.UserInfo{UserId: "user-42", UserName: "curator@example.com"})
		if got := docprocessing.LLMUserIDFromContext(ctx); got != "user-42" {
			t.Fatalf("expected LLM user_id %q, got %q", "user-42", got)
		}
		if got := docprocessing.LLMUserIDFromContext(ontologyRequestContext(c, nil)); got != "" {
			t.Fatalf("expected empty LLM user_id for nil user, got %q", got)
		}
	})
}
