package docprocessing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	ontologytopics "github.com/chendingplano/deepdoc/server/api/ontology/topics"
	llmclients "github.com/chendingplano/shared/go/api/llm"
)

func TestTopicSubjectCorrectionAndFileReplay(t *testing.T) {
	const good = `{"topics":[{"topic_label":"Lubricación","topic_label_en":"Lubrication","topic_lang":"es","topic_desc":"Comprobar cada mes","lines":["38-40"]}]}`
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls++
		answer := good
		switch calls {
		case 1:
			answer = strings.Replace(good, "Lubrication", "", 1)
		case 2:
			if !strings.Contains(string(body), "Include topic_label_en") {
				t.Error("missing translation correction")
			}
			answer = strings.Replace(good, "38-40", "38-41", 1)
		case 3:
			if !strings.Contains(string(body), "supplied line numbers") {
				t.Error("missing evidence correction")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": answer}}}})
	}))
	defer srv.Close()
	client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "test-key", HTTPClient: srv.Client()}
	payload, err := extractTopicPayload(context.Background(), client, map[int]bool{38: true, 39: true, 40: true}, llmclients.JSONExtractionInput{PromptText: "Extract topics", InputText: "38-40", ModelName: "test-model"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("got %d calls", calls)
	}
	items := normalizeExtractedTopics(payload["topics"].([]any), 1, nil, "chunk", 1, 42)
	path, err := writeTopicsFile(t.TempDir(), 42, "fixture.topics", items)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := parseTopicArtifactFile(path)
	if err != nil || len(rows) != 1 || rows[0].Lang != "es" || rows[0].LabelEn != "Lubrication" || rows[0].Label != "Lubricación" || rows[0].TopicDesc != "Comprobar cada mes" {
		t.Fatalf("round trip %+v %v", rows, err)
	}
}

func TestTopicReviewReplay(t *testing.T) {
	old := []topicReview{{id: 10, item: TopicItem{Lang: "en", Label: "Bearing lubrication", Topic: "Check monthly", Lines: []string{"38-40"}}, at: sql.NullTime{Valid: true}, result: ontologytopics.BatchResolveResult{MatchMethod: "manual"}}}
	unchanged := TopicItem{Lang: "en", Label: "bearing lubrication", Topic: "Check monthly", Lines: []string{"40", "38-39"}}
	other := unchanged
	other.Lines = []string{"90"}
	got := matchTopicReviews(old, []TopicItem{other, unchanged})
	if got[0] != nil || got[1] == nil || got[1].id != 10 || got[1].result.CanonicalTopicID != "" {
		t.Fatalf("reviewed unlink lost or copied: %+v", got)
	}
	for _, in := range [][]TopicItem{{other}, {unchanged, unchanged}} {
		for _, decision := range matchTopicReviews(old, in) {
			if decision == nil || decision.result.MatchMethod != "ambiguous" || len(decision.result.Candidates) != 1 {
				t.Errorf("moved or ambiguous evidence: %+v", decision)
			}
		}
	}
	legacy := []TopicItem{{Topic: "Check monthly", Lines: []string{"38-40"}}}
	if got := matchTopicReviews(old, legacy); got[0] == nil || got[0].id != 10 || legacy[0].Label != "Bearing lubrication" {
		t.Fatal("legacy replay lost reviewed label")
	}
}

func TestTopicLanguageRequirements(t *testing.T) {
	for _, v := range [][3]string{{"Oil", "en-US", ""}, {"Aceite", "es", "Oil"}, {"润滑油", "zh-Hans", "Oil"}} {
		if issue := topicLabelIssue(v[0], v[1], v[2]); issue != "" {
			t.Error(issue)
		}
	}
	for _, v := range [][3]string{{"", "en", ""}, {"Oil", "en", "Oil"}, {"Oil", "invalid-tag", ""}, {"Aceite", "es", ""}, {"Oil", "und", "Oil"}} {
		if topicLabelIssue(v[0], v[1], v[2]) == "" {
			t.Errorf("accepted %v", v)
		}
	}
}

func TestTopicReviewRollbackOnLinkReadFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := ontologytopics.NewStore(db, nil)
	store.RefreshRecord = RefreshTopicLinksTx
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT i.id FROM kb.inputs").WithArgs(int64(3), "example").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery("SELECT input_record_id,extracted_surface_text").WithArgs(int64(3), "example").WillReturnRows(sqlmock.NewRows([]string{"record", "surface", "target", "lang"}).AddRow(42, "Lubrication", "topic:example:1", "en"))
	mock.ExpectExec("UPDATE kb.topics").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT btrim").WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"owner"}).AddRow("example"))
	mock.ExpectExec("SELECT id FROM kb.topics").WithArgs(int64(42)).WillReturnResult(sqlmock.NewResult(0, 1))
	failure := errors.New("read interrupted")
	mock.ExpectQuery("WITH arts").WithArgs(int64(42), "example").WillReturnError(failure)
	mock.ExpectRollback()
	err = store.OverrideSemanticAutoLink(context.Background(), ontologytopics.OverrideSemanticLinkRequest{TenantID: "example", AssignmentID: 3, Action: "unlink", Actor: "reviewer"})
	if !errors.Is(err, failure) {
		t.Fatalf("expected read failure, got %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
