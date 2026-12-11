package devplan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMarkdownRoundTrip(t *testing.T) {
	orig := &DevPlan{
		ID:          15,
		Name:        "chat-research-docs",
		Title:       "Expose Research Docs in Chat",
		Subtitle:    "Mirror and version diary & dev plans",
		PlanType:    "feature",
		Category:    "Research",
		Description: "## Goals\n\n- Accessible from Chat Explorer\n- Auto-save and versions",
		Priority:    "high",
		Source:      "Roadmap",
		Status:      "implementation",
		SemosURL:    "/development?view=chat",
		Creator:     "u-1",
		UpdatedAt:   time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC),
	}

	if got := Filename(orig); got != "plan-15-chat-research-docs.md" {
		t.Fatalf("Filename = %q, want plan-15-chat-research-docs.md", got)
	}

	md := RenderMarkdown(orig)
	parsed := ParseMarkdown(md, orig)

	if parsed.Name != orig.Name || parsed.Title != orig.Title || parsed.Subtitle != orig.Subtitle {
		t.Errorf("header fields mismatch: %+v", parsed)
	}
	if parsed.PlanType != orig.PlanType || parsed.Priority != orig.Priority || parsed.Status != orig.Status {
		t.Errorf("enum fields mismatch: %+v", parsed)
	}
	if parsed.Description != orig.Description {
		t.Errorf("Description = %q, want %q", parsed.Description, orig.Description)
	}
}

func TestMirrorWriteAndDelete(t *testing.T) {
	dir := t.TempDir()
	p := &DevPlan{
		ID:          3,
		Name:        "my-plan",
		Title:       "My Plan",
		PlanType:    "module",
		Priority:    "medium",
		Status:      "design",
		Description: "Plan details",
		UpdatedAt:   time.Now(),
	}
	outPath, err := MirrorWrite(dir, p)
	if err != nil {
		t.Fatalf("MirrorWrite: %v", err)
	}
	if filepath.Base(outPath) != "plan-3-my-plan.md" {
		t.Fatalf("unexpected path %q", outPath)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(raw), "Plan details") {
		t.Fatalf("mirrored file missing description: %s", string(raw))
	}
	MirrorDelete(dir, p)
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Fatalf("expected file to be deleted, stat err = %v", err)
	}
}
