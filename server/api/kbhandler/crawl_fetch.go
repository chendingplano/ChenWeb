package kbhandler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/jimsmart/grobotstxt"
	"github.com/temoto/robotstxt"
)

const crawl4AIVersion = "0.9.6"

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
}

type crawlFetchError struct {
	State     string
	Reason    string
	Retryable bool
}

func (e *crawlFetchError) Error() string { return e.Reason }

type crawlFetchLimits struct {
	Timeout  time.Duration
	MaxBytes int64
}

type crawl4AIClient struct {
	endpoint string
	token    string
	limits   crawlFetchLimits
	http     *http.Client
	resolver crawlResolver
}

// newCrawl4AIClient takes operator configuration only. It is deliberately not
// wired to submission: worker recovery, robots handling for redirects/downloads,
// and verified container isolation must exist before jobs can be accepted.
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
	if limits.Timeout < time.Millisecond || limits.MaxBytes < 1 || limits.MaxBytes > (1<<60)/6 {
		return nil, fmt.Errorf("invalid crawler fetch limits (MID-20261207-93)")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &crawl4AIClient{
		endpoint: strings.TrimRight(endpoint, "/"), token: token, limits: limits,
		resolver: net.DefaultResolver,
		http:     &http.Client{Transport: transport, Timeout: limits.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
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
		Headers      map[string]string `json:"response_headers"`
		StatusCode   int               `json:"status_code"`
		ErrorMessage string            `json:"error_message"`
		ErrorCode    string            `json:"error_code"`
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
	ctx, cancel := context.WithTimeout(ctx, client.limits.Timeout)
	defer cancel()
	canonical, err := validatePublicCrawlURL(ctx, raw, client.resolver)
	if err != nil {
		if failure, ok := err.(*crawlFetchError); ok {
			failure.Retryable = failure.Retryable && parent.Err() == nil
			return page, failure
		}
		return page, &crawlFetchError{State: "rejected", Reason: err.Error()}
	}
	if err := client.checkVersion(ctx); err != nil {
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
	if !result.Success {
		switch result.ErrorCode {
		case "rejected", "robots_blocked":
			return page, &crawlFetchError{State: result.ErrorCode, Reason: "crawler request blocked by collection policy (MID-20261208-14)"}
		case "timeout":
			return page, &crawlFetchError{State: "failed", Reason: "page fetch timed out (MID-20261208-16)", Retryable: true}
		case "too_large", "refused":
			return page, &crawlFetchError{State: "failed", Reason: "page exceeds collection limits or refuses collection (MID-20261208-18)"}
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
		return page, &crawlFetchError{State: "failed", Reason: fmt.Sprintf("page fetch failed with HTTP %d (MID-20261207-33)", result.StatusCode), Retryable: result.StatusCode >= 500}
	}
	final := result.RedirectedURL
	if final == "" {
		final = result.URL
	}
	if final == "" {
		return page, &crawlFetchError{State: "failed", Reason: "crawler response omitted final URL (MID-20261207-40)"}
	}
	final, err = validatePublicCrawlURL(ctx, final, client.resolver)
	if err != nil {
		if failure, ok := err.(*crawlFetchError); ok {
			failure.Retryable = failure.Retryable && parent.Err() == nil
			return page, failure
		}
		return page, &crawlFetchError{State: "rejected", Reason: err.Error()}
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
	return crawlFetchedPage{FinalURL: final, HTML: result.HTML, Markdown: result.Markdown.Raw, Title: result.Metadata.Title, Language: result.Metadata.Language, Links: links, StatusCode: result.StatusCode, Version: crawl4AIVersion, Settings: client.settings(), FetchedAt: time.Now().UTC()}, nil
}

// checkVersion prevents provenance from silently claiming a different converter
// version or using the upstream API without the SemOS request guards.
// Health capabilities do not establish independent network isolation.
func (client *crawl4AIClient) checkVersion(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.endpoint+"/health", nil)
	if err != nil {
		return &crawlFetchError{State: "failed", Reason: "could not create crawler health request (MID-20261207-72)"}
	}
	request.Header.Set("Authorization", "Bearer "+client.token)
	response, err := client.http.Do(request)
	if err != nil {
		return &crawlFetchError{State: "failed", Reason: "crawler health check unavailable (MID-20261207-77)", Retryable: true}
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
		} `json:"capabilities"`
	}
	if err != nil || len(data) > 4096 || response.StatusCode != http.StatusOK || json.Unmarshal(data, &health) != nil || health.Status != "ok" || health.Version != crawl4AIVersion || health.Service != "semos-crawl4ai" || health.ServiceVersion != "1.0.0" || !health.Capabilities.RequestGuard || !health.Capabilities.RobotsGuard || !health.Capabilities.DownloadBudget || !health.Capabilities.NoLoopbackDependency || !health.Capabilities.BrowserNetworkDenied {
		return &crawlFetchError{State: "failed", Reason: "crawler service requires the pinned version and SemOS collection guards (MID-20261208-95)"}
	}
	return nil
}

const crawlUserAgent = "SemOSCrawler/1.0"
const crawlRobotsAgent = "SemOSCrawler"

// The Google-derived matcher owns permissions. The legacy parser is used only
// to read the nonstandard Crawl-delay extension; its Allow/Disallow matcher is
// never consulted.
type crawlRobotsRules struct {
	body  string
	delay time.Duration
}

// crawlSelectedPageFetcher performs native preflight and file downloading before
// browser conversion. Its native requests pin DNS and check robots at each hop.
// Browser-driven redirects/subrequests still require service/network enforcement.
type crawlSelectedPageFetcher struct {
	client       *crawl4AIClient
	http         *http.Client
	waitRequest  func(context.Context, string) error
	siteInterval time.Duration
	siteMu       sync.Mutex
	siteNext     map[string]time.Time
}

func newSelectedPageFetcher(client *crawl4AIClient) *crawlSelectedPageFetcher {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DisableCompression = true
	transport.DialContext = crawlPinnedDialContext(client.resolver, (&net.Dialer{Timeout: client.limits.Timeout}).DialContext)
	return &crawlSelectedPageFetcher{client: client, http: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, siteInterval: time.Second, siteNext: map[string]time.Time{}}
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
			crawlFetchLogger.Info("selected page fetched (MID-20261207-71)", "loc", "MID-20261207-71", "file_type", page.FileType, "elapsed", time.Since(started))
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, fetcher.client.limits.Timeout)
	defer cancel()
	robots := map[string]*crawlRobotsRules{}
	response, final, err := fetcher.nativeRequest(ctx, raw, true, robots)
	if err != nil {
		return page, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return page, &crawlFetchError{State: "failed", Reason: fmt.Sprintf("page download returned HTTP %d (MID-20261207-83)", response.StatusCode), Retryable: response.StatusCode == 429 || response.StatusCode >= 500}
	}
	if response.ContentLength > fetcher.client.limits.MaxBytes {
		return page, &crawlFetchError{State: "failed", Reason: "page download exceeds size limit (MID-20261207-86)"}
	}
	if encoding := response.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return page, &crawlFetchError{State: "failed", Reason: "unsupported page content encoding (MID-20261207-89)"}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, fetcher.client.limits.MaxBytes+1))
	if err != nil {
		return page, &crawlFetchError{State: "failed", Reason: "page download interrupted or timed out (MID-20261207-93)", Retryable: !errors.Is(ctx.Err(), context.Canceled)}
	}
	if int64(len(body)) > fetcher.client.limits.MaxBytes {
		return page, &crawlFetchError{State: "failed", Reason: "page download exceeds size limit (MID-20261207-96)"}
	}
	contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if contentType == "" || contentType == "application/octet-stream" {
		contentType = http.DetectContentType(body)
	}
	kind, filename := crawlNativeFile(contentType, body, final)
	if kind != "" {
		return crawlFetchedPage{File: body, FileType: kind, Filename: filename, ContentType: contentType, FinalURL: final, StatusCode: response.StatusCode, Version: "native-http-v1", Settings: fetcher.client.settings(), FetchedAt: time.Now().UTC()}, nil
	}
	if contentType != "text/html" && contentType != "application/xhtml+xml" {
		return page, &crawlFetchError{State: "failed", Reason: "URL is not a supported web page or document (MID-20261207-07)"}
	}
	if err := fetcher.wait(ctx, final, 0); err != nil {
		return page, &crawlFetchError{State: "failed", Retryable: !errors.Is(ctx.Err(), context.Canceled), Reason: "page fetch canceled while waiting for site limit (MID-20261207-10)"}
	}
	page, err = fetcher.client.Fetch(ctx, final)
	if err != nil {
		return page, err
	}
	// This check prevents accepting a browser destination disallowed by robots.
	// It is post-fetch: prevention of that browser redirect needs service support.
	if _, err = fetcher.robotsPermission(ctx, page.FinalURL, robots); err != nil {
		return crawlFetchedPage{}, err
	}
	return page, nil
}

