package kbhandler

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

func TestFindInputMarkdown(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("# Test"), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if _, err := findInputMarkdown(dir, "sample"); !os.IsNotExist(err) {
		t.Fatal("missing Markdown should be unavailable")
	}
	legacy := write("sample/hybrid_ocr/sample.md")
	if got, err := findInputMarkdown(dir, "sample"); err != nil || got != legacy {
		t.Fatalf("legacy: %s %v", got, err)
	}
	write("sample/ocr/sample.md")
	if _, err := findInputMarkdown(dir, "sample"); !os.IsNotExist(err) {
		t.Fatal("ambiguous legacy outputs must not select an arbitrary file")
	}
	current := write("sample.md")
	if got, err := findInputMarkdown(dir, "sample"); err != nil || got != current {
		t.Fatalf("current: %s %v", got, err)
	}
}

func TestGetInputMarkdown(t *testing.T) {
	dir := t.TempDir()
	recordDir := filepath.Join(dir, "0", "42")
	if err := os.MkdirAll(filepath.Join(recordDir, "images"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"sample.md": "# Document", "sample_content_list.json": `{"pages":[]}`, "images/figure.png": "image", "images/chart.svg": `<svg xmlns="http://www.w3.org/2000/svg"><text x="20" y="30">Review</text></svg>`} {
		if err := os.WriteFile(filepath.Join(recordDir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(dir, "secret.png")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(recordDir, "images", "escape.png")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARTIFACT_DIR", dir)
	for _, tc := range []struct {
		name, asset, query string
		code               int
		body               string
	}{
		{"markdown", "", "", 200, "# Document"},
		{"page metadata", "", "?pages=1", 200, `{"pages":[]}`},
		{"image", "images/figure.png", "", 200, "image"},
		{"chart", "images/chart.svg", "", 200, `<svg xmlns="http://www.w3.org/2000/svg"><text x="20" y="30">Review</text></svg>`},
		{"missing", "images/missing.png", "", 404, ""},
		{"traversal", "../../secret.png", "", 404, ""},
		{"symlink", "images/escape.png", "", 404, ""},
		{"html", "images/a.html", "", 404, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			prev := ApiTypes.ProjectDBHandle
			ApiTypes.ProjectDBHandle = db
			defer func() { ApiTypes.ProjectDBHandle = prev }()
			expectResolveInputTablePlural(mock)
			mock.ExpectQuery(`SELECT EXISTS \(`).WithArgs("kb", "inputs", "staging_filename").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
			mock.ExpectQuery(`SELECT COALESCE\(i.staging_filename`).WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"staging_filename"}).AddRow("sample.pdf"))
			e := echo.New()
			rec := httptest.NewRecorder()
			c := e.NewContext(httptest.NewRequest("GET", "/"+tc.query, nil), rec)
			c.SetParamNames("id", "*")
			c.SetParamValues("42", tc.asset)
			if err := GetInputMarkdown(c); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tc.code {
				t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
			}
			if tc.body != "" && rec.Body.String() != tc.body {
				t.Fatalf("body %q", rec.Body.String())
			}
			if tc.name == "chart" {
				if rec.Header().Get("Content-Type") != "image/svg+xml; charset=utf-8" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") {
					t.Errorf("missing SVG content type or sandbox: %v", rec.Header())
				}
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
