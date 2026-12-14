package docprocessing

import (
	"context"
	"encoding/json"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestReferenceSingleSourceLine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input any
		want  []string
	}{
		{"numeric source line", float64(117), []string{"117"}},
		{"string source line", "117", []string{"117"}},
		{"array", []any{"116", "117#r1"}, []string{"116", "117#r1"}},
		{"missing", nil, nil}, {"fraction", 117.5, nil}, {"zero", float64(0), nil},
		{"negative", float64(-1), nil}, {"text", "unknown", nil}, {"object", map[string]any{"line": 117}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := refSpans(tc.input); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("refSpans(%v)=%v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

// Private saved responses can be replayed without committing source documents.
func TestReferenceSavedScalarResponses(t *testing.T) {
	dir := os.Getenv("REFERENCE_REPLAY_DIR")
	if dir == "" {
		t.Skip("set REFERENCE_REPLAY_DIR to saved response directory")
	}
	for _, id := range []string{"85187", "85192", "85197"} {
		t.Run(id, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, id+"-response.json"))
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(raw)}}}})
			}))
			defer srv.Close()
			client := &llmclients.OpenAIJSONClient{BaseURL: srv.URL, APIKey: "test", HTTPClient: srv.Client()}
			payload, err := extractReferenceChunk(context.Background(), client, llmclients.JSONExtractionInput{PromptText: "Extract references.", InputText: "Saved response test.", ModelName: "test-model"})
			if err != nil {
				t.Fatal(err)
			}
			if calls != 1 {
				t.Fatalf("needed %d requests, want 1", calls)
			}
			for i, m := range parseRefMentions(payload) {
				if len(m.SourceLineSpans) == 0 {
					t.Fatalf("reference %d lost its source lines", i)
				}
			}
		})
	}
}

func TestReferenceFailureExplainsActualReturnedValue(t *testing.T) {
	var payload map[string]any
	if err := json.Unmarshal([]byte(`{"references":[{"cited_raw":"sample citation","source_line_spans":117}]}`), &payload); err != nil {
		t.Fatal(err)
	}
	want := `For reference 1, the model returned source line 117 instead of an array such as ["117"]`
	if got := describeReferenceSourceFailure(payload); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
