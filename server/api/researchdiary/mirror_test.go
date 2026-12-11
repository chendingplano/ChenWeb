package researchdiary

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMarkdownRoundTrip(t *testing.T) {
	orig := &ResearchDiary{
		ID:         42,
		UserID:     "u-1",
		UserName:   "Alice",
		Title:      "Scaling Notes",
		Summary:    "Summary line",
		Keywords:   []string{"go", "search, v2"},
		Content:    "<p>Body paragraph</p>\n<p>Second line</p>",
		DiaryType:  "design",
		Action:     "to-read",
		DocumentID: "20261211-01-design",
		UpdatedAt:  time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC),
	}

	if got := Filename(orig); got != "20261211-01-design.md" {
		t.Fatalf("Filename = %q, want 20261211-01-design.md", got)
	}

	md := RenderMarkdown(orig)
	parsed := ParseMarkdown(md, orig)

	if parsed.Title != orig.Title {
		t.Errorf("Title = %q, want %q", parsed.Title, orig.Title)
	}
	if parsed.Summary != orig.Summary {
		t.Errorf("Summary = %q, want %q", parsed.Summary, orig.Summary)
	}
	if parsed.DiaryType != orig.DiaryType {
		t.Errorf("DiaryType = %q, want %q", parsed.DiaryType, orig.DiaryType)
	}
	if parsed.Action != orig.Action {
		t.Errorf("Action = %q, want %q", parsed.Action, orig.Action)
	}
	if parsed.DocumentID != orig.DocumentID {
		t.Errorf("DocumentID = %q, want %q", parsed.DocumentID, orig.DocumentID)
	}
	if len(parsed.Keywords) != 2 || parsed.Keywords[0] != "go" || parsed.Keywords[1] != "search, v2" {
		t.Errorf("Keywords = %#v, want [go, 'search, v2']", parsed.Keywords)
	}
	if parsed.Content != orig.Content {
		t.Errorf("Content = %q, want %q", parsed.Content, orig.Content)
	}
}

func TestMirrorWriteAndDelete(t *testing.T) {
	dir := t.TempDir()
	d := &ResearchDiary{
		ID:         7,
		Title:      "Test Diary",
		DocumentID: "20261211-02-diary",
		DiaryType:  "diary",
		Action:     "none",
		Content:    "Hello world",
		UpdatedAt:  time.Now(),
	}
	p, err := MirrorWrite(dir, d)
	if err != nil {
		t.Fatalf("MirrorWrite: %v", err)
	}
	if filepath.Base(p) != "20261211-02-diary.md" {
		t.Fatalf("unexpected path %q", p)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(raw), "Hello world") {
		t.Fatalf("mirrored file missing content: %s", string(raw))
	}
	MirrorDelete(dir, d)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("expected file to be deleted, stat err = %v", err)
	}
}