// nativeRequest follows only HTTP redirects, checking public destinations and
// page robots before every hop. Robots redirects do not recursively load robots.
func (fetcher *crawlSelectedPageFetcher) nativeRequest(ctx context.Context, raw string, checkRobots bool, robots map[string]*crawlRobotsRules) (*http.Response, string, error) {
	for redirects := 0; redirects <= 5; redirects++ {
		canonical, err := validatePublicCrawlURL(ctx, raw, fetcher.client.resolver)
		if err != nil {
			var failure *crawlFetchError
			if errors.As(err, &failure) {
				return nil, "", failure
			}
			return nil, "", &crawlFetchError{State: "rejected", Reason: err.Error()}
		}
		delay := time.Duration(0)
		if checkRobots {
			delay, err = fetcher.robotsPermission(ctx, canonical, robots)
			if err != nil {
				return nil, "", err
			}
		}
		if err = fetcher.wait(ctx, canonical, delay); err != nil {
			return nil, "", &crawlFetchError{State: "failed", Retryable: !errors.Is(ctx.Err(), context.Canceled), Reason: "page request canceled while waiting for site limit (MID-20261207-44)"}
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, canonical, nil)
		if err != nil {
			return nil, "", &crawlFetchError{State: "rejected", Reason: "invalid public page request (MID-20261207-48)"}
		}
		request.Header.Set("User-Agent", crawlUserAgent)
		request.Header.Set("Accept-Encoding", "identity")
		response, err := fetcher.http.Do(request)
		if err != nil {
			var failure *crawlFetchError
			if errors.As(err, &failure) {
				return nil, "", failure
			}
			return nil, "", &crawlFetchError{State: "failed", Reason: "public page unavailable or timed out (MID-20261207-58)", Retryable: !errors.Is(ctx.Err(), context.Canceled)}
		}
		switch response.StatusCode {
		case 301, 302, 303, 307, 308:
			destination, locationErr := response.Location()
			response.Body.Close()
			if locationErr != nil || redirects == 5 {
				return nil, "", &crawlFetchError{State: "rejected", Reason: "invalid or excessive page redirects (MID-20261207-65)"}
			}
			raw = destination.String()
		default:
			return response, canonical, nil
		}
	}
	return nil, "", &crawlFetchError{State: "rejected", Reason: "page redirect limit exceeded (MID-20261207-72)"}
}

