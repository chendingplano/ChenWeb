package kbhandler

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCrawlSiteKeyAndChineseDomains(t *testing.T) {
	for in, want := range map[string]string{"WWW.NYTimes.com": "nytimes.com", "www.nytimes.com.": "nytimes.com", "cooking.nytimes.com": "cooking.nytimes.com", "www2.example.org": "www2.example.org"} {
		if got := crawlSiteKey(in); got != want {
			t.Errorf("crawlSiteKey(%q)=%q want %q", in, got, want)
		}
	}
	for host, want := range map[string]bool{"example.cn": true, "www.gov.cn": true, "example.com.cn": true, "例子.中国": true, "example.xn--fiqs8s": true, "example.公司": true,
		"example.com": false, "cnn.com": false, "example.cn.com": false, "example.hk": false} {
		if got := crawlChineseDomain(host); got != want {
			t.Errorf("crawlChineseDomain(%q)=%v want %v", host, got, want)
		}
	}
}

func TestParseAPNICChinaNetworks(t *testing.T) {
	file := strings.Join([]string{
		"2|apnic|20261208|1|19830613|20261207|+1000",
		"apnic|*|ipv4|*|1|summary",
		"apnic|CN|ipv4|1.0.1.0|256|20110414|allocated",
		"apnic|CN|ipv4|1.0.2.0|512|20110414|allocated",
		"apnic|CN|ipv4|1.0.8.0|768|20110412|assigned", // not a power of two: /23 then /24
		"apnic|HK|ipv4|1.32.0.0|8192|20110414|allocated",
		"apnic|CN|ipv4|1.1.0.0|256|20110414|reserved",
		"apnic|CN|ipv6|2400:da00::|32|20110407|allocated",
		"apnic|CN|asn|4134|1|20020801|allocated",
	}, "\n")
	got, err := parseAPNICChinaNetworks(strings.NewReader(file))
	want := []string{"1.0.1.0/24", "1.0.2.0/23", "1.0.8.0/23", "1.0.10.0/24", "2400:da00::/32"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v err=%v; want %v", got, err, want)
	}
	if _, err := parseAPNICChinaNetworks(strings.NewReader("apnic|JP|ipv4|1.0.16.0|4096|20110412|allocated")); err == nil {
		t.Error("accepted a file with no China networks")
	}
	if _, err := parseAPNICChinaNetworks(strings.NewReader("apnic|CN|ipv4|bad|256|20110414|allocated")); err == nil {
		t.Error("accepted a malformed line")
	}
}

type fakeCrawlSites struct {
	blocked     map[string]bool
	learned     []string
	addresses   []string
	refused     []string
	cleared     []string
	blockedAsks int
}

func (f *fakeCrawlSites) BlockedInChina(_ context.Context, host string) bool {
	f.blockedAsks++
	return f.blocked[crawlSiteKey(host)]
}
func (f *fakeCrawlSites) LearnBlockedInChina(_ context.Context, host string, addresses []string) {
	f.learned, f.addresses = append(f.learned, host), addresses
}
func (f *fakeCrawlSites) LearnNotCollectable(_ context.Context, host, reason string) {
	f.refused = append(f.refused, host+":"+reason)
}
func (f *fakeCrawlSites) ClearNotCollectable(_ context.Context, host string) {
	f.cleared = append(f.cleared, host)
}

func TestCrawlListedSiteGoesStraightToFallback(t *testing.T) {
	fetcher, calls := testFallbackFetcher(t, `{"success":true,"results":[{"success":true,"url":"https://www.blocked.example/","status_code":200,"html":"<p>near</p>","markdown":{"raw_markdown":"near"}}]}`)
	ownCalls := 0
	own := fetcher.client
	fetcher.client = testCrawlFetcherWithHealth(t, crawlHealth120, func(http.ResponseWriter, *http.Request) { ownCalls++ })
	fetcher.client.requireUnreachable = own.requireUnreachable
	sites := &fakeCrawlSites{blocked: map[string]bool{"blocked.example": true}}
	fetcher.sites = sites
	page, err := fetcher.Fetch(context.Background(), "https://www.blocked.example/")
	if err != nil || page.Settings["crawler"] != "fallback" || *calls != 1 || ownCalls != 0 {
		t.Fatalf("page=%#v err=%v fallback=%d own=%d", page.Settings, err, *calls, ownCalls)
	}
	if len(sites.learned) != 0 {
		t.Errorf("listed site learned again: %v", sites.learned)
	}
	// Without a fallback the list is not consulted.
	fetcher.fallback = nil
	sites.blockedAsks = 0
	fetcher.Fetch(context.Background(), "https://www.blocked.example/")
	if sites.blockedAsks != 0 {
		t.Error("blocked list consulted without a fallback crawler")
	}
}

