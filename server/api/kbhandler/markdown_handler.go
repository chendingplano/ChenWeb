package kbhandler

import (
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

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

// GetInputMarkdown serves the parsed Markdown or an image relative to its folder.
// Paths come from the selected record, never from a client-supplied filesystem path.
func GetInputMarkdown(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261125-641")
	defer rc.Close()
	logger := rc.GetLogger()
	fail := func(code int, message string) error {
		return c.JSON(code, errorResponse{Status: false, ErrorMsg: message})
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return fail(http.StatusBadRequest, "invalid id")
	}
	artifactDir := strings.TrimSpace(os.Getenv("ARTIFACT_DIR"))
	if artifactDir == "" {
		return fail(http.StatusInternalServerError, "missing ARTIFACT_DIR")
	}
	db := ApiTypes.ProjectDBHandle
	table, err := resolveInputTable(db)
	if err != nil {
		logger.Error("resolve input table failed", "err", err)
		return fail(500, "failed to resolve input table")
	}
	stagingExpr, err := resolveStagingOrNameExpr(db, table)
	if err != nil {
		logger.Error("resolve input filename failed", "err", err)
		return fail(500, "failed to resolve input filename")
	}
	var staging sql.NullString
	if err := db.QueryRow(fmt.Sprintf("SELECT %s FROM %s i WHERE i.id = $1", stagingExpr, table), id).Scan(&staging); err != nil {
		if err == sql.ErrNoRows {
			return fail(404, "record not found")
		}
		logger.Error("query markdown input failed", "input_id", id, "err", err)
		return fail(500, "failed to retrieve record")
	}
	base := filepath.Base(strings.TrimSpace(staging.String))
	if base == "." || base == "" {
		return fail(404, "Markdown file is not available")
	}
	dir := filepath.Join(artifactDir, strconv.FormatInt(id/1000, 10), strconv.FormatInt(id, 10))
	markdown, err := findInputMarkdown(dir, strings.TrimSuffix(base, filepath.Ext(base)))
	if err != nil {
		logger.Info("markdown unavailable", "input_id", id, "err", err)
		return fail(404, "Markdown file is not available")
	}
	if c.QueryParam("lang") == "zh-cn" {
		localized := strings.TrimSuffix(markdown, ".md") + ".zh-cn.md"
		if info, statErr := os.Stat(localized); statErr == nil && info.Mode().IsRegular() {
			markdown = localized
		}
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
		name = strings.TrimSuffix(base, filepath.Ext(base)) + "_content_list.json"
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
