package fileconverters

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConvertMarkdownFilePreservesStructure(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "article.md")
	markdown := "# Article\n\nA [reference](https://example.org) with **emphasis**.\n\n- First\n  - Nested\n\n| Name | Value |\n| --- | --- |\n| test | 12 |\n\n```go\n\tvalue := 2\n\nprint(value)\n```\n\n<div>untrusted text</div>\n"
	if err := os.WriteFile(source, []byte(markdown), 0600); err != nil {
		t.Fatal(err)
	}
	path, err := ConvertMarkdownFile(source, dir)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "article_markdown.txt") {
		t.Fatalf("path = %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	for _, row := range rows {
		if len(strings.Split(row, "\t")) != 7 {
			t.Errorf("invalid canonical row %q", row)
		}
	}
	for _, want := range []string{"\theading(1)\t", "A [reference](https://example.org) with **emphasis**.", "\tlist-item\t", "\ttable\t", "<table>", "<td>12</td>", "\\tvalue := 2\\n\\nprint(value)\\n", "<div>untrusted text</div>"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in %s", want, data)
		}
	}
	origin, err := os.ReadFile(strings.TrimSuffix(path, ".txt") + ".origin")
	if err != nil || string(origin) != string(data) {
		t.Fatalf("origin mismatch: %v", err)
	}
	info, err := os.Stat(strings.TrimSuffix(path, ".txt") + ".origin")
	if err != nil || info.Mode().Perm()&0222 != 0 {
		t.Fatalf("origin is writable: %v", err)
	}
}

func TestMarkdownConversionServiceAdmitsWebPage(t *testing.T) {
	t.Setenv("DOC_PROCESSOR_MODE", "auto")
	dir := t.TempDir()
	source := filepath.Join(dir, "article.md")
	if err := os.WriteFile(source, []byte("# Article\n\nBody\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{rec: InputRecord{ID: 42, Type: "web", DocOrigin: "web", ParserName: "crawl4ai", FileName: source, UserID: "requester", StatusRaw: `[{"operation":"parsed","proc_status":"success"}]`}}
	service := NewService(store, nil)
	publisher := &fakePublisher{}
	service.Publisher = publisher
	if err := service.HandleMessage(context.Background(), []byte(`{"record_id":42,"type":"web","status":"success"}`)); err != nil {
		t.Fatal(err)
	}
	if len(publisher.payloads) != 1 {
		t.Fatalf("published events = %d", len(publisher.payloads))
	}
	var event LineFileGeneratedEvent
	if err := json.Unmarshal(publisher.payloads[0], &event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "web" || event.UserID != "requester" || event.LineFileFilename != filepath.Join(dir, "article_markdown.txt") {
		t.Fatalf("event = %+v", event)
	}
	if store.updateCalls != 1 || !HasOperationSuccess(store.updatedStatus, "converted") {
		t.Fatalf("web conversion was not completed: %+v", store)
	}
	if _, err := os.Stat(filepath.Join(dir, "article_markdown.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestConvertMarkdownFileRejectsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "empty.md")
	if err := os.WriteFile(path, []byte(" \n\t\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ConvertMarkdownFile(path, filepath.Dir(path)); err == nil {
		t.Fatal("empty Markdown accepted")
	}
}