func TestCrawlLearnsBlockedSiteWithBothCrawlersAddresses(t *testing.T) {
	fetcher, _ := testFallbackFetcher(t, `{"success":true,"results":[{"success":false,"error_code":"unreachable","failure_host":"example.com","addresses":["203.0.113.9"]}]}`)
	fetcher.fallback = testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"success":true,"results":[{"success":true,"url":"https://example.com/","status_code":200,"html":"<p>x</p>","markdown":{"raw_markdown":"x"},"addresses":["93.184.216.34"]}]}`))
	})
	sites := &fakeCrawlSites{}
	fetcher.sites = sites
	if _, err := fetcher.Fetch(context.Background(), "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sites.learned, []string{"example.com"}) || !reflect.DeepEqual(sites.addresses, []string{"203.0.113.9", "93.184.216.34"}) {
		t.Fatalf("learned=%v addresses=%v", sites.learned, sites.addresses)
	}
	if !reflect.DeepEqual(sites.cleared, []string{"example.com"}) {
		t.Errorf("success should clear a learned not-collectable entry: %v", sites.cleared)
	}
}

func TestCrawlDoesNotLearnRedirectTargetOrFailedFallback(t *testing.T) {
	// The unreachable host is a redirect target, not the requested host.
	fetcher, calls := testFallbackFetcher(t, `{"success":true,"results":[{"success":false,"error_code":"unreachable","failure_host":"blocked.example"}]}`)
	sites := &fakeCrawlSites{}
	fetcher.sites = sites
	if _, err := fetcher.Fetch(context.Background(), "https://short.example/x"); err != nil || *calls != 1 {
		t.Fatalf("err=%v calls=%d", err, *calls)
	}
	if len(sites.learned) != 0 {
		t.Errorf("redirect target learned: %v", sites.learned)
	}
	// The fallback fails too: nothing learned.
	fetcher, _ = testFallbackFetcher(t, `{"success":true,"results":[{"success":false,"error_code":"unreachable","failure_host":"example.com"}]}`)
	fetcher.fallback = testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`{"success":true,"results":[{"success":false,"error_code":"unreachable","failure_host":"example.com"}]}`))
	})
	sites = &fakeCrawlSites{}
	fetcher.sites = sites
	if _, err := fetcher.Fetch(context.Background(), "https://example.com/"); err == nil || len(sites.learned) != 0 {
		t.Fatalf("err=%v learned=%v", err, sites.learned)
	}
}

func TestCrawlLearnsNotCollectableFromSiteRefusal(t *testing.T) {
	for _, tt := range []struct {
		response, want string
	}{
		{`{"success":true,"results":[{"success":false,"error_code":"refused","status_code":403,"failure_host":"www.nytimes.com","site_refusal":true}]}`, "www.nytimes.com:refused"},
		{`{"success":true,"results":[{"success":false,"error_code":"http_error","status_code":451,"failure_host":"nytimes.com","site_refusal":true}]}`, "www.nytimes.com:legal"},
		{`{"success":true,"results":[{"success":false,"error_code":"robots_blocked","status_code":403,"failure_host":"nytimes.com","site_refusal":true,"response_headers":{"X-Robots-Status":"Blocked by robots.txt"}}]}`, "www.nytimes.com:robots"},
		{`{"success":true,"results":[{"success":false,"error_code":"robots_blocked","status_code":403,"failure_host":"nytimes.com","site_refusal":false}]}`, ""},
		{`{"success":true,"results":[{"success":false,"error_code":"refused","status_code":403,"failure_host":"other.example","site_refusal":true}]}`, ""},
		{`{"success":true,"results":[{"success":false,"status_code":404}]}`, ""},
	} {
		client := testCrawlFetcher(t, func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(tt.response)) })
		fetcher := newSelectedPageFetcher(client)
		fetcher.siteInterval = 0
		sites := &fakeCrawlSites{}
		fetcher.sites = sites
		if _, err := fetcher.Fetch(context.Background(), "https://www.nytimes.com/a"); err == nil {
			t.Fatalf("%s: accepted", tt.response)
		}
		got := strings.Join(sites.refused, ",")
		if got != tt.want || len(sites.cleared) != 0 {
			t.Errorf("%s: learned %q cleared %v; want %q", tt.response, got, sites.cleared, tt.want)
		}
	}
}

func TestCrawlSiteRowValidation(t *testing.T) {
	now := time.Now()
	good := crawlSiteRow{Host: "WWW.Example.org", Restriction: crawlNotCollectable, Reason: "refused", Origin: "learned", UpdateTime: now}
	if !good.valid() || good.Host != "example.org" {
		t.Fatalf("good row rejected or not normalized: %#v", good)
	}
	for _, row := range []crawlSiteRow{
		{Host: "example.cn", Restriction: crawlBlockedInChina, Reason: "unreachable", Origin: "learned", UpdateTime: now},
		{Host: "", Restriction: crawlNotCollectable, Reason: "refused", Origin: "learned", UpdateTime: now},
		{Host: "a.org/x", Restriction: crawlNotCollectable, Reason: "refused", Origin: "learned", UpdateTime: now},
		{Host: "a.org", Restriction: "other", Reason: "refused", Origin: "learned", UpdateTime: now},
		{Host: "a.org", Restriction: crawlNotCollectable, Reason: "other", Origin: "learned", UpdateTime: now},
		{Host: "a.org", Restriction: crawlNotCollectable, Reason: "refused", Origin: "x", UpdateTime: now},
		{Host: "a.org", Restriction: crawlNotCollectable, Reason: "refused", Origin: "admin"},
	} {
		if row.valid() {
			t.Errorf("accepted %#v", row)
		}
	}
	for in, want := range map[string]string{"https://www.nytimes.com/a?b": "nytimes.com", " Example.org ": "example.org", "localhost": "", "a b.org": "", "": ""} {
		if got := crawlSiteInputHost(in); got != want {
			t.Errorf("crawlSiteInputHost(%q)=%q want %q", in, got, want)
		}
	}
}
