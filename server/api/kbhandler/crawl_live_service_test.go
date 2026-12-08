package kbhandler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"net/url"
	"os"
	"testing"
	"time"
)

// TestCrawlLiveServiceFetch drives the real client against a running guarded
// service, with no database: an HTML page, a PDF and a Word file served under a
// generic content type all come back through the service (WC-25).
func TestCrawlLiveServiceFetch(t *testing.T) {
	pdfURL := os.Getenv("CRAWL_LIVE_SERVICE_PDF_URL")
	if os.Getenv("CRAWL_LIVE_ACCEPTANCE") != "1" || pdfURL == "" {
		t.Skip("set CRAWL_LIVE_ACCEPTANCE=1, CRAWL_LIVE_SERVICE_PDF_URL and the service settings (MID-20261208-20)")
	}
	client, err := newCrawl4AIClient(os.Getenv("CRAWLER_SERVICE_URL"), os.Getenv("CRAWLER_SERVICE_TOKEN"), crawlFetchLimits{Timeout: 60 * time.Second, MaxBytes: 20 * 1024 * 1024})
	if err != nil {
		t.Fatal(err)
	}
	fetcher := newSelectedPageFetcher(client)
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, _ := writer.Create("word/document.xml")
	entry.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"/>`))
	writer.Close()
	wordURL := "https://httpbingo.org/base64/decode/" + url.PathEscape(base64.StdEncoding.EncodeToString(archive.Bytes())) + "?content-type=application%2Foctet-stream"
	for _, tt := range []struct{ name, raw, kind string }{
		{"page", "https://example.com/", ""},
		{"pdf", pdfURL, "pdf"},
		{"word", wordURL, "docx"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			page, err := fetcher.Fetch(ctx, tt.raw)
			if err != nil {
				t.Fatal(err)
			}
			if page.FileType != tt.kind || (tt.kind == "" && page.Markdown == "") || (tt.kind != "" && len(page.File) == 0) {
				t.Fatalf("kind=%q file=%d markdown=%d version=%s", page.FileType, len(page.File), len(page.Markdown), page.Version)
			}
			t.Logf("kind=%q file_bytes=%d markdown_bytes=%d final=%s version=%s", page.FileType, len(page.File), len(page.Markdown), page.FinalURL, page.Version)
		})
	}
}
