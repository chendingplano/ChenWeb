package kbhandler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

const crawl4AIVersion = "0.9.6"

// crawlServiceVersions are the guarded service contracts SemOS accepts: every
// target-site request, native documents included, is made by the service
// (requirements WC-25 to WC-27). 1.2.0 adds the `unreachable` outcome a
// deployment needs before it can send pages to a fallback crawler.
var crawlServiceVersions = map[string]bool{"1.1.0": true, "1.2.0": true}

var crawlFetchLogger = loggerutil.CreateDefaultLogger("20261207-816")

// crawlPageFetcher only fetches one selected public page. It never follows links
// to expand a job. The container still needs independent egress restrictions.
type crawlPageFetcher interface {
	Fetch(context.Context, string) (crawlFetchedPage, error)
}

type crawlFetchedPage struct {
	Settings    map[string]any
	File        []byte
	FileType    string
	Filename    string
	ContentType string
	FinalURL    string
	HTML        string
	Markdown    string
	Title       string
	Language    string
	Links       []string
	StatusCode  int
	Version     string
	FetchedAt   time.Time
	// Addresses the crawler resolved for the requested host (in-China check).
	Addresses []string
}

type crawlFetchError struct {
	State     string
	Reason    string
	Retryable bool
	// Unreachable: the crawler got no HTTP response from the site, so a
	// fallback crawler elsewhere may still reach it.
	Unreachable bool
	// From the crawler's answer: the host the failure is about, the addresses
	// resolved for the requested host, whether the site refused as a whole, and
	// the site's HTTP status.
	FailureHost string
	Addresses   []string
	SiteRefusal bool
	Status      int
}

func (e *crawlFetchError) Error() string { return e.Reason }

type crawlFetchLimits struct {
	Timeout  time.Duration
	MaxBytes int64
	// Transfer is added to Timeout for the service call: the response may cross a
	// slow link between deployments after the service has finished fetching.
	Transfer time.Duration
}

type crawl4AIClient struct {
	endpoint string
	token    string
	limits   crawlFetchLimits
	http     *http.Client
	// requireUnreachable is set on a deployment's own crawler when it has a
	// fallback: without the `unreachable` outcome SemOS cannot tell when to use it.
	requireUnreachable bool
}