func (fetcher *crawlSelectedPageFetcher) robotsPermission(ctx context.Context, raw string, cache map[string]*crawlRobotsRules) (time.Duration, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return 0, &crawlFetchError{State: "rejected", Reason: "invalid robots page URL (MID-20261207-78)"}
	}
	origin := u.Scheme + "://" + u.Host
	group, found := cache[origin]
	if !found {
		response, _, err := fetcher.nativeRequest(ctx, origin+"/robots.txt", false, cache)
		if err != nil {
			return 0, err
		}
		defer response.Body.Close()
		if response.StatusCode == 404 || response.StatusCode == 410 {
			cache[origin] = nil
			return 0, nil
		}
		if response.StatusCode == 401 || response.StatusCode == 403 {
			return 0, &crawlFetchError{State: "robots_blocked", Reason: "robots rules are not publicly accessible (MID-20261207-93)"}
		}
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return 0, &crawlFetchError{State: "failed", Reason: fmt.Sprintf("robots request returned HTTP %d (MID-20261207-96)", response.StatusCode), Retryable: response.StatusCode == 429 || response.StatusCode >= 500}
		}
		if encoding := response.Header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
			return 0, &crawlFetchError{State: "failed", Reason: "robots response uses unsupported content encoding (MID-20261207-99)"}
		}
		// RFC 9309 requires support for at least 500 KiB; larger files are rejected.
		const robotsMaxBytes = 512 * 1024
		content, err := io.ReadAll(io.LimitReader(response.Body, robotsMaxBytes+1))
		if err != nil || len(content) > robotsMaxBytes {
			return 0, &crawlFetchError{State: "failed", Reason: "robots rules unavailable or exceed size limit (MID-20261207-05)", Retryable: err != nil && !errors.Is(ctx.Err(), context.Canceled)}
		}
		contentType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if sniffed := http.DetectContentType(content); contentType == "text/html" || contentType == "application/xhtml+xml" || strings.HasPrefix(sniffed, "text/html") {
			return 0, &crawlFetchError{State: "failed", Reason: "robots response is a web page instead of rules (MID-20261207-09)"}
		}
		rules, err := robotstxt.FromBytes(normalizeCrawlRobotsDirectives(content))
		if err != nil {
			return 0, &crawlFetchError{State: "failed", Reason: "robots rules could not be parsed (MID-20261207-13)"}
		}
		group = &crawlRobotsRules{body: string(normalizeCrawlRobotsDirectives(content)), delay: rules.FindGroup(crawlUserAgent).CrawlDelay}
		cache[origin] = group
	}
	if group == nil {
		return 0, nil
	}
	target := u.EscapedPath()
	if target == "" {
		target = "/"
	}
	if u.RawQuery != "" {
		target += "?" + u.RawQuery
	}
	if !grobotstxt.AgentAllowed(group.body, crawlRobotsAgent, origin+normalizeCrawlRobotsPath(target)) {
		return 0, &crawlFetchError{State: "robots_blocked", Reason: "page blocked by robots.txt (MID-20261207-29)"}
	}
	return group.delay, nil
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

