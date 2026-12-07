package kbhandler

import (
	"context"
	"errors"
	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"testing"
	"time"
)

type crawlFakeFetcher struct {
	calls    int
	failures []error
}

func (f *crawlFakeFetcher) Fetch(context.Context, string) (crawlFetchedPage, error) {
	f.calls++
	if len(f.failures) > 0 {
		err := f.failures[0]
		f.failures = f.failures[1:]
		return crawlFetchedPage{}, err
	}
	return crawlFetchedPage{HTML: "<p>text</p>", Markdown: "text"}, nil
}

type crawlFakeRecorder struct {
	calls    int
	failures []error
}

func (r *crawlFakeRecorder) Record(context.Context, crawlWorkItem, crawlFetchedPage) (crawlRecordResult, error) {
	r.calls++
	if len(r.failures) > 0 {
		err := r.failures[0]
		r.failures = r.failures[1:]
		return crawlRecordResult{}, err
	}
	return crawlRecordResult{InputID: 42, State: "collected"}, nil
}

func TestCrawlWorkerRetriesTransientFailureOnly(t *testing.T) {
	fetcher := &crawlFakeFetcher{failures: []error{&crawlFetchError{State: "failed", Reason: "timeout", Retryable: true}, &crawlFetchError{State: "failed", Reason: "timeout", Retryable: true}}}
	recorder := &crawlFakeRecorder{}
	attempts := 0
	service := &crawlService{fetcher: fetcher, recorder: recorder, config: crawlConfig{Retries: 2}, beforeAttempt: func(context.Context, crawlWorkItem) error { attempts++; return nil }}
	result, err := service.collect(context.Background(), crawlWorkItem{CanonicalURL: "https://example.com/"}, 0)
	if err != nil || result.InputID != 42 || attempts != 3 || fetcher.calls != 3 || recorder.calls != 1 {
		t.Fatalf("result=%+v err=%v attempts=%d fetches=%d recordings=%d", result, err, attempts, fetcher.calls, recorder.calls)
	}
}

func TestCrawlWorkerDoesNotRetryRefusedOrRobots(t *testing.T) {
	for _, state := range []string{"failed", "rejected", "robots_blocked"} {
		t.Run(state, func(t *testing.T) {
			failure := &crawlFetchError{State: state, Reason: "refused", Retryable: false}
			fetcher := &crawlFakeFetcher{failures: []error{failure}}
			recorder := &crawlFakeRecorder{}
			service := &crawlService{fetcher: fetcher, recorder: recorder, config: crawlConfig{Retries: 2}}
			_, err := service.collect(context.Background(), crawlWorkItem{CanonicalURL: "https://example.com/"}, 0)
			if !errors.Is(err, failure) || fetcher.calls != 1 || recorder.calls != 0 {
				t.Fatalf("err=%v calls=%d recordings=%d", err, fetcher.calls, recorder.calls)
			}
		})
	}
}

func TestCrawlWorkerRetryBudgetSurvivesRestart(t *testing.T) {
	fetcher := &crawlFakeFetcher{}
	service := &crawlService{fetcher: fetcher, recorder: &crawlFakeRecorder{}, config: crawlConfig{Retries: 2}}
	if _, err := service.collect(context.Background(), crawlWorkItem{}, 3); err == nil || fetcher.calls != 0 {
		t.Fatalf("exhausted job fetched again: %v", err)
	}
}

func TestCrawlWorkerWaitsForBusyDocumentWithoutRefetching(t *testing.T) {
	fetcher := &crawlFakeFetcher{}
	recorder := &crawlFakeRecorder{failures: []error{docprocessing.ErrDocumentBusy}}
	service := &crawlService{fetcher: fetcher, recorder: recorder, config: crawlConfig{Timeout: time.Second}}
	result, err := service.collect(context.Background(), crawlWorkItem{}, 0)
	if err != nil || result.InputID != 42 || fetcher.calls != 1 || recorder.calls != 2 {
		t.Fatalf("result=%+v err=%v fetches=%d recordings=%d", result, err, fetcher.calls, recorder.calls)
	}
}
func TestCrawlConfigurationDefaultsAndBounds(t *testing.T) {
	for _, key := range []string{"CRAWLER_MAX_URLS", "CRAWLER_CONCURRENCY", "CRAWLER_RETRIES", "CRAWLER_PAGE_TIMEOUT", "CRAWLER_MAX_BYTES", "CRAWLER_SITE_INTERVAL"} {
		t.Setenv(key, "")
	}
	cfg, err := loadCrawlConfig()
	if err != nil || cfg.MaxURLs != 200 || cfg.Concurrency != 2 || cfg.Retries != 2 || cfg.Timeout != 60*time.Second || cfg.MaxBytes != 20*1024*1024 || cfg.SiteInterval != time.Second {
		t.Fatalf("defaults=%+v err=%v", cfg, err)
	}
	t.Setenv("CRAWLER_RETRIES", "3")
	if _, err := loadCrawlConfig(); err == nil {
		t.Fatal("accepted more than two retries")
	}
	t.Setenv("CRAWLER_ENABLED", "true")
	t.Setenv("CRAWLER_NETWORK_VERIFIED", "false")
	if _, err := StartCrawlWorkers(context.Background()); err == nil {
		t.Fatal("enabled worker without network acceptance assertion")
	}
}
