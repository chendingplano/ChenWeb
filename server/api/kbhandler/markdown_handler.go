package kbhandler

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// findInputMarkdown prefers the parser's current output; legacy MinerU outputs
// are accepted only when exactly one rendering exists.
func findInputMarkdown(dir, stem string) (string, error) {
	current := filepath.Join(dir, stem+".md")
	if info, err := os.Stat(current); err == nil && info.Mode().IsRegular() {
		return current, nil
	}
	entries, err := os.ReadDir(filepath.Join(dir, stem))
	if err != nil {
		return "", err
	}
	var matches []string
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		candidate := filepath.Join(dir, stem, entry.Name(), stem+".md")
		if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
			matches = append(matches, candidate)
		}
	}
	if len(matches) != 1 {
		return "", os.ErrNotExist
	}
	return matches[0], nil
}

func resolveInputMarkdownPath(c echo.Context, logger ApiTypes.JimoLogger) (int64, string, string, int, string) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, "", "", http.StatusBadRequest, "invalid id"
	}
	artifactDir := strings.TrimSpace(os.Getenv("ARTIFACT_DIR"))
	if artifactDir == "" {
		return 0, "", "", http.StatusInternalServerError, "missing ARTIFACT_DIR"
	}
	db := ApiTypes.ProjectDBHandle
	table, err := resolveInputTable(db)
	if err != nil {
		logger.Error("resolve input table failed", "err", err)
		return 0, "", "", http.StatusInternalServerError, "failed to resolve input table"
	}
	stagingExpr, err := resolveStagingOrNameExpr(db, table)
	if err != nil {
		logger.Error("resolve input filename failed", "err", err)
		return 0, "", "", http.StatusInternalServerError, "failed to resolve input filename"
	}
	var staging sql.NullString
	if err := db.QueryRow(fmt.Sprintf("SELECT %s FROM %s i WHERE i.id = $1", stagingExpr, table), id).Scan(&staging); err != nil {
		if err == sql.ErrNoRows {
			return 0, "", "", http.StatusNotFound, "record not found"
		}
		logger.Error("query markdown input failed", "input_id", id, "err", err)
		return 0, "", "", http.StatusInternalServerError, "failed to retrieve record"
	}
	base := filepath.Base(strings.TrimSpace(staging.String))
	if base == "." || base == "" {
		return 0, "", "", http.StatusNotFound, "Markdown file is not available"
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	dir := filepath.Join(artifactDir, strconv.FormatInt(id/1000, 10), strconv.FormatInt(id, 10))
	markdown, err := findInputMarkdown(dir, stem)
	if err != nil {
		logger.Info("markdown unavailable", "input_id", id, "err", err)
		return 0, "", "", http.StatusNotFound, "Markdown file is not available"
	}
	if c.QueryParam("lang") == "zh-cn" {
		localized := strings.TrimSuffix(markdown, ".md") + ".zh-cn.md"
		if info, statErr := os.Stat(localized); statErr == nil && info.Mode().IsRegular() {
			markdown = localized
		}
	}
	return id, markdown, stem, 0, ""
}

