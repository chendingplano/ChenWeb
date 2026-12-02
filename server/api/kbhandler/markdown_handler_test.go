package kbhandler

import (
	"archive/zip"
	"bytes"
	"io"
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

func TestDownloadInputMarkdownAndOfficePreview(t *testing.T) {
	dir := t.TempDir()
	recordDir := filepath.Join(dir, "0", "42")
	if err := os.MkdirAll(recordDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recordDir, "sample.md"), []byte("# Document\n\n<table>\n<tr><th rowspan=\"2\">Item</th><th colspan=\"2\">Tests</th></tr>\n<tr><th>Blank</th><th>Finished</th></tr>\n<tr><td>111</td><td></td><td>C-M-Q</td></tr>\n</table>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARTIFACT_DIR", dir)

	setupMock := func(t *testing.T) sqlmock.Sqlmock {
		t.Helper()
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		prev := ApiTypes.ProjectDBHandle
		ApiTypes.ProjectDBHandle = db
		t.Cleanup(func() { ApiTypes.ProjectDBHandle = prev })
		expectResolveInputTablePlural(mock)
		mock.ExpectQuery(`SELECT EXISTS \(`).WithArgs("kb", "inputs", "staging_filename").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
		mock.ExpectQuery(`SELECT COALESCE\(i.staging_filename`).WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"staging_filename"}).AddRow("sample.pdf"))
		return mock
	}

	t.Run("download markdown", func(t *testing.T) {
		mock := setupMock(t)
		e := echo.New()
		rec := httptest.NewRecorder()
		c := e.NewContext(httptest.NewRequest("GET", "/?format=md", nil), rec)
		c.SetParamNames("id")
		c.SetParamValues("42")
		if err := DownloadInputMarkdown(c); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Disposition"), "sample.md") {
			t.Fatalf("unexpected response %d headers=%v", rec.Code, rec.Header())
		}
		if !strings.Contains(rec.Body.String(), "# Document") {
			t.Fatalf("unexpected body %q", rec.Body.String())
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("invalid format", func(t *testing.T) {
		mock := setupMock(t)
		e := echo.New()
		rec := httptest.NewRecorder()
		c := e.NewContext(httptest.NewRequest("GET", "/?format=rtf", nil), rec)
		c.SetParamNames("id")
		c.SetParamValues("42")
		if err := DownloadInputMarkdown(c); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 400 {
			t.Fatalf("expected 400, got %d", rec.Code)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("download docx", func(t *testing.T) {
		if _, err := resolveToolBinary("pandoc", "/etc/profiles/per-user/cding/bin/pandoc", "/opt/homebrew/bin/pandoc", "/usr/local/bin/pandoc"); err != nil {
			t.Skip("pandoc not installed")
		}
		mock := setupMock(t)
		e := echo.New()
		rec := httptest.NewRecorder()
		c := e.NewContext(httptest.NewRequest("GET", "/?format=docx", nil), rec)
		c.SetParamNames("id")
		c.SetParamValues("42")
		if err := DownloadInputMarkdown(c); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Disposition"), "sample.docx") {
			t.Fatalf("unexpected response %d body=%s", rec.Code, rec.Body.String())
		}
		if !bytes.HasPrefix(rec.Body.Bytes(), []byte("PK")) {
			t.Fatalf("expected zip/docx header")
		}
		if _, err := os.Stat(filepath.Join(recordDir, "sample.docx")); err != nil {
			t.Fatalf("expected sample.docx saved in directory: %v", err)
		}
		zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
		if err != nil {
			t.Fatalf("open docx zip: %v", err)
		}
		readEntry := func(name string) string {
			for _, f := range zr.File {
				if f.Name == name {
					rc, err := f.Open()
					if err != nil {
						t.Fatal(err)
					}
					b, err := io.ReadAll(rc)
					rc.Close()
					if err != nil {
						t.Fatal(err)
					}
					return string(b)
				}
			}
			return ""
		}
		if docXML := readEntry("word/document.xml"); !strings.Contains(docXML, "<w:tbl>") {
			t.Fatalf("expected <w:tbl> in word/document.xml")
		}
		if stylesXML := readEntry("word/styles.xml"); !strings.Contains(stylesXML, "<w:tblBorders>") {
			t.Fatalf("expected <w:tblBorders> in word/styles.xml")
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("office preview", func(t *testing.T) {
		if _, err := resolveToolBinary("pandoc", "/etc/profiles/per-user/cding/bin/pandoc", "/opt/homebrew/bin/pandoc", "/usr/local/bin/pandoc"); err != nil {
			t.Skip("pandoc not installed")
		}
		if _, err := resolveToolBinary("soffice", "/Applications/LibreOffice.app/Contents/MacOS/soffice", "/usr/bin/soffice"); err != nil {
			t.Skip("soffice not installed")
		}
		mock := setupMock(t)
		e := echo.New()
		rec := httptest.NewRecorder()
		c := e.NewContext(httptest.NewRequest("GET", "/", nil), rec)
		c.SetParamNames("id")
		c.SetParamValues("42")
		if err := GetInputMarkdownOfficePreview(c); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
			t.Fatalf("expected PDF preview, got %d body=%q", rec.Code, rec.Body.String())
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatal(err)
		}
	})
}
