package kbhandler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testCrawlFetcher(t *testing.T, handler http.HandlerFunc) *crawl4AIClient {
	t.Helper()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Write([]byte(`{"status":"ok","version":"0.9.6","service":"semos-crawl4ai","service_version":"1.1.0","capabilities":{"request_guard":true,"robots_guard":true,"download_budget":true,"no_loopback_dependency":true,"browser_network_denied":true,"native_documents":true}}`))
			return
		}
		handler(w, r)
	}))
	t.Cleanup(service.Close)
	client, err := newCrawl4AIClient(service.URL, "test-secret", crawlFetchLimits{Timeout: time.Second, MaxBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestCrawl4AIRequestAndResult(t *testing.T) {
	client := testCrawlFetcher(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/crawl" || r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		urls := body["urls"].([]any)
		if len(urls) != 1 || urls[0] != "https://example.com/" {
			t.Errorf("unexpected URLs: %v", urls)
		}
		config := body["crawler_config"].(map[string]any)
		if config["check_robots_txt"] != true || config["max_retries"] != float64(0) || config["page_timeout"] != float64(1000) || config["stream"] != false || config["max_page_bytes"] != float64(1024) {
			t.Errorf("unsafe config: %v", config)
		}
		cache := config["cache_mode"].(map[string]any)
		if cache["params"] != "bypass" {
			t.Error("cache must be bypassed")
		}
		for _, field := range []string{"js_code", "hooks", "deep_crawl_strategy", "extraction_strategy"} {
			if _, present := config[field]; present {
				t.Errorf("unexpected field %s", field)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"success":true,"results":[{"success":true,"url":"https://example.com/","redirected_url":"https://example.org/final","status_code":200,"html":"<h1>Title</h1>","markdown":{"raw_markdown":"# Title"},"metadata":{"title":"Title","language":"en"},"links":{"internal":[{"href":"https://example.com/a"}],"external":[{"href":"https://example.org/"}]}}]}`))
	})
	page, err := client.Fetch(context.Background(), "HTTPS://EXAMPLE.COM:443/#part")
	if err != nil {
		t.Fatal(err)
	}
	if page.FinalURL != "https://example.org/final" || page.HTML != "<h1>Title</h1>" || page.Markdown != "# Title" || page.Title != "Title" || page.Language != "en" || len(page.Links) != 2 {
		t.Fatalf("unexpected page: %#v", page)
	}
}

func TestCrawl4AIClassifiesFailures(t *testing.T) {
	tests := []struct {
		name, response, state string
		retry                 bool
	}{
		{"guard private", `{"success":true,"results":[{"success":false,"error_code":"rejected"}]}`, "rejected", false},
		{"guard robots", `{"success":true,"results":[{"success":false,"error_code":"robots_blocked"}]}`, "robots_blocked", false},
		{"guard budget", `{"success":true,"results":[{"success":false,"error_code":"too_large"}]}`, "failed", false},
		{"guard refused", `{"success":true,"results":[{"success":false,"error_code":"refused"}]}`, "failed", false},
		{"guard timeout", `{"success":true,"results":[{"success":false,"error_code":"timeout"}]}`, "failed", true},
		{"robots", `{"success":true,"results":[{"success":false,"status_code":403,"response_headers":{"X-Robots-Status":"Blocked by robots.txt"}}]}`, "robots_blocked", false},
		{"forbidden", `{"success":true,"results":[{"success":false,"status_code":403}]}`, "failed", false},
		{"not found", `{"success":true,"results":[{"success":false,"status_code":404}]}`, "failed", false},
		{"page timeout", `{"success":true,"results":[{"success":false,"status_code":0,"error_message":"Page load timed out"}]}`, "failed", true},
		{"server error", `{"success":true,"results":[{"success":false,"status_code":503}]}`, "failed", true},
		{"rate limited", `{"success":true,"results":[{"success":false,"error_code":"http_error","status_code":429}]}`, "failed", true},
		{"service busy", `{"success":true,"results":[{"success":false,"error_code":"busy"}]}`, "failed", true},
		{"unsupported document", `{"success":true,"results":[{"success":true,"status_code":200,"url":"https://example.com/a.bin","document":{"content_type":"image/png","data":"iVBORw0KGgo="}}]}`, "failed", false},
		{"bad document encoding", `{"success":true,"results":[{"success":true,"status_code":200,"url":"https://example.com/a.pdf","document":{"content_type":"application/pdf","data":"%%%"}}]}`, "failed", false},
		{"private redirect", `{"success":true,"results":[{"success":true,"status_code":200,"redirected_url":"http://127.0.0.1/","html":"secret","markdown":{"raw_markdown":"secret"}}]}`, "rejected", false},
		{"missing final URL", `{"success":true,"results":[{"success":true,"status_code":200,"html":"x","markdown":{"raw_markdown":"x"}}]}`, "failed", false},
		{"malformed", `{`, "failed", false},
		{"empty results", `{"success":true,"results":[]}`, "failed", false},
		{"service failure", `{"success":false,"results":[]}`, "failed", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(tt.response)) })
			_, err := client.Fetch(context.Background(), "https://example.com/")
			failure, ok := err.(*crawlFetchError)
			if !ok || failure.State != tt.state || failure.Retryable != tt.retry {
				t.Fatalf("got %#v; want %s retry=%v", err, tt.state, tt.retry)
			}
		})
	}
}

func TestCrawl4AIRejectsPrivateBeforeService(t *testing.T) {
	client := testCrawlFetcher(t, func(http.ResponseWriter, *http.Request) { t.Error("service called for private URL") })
	if _, err := client.Fetch(context.Background(), "http://169.254.169.254/"); err == nil {
		t.Fatal("accepted private URL")
	}
}

func TestCrawl4AISizeLimit(t *testing.T) {
	client := testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"success": true, "results": []any{map[string]any{"success": true, "status_code": 200, "url": "https://example.com/", "html": strings.Repeat("x", 1025), "markdown": map[string]string{"raw_markdown": "text"}}}})
	})
	if _, err := client.Fetch(context.Background(), "https://example.com/"); err == nil {
		t.Fatal("accepted oversized HTML")
	}
}

func TestCrawl4AIServiceRedirectDoesNotLeakToken(t *testing.T) {
	sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("followed service redirect") }))
	defer sink.Close()
	client := testCrawlFetcher(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
	})
	if _, err := client.Fetch(context.Background(), "https://example.com/"); err == nil {
		t.Fatal("accepted service redirect")
	}
}

func TestCrawl4AIRejectsUnpinnedService(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			t.Error("fetch attempted before version verification")
		}
		w.Write([]byte(`{"status":"ok","version":"0.9.5"}`))
	}))
	defer service.Close()
	client, err := newCrawl4AIClient(service.URL, "test-secret", crawlFetchLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Fetch(context.Background(), "https://93.184.216.34/"); err == nil {
		t.Fatal("accepted unpinned service")
	}
}

func TestCrawl4AIRejectsInvalidConfiguration(t *testing.T) {
	for _, endpoint := range []string{"", "file:///tmp/crawler", "http://user:secret@localhost", "https://example.com/?secret=x", "https://example.com/#x"} {
		if _, err := newCrawl4AIClient(endpoint, "test-secret", crawlFetchLimits{}); err == nil {
			t.Errorf("accepted endpoint %q", endpoint)
		}
	}
	for _, token := range []string{"", "  ", "secret\r\ninjected"} {
		if _, err := newCrawl4AIClient("http://localhost:11235", token, crawlFetchLimits{}); err == nil {
			t.Error("accepted invalid token")
		}
	}
	for _, limits := range []crawlFetchLimits{{Timeout: -time.Second}, {MaxBytes: -1}} {
		if _, err := newCrawl4AIClient("http://localhost:11235", "test-secret", limits); err == nil {
			t.Error("accepted invalid limits")
		}
	}
}

func TestCrawl4AIRecognizesOnlyPinnedSeedGuardDiscriminator(t *testing.T) {
	for _, tt := range []struct{ detail, state string }{
		{"URL blocked (SSRF protection): URL blocked", "rejected"},
		{"blocked", "failed"},
		{"URL blocked because of a CAPTCHA", "failed"},
	} {
		client := testCrawlFetcher(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"detail": tt.detail})
		})
		_, err := client.Fetch(context.Background(), "https://example.com/")
		if failure, ok := err.(*crawlFetchError); !ok || failure.State != tt.state {
			t.Fatalf("detail=%s error=%#v", tt.detail, err)
		}
	}
}

func crawlDocumentResponse(final, contentType string, body []byte) string {
	data, _ := json.Marshal(map[string]any{"success": true, "results": []any{map[string]any{
		"success": true, "url": "https://example.com/download", "redirected_url": final, "status_code": 200,
		"document": map[string]string{"content_type": contentType, "data": base64.StdEncoding.EncodeToString(body)},
	}}})
	return string(data)
}

func TestCrawl4AIDocumentResultIsClassifiedBySemOS(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	entry, _ := writer.Create("word/document.xml")
	entry.Write([]byte("<document/>"))
	writer.Close()
	for _, tt := range []struct{ final, mime, body, kind, filename string }{
		{"https://example.com/files/report", "application/pdf", "%PDF-1.7\npublic document", "pdf", "page.pdf"},
		{"https://example.com/report.doc", "text/html", "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1document", "doc", "page.doc"},
		{"https://example.com/download", "text/html", archive.String(), "docx", "page.docx"},
		{"https://example.com/notes", "text/markdown; charset=utf-8", "# Notes", "markdown", "page.md"},
		{"https://example.com/notes", "", "plain words", "text", "page.txt"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			client := testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Write([]byte(crawlDocumentResponse(tt.final, tt.mime, []byte(tt.body))))
			})
			page, err := client.Fetch(context.Background(), "https://example.com/download")
			if err != nil || string(page.File) != tt.body || page.FileType != tt.kind || page.Filename != tt.filename || page.FinalURL != tt.final || page.HTML != "" || page.Version != "guarded-service-1.1.0" {
				t.Fatalf("page=%#v err=%v", page, err)
			}
		})
	}
}

func TestCrawl4AIDocumentBoundsAndFinalURL(t *testing.T) {
	for name, response := range map[string]string{
		"oversized":     crawlDocumentResponse("https://example.com/a.pdf", "application/pdf", []byte("%PDF-"+strings.Repeat("x", 1024))),
		"private final": crawlDocumentResponse("http://127.0.0.1/a.pdf", "application/pdf", []byte("%PDF-1.4")),
	} {
		t.Run(name, func(t *testing.T) {
			client := testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(response)) })
			if page, err := client.Fetch(context.Background(), "https://example.com/download"); err == nil || page.File != nil {
				t.Fatalf("accepted %s document: %#v", name, page)
			}
		})
	}
}

func TestCrawlSelectedFetcherSendsEveryURLToService(t *testing.T) {
	requests := 0
	client := testCrawlFetcher(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		var payload struct {
			URLs []string `json:"urls"`
		}
		json.NewDecoder(r.Body).Decode(&payload)
		if len(payload.URLs) != 1 || payload.URLs[0] != "https://example.com/report.pdf" {
			t.Errorf("service URLs=%v", payload.URLs)
		}
		w.Write([]byte(crawlDocumentResponse("https://example.com/report.pdf", "application/pdf", []byte("%PDF-1.4"))))
	})
	fetcher := newSelectedPageFetcher(client)
	fetcher.siteInterval = 0
	waited := ""
	fetcher.waitRequest = func(_ context.Context, raw string) error { waited = raw; return nil }
	page, err := fetcher.Fetch(context.Background(), "HTTPS://EXAMPLE.COM/report.pdf#top")
	if err != nil || page.FileType != "pdf" || requests != 1 || waited != "https://example.com/report.pdf" {
		t.Fatalf("page=%#v err=%v requests=%d waited=%q", page, err, requests, waited)
	}
}

func TestCrawlSelectedFetcherRejectsPrivateLiteralWithoutService(t *testing.T) {
	client := testCrawlFetcher(t, func(http.ResponseWriter, *http.Request) { t.Error("service called for private URL") })
	fetcher := newSelectedPageFetcher(client)
	fetcher.waitRequest = func(context.Context, string) error { t.Error("site wait for private URL"); return nil }
	if _, err := fetcher.Fetch(context.Background(), "http://10.0.0.1/report.pdf"); err == nil {
		t.Fatal("accepted private literal")
	}
}

func TestCrawl4AITransferAllowanceExtendsServiceDeadline(t *testing.T) {
	client := testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(1200 * time.Millisecond) // past the one-second page timeout, within the transfer allowance
		w.Write([]byte(crawlDocumentResponse("https://example.com/a.pdf", "application/pdf", []byte("%PDF-1.4"))))
	})
	client.limits.Transfer = 2 * time.Second
	client.http.Timeout = client.limits.Timeout + client.limits.Transfer
	if _, err := client.Fetch(context.Background(), "https://example.com/a.pdf"); err != nil {
		t.Fatalf("slow transfer within allowance failed: %v", err)
	}
	client.limits.Transfer, client.http.Timeout = time.Millisecond, client.limits.Timeout+time.Millisecond
	_, err := client.Fetch(context.Background(), "https://example.com/a.pdf")
	if failure, ok := err.(*crawlFetchError); !ok || !failure.Retryable {
		t.Fatalf("missed transfer deadline not retryable: %#v", err)
	}
}

func TestCrawl4AIRequiresGuardedService(t *testing.T) {
	for _, response := range []string{
		`{"status":"ok","version":"0.9.6"}`,
		`{"status":"ok","version":"0.9.6","service":"semos-crawl4ai","service_version":"1.0.0","capabilities":{"request_guard":true,"robots_guard":true,"download_budget":true}}`,
		`{"status":"ok","version":"0.9.6","service":"semos-crawl4ai","service_version":"1.0.0","capabilities":{"request_guard":true,"robots_guard":false,"download_budget":true,"no_loopback_dependency":true,"browser_network_denied":true}}`,
		`{"status":"ok","version":"0.9.6","service":"semos-crawl4ai","service_version":"1.0.0","capabilities":{"request_guard":true,"robots_guard":true,"download_budget":true,"no_loopback_dependency":true,"browser_network_denied":true}}`,
		`{"status":"ok","version":"0.9.6","service":"semos-crawl4ai","service_version":"1.1.0","capabilities":{"request_guard":true,"robots_guard":true,"download_budget":true,"no_loopback_dependency":true,"browser_network_denied":true}}`,
	} {
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/health" {
				t.Error("unguarded service received a crawl request")
			}
			w.Write([]byte(response))
		}))
		client, err := newCrawl4AIClient(service.URL, "test-secret", crawlFetchLimits{})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.checkVersion(context.Background()); err == nil {
			t.Error("accepted missing request guard")
		}
		service.Close()
	}
}