// GetInputMarkdown serves the parsed Markdown or an image relative to its folder.
// Paths come from the selected record, never from a client-supplied filesystem path.
func GetInputMarkdown(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261125-641")
	defer rc.Close()
	logger := rc.GetLogger()
	fail := func(code int, message string) error {
		return c.JSON(code, errorResponse{Status: false, ErrorMsg: message})
	}
	id, markdown, stem, code, errMsg := resolveInputMarkdownPath(c, logger)
	if code != 0 {
		if code == http.StatusNotFound && c.QueryParam("optional") == "1" && c.Param("*") == "" {
			return c.NoContent(http.StatusNoContent)
		}
		return fail(code, errMsg)
	}
	root, err := os.OpenRoot(filepath.Dir(markdown))
	if err != nil {
		logger.Error("open markdown directory failed", "err", err)
		return fail(500, "failed to open Markdown directory")
	}
	defer root.Close()
	name := filepath.Base(markdown)
	contentType := "text/markdown; charset=utf-8"
	if c.QueryParam("pages") == "1" && c.Param("*") == "" {
		name = stem + "_content_list.json"
		contentType = "application/json; charset=utf-8"
	}
	if asset := c.Param("*"); asset != "" {
		name = asset
		switch strings.ToLower(filepath.Ext(asset)) {
		case ".png":
			contentType = "image/png"
		case ".jpg", ".jpeg":
			contentType = "image/jpeg"
		case ".webp":
			contentType = "image/webp"
		case ".gif":
			contentType = "image/gif"
		case ".svg":
			contentType = "image/svg+xml; charset=utf-8"
			c.Response().Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
		default:
			return fail(404, "unsupported Markdown image")
		}
	}
	f, err := root.Open(name) // OpenRoot rejects traversal and symlink escapes.
	if err != nil {
		return fail(404, "Markdown file or image is not available")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fail(404, "Markdown file or image is not available")
	}
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	logger.Info("serve parsed Markdown", "input_id", id, "asset", c.Param("*") != "")
	return c.Stream(http.StatusOK, contentType, io.Reader(f))
}

func resolveToolBinary(name string, fallbacks ...string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	for _, candidate := range fallbacks {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s binary not found", name)
}

func addDocxTableBorders(docxPath string) error {
	r, err := zip.OpenReader(docxPath)
	if err != nil {
		return err
	}
	tmpZip := docxPath + ".borders.tmp"
	outFile, err := os.Create(tmpZip)
	if err != nil {
		r.Close()
		return err
	}
	w := zip.NewWriter(outFile)
	const bordersXML = `<w:tblBorders><w:top w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:left w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:bottom w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:right w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:insideH w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:insideV w:val="single" w:sz="4" w:space="0" w:color="auto"/></w:tblBorders>`

	copyErr := func() error {
		for _, f := range r.File {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return err
			}
			if f.Name == "word/styles.xml" {
				s := string(data)
				const tableMarker = `w:styleId="Table"`
				if idx := strings.Index(s, tableMarker); idx >= 0 {
					if tblPrIdx := strings.Index(s[idx:], "<w:tblPr>"); tblPrIdx >= 0 && !strings.Contains(s[idx:idx+tblPrIdx+200], "<w:tblBorders>") {
						insertAt := idx + tblPrIdx + len("<w:tblPr>")
						s = s[:insertAt] + bordersXML + s[insertAt:]
						data = []byte(s)
					}
				}
			}
			hdr := f.FileHeader
			hdr.UncompressedSize64 = uint64(len(data))
			fw, err := w.CreateHeader(&hdr)
			if err != nil {
				return err
			}
			if _, err := fw.Write(data); err != nil {
				return err
			}
		}
		return nil
	}()
	r.Close()
	closeErr := w.Close()
	fileCloseErr := outFile.Close()
	if copyErr != nil || closeErr != nil || fileCloseErr != nil {
		os.Remove(tmpZip)
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		return fileCloseErr
	}
	return os.Rename(tmpZip, docxPath)
}

