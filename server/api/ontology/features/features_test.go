package features

import (
	"testing"
)

func TestFormatFeatureID(t *testing.T) {
	cases := []struct {
		seq  int64
		want string
	}{
		{1, "feature-001"},
		{42, "feature-042"},
		{999, "feature-999"},
		{1000, "feature-1000"},
		{12345, "feature-12345"},
	}
	for _, tc := range cases {
		if got := FormatFeatureID(tc.seq); got != tc.want {
			t.Fatalf("FormatFeatureID(%d) = %q, want %q", tc.seq, got, tc.want)
		}
	}
}

func TestSequenceNameForTenant(t *testing.T) {
	if got := SequenceNameForTenant(""); got != "ontology_feature:default" {
		t.Fatalf("empty tenant seq = %q", got)
	}
	if got := SequenceNameForTenant("acme"); got != "ontology_feature:acme" {
		t.Fatalf("acme tenant seq = %q", got)
	}
}

func TestValidateCode(t *testing.T) {
	valid := []string{"proposal", "on_hold", "beta-2", "a"}
	for _, c := range valid {
		if !ValidateCode(c) {
			t.Fatalf("expected %q to be valid", c)
		}
	}
	invalid := []string{"", "Proposal", "-bad", "has space", "a/b"}
	for _, c := range invalid {
		if ValidateCode(c) {
			t.Fatalf("expected %q to be invalid", c)
		}
	}
}

func TestNormalizeAndValidateLinks(t *testing.T) {
	links, err := NormalizeAndValidateLinks([]ReferenceLink{
		{URL: "https://example.com/spec", Title: "Spec", LinkType: "spec"},
		{URL: "https://example.com/spec", Title: "Duplicate"},
		{URL: "https://docs.example.org/guide"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(links) != 2 {
		t.Fatalf("expected 2 deduplicated links, got %d", len(links))
	}
	if links[1].Title != "docs.example.org/guide" || links[1].LinkType != "reference" {
		t.Fatalf("unexpected default title/link_type: %+v", links[1])
	}

	if _, err := NormalizeAndValidateLinks([]ReferenceLink{{URL: "javascript:alert(1)"}}); err == nil {
		t.Fatalf("expected javascript: URL to be rejected")
	}
	if _, err := NormalizeAndValidateLinks([]ReferenceLink{{URL: "https://example.com", LinkType: "bogus"}}); err == nil {
		t.Fatalf("expected invalid link_type to be rejected")
	}
}

func TestNormalizeStringList(t *testing.T) {
	got := NormalizeStringList([]string{" Ontology ", "ontology", "", "Reusable Modules"})
	if len(got) != 2 || got[0] != "Ontology" || got[1] != "Reusable Modules" {
		t.Fatalf("unexpected normalized list: %#v", got)
	}
}