// newCrawl4AIClient takes operator configuration only.
func newCrawl4AIClient(endpoint, token string, limits crawlFetchLimits) (*crawl4AIClient, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("invalid crawler service endpoint (MID-20261207-81)")
	}
	if strings.TrimSpace(token) == "" || strings.ContainsAny(token, "\r\n") {
		return nil, fmt.Errorf("crawler service token is required and must not contain newlines (MID-20261207-84)")
	}
	if limits.Timeout == 0 {
		limits.Timeout = 60 * time.Second
	}
	if limits.MaxBytes == 0 {
		limits.MaxBytes = 20 * 1024 * 1024
	}
	if limits.Transfer == 0 {
		limits.Transfer = 120 * time.Second
	}
	if limits.Timeout < time.Millisecond || limits.Transfer < 0 || limits.MaxBytes < 1 || limits.MaxBytes > (1<<60)/6 {
		return nil, fmt.Errorf("invalid crawler fetch limits (MID-20261207-93)")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &crawl4AIClient{
		endpoint: strings.TrimRight(endpoint, "/"), token: token, limits: limits,
		http: &http.Client{Transport: transport, Timeout: limits.Timeout + limits.Transfer, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

type crawl4AIResponse struct {
	Success bool `json:"success"`
	Results []struct {
		Success       bool   `json:"success"`
		URL           string `json:"url"`
		RedirectedURL string `json:"redirected_url"`
		HTML          string `json:"html"`
		Markdown      struct {
			Raw string `json:"raw_markdown"`
		} `json:"markdown"`
		Metadata struct {
			Title    string `json:"title"`
			Language string `json:"language"`
		} `json:"metadata"`
		Links struct {
			Internal []struct {
				Href string `json:"href"`
			} `json:"internal"`
			External []struct {
				Href string `json:"href"`
			} `json:"external"`
		} `json:"links"`
		// Document carries a non-HTML response's bytes; SemOS decides its type.
		Document *struct {
			ContentType string `json:"content_type"`
			Data        string `json:"data"`
		} `json:"document"`
		Headers      map[string]string `json:"response_headers"`
		StatusCode   int               `json:"status_code"`
		ErrorMessage string            `json:"error_message"`
		ErrorCode    string            `json:"error_code"`
		Addresses    []string          `json:"addresses"`
		FailureHost  string            `json:"failure_host"`
		SiteRefusal  bool              `json:"site_refusal"`
	} `json:"results"`
}

func (client *crawl4AIClient) Fetch(ctx context.Context, raw string) (page crawlFetchedPage, resultErr error) {
	started := time.Now()
	defer func() {
		if resultErr != nil {
			loc := strings.TrimSuffix(resultErr.Error()[strings.LastIndex(resultErr.Error(), "(")+1:], ")")
			crawlFetchLogger.Warn(resultErr.Error(), "loc", loc, "elapsed", time.Since(started))
		} else {
			crawlFetchLogger.Info("crawl page fetched (MID-20261207-40)", "loc", "MID-20261207-40", "status_code", page.StatusCode, "html_bytes", len(page.HTML), "elapsed", time.Since(started))
		}
	}()
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, client.limits.Timeout+client.limits.Transfer)
	defer cancel()
	// SemOS never resolves the target name: in a deployment that uses a remote
	// crawler, that lookup is target-site traffic too. The service checks every hop.
	canonical, err := checkCrawlURL(raw)
	if err != nil {
		return page, &crawlFetchError{State: "rejected", Reason: err.Error()}
	}
	serviceVersion, err := client.checkVersion(ctx)
	if err != nil {
		return page, err
	}
	// Build a fixed request. No caller-provided configuration, code, hooks,
	// extraction instructions or link-following strategy can enter this payload.
	body, err := json.Marshal(map[string]any{
		"urls": []string{canonical}, "browser_config": map[string]any{"user_agent": crawlUserAgent},
		"crawler_config": map[string]any{
			"check_robots_txt": true, "page_timeout": client.limits.Timeout.Milliseconds(),
			"cache_mode":  map[string]string{"type": "CacheMode", "params": "bypass"},
			"max_retries": 0, "stream": false, "max_page_bytes": client.limits.MaxBytes,
		},
	})
	if err != nil {
		return page, &crawlFetchError{State: "failed", Reason: "could not encode crawler request (MID-20261207-68)"}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint+"/crawl", bytes.NewReader(body))
	if err != nil {
		return page, &crawlFetchError{State: "failed", Reason: "could not create crawler request (MID-20261207-72)"}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+client.token)
	response, err := client.http.Do(request)
	if err != nil {
		// Never expose transport errors: they may include operator endpoint details.
		return page, &crawlFetchError{State: "failed", Reason: "crawler service unavailable or page timed out (MID-20261207-79)", Retryable: parent.Err() == nil}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		// v0.9.6 validate_url_destination emits this exact opaque JSON detail.
		// A generic 400 or a page's CAPTCHA/"blocked" text is not this rule failure.
		if response.StatusCode == http.StatusBadRequest {
			data, readErr := io.ReadAll(io.LimitReader(response.Body, 4097))
			var refusal struct {
				Detail string `json:"detail"`
			}
			if readErr == nil && len(data) <= 4096 && json.Unmarshal(data, &refusal) == nil && refusal.Detail == "URL blocked (SSRF protection): URL blocked" {
				return page, &crawlFetchError{State: "rejected", Reason: "crawler rejected destination under its network rules (MID-20261207-91)"}
			}
		}
		return page, &crawlFetchError{State: "failed", Reason: fmt.Sprintf("crawler service returned HTTP %d (MID-20261207-94)", response.StatusCode), Retryable: response.StatusCode >= 500}
	}
	// JSON can expand a byte to a six-byte escape. This bounds the wire response
	// separately from the decoded raw HTML and Markdown limits below.
	wireLimit := 6*client.limits.MaxBytes + 64*1024
	data, err := io.ReadAll(io.LimitReader(response.Body, wireLimit+1))
	if err != nil {
		return page, &crawlFetchError{State: "failed", Reason: "could not read crawler response (MID-20261207-01)", Retryable: true}
	}
	if int64(len(data)) > wireLimit {
		return page, &crawlFetchError{State: "failed", Reason: "crawler response exceeds size limit (MID-20261207-04)"}
	}
	var payload crawl4AIResponse
	if err := json.Unmarshal(data, &payload); err != nil || !payload.Success || len(payload.Results) != 1 {
		return page, &crawlFetchError{State: "failed", Reason: "invalid crawler response (MID-20261207-08)"}
	}
	result := payload.Results[0]
	defer func() {
		var failure *crawlFetchError
		if errors.As(resultErr, &failure) {
			failure.FailureHost, failure.Addresses, failure.SiteRefusal, failure.Status = result.FailureHost, result.Addresses, result.SiteRefusal, result.StatusCode
		} else if resultErr == nil {
			page.Addresses = result.Addresses
		}
	}()
	if !result.Success {
		switch result.ErrorCode {
		case "rejected", "robots_blocked":
			return page, &crawlFetchError{State: result.ErrorCode, Reason: "crawler request blocked by collection policy (MID-20261208-20)"}
		case "timeout":
			return page, &crawlFetchError{State: "failed", Reason: "page fetch timed out (MID-20261208-22)", Retryable: true}
		case "too_large", "refused":
			return page, &crawlFetchError{State: "failed", Reason: "page exceeds collection limits or refuses collection (MID-20261208-24)"}
		case "busy":
			return page, &crawlFetchError{State: "failed", Reason: "crawler service is busy (MID-20261208-26)", Retryable: true}
		case "unreachable":
			return page, &crawlFetchError{State: "failed", Reason: "site could not be reached from the crawler (MID-20261208-37)", Retryable: true, Unreachable: true}
		}
	}
	for key, value := range result.Headers {
		if strings.EqualFold(key, "X-Robots-Status") && value == "Blocked by robots.txt" {
			return page, &crawlFetchError{State: "robots_blocked", Reason: "page blocked by robots.txt (MID-20261207-23)"}
		}
	}
	if !result.Success && result.ErrorMessage == "URL blocked (SSRF protection): URL blocked" {
		return page, &crawlFetchError{State: "rejected", Reason: "crawler rejected destination under its network rules (MID-20261207-27)"}
	}
	if !result.Success && result.StatusCode != http.StatusForbidden && (strings.Contains(strings.ToLower(result.ErrorMessage), "timed out") || strings.Contains(strings.ToLower(result.ErrorMessage), "timeout")) {
		return page, &crawlFetchError{State: "failed", Reason: "page fetch timed out (MID-20261207-30)", Retryable: true}
	}
	if !result.Success || result.StatusCode < 200 || result.StatusCode >= 300 {
		return page, &crawlFetchError{State: "failed", Reason: fmt.Sprintf("page fetch failed with HTTP %d (MID-20261207-33)", result.StatusCode), Retryable: result.StatusCode == http.StatusTooManyRequests || result.StatusCode >= 500}
	}
	final := result.RedirectedURL
	if final == "" {
		final = result.URL
	}
	if final == "" {
		return page, &crawlFetchError{State: "failed", Reason: "crawler response omitted final URL (MID-20261207-40)"}
	}
	final, err = checkCrawlURL(final)
	if err != nil {
		return page, &crawlFetchError{State: "rejected", Reason: err.Error()}
	}
	if result.Document != nil {
		return client.document(final, result.StatusCode, result.Document.ContentType, result.Document.Data, serviceVersion)
	}
	if int64(len(result.HTML)) > client.limits.MaxBytes || int64(len(result.Markdown.Raw)) > client.limits.MaxBytes {
		return page, &crawlFetchError{State: "failed", Reason: "page exceeds size limit (MID-20261207-51)"}
	}
	if result.HTML == "" || strings.TrimSpace(result.Markdown.Raw) == "" {
		return page, &crawlFetchError{State: "failed", Reason: "crawler returned no HTML or Markdown (MID-20261207-54)"}
	}
	links := make([]string, 0, len(result.Links.Internal)+len(result.Links.External))
	for _, link := range result.Links.Internal {
		links = append(links, link.Href)
	}
	for _, link := range result.Links.External {
		links = append(links, link.Href)
	}
	return crawlFetchedPage{FinalURL: final, HTML: result.HTML, Markdown: result.Markdown.Raw, Title: result.Metadata.Title, Language: result.Metadata.Language, Links: links, StatusCode: result.StatusCode, Version: crawl4AIVersion, Settings: client.settings(serviceVersion), FetchedAt: time.Now().UTC()}, nil
}

// document turns the service's non-HTML response into a native file. The
// service only separates HTML from everything else; crawlNativeFile decides the
// type here, and the recorder rejects types the pipeline cannot process.
func (client *crawl4AIClient) document(final string, status int, declared, data, serviceVersion string) (crawlFetchedPage, error) {
	if int64(base64.StdEncoding.DecodedLen(len(data))) > client.limits.MaxBytes+2 {
		return crawlFetchedPage{}, &crawlFetchError{State: "failed", Reason: "document exceeds size limit (MID-20261208-78)"}
	}
	body, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return crawlFetchedPage{}, &crawlFetchError{State: "failed", Reason: "invalid crawler document encoding (MID-20261208-82)"}
	}
	if int64(len(body)) > client.limits.MaxBytes {
		return crawlFetchedPage{}, &crawlFetchError{State: "failed", Reason: "document exceeds size limit (MID-20261208-85)"}
	}
	contentType, _, _ := mime.ParseMediaType(declared)
	if contentType == "" || contentType == "application/octet-stream" {
		contentType, _, _ = mime.ParseMediaType(http.DetectContentType(body))
	}
	kind, filename := crawlNativeFile(contentType, body, final)
	if kind == "" {
		return crawlFetchedPage{}, &crawlFetchError{State: "failed", Reason: "URL is not a supported web page or document (MID-20261208-93)"}
	}
	return crawlFetchedPage{File: body, FileType: kind, Filename: filename, ContentType: contentType, FinalURL: final, StatusCode: status, Version: "guarded-service-" + serviceVersion, Settings: client.settings(serviceVersion), FetchedAt: time.Now().UTC()}, nil
}

// checkVersion prevents provenance from silently claiming a different converter
// version or using the upstream API without the SemOS request guards.
// Health capabilities do not establish independent network isolation.
func (client *crawl4AIClient) checkVersion(ctx context.Context) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.endpoint+"/health", nil)
	if err != nil {
		return "", &crawlFetchError{State: "failed", Reason: "could not create crawler health request (MID-20261207-72)"}
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	response, err := client.http.Do(request)
	if err != nil {
		return "", &crawlFetchError{State: "failed", Reason: "crawler health check unavailable (MID-20261207-77)", Retryable: true}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	var health struct {
		Status         string `json:"status"`
		Version        string `json:"version"`
		Service        string `json:"service"`
		ServiceVersion string `json:"service_version"`
		Capabilities   struct {
			RequestGuard         bool `json:"request_guard"`
			RobotsGuard          bool `json:"robots_guard"`
			DownloadBudget       bool `json:"download_budget"`
			NoLoopbackDependency bool `json:"no_loopback_dependency"`
			BrowserNetworkDenied bool `json:"browser_network_denied"`
			NativeDocuments      bool `json:"native_documents"`
			UnreachableOutcome   bool `json:"unreachable_outcome"`
		} `json:"capabilities"`
	}
	if err != nil || len(data) > 4096 || response.StatusCode != http.StatusOK || json.Unmarshal(data, &health) != nil || health.Status != "ok" || health.Version != crawl4AIVersion || health.Service != "semos-crawl4ai" || !crawlServiceVersions[health.ServiceVersion] || !health.Capabilities.NativeDocuments || !health.Capabilities.RequestGuard || !health.Capabilities.RobotsGuard || !health.Capabilities.DownloadBudget || !health.Capabilities.NoLoopbackDependency || !health.Capabilities.BrowserNetworkDenied {
		return "", &crawlFetchError{State: "failed", Reason: "crawler service requires the pinned version and SemOS collection guards (MID-20261208-28)"}
	}
	if client.requireUnreachable && !health.Capabilities.UnreachableOutcome {
		return "", &crawlFetchError{State: "failed", Reason: "with a fallback crawler configured, this deployment's own crawler must be service version 1.2.0 or later, which reports unreachable sites (MID-20261208-43)"}
	}
	return health.ServiceVersion, nil
}

const crawlUserAgent = "SemOSCrawler/1.0"

// crawlSelectedPageFetcher spaces requests to one site from this deployment,
// then asks the guarded service for the URL. The service makes every request to
// the site: robots, redirects, documents, the page and its resources. A page
// goes to the fallback crawler only when the deployment's own crawler could not
// reach the site at all; every other outcome stands (see crawler-fetch-service).
type crawlSelectedPageFetcher struct {
	client       *crawl4AIClient
	fallback     *crawl4AIClient
	sites        crawlSiteStore
	waitRequest  func(context.Context, string) error
	siteInterval time.Duration
	siteMu       sync.Mutex
	siteNext     map[string]time.Time
}

func newSelectedPageFetcher(client *crawl4AIClient) *crawlSelectedPageFetcher {
	return &crawlSelectedPageFetcher{client: client, siteInterval: time.Second, siteNext: map[string]time.Time{}}
}

func (fetcher *crawlSelectedPageFetcher) wait(ctx context.Context, raw string, delay time.Duration) error {
	u, _ := url.Parse(raw)
	if delay < fetcher.siteInterval {
		delay = fetcher.siteInterval
	}
	fetcher.siteMu.Lock()
	now := time.Now()
	next := fetcher.siteNext[u.Hostname()]
	if next.Before(now) {
		next = now
	}
	fetcher.siteNext[u.Hostname()] = next.Add(delay)
	if len(fetcher.siteNext) > 2048 {
		for host, when := range fetcher.siteNext {
			if when.Before(now) {
				delete(fetcher.siteNext, host)
			}
		}
	}
	fetcher.siteMu.Unlock()
	timer := time.NewTimer(time.Until(next))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	if fetcher.waitRequest != nil {
		return fetcher.waitRequest(ctx, raw)
	}
	return nil
}

func (fetcher *crawlSelectedPageFetcher) Fetch(ctx context.Context, raw string) (page crawlFetchedPage, resultErr error) {
	started := time.Now()
	defer func() {
		if resultErr != nil {
			loc := strings.TrimSuffix(resultErr.Error()[strings.LastIndex(resultErr.Error(), "(")+1:], ")")
			crawlFetchLogger.Warn(resultErr.Error(), "loc", loc, "elapsed", time.Since(started))
		} else {
			crawlFetchLogger.Info("selected page fetched (MID-20261208-90)", "loc", "MID-20261208-90", "file_type", page.FileType, "elapsed", time.Since(started))
		}
	}()
	canonical, err := checkCrawlURL(raw)
	if err != nil {
		return page, &crawlFetchError{State: "rejected", Reason: err.Error()}
	}
	if err := fetcher.wait(ctx, canonical, 0); err != nil {
		return page, &crawlFetchError{State: "failed", Retryable: !errors.Is(ctx.Err(), context.Canceled), Reason: "page fetch canceled while waiting for site limit (MID-20261208-98)"}
	}
	host := crawlURLHost(canonical)
	route := "own"
	if fetcher.fallback != nil && fetcher.sites != nil && fetcher.sites.BlockedInChina(ctx, host) {
		crawlFetchLogger.Info("site is on the blocked-in-China list; asking fallback crawler (MID-20261208-42)", "host", crawlSiteKey(host), "loc", "MID-20261208-42")
		route = "fallback"
		page, err = fetcher.fallback.Fetch(ctx, canonical)
	} else {
		page, err = fetcher.client.Fetch(ctx, canonical)
		var failure *crawlFetchError
		if fetcher.fallback != nil && errors.As(err, &failure) && failure.Unreachable {
			// The site received no request from the own crawler, so no further site wait is owed.
			crawlFetchLogger.Info("site unreachable from own crawler; asking fallback crawler (MID-20261208-23)", "loc", "MID-20261208-23")
			route = "fallback"
			own := failure
			page, err = fetcher.fallback.Fetch(ctx, canonical)
			// Learn only the requested host, from both crawlers' addresses.
			if err == nil && fetcher.sites != nil && crawlSiteKey(own.FailureHost) == crawlSiteKey(host) {
				fetcher.sites.LearnBlockedInChina(ctx, host, append(append([]string{}, own.Addresses...), page.Addresses...))
			}
		}
	}
	if fetcher.sites != nil {
		var failure *crawlFetchError
		if errors.As(err, &failure) && failure.SiteRefusal && crawlSiteKey(failure.FailureHost) == crawlSiteKey(host) {
			fetcher.sites.LearnNotCollectable(ctx, host, crawlRefusalReason(failure))
		} else if err == nil {
			fetcher.sites.ClearNotCollectable(ctx, host)
		}
	}
	if err != nil {
		return page, err
	}
	page.Settings["crawler"] = route
	return page, nil
}

func crawlURLHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// crawlRefusalReason names why a site refused: legal (451), robots, or refused (401/403).
func crawlRefusalReason(failure *crawlFetchError) string {
	switch {
	case failure.Status == http.StatusUnavailableForLegalReasons:
		return "legal"
	case failure.State == "robots_blocked":
		return "robots"
	}
	return "refused"
}

func crawlNativeFile(contentType string, body []byte, raw string) (kind, filename string) {
	u, _ := url.Parse(raw)
	extension := strings.ToLower(path.Ext(u.Path))

	// Known binary signatures take precedence over incorrect HTML MIME headers.
	// An unrecognized binary document remains a native file and will be rejected
	// by the recorder rather than accidentally submitted for browser conversion.
	if bytes.HasPrefix(body, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}) {
		switch {
		case contentType == "application/msword" || extension == ".doc":
			return "doc", "page.doc"
		case extension == ".xls":
			return "excel", "page.xls"
		case extension == ".ppt":
			return "ppt", "page.ppt"
		default:
			return "ole", "page.ole"
		}
	}
	if bytes.HasPrefix(body, []byte("PK\x03\x04")) || bytes.HasPrefix(body, []byte("PK\x05\x06")) || bytes.HasPrefix(body, []byte("PK\x07\x08")) {
		if kind := crawlOOXMLKind(body); kind != "" {
			switch kind {
			case "ppt":
				return kind, "page.pptx"
			case "excel":
				return kind, "page.xlsx"
			}
			return kind, "page." + kind
		}
		// Keep a declared OOXML document on the native processing path even when
		// its archive is malformed; existing document processing reports that error.
		switch contentType {
		case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
			return "docx", "page.docx"
		case "application/vnd.openxmlformats-officedocument.presentationml.presentation":
			return "ppt", "page.pptx"
		case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
			return "excel", "page.xlsx"
		}
		return "zip", "page.zip"
	}
	switch {
	case bytes.HasPrefix(body, []byte("%PDF-")) || contentType == "application/pdf":
		return "pdf", "page.pdf"
	case contentType == "application/msword":
		return "doc", "page.doc"
	case contentType == "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "docx", "page.docx"
	case contentType == "application/vnd.ms-powerpoint":
		return "ppt", "page.ppt"
	case contentType == "application/vnd.openxmlformats-officedocument.presentationml.presentation":
		return "ppt", "page.pptx"
	case contentType == "application/vnd.ms-excel":
		return "excel", "page.xls"
	case contentType == "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "excel", "page.xlsx"
	case contentType == "text/plain":
		return "text", "page.txt"
	case contentType == "text/markdown":
		return "markdown", "page.md"
	case contentType == "application/json":
		return "json", "page.json"
	case contentType == "application/xml" || contentType == "text/xml":
		return "xml", "page.xml"
	}
	// Generic download MIME is resolved by trusted magic and the URL extension;
	// extensions alone never override an actual HTML response (e.g. login pages).
	if contentType != "text/html" && contentType != "application/xhtml+xml" {
		switch extension {
		case ".pdf":
			return "pdf", "page.pdf"
		case ".doc":
			return "doc", "page.doc"
		case ".docx":
			return "docx", "page.docx"
		case ".ppt", ".pptx":
			return "ppt", "page" + extension
		case ".xls", ".xlsx":
			return "excel", "page" + extension
		}
	}
	return "", ""
}

