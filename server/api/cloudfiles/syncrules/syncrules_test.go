package syncrules

import (
	"strings"
	"testing"
)

func TestValidateName(t *testing.T) {
	cases := []struct {
		name string
		code string
	}{
		{"plan.md", ""},
		{"报告（初稿）.md", ""},
		{"Report v2 (final)_x-y.md", ""},
		{"résumé.md", "name_bad_char"},
		{"a:b.txt", "name_bad_char"},
		{"a/b", "name_bad_char"},
		{".env", "name_dot_start"},
		{"notes.", "name_bad_end"},
		{"notes ", "name_bad_end"},
		{"con.txt", "name_reserved"},
		{"LPT1", "name_reserved"},
		{"Com9.tar.gz", "name_reserved"},
		{"console.txt", ""},
		{"", "name_empty"},
		{"\xff", "name_bad_char"},
		{strings.Repeat("报", 81), "name_too_long"},
		{strings.Repeat("报", 80), ""},
	}
	for _, tc := range cases {
		err := ValidateName(tc.name, 80)
		got := ""
		if err != nil {
			got = err.Code
			if !strings.HasPrefix(err.Loc, "MID-20261130-") {
				t.Errorf("%q: LOC %q is not a message ID", tc.name, err.Loc)
			}
		}
		if got != tc.code {
			t.Errorf("ValidateName(%q) = %q, want %q", tc.name, got, tc.code)
		}
	}
	err := ValidateName("résumé.md", 80)
	if len(err.Params) != 2 || err.Params[0] != "char" || err.Params[1] != "é" {
		t.Errorf("bad char params = %v", err.Params)
	}
	if !strings.HasSuffix(err.Error(), "("+err.Loc+")") {
		t.Errorf("Error() = %q does not end with the LOC", err.Error())
	}
}

func TestValidatePathLength(t *testing.T) {
	if ValidatePathLength(strings.Repeat("a", 200), 200) != nil {
		t.Fatal("200 characters must pass")
	}
	if err := ValidatePathLength(strings.Repeat("报", 201), 200); err == nil || err.Code != "path_too_long" {
		t.Fatalf("201 characters: %v", err)
	}
}

func TestIgnored(t *testing.T) {
	cases := map[string]bool{
		"plan.md":            false,
		"~$report.docx":      true,
		".~lock.report.odt#": true,
		"build.TMP":          true,
		"notes.swp":          true,
		".DS_Store":          true,
		"thumbs.db":          true,
		"Desktop.ini":        true,
		".git":               true,
		"report-tmp.md":      false,
		".semos-part":        true,
		"plan.md.semos-part": false,
	}
	for name, want := range cases {
		if got := IgnoredName(name, DefaultIgnore); got != want {
			t.Errorf("IgnoredName(%q) = %v, want %v", name, got, want)
		}
	}
	if !IgnoredPath("notes/.git/config", DefaultIgnore) {
		t.Error("a path inside an ignored folder must be ignored")
	}
	if IgnoredPath("notes/plan.md", DefaultIgnore) {
		t.Error("an ordinary path must not be ignored")
	}
	if !IgnoredName("draft.bak", []string{"*.BAK"}) {
		t.Error("patterns compare without regard to capitals")
	}
}

func TestSameName(t *testing.T) {
	if !SameName("Report.md", "report.MD") || SameName("a.md", "b.md") {
		t.Error("SameName must ignore capitals only")
	}
}

func TestReleaseNames(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   bool
		r    Release
	}{
		{"semos-sync-1.2.3-darwin-arm64", true, Release{"semos-sync-1.2.3-darwin-arm64", "1.2.3", "darwin", "arm64"}},
		{"semos-sync-0.1.0-windows-amd64.exe", true, Release{"semos-sync-0.1.0-windows-amd64.exe", "0.1.0", "windows", "amd64"}},
		{"semos-sync-0.1.0-windows-amd64", false, Release{}},
		{"semos-sync-0.1.0-linux-amd64.exe", false, Release{}},
		{"semos-sync-0.1-linux-amd64", false, Release{}},
		{"../semos-sync-0.1.0-linux-amd64", false, Release{}},
		{"SHA256SUMS", false, Release{}},
	} {
		r, ok := ParseReleaseName(tc.name)
		if ok != tc.ok || r != tc.r {
			t.Errorf("ParseReleaseName(%q) = %+v %v", tc.name, r, ok)
		}
	}
	if ReleaseName("1.0.0", "windows", "amd64") != "semos-sync-1.0.0-windows-amd64.exe" || ReleaseName("1.0.0", "linux", "arm64") != "semos-sync-1.0.0-linux-arm64" {
		t.Error("ReleaseName")
	}
}

func TestCompareVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0}, {"1.2.10", "1.2.9", 1}, {"0.9.0", "1.0.0", -1}, {"v1.0.0", "1.0.0", 0},
		{"dev", "0.0.1", -1}, {"0.0.1", "dev", 1}, {"dev", "x", 0},
	} {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseSums(t *testing.T) {
	h := strings.Repeat("ab", 32)
	got := ParseSums(h + "  semos-sync-1.0.0-linux-amd64\n" + h + " *semos-sync-1.0.0-darwin-arm64\r\nnot a line\n")
	if len(got) != 2 || got["semos-sync-1.0.0-linux-amd64"] != h || got["semos-sync-1.0.0-darwin-arm64"] != h {
		t.Fatalf("ParseSums = %v", got)
	}
}