func ensureInputDocx(ctx context.Context, markdownPath, stem string) (string, error) {
	dir := filepath.Dir(markdownPath)
	docxPath := filepath.Join(dir, stem+".docx")
	if _, err := os.Stat(markdownPath); err != nil {
		return "", err
	}
	pandocBin, err := resolveToolBinary("pandoc", "/etc/profiles/per-user/cding/bin/pandoc", "/opt/homebrew/bin/pandoc", "/usr/local/bin/pandoc")
	if err != nil {
		return "", err
	}
	stamp := time.Now().UnixNano()
	tmpHTML := filepath.Join(dir, fmt.Sprintf(".%s.%d.html.tmp", stem, stamp))
	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.%d.docx.tmp", stem, stamp))
	defer os.Remove(tmpHTML)
	defer os.Remove(tmpPath)

	cmdCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	// Convert Markdown -> HTML5 first so raw HTML tables (e.g. MinerU colspan/rowspan tables)
	// are parsed as structured tables instead of being flattened by pandoc's markdown reader.
	htmlCmd := exec.CommandContext(cmdCtx, pandocBin, markdownPath, "--from="+pandocMarkdownReader(cmdCtx, pandocBin), "--to=html5", "-o", tmpHTML)
	htmlCmd.Dir = dir
	if out, err := htmlCmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("pandoc markdown->html failed: %w: %s", err, strings.TrimSpace(string(out)))
	}

	docxCmd := exec.CommandContext(cmdCtx, pandocBin, tmpHTML, "--from=html", "--to=docx", "-o", tmpPath)
	docxCmd.Dir = dir
	if out, err := docxCmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("pandoc html->docx failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if err := addDocxTableBorders(tmpPath); err != nil {
		return "", fmt.Errorf("add docx table borders failed: %w (MID-20261210-66)", err)
	}
	if _, err := convertDocxSVGsToEditableShapes(tmpPath); err != nil {
		return "", fmt.Errorf("convert docx svg diagrams to editable shapes failed: %w (MID-20261210-69)", err)
	}
	if err := os.Rename(tmpPath, docxPath); err != nil {
		return "", err
	}
	return docxPath, nil
}

