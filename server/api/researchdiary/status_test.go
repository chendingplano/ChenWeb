package researchdiary

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
)

func TestCreateStatusRequiresEveryLocale(t *testing.T) {
	e := echo.New()
	body := `{"labels":{"en":"Waiting for legal"},"descriptions":{"en":"Waiting for the legal team."}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/diaries/statuses", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := createStatusWithDB(c, nil); err != nil {
		t.Fatalf("createStatusWithDB: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when zh-cn is missing, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "MID-20261212-14") {
		t.Fatalf("expected the missing-label message, got %s", rec.Body.String())
	}
}

func TestCreateStatusRequiresDescriptionInEveryLocale(t *testing.T) {
	e := echo.New()
	body := `{"labels":{"en":"Waiting","zh-cn":"等待中"},"descriptions":{"en":"Waiting."}}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/research/diaries/statuses", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := createStatusWithDB(c, nil); err != nil {
		t.Fatalf("createStatusWithDB: %v", err)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when zh-cn description is missing, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "MID-20261212-15") {
		t.Fatalf("expected the missing-description message, got %s", rec.Body.String())
	}
}

func TestStatusRoundTripsThroughMirror(t *testing.T) {
	now := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	d := &ResearchDiary{
		ID:         42,
		Title:      "Status round trip",
		DiaryType:  "table",
		Action:     "none",
		Status:     "human-reviewing",
		DocumentID: "20261212-42-table",
		Content:    "Body",
		UpdatedAt:  now,
	}

	text := RenderMarkdown(d)
	if !strings.Contains(text, "status: \"human-reviewing\"\n") {
		t.Fatalf("rendered mirror is missing the status line:\n%s", text)
	}

	parsed := ParseMarkdown(text, nil)
	if parsed.Status != "human-reviewing" {
		t.Fatalf("parsed status = %q, want human-reviewing", parsed.Status)
	}
}

func TestEmptyStatusIsOmittedFromMirror(t *testing.T) {
	d := &ResearchDiary{ID: 43, Title: "No status", DiaryType: "diary", Action: "none", Content: "Body"}
	if text := RenderMarkdown(d); strings.Contains(text, "status:") {
		t.Fatalf("a document with no status should not render a status line:\n%s", text)
	}
}
