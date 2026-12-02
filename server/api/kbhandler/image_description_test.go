package kbhandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	fileconverters "github.com/chendingplano/deepdoc/server/api/file-converters"
	"github.com/chendingplano/shared/go/api/imagedescription"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

func TestDescribeUploadedImageUsesVisionChat(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		messages, _ := body["messages"].([]any)
		if len(messages) == 0 {
			t.Error("missing messages")
		} else {
			parts, _ := messages[0].(map[string]any)["content"].([]any)
			if len(parts) != 2 || parts[0].(map[string]any)["text"] != "Custom image description instructions." || parts[1].(map[string]any)["type"] != "image_url" {
				t.Errorf("missing image: %v", parts)
			}
		}
		if _, ok := body["logprobs"]; ok {
			t.Error("decision logprobs sent to vision chat")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"English description. 中文描述。"},"finish_reason":"stop"}]}`)
	}))
	defer server.Close()
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Setenv("IMAGE_DESCRIPTION_MODEL_NAME", "vision-fixture")
	t.Setenv("MODEL_DEF_FILE", write("models.toml", fmt.Sprintf("[vision-fixture]\nmodel_type='llm'\nmodel_name='fixture-vision'\napi_key='test-only'\nbase_url='%s'\ntimeout_sec=5\n", server.URL)))
	t.Setenv("PROMPT_DIR", dir)
	t.Setenv("IMAGE_DESCRIPTION_PROMPT", " prompt-custom-image-v2.md ")
	write("prompt-custom-image-v2.md", "Custom image description instructions.")
	image := write("sample.png", "\x89PNG\r\n\x1a\nimage")
	logger := loggerutil.CreateDefaultLogger("20261202-594")
	defer logger.Close()
	got, err := describeUploadedImage(context.Background(), image, "test-user", logger)
	if err != nil || got != "English description. 中文描述。" || calls != 1 {
		t.Fatalf("description=%q calls=%d error=%v", got, calls, err)
	}
}

func TestImageArtifactsResolveLikePDFArtifacts(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "photo.png")
	if err := os.WriteFile(source, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	files, err := imagedescription.WriteArtifacts(filepath.Join(root, "0", "42"), source, "A room.\n中文描述。")
	if err != nil {
		t.Fatal(err)
	}
	got, err := docprocessing.ResolveInputFilePath(docprocessing.LineFileGeneratedEvent{RecordID: 42}, files.JSON, "image", source)
	if err != nil || got != files.Lines {
		t.Fatalf("line path=%s error=%v", got, err)
	}
	markdown, err := findInputMarkdown(filepath.Dir(files.Source), "photo")
	if err != nil || markdown != files.Markdown {
		t.Fatalf("markdown=%s error=%v", markdown, err)
	}
	converted, err := fileconverters.ConvertMineruFile(files.JSON)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(files.Lines)
	actual, _ := os.ReadFile(converted)
	if string(actual) != string(want) {
		t.Fatalf("image lines differ from canonical converter: %q vs %q", actual, want)
	}
}