func ensureDocxPDF(ctx context.Context, docxPath string) (string, error) {
	docxInfo, err := os.Stat(docxPath)
	if err != nil {
		return "", err
	}
	cacheDir := filepath.Join(os.TempDir(), "chenweb-md-office-preview")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", docxPath, docxInfo.Size(), docxInfo.ModTime().UnixNano())))
	cachedPDF := filepath.Join(cacheDir, hex.EncodeToString(sum[:])+".pdf")
	if info, err := os.Stat(cachedPDF); err == nil && info.Mode().IsRegular() {
		return cachedPDF, nil
	}
	sofficeBin, err := resolveToolBinary("soffice", "/Applications/LibreOffice.app/Contents/MacOS/soffice", "/usr/bin/soffice")
	if err != nil {
		return "", err
	}
	workDir, err := os.MkdirTemp("", "chenweb-soffice-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(workDir)

	outDir := filepath.Join(workDir, "out")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		cmdCtx,
		sofficeBin,
		"--headless",
		"--norestore",
		"--nolockcheck",
		"-env:UserInstallation=file://"+filepath.ToSlash(filepath.Join(workDir, "profile")),
		"--convert-to", "pdf",
		"--outdir", outDir,
		docxPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("libreoffice failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	stem := strings.TrimSuffix(filepath.Base(docxPath), filepath.Ext(docxPath))
	producedPDF := filepath.Join(outDir, stem+".pdf")
	if _, err := os.Stat(producedPDF); err != nil {
		return "", fmt.Errorf("libreoffice did not produce PDF: %w", err)
	}
	// Copy to cachedPDF (os.TempDir may be on a different mount than workDir on some systems, though usually same).
	src, err := os.Open(producedPDF)
	if err != nil {
		return "", err
	}
	defer src.Close()
	tmpCached := cachedPDF + ".tmp"
	dst, err := os.Create(tmpCached)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		os.Remove(tmpCached)
		return "", err
	}
	if err := dst.Close(); err != nil {
		os.Remove(tmpCached)
		return "", err
	}
	if err := os.Rename(tmpCached, cachedPDF); err != nil {
		os.Remove(tmpCached)
		return "", err
	}
	return cachedPDF, nil
}

// GetInputMarkdownOfficePreview converts the Markdown file to .docx in its directory
// and streams a PDF rendering of that .docx file for in-browser viewing.
func GetInputMarkdownOfficePreview(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261202-267")
	defer rc.Close()
	logger := rc.GetLogger()
	fail := func(code int, message string) error {
		return c.JSON(code, errorResponse{Status: false, ErrorMsg: message})
	}
	id, markdownPath, stem, code, errMsg := resolveInputMarkdownPath(c, logger)
	if code != 0 {
		return fail(code, errMsg+" (MID-20261202-53)")
	}
	stem = strings.TrimSuffix(filepath.Base(markdownPath), ".md")
	docxPath, err := ensureInputDocx(c.Request().Context(), markdownPath, stem)
	if err != nil {
		logger.Error("convert markdown to docx failed (ChenWeb#96)", "loc", "MID-20261202-66", "input_id", id, "err", err)
		return fail(http.StatusInternalServerError, "failed to convert Markdown to Office Doc (ChenWeb#96) (MID-20261202-67)")
	}
	pdfPath, err := ensureDocxPDF(c.Request().Context(), docxPath)
	if err != nil {
		logger.Error("render docx preview failed", "loc", "MID-20261202-62", "input_id", id, "err", err)
		return fail(http.StatusInternalServerError, "failed to render Office Doc preview (MID-20261202-63)")
	}
	f, err := os.Open(pdfPath)
	if err != nil {
		logger.Error("open docx preview pdf failed", "loc", "MID-20261202-76", "input_id", id, "err", err)
		return fail(http.StatusInternalServerError, "failed to open Office Doc preview (MID-20261202-77)")
	}
	defer f.Close()
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	logger.Info("serve office doc preview", "loc", "MID-20261202-72", "input_id", id, "docx", filepath.Base(docxPath))
	return c.Stream(http.StatusOK, "application/pdf", f)
}

// DownloadInputMarkdown downloads the parsed Markdown or its converted .docx file.
func DownloadInputMarkdown(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261202-301")
	defer rc.Close()
	logger := rc.GetLogger()
	fail := func(code int, message string) error {
		return c.JSON(code, errorResponse{Status: false, ErrorMsg: message})
	}
	id, markdownPath, stem, code, errMsg := resolveInputMarkdownPath(c, logger)
	if code != 0 {
		return fail(code, errMsg+" (MID-20261202-86)")
	}
	stem = strings.TrimSuffix(filepath.Base(markdownPath), ".md")
	format := strings.ToLower(strings.TrimSpace(c.QueryParam("format")))
	if format == "" {
		format = "md"
	}
	var targetPath, filename, contentType string
	switch format {
	case "md", "markdown":
		targetPath = markdownPath
		filename = stem + ".md"
		contentType = "text/markdown; charset=utf-8"
	case "docx", "office":
		docxPath, err := ensureInputDocx(c.Request().Context(), markdownPath, stem)
		if err != nil {
			logger.Error("convert markdown to docx for download failed (ChenWeb#96)", "loc", "MID-20261202-11", "input_id", id, "err", err)
			return fail(http.StatusInternalServerError, "failed to convert Markdown to Office Doc (ChenWeb#96) (MID-20261202-12)")
		}
		targetPath = docxPath
		filename = stem + ".docx"
		contentType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	default:
		return fail(http.StatusBadRequest, "unsupported download format (MID-20261202-08)")
	}
	f, err := os.Open(targetPath)
	if err != nil {
		logger.Error("open download file failed", "loc", "MID-20261202-22", "input_id", id, "err", err)
		return fail(http.StatusNotFound, "requested file is not available (MID-20261202-23)")
	}
	defer f.Close()
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	c.Response().Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(filename)))
	logger.Info("download markdown artifact", "loc", "MID-20261202-18", "input_id", id, "format", format)
	return c.Stream(http.StatusOK, contentType, f)
}

// pandocMarkdownReader chooses a Markdown reader supported by the installed Pandoc version.
// Older distribution packages use markdown_github and do not accept newer GFM options.
func pandocMarkdownReader(ctx context.Context, pandocBin string) string {
	output, err := exec.CommandContext(ctx, pandocBin, "--list-input-formats").Output()
	if err == nil {
		formats := make(map[string]struct{})
		for _, format := range strings.Fields(string(output)) {
			formats[format] = struct{}{}
		}
		if _, ok := formats["gfm"]; ok {
			return "gfm+tex_math_dollars"
		}
		if _, ok := formats["markdown_github"]; ok {
			return "markdown_github+tex_math_dollars"
		}
	}
	return "gfm+tex_math_dollars"
}
