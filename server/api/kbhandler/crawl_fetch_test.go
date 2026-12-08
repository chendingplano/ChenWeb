package kbhandler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func testCrawlFetcher(t *testing.T, handler http.HandlerFunc) *crawl4AIClient {
	t.Helper()
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Write([]byte(`{"status":"ok","version":"0.9.6","service":"semos-crawl4ai","service_version":"1.0.0","capabilities":{"request_guard":true,"robots_guard":true,"download_budget":true,"no_loopback_dependency":true,"browser_network_denied":true}}`))
			return
		}
		handler(w, r)
	}))
	t.Cleanup(service.Close)
	client, err := newCrawl4AIClient(service.URL, "test-secret", crawlFetchLimits{Timeout: time.Second, MaxBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	client.resolver = &crawlTestResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}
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

func TestCrawl4AIResolverFailureCanRetry(t *testing.T) {
	client := testCrawlFetcher(t, func(http.ResponseWriter, *http.Request) { t.Error("service called after DNS failure") })
	client.resolver = &crawlTestResolver{err: errors.New("temporary DNS outage")}
	_, err := client.Fetch(context.Background(), "https://example.com/")
	failure, ok := err.(*crawlFetchError)
	if !ok || failure.State != "failed" || !failure.Retryable {
		t.Fatalf("got %#v; want retryable failure", err)
	}
}

func TestCrawl4AIFinalResolverFailureCanRetry(t *testing.T) {
	client := testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"success":true,"results":[{"success":true,"url":"https://example.com/","redirected_url":"https://example.org/final","status_code":200,"html":"<p>text</p>","markdown":{"raw_markdown":"text"}}]}`))
	})
	client.resolver = &crawlTestResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}, err: errors.New("temporary DNS outage"), failAfter: 1}
	_, err := client.Fetch(context.Background(), "https://example.com/")
	failure, ok := err.(*crawlFetchError)
	if !ok || failure.State != "failed" || !failure.Retryable {
		t.Fatalf("got %#v; want retryable failure", err)
	}
}

type crawlRoundTripFunc func(*http.Request) (*http.Response, error)

func (f crawlRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func selectedTestFetcher(t *testing.T, native func(*http.Request) (int, http.Header, string)) *crawlSelectedPageFetcher {
	t.Helper()
	client := testCrawlFetcher(t, func(http.ResponseWriter, *http.Request) { t.Error("native file sent to converter") })
	fetcher := newSelectedPageFetcher(client)
	fetcher.siteInterval = 0
	fetcher.waitRequest = func(context.Context, string) error { return nil }
	fetcher.http.Transport = crawlRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("User-Agent") != crawlUserAgent {
			t.Errorf("unexpected public-site credentials or identity: %v", r.Header)
		}
		status, headers, body := native(r)
		return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	return fetcher
}

func TestSelectedFetcherDownloadsDocumentWithoutConversion(t *testing.T) {
	for _, tt := range []struct{ mime, body, kind, filename string }{
		{"application/pdf", "%PDF-1.7\npublic document", "pdf", "page.pdf"},
		{"application/msword", "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1document", "doc", "page.doc"},
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", "PK\x03\x04document", "docx", "page.docx"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
				if r.URL.Path == "/robots.txt" {
					return 200, http.Header{"Content-Type": {"text/plain"}}, "User-agent: *\nAllow: /\n"
				}
				return 200, http.Header{"Content-Type": {tt.mime}}, tt.body
			})
			page, err := fetcher.Fetch(context.Background(), "https://example.com/download")
			if err != nil || string(page.File) != tt.body || page.FileType != tt.kind || page.Filename != tt.filename || page.HTML != "" {
				t.Fatalf("page=%#v err=%v", page, err)
			}
		})
	}
}

func TestSelectedFetcherRobotsDisallowPreventsPageRequest(t *testing.T) {
	fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
		if r.URL.Path != "/robots.txt" {
			t.Error("disallowed document requested")
		}
		return 200, http.Header{"Content-Type": {"text/plain"}}, "User-agent: SemOSCrawler\nDisallow: /private\nAllow: /private/public$\n"
	})
	_, err := fetcher.Fetch(context.Background(), "https://example.com/private/report.pdf")
	if failure, ok := err.(*crawlFetchError); !ok || failure.State != "robots_blocked" || failure.Retryable {
		t.Fatalf("unexpected error %#v", err)
	}
}

func TestSelectedFetcherChecksRedirectRobotsAndPrivateBeforeRequest(t *testing.T) {
	for _, target := range []string{"http://127.0.0.1/secret", "http://169.254.169.254/secret", "https://other.example/private"} {
		t.Run(target, func(t *testing.T) {
			fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
				if r.URL.Path == "/robots.txt" {
					rules := "User-agent: *\nAllow: /\n"
					if r.URL.Host == "other.example" {
						rules = "User-agent: *\nDisallow: /private\n"
					}
					return 200, http.Header{"Content-Type": {"text/plain"}}, rules
				}
				if r.URL.Host != "example.com" {
					t.Errorf("redirect target fetched: %s", r.URL)
				}
				return 302, http.Header{"Location": {target}}, ""
			})
			_, err := fetcher.Fetch(context.Background(), "https://example.com/document")
			failure, ok := err.(*crawlFetchError)
			if !ok || (failure.State != "rejected" && failure.State != "robots_blocked") {
				t.Fatalf("unexpected error %#v", err)
			}
		})
	}
}

func TestSelectedFetcherFailsClosedOnUnavailableRobots(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
				if r.URL.Path != "/robots.txt" {
					t.Error("page requested without robots permission")
				}
				return status, http.Header{}, ""
			})
			_, err := fetcher.Fetch(context.Background(), "https://example.com/report.pdf")
			if err == nil {
				t.Fatal("unavailable robots allowed page fetch")
			}
		})
	}
}

func TestSelectedFetcherBoundsNativeDownloads(t *testing.T) {
	fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
		if r.URL.Path == "/robots.txt" {
			return 404, http.Header{}, ""
		}
		return 200, http.Header{"Content-Type": {"application/pdf"}}, "%PDF-" + strings.Repeat("x", 1024)
	})
	_, err := fetcher.Fetch(context.Background(), "https://example.com/report")
	if failure, ok := err.(*crawlFetchError); !ok || failure.State != "failed" || failure.Retryable {
		t.Fatalf("unexpected error %#v", err)
	}
}

func TestSelectedFetcherRedirectLoopIsBounded(t *testing.T) {
	requests := 0
	fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
		requests++
		if r.URL.Path == "/robots.txt" {
			return 404, http.Header{}, ""
		}
		return 302, http.Header{"Location": {"/loop"}}, ""
	})
	if _, err := fetcher.Fetch(context.Background(), "https://example.com/loop"); err == nil || requests > 8 {
		t.Fatalf("redirect loop err=%v requests=%d", err, requests)
	}
}

func TestSelectedFetcherDetectsWordMagicDespiteHTMLType(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	document, _ := writer.Create("word/document.xml")
	document.Write([]byte("<document/>"))
	writer.Close()
	for _, tt := range []struct{ raw, body, kind string }{
		{"https://example.com/report.doc", "\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1document", "doc"},
		{"https://example.com/download", archive.String(), "docx"},
	} {
		fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
			if r.URL.Path == "/robots.txt" {
				return 404, http.Header{}, ""
			}
			return 200, http.Header{"Content-Type": {"text/html"}}, tt.body
		})
		page, err := fetcher.Fetch(context.Background(), tt.raw)
		if err != nil || page.FileType != tt.kind {
			t.Fatalf("native Word page=%#v err=%v", page, err)
		}
	}
}

func TestSelectedFetcherRejectsHTMLAndEncodedRobotsBody(t *testing.T) {
	for _, tt := range []struct {
		header http.Header
		body   string
	}{
		{http.Header{}, "<!DOCTYPE html><html><body>Access refused</body></html>"},
		{http.Header{"Content-Type": {"text/plain"}}, "<html><body>Challenge</body></html>"},
		{http.Header{"Content-Encoding": {"gzip"}}, "\x1f\x8bcompressed rules"},
	} {
		fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
			if r.URL.Path != "/robots.txt" {
				t.Error("page fetched without readable robots rules")
			}
			return 200, tt.header, tt.body
		})
		if _, err := fetcher.Fetch(context.Background(), "https://example.com/report"); err == nil {
			t.Fatal("unreadable robots allowed page fetch")
		}
	}
}

func TestSelectedFetcherOwnTimeoutIsRetryable(t *testing.T) {
	fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) { return 404, http.Header{}, "" })
	fetcher.client.limits.Timeout = 5 * time.Millisecond
	fetcher.http.Transport = crawlRoundTripFunc(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	_, err := fetcher.Fetch(context.Background(), "https://example.com/report")
	if failure, ok := err.(*crawlFetchError); !ok || !failure.Retryable {
		t.Fatalf("timeout not retryable: %#v", err)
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

func TestSelectedFetcherPassesOnlyPreflightFinalHTMLToConverter(t *testing.T) {
	conversions := 0
	client := testCrawlFetcher(t, func(w http.ResponseWriter, r *http.Request) {
		conversions++
		var payload struct {
			URLs []string `json:"urls"`
		}
		json.NewDecoder(r.Body).Decode(&payload)
		if len(payload.URLs) != 1 || payload.URLs[0] != "https://example.com/final" {
			t.Errorf("conversion URLs=%v", payload.URLs)
		}
		w.Write([]byte(`{"success":true,"results":[{"success":true,"url":"https://example.com/final","status_code":200,"html":"<p>public content</p>","markdown":{"raw_markdown":"public content"}}]}`))
	})
	fetcher := newSelectedPageFetcher(client)
	fetcher.siteInterval = 0
	requests := []string{}
	fetcher.http.Transport = crawlRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.Path)
		response := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<p>public content</p>")), Request: r}
		switch r.URL.Path {
		case "/robots.txt":
			response.StatusCode = 404
		case "/source":
			response.StatusCode = 302
			response.Header.Set("Location", "/final")
		}
		return response, nil
	})
	page, err := fetcher.Fetch(context.Background(), "https://example.com/source")
	if err != nil || page.FinalURL != "https://example.com/final" || conversions != 1 || strings.Join(requests, ",") != "/robots.txt,/source,/final" {
		t.Fatalf("page=%#v err=%v conversions=%d requests=%v", page, err, conversions, requests)
	}
}

func TestSelectedFetcherNormalizesRobotsPathOctets(t *testing.T) {
	for _, tt := range []struct {
		name, rules, target string
		blocked             bool
	}{
		{"encoded target", "User-agent: *\nDisallow: /private\n", "https://example.com/%70rivate/report", true},
		{"encoded rule", "User-agent: *\nDisallow: /%70rivate\n", "https://example.com/private/report", true},
		{"encoded query", "User-agent: *\nDisallow: /report?kind=private\n", "https://example.com/report?kind=%70rivate", true},
		{"reserved slash remains distinct", "User-agent: *\nDisallow: /private/\n", "https://example.com/private%2Freport", false},
		{"reserved escape letter case", "User-agent: *\nDisallow: /private%2freport\n", "https://example.com/private%2Freport", true},
		{"UTF8 rule", "User-agent: *\nDisallow: /秘密\n", "https://example.com/%e7%a7%98%e5%af%86/report", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pageRequested := false
			fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
				if r.URL.Path == "/robots.txt" {
					return 200, http.Header{"Content-Type": {"text/plain"}}, tt.rules
				}
				pageRequested = true
				return 200, http.Header{"Content-Type": {"application/pdf"}}, "%PDF-public"
			})
			_, err := fetcher.Fetch(context.Background(), tt.target)
			if tt.blocked {
				failure, ok := err.(*crawlFetchError)
				if !ok || failure.State != "robots_blocked" || pageRequested {
					t.Fatalf("error=%#v pageRequested=%v", err, pageRequested)
				}
			} else if err != nil || !pageRequested {
				t.Fatalf("reserved escape collapsed: err=%v pageRequested=%v", err, pageRequested)
			}
		})
	}
}

func TestSelectedFetcherUsesAnchoredRobotsWildcardsAndAllowTies(t *testing.T) {
	for _, tt := range []struct {
		name, rules, target string
		blocked             bool
	}{
		{"wildcard Allow cannot match later substring", "User-agent: *\nDisallow: /foo\nAllow: /bar*baz\n", "https://example.com/foo/barbaz", true},
		{"equal-length Allow wins when listed second", "User-agent: *\nDisallow: /public\nAllow: /public\n", "https://example.com/public", false},
		{"equal-length Allow wins when listed first", "User-agent: *\nAllow: /public\nDisallow: /public\n", "https://example.com/public", false},
		{"specific product group matches versioned identity", "User-agent: SemOSCrawler\nDisallow: /private\nUser-agent: *\nAllow: /\n", "https://example.com/private", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pageRequested := false
			fetcher := selectedTestFetcher(t, func(r *http.Request) (int, http.Header, string) {
				if r.URL.Path == "/robots.txt" {
					return 200, http.Header{"Content-Type": {"text/plain"}}, tt.rules
				}
				pageRequested = true
				return 200, http.Header{"Content-Type": {"application/pdf"}}, "%PDF-public"
			})
			_, err := fetcher.Fetch(context.Background(), tt.target)
			if tt.blocked {
				failure, ok := err.(*crawlFetchError)
				if !ok || failure.State != "robots_blocked" || pageRequested {
					t.Fatalf("error=%#v pageRequested=%v", err, pageRequested)
				}
			} else if err != nil || !pageRequested {
				t.Fatalf("Allow tie failed error=%v pageRequested=%v", err, pageRequested)
			}
		})
	}
}

func TestCrawl4AIRequiresGuardedService(t *testing.T) {
	for _, response := range []string{
		`{"status":"ok","version":"0.9.6"}`,
		`{"status":"ok","version":"0.9.6","service":"semos-crawl4ai","service_version":"1.0.0","capabilities":{"request_guard":true,"robots_guard":true,"download_budget":true}}`,
		`{"status":"ok","version":"0.9.6","service":"semos-crawl4ai","service_version":"1.0.0","capabilities":{"request_guard":true,"robots_guard":false,"download_budget":true,"no_loopback_dependency":true,"browser_network_denied":true}}`,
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