func (client *crawl4AIClient) settings() map[string]any {
	return map[string]any{"timeout_ms": client.limits.Timeout.Milliseconds(), "max_bytes": client.limits.MaxBytes, "check_robots_txt": true, "cache_mode": "bypass", "service_retries": 0, "guard_service_version": "1.0.0"}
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

// normalizeCrawlRobotsPath follows the RFC 9309 comparison representation:
// decode percent-encoded ASCII unreserved octets, retain reserved escapes in
// uppercase, and percent-encode raw non-ASCII UTF-8 bytes without decoding them.
// In particular, %2F stays distinct from the path delimiter /.
func normalizeCrawlRobotsPath(value string) string {
	const hex = "0123456789ABCDEF"
	var normalized strings.Builder
	for i := 0; i < len(value); i++ {
		octet := value[i]
		if octet == '%' && i+2 < len(value) {
			parsed, err := strconv.ParseUint(value[i+1:i+3], 16, 8)
			if err == nil {
				decoded := byte(parsed)
				if decoded >= 'a' && decoded <= 'z' || decoded >= 'A' && decoded <= 'Z' || decoded >= '0' && decoded <= '9' || strings.ContainsRune("-._~", rune(decoded)) {
					normalized.WriteByte(decoded)
				} else {
					normalized.WriteByte('%')
					normalized.WriteByte(hex[decoded>>4])
					normalized.WriteByte(hex[decoded&15])
				}
				i += 2
				continue
			}
		}
		if octet >= 128 {
			normalized.WriteByte('%')
			normalized.WriteByte(hex[octet>>4])
			normalized.WriteByte(hex[octet&15])
		} else {
			normalized.WriteByte(octet)
		}
	}
	return normalized.String()
}

func normalizeCrawlRobotsDirectives(content []byte) []byte {
	lines := strings.Split(string(content), "\n")
	for i, line := range lines {
		key, value, found := strings.Cut(line, ":")
		if !found || (!strings.EqualFold(strings.TrimSpace(key), "allow") && !strings.EqualFold(strings.TrimSpace(key), "disallow")) {
			continue
		}
		rule, comment, hasComment := strings.Cut(value, "#")
		lines[i] = key + ":" + normalizeCrawlRobotsPath(rule)
		if hasComment {
			lines[i] += "#" + comment
		}
	}
	return []byte(strings.Join(lines, "\n"))
}
