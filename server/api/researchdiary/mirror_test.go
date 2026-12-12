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

	if got := Filename(orig); got != "20261211-01-design-scaling-notes.md" {
		t.Fatalf("Filename = %q, want 20261211-01-design-scaling-notes.md", got)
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
	wantPath := filepath.Join(dir, "diaries", "20261211-02-diary-test-diary.md")
	if p != wantPath {
		t.Fatalf("unexpected path %q, want %q", p, wantPath)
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

func TestTypeSubdirAndRelPath(t *testing.T) {
	cases := []struct {
		diaryType string
		want      string
	}{
		{"diary", "diaries"},
		{"", "diaries"},
		{"devdoc", "devdocs"},
		{"bug", "bugs"},
		{"rqmt", "rqmts"},
		{"design", "designs"},
		{"user-manual", "user-manuals"},
		{"resource", "resources"},
		{"review", "reviews"},
		{"table", "tables"},
		{"notes", "notes"},
	}
	for _, tc := range cases {
		if got := TypeSubdir(tc.diaryType); got != tc.want {
			t.Errorf("TypeSubdir(%q) = %q, want %q", tc.diaryType, got, tc.want)
		}
	}

	d := &ResearchDiary{
		ID:         1,
		DocumentID: "20261212-01-devdoc",
		Title:      "Guide",
		DiaryType:  "devdoc",
	}
	if got := RelPath(d); got != "devdocs/20261212-01-devdoc-guide.md" {
		t.Fatalf("RelPath() = %q, want devdocs/20261212-01-devdoc-guide.md", got)
	}
}

func TestFilenameFormats(t *testing.T) {
	cases := []struct {
		name string
		in   *ResearchDiary
		want string
	}{
		{
			name: "doc id and em-dash title",
			in: &ResearchDiary{
				ID:         12,
				DocumentID: "20261211-01-devdoc",
				Title:      "Canonical Topics Ontology — Developer Guide",
			},
			want: "20261211-01-devdoc-canonical-topics-ontology-developer-guide.md",
		},
		{
			name: "doc id with empty title",
			in: &ResearchDiary{
				ID:         5,
				DocumentID: "20261211-03-review",
				Title:      "",
			},
			want: "20261211-03-review.md",
		},
		{
			name: "empty doc id with title",
			in: &ResearchDiary{
				ID:    9,
				Title: "Langfuse Notes",
			},
			want: "diary-9-langfuse-notes.md",
		},
		{
			name: "empty doc id and empty title",
			in:   &ResearchDiary{ID: 9},
			want: "diary-9.md",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Filename(tc.in); got != tc.want {
				t.Fatalf("Filename() = %q, want %q", got, tc.want)
			}
		})
	}
}
