package kbhandler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

func TestOntologyFeaturesHandlersRequireAuth(t *testing.T) {
	e := echo.New()
	cases := []struct {
		name    string
		method  string
		path    string
		handler echo.HandlerFunc
	}{
		{"list", http.MethodGet, "/api/v1/kb/ontology/features", ListOntologyFeatures},
		{"create", http.MethodPost, "/api/v1/kb/ontology/features", CreateOntologyFeature},
		{"get", http.MethodGet, "/api/v1/kb/ontology/features/feature-001", GetOntologyFeature},
		{"update", http.MethodPatch, "/api/v1/kb/ontology/features/feature-001", UpdateOntologyFeature},
		{"delete", http.MethodDelete, "/api/v1/kb/ontology/features/feature-001", DeleteOntologyFeature},
		{"merge", http.MethodPost, "/api/v1/kb/ontology/features/feature-001/merge", MergeOntologyFeature},
		{"statuses", http.MethodGet, "/api/v1/kb/ontology/feature-statuses", ListOntologyFeatureStatuses},
		{"create_status", http.MethodPost, "/api/v1/kb/ontology/feature-statuses", CreateOntologyFeatureStatus},
		{"types", http.MethodGet, "/api/v1/kb/ontology/feature-types", ListOntologyFeatureTypes},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`))
			req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			rec := httptest.NewRecorder()
			c := e.NewContext(req, rec)
			if err := tc.handler(c); err != nil {
				t.Fatalf("handler returned error: %v", err)
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("got status %d, want 401; body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}