func (client *crawl4AIClient) settings(serviceVersion string) map[string]any {
	return map[string]any{"timeout_ms": client.limits.Timeout.Milliseconds(), "max_bytes": client.limits.MaxBytes, "check_robots_txt": true, "cache_mode": "bypass", "service_retries": 0, "guard_service_version": serviceVersion}
}

// crawlOOXMLKind inspects archive entry names only. It never decompresses data.
// Cap directory metadata and entries before archive/zip allocates its file list;
// ZIP64 or oversized directories remain unsupported native archives.
func crawlOOXMLKind(body []byte) string {
	start := len(body) - 65557
	if start < 0 {
		start = 0
	}
	index := bytes.LastIndex(body[start:], []byte("PK\x05\x06"))
	if index < 0 {
		return ""
	}
	index += start
	if index+22 > len(body) {
		return ""
	}
	end := body[index:]
	entries := binary.LittleEndian.Uint16(end[10:12])
	if entries > 4096 || binary.LittleEndian.Uint32(end[12:16]) > 2*1024*1024 || binary.LittleEndian.Uint16(end[4:6]) != 0 || binary.LittleEndian.Uint16(end[6:8]) != 0 {
		return ""
	}
	archive, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil || len(archive.File) > 4096 {
		return ""
	}
	for _, entry := range archive.File {
		switch entry.Name {
		case "word/document.xml":
			return "docx"
		case "ppt/presentation.xml":
			return "ppt"
		case "xl/workbook.xml":
			return "excel"
		}
	}
	return ""
}
