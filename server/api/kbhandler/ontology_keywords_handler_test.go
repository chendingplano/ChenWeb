package kbhandler

import (
	"net/http"
	"testing"

	"github.com/chendingplano/shared/go/api/ApiTypes"
)

func TestOntologyKeywordsAuthAndCuratorPermissions(t *testing.T) {
	t.Run("unauthenticated list returns 401", func(t *testing.T) {
		restore := installProposalAuth(t, nil)
		defer restore()

		c, rec := newTopicTestContext(http.MethodGet, "/api/v1/kb/ontology/keywords", "", "")
		if err := ListOntologyKeywords(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-curator cannot direct approve on create", func(t *testing.T) {
		restore := installProposalAuth(t, &ApiTypes.UserInfo{UserName: "member@example.com", Roles: []string{"reader"}})
		defer restore()

		c, rec := newTopicTestContext(http.MethodPost, "/api/v1/kb/ontology/keywords", "", `{"label":"Display Luminance","direct_approve":true}`)
		if err := CreateOntologyKeyword(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-curator cannot approve keyword", func(t *testing.T) {
		restore := installProposalAuth(t, &ApiTypes.UserInfo{UserName: "member@example.com", Roles: []string{"reader"}})
		defer restore()

		c, rec := newTopicTestContext(http.MethodPost, "/api/v1/kb/ontology/keywords/keyword:demo:1/approve", "keyword:demo:1", `{}`)
		if err := ApproveOntologyKeyword(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-curator cannot merge keyword", func(t *testing.T) {
		restore := installProposalAuth(t, &ApiTypes.UserInfo{UserName: "member@example.com", Roles: []string{"reader"}})
		defer restore()

		c, rec := newTopicTestContext(http.MethodPost, "/api/v1/kb/ontology/keywords/keyword:demo:1/merge", "keyword:demo:1", `{"target_term_id":"keyword:demo:2"}`)
		if err := MergeOntologyKeyword(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("non-curator cannot reject keyword", func(t *testing.T) {
		restore := installProposalAuth(t, &ApiTypes.UserInfo{UserName: "member@example.com", Roles: []string{"reader"}})
		defer restore()

		c, rec := newTopicTestContext(http.MethodPost, "/api/v1/kb/ontology/keywords/keyword:demo:1/reject", "keyword:demo:1", `{"target_status":"rejected"}`)
		if err := RejectOntologyKeyword(c); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403, got %d (%s)", rec.Code, rec.Body.String())
		}
	})

	t.Run("decodedTermIDParam unescapes percent-encoded colons", func(t *testing.T) {
		c, _ := newTopicTestContext(http.MethodGet, "/api/v1/kb/ontology/keywords/keyword%3Ademo%3Akwc_38f004cb081", "keyword%3Ademo%3Akwc_38f004cb081", "")
		got := decodedTermIDParam(c)
		if got != "keyword:demo:kwc_38f004cb081" {
			t.Fatalf("expected decoded term_id %q, got %q", "keyword:demo:kwc_38f004cb081", got)
		}
	})
}
