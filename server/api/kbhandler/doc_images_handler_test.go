package kbhandler

import (
	"testing"
)

func TestMatchesDocImageFilters(t *testing.T) {
	fig := DocImageListItem{
		SourceLineType: "image",
		ImageType:      "diagram",
		AnalysisStatus: "success",
		Title:          "System Architecture",
		Description:    "Shows API gateway and PostgreSQL.",
		Keywords:       []string{"gateway", "database"},
	}
	tbl := DocImageListItem{
		SourceLineType: "table-image",
		ImageType:      "table",
		AnalysisStatus: "skipped",
		Caption:        "Table 1: Performance",
	}
	eq := DocImageListItem{
		SourceLineType: "equation-image",
		ImageType:      "formula",
		AnalysisStatus: "skipped",
	}

	if !matchesDocImageFilters(fig, "API Gateway", "figures", "all", "all", "") {
		t.Fatal("figure should match figures filter")
	}
	if matchesDocImageFilters(tbl, "", "figures", "all", "all", "") {
		t.Fatal("table-image should not match figures filter")
	}
	if !matchesDocImageFilters(tbl, "", "tables", "all", "skipped", "") {
		t.Fatal("table-image should match tables + skipped filter")
	}
	if !matchesDocImageFilters(eq, "", "formulas", "formula", "all", "") {
		t.Fatal("equation-image should match formulas filter")
	}
	if !matchesDocImageFilters(fig, "PostgreSQL Primary", "all", "all", "all", "postgresql") {
		t.Fatal("search should match object names and description")
	}
	if matchesDocImageFilters(fig, "PostgreSQL Primary", "all", "all", "all", "nonexistent-term") {
		t.Fatal("search should reject non-matching query")
	}
}

func TestExtractAnalyzeImagesProcStatus(t *testing.T) {
	raw := `[{"operation":"parsed","proc_status":"success"},{"operation":"analyze_images","proc_status":"active"}]`
	if got := extractAnalyzeImagesProcStatus(raw); got != "active" {
		t.Fatalf("expected active, got %q", got)
	}
	if got := extractAnalyzeImagesProcStatus(`[{"operation":"parsed","proc_status":"success"}]`); got != "" {
		t.Fatalf("expected empty status when analyze_images absent, got %q", got)
	}
}

func TestResolveImageLookupClause(t *testing.T) {
	clause, arg := resolveImageLookupClause("123")
	if clause != "d.id = $2" || arg != int64(123) {
		t.Fatalf("expected numeric id lookup, got %q %v", clause, arg)
	}
	clause, arg = resolveImageLookupClause("42_img_1")
	if clause != "d.image_id = $2" || arg != "42_img_1" {
		t.Fatalf("expected image_id lookup, got %q %v", clause, arg)
	}
}
