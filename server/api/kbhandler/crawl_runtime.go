package kbhandler

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/idmanager"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

var crawlWorkerLogger = loggerutil.CreateDefaultLogger("20261207-618")
var activeCrawler atomic.Pointer[crawlService]

type crawlConfig struct {
	MaxURLs      int
	Concurrency  int
	Retries      int
	Timeout      time.Duration
	MaxBytes     int64
	SiteInterval time.Duration
	Transfer     time.Duration
}

func loadCrawlConfig() (crawlConfig, error) {
	cfg := crawlConfig{MaxURLs: 200, Concurrency: 2, Retries: 2, Timeout: 60 * time.Second, MaxBytes: 20 * 1024 * 1024, SiteInterval: time.Second, Transfer: 120 * time.Second}
	values := []struct {
		key      string
		min, max int
		dest     *int
	}{
		{"CRAWLER_MAX_URLS", 1, 10000, &cfg.MaxURLs},
		{"CRAWLER_CONCURRENCY", 1, 32, &cfg.Concurrency},
		{"CRAWLER_RETRIES", 0, 2, &cfg.Retries},
	}
	for _, v := range values {
		raw := strings.TrimSpace(os.Getenv(v.key))
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < v.min || n > v.max {
			return cfg, fmt.Errorf("invalid crawler setting %s (MID-20261207-49)", v.key)
		}
		*v.dest = n
	}
	for _, v := range []struct {
		key  string
		dest *time.Duration
	}{{"CRAWLER_PAGE_TIMEOUT", &cfg.Timeout}, {"CRAWLER_SITE_INTERVAL", &cfg.SiteInterval}, {"CRAWLER_TRANSFER_TIMEOUT", &cfg.Transfer}} {
		raw := strings.TrimSpace(os.Getenv(v.key))
		if raw == "" {
			continue
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d < time.Millisecond || d > 24*time.Hour {
			return cfg, fmt.Errorf("invalid crawler duration %s (MID-20261207-63)", v.key)
		}
		*v.dest = d
	}
	if raw := strings.TrimSpace(os.Getenv("CRAWLER_MAX_BYTES")); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 || n > 1024*1024*1024 {
			return cfg, fmt.Errorf("invalid CRAWLER_MAX_BYTES (MID-20261207-70)")
		}
		cfg.MaxBytes = n
	}
	return cfg, nil
}

// newCrawlFallbackClient returns the optional fallback crawler, which fetches
// only pages whose site the deployment's own crawler cannot reach; nil when unset.
func newCrawlFallbackClient(cfg crawlConfig) (*crawl4AIClient, error) {
	endpoint, token := strings.TrimSpace(os.Getenv("CRAWLER_FALLBACK_SERVICE_URL")), strings.TrimSpace(os.Getenv("CRAWLER_FALLBACK_SERVICE_TOKEN"))
	if (endpoint == "") != (token == "") {
		return nil, fmt.Errorf("set both CRAWLER_FALLBACK_SERVICE_URL and CRAWLER_FALLBACK_SERVICE_TOKEN, or neither (MID-20261208-83)")
	}
	if endpoint == "" {
		return nil, nil
	}
	return newCrawl4AIClient(endpoint, token, crawlFetchLimits{Timeout: cfg.Timeout, MaxBytes: cfg.MaxBytes, Transfer: cfg.Transfer})
}

type crawlEventPublisher interface {
	Publish(context.Context, int64, string, []byte) error
	Ready() bool
	Close()
}

type crawlService struct {
	db            *sql.DB
	ids           crawlIDManager
	fetcher       crawlPageFetcher
	recorder      crawlPageRecorder
	publisher     crawlEventPublisher
	config        crawlConfig
	beforeAttempt func(context.Context, crawlWorkItem) error
	workers       atomic.Int32
}

func (s *crawlService) available() bool {
	return s != nil && s.workers.Load() > 0 && s.publisher != nil && s.publisher.Ready()
}

// StartCrawlWorkers is opt-in. Network acceptance must be performed by the
// operator before setting CRAWLER_NETWORK_VERIFIED; URL validation is not a
// substitute for container isolation. The default server starts no crawler.
func StartCrawlWorkers(ctx context.Context) (func(), error) {
	stopNothing := func() {}
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("CRAWLER_ENABLED")), "true") {
		return stopNothing, nil
	}
	if !strings.EqualFold(strings.TrimSpace(os.Getenv("CRAWLER_NETWORK_VERIFIED")), "true") {
		return stopNothing, fmt.Errorf("crawler requires verified container network isolation before enabling CRAWLER_NETWORK_VERIFIED (MID-20261207-07)")
	}
	cfg, err := loadCrawlConfig()
	if err != nil {
		return stopNothing, err
	}
	if ApiTypes.ProjectDBHandle == nil || ApiTypes.SharedDBHandle == nil {
		return stopNothing, fmt.Errorf("crawler database pools are unavailable (MID-20261207-14)")
	}
	artifactDir := strings.TrimSpace(os.Getenv("ARTIFACT_DIR"))
	stagingDir := strings.TrimSpace(os.Getenv("UPLOAD_FILE_STAGING_DIR"))
	if artifactDir == "" || stagingDir == "" {
		return stopNothing, fmt.Errorf("crawler requires ARTIFACT_DIR and UPLOAD_FILE_STAGING_DIR (MID-20261207-19)")
	}
	for _, dir := range []string{artifactDir, stagingDir} {
		if err := os.MkdirAll(dir, 0750); err != nil {
			return stopNothing, fmt.Errorf("crawler storage directory is unavailable (MID-20261207-23)")
		}
	}
	client, err := newCrawl4AIClient(strings.TrimSpace(os.Getenv("CRAWLER_SERVICE_URL")), strings.TrimSpace(os.Getenv("CRAWLER_SERVICE_TOKEN")), crawlFetchLimits{Timeout: cfg.Timeout, MaxBytes: cfg.MaxBytes, Transfer: cfg.Transfer})
	if err != nil {
		return stopNothing, err
	}
	fallback, err := newCrawlFallbackClient(cfg)
	if err != nil {
		return stopNothing, err
	}
	client.requireUnreachable = fallback != nil
	checkCtx, cancelCheck := context.WithTimeout(ctx, cfg.Timeout+cfg.Transfer)
	_, err = client.checkVersion(checkCtx)
	cancelCheck()
	if err != nil {
		return stopNothing, err
	}
	if fallback != nil {
		// A fallback that is down (e.g. its tunnel) must not stop collection from reachable sites.
		checkCtx, cancelCheck := context.WithTimeout(ctx, cfg.Timeout+cfg.Transfer)
		_, fallbackErr := fallback.checkVersion(checkCtx)
		cancelCheck()
		if fallbackErr != nil {
			crawlWorkerLogger.Warn("fallback crawler is not available now; pages sent to it will be retried (MID-20261208-61)", "error", fallbackErr.Error(), "loc", "MID-20261208-61")
		}
	}
	publisher, err := newCrawlNATSPublisher()
	if err != nil {
		return stopNothing, err
	}
	ids, err := idmanager.New(ApiTypes.SharedDBHandle, "chenweb-crawler")
	if err != nil {
		publisher.Close()
		return stopNothing, err
	}
	if err := ids.Provision(ctx, idmanager.Sequence{Name: crawlJobIDSequence, Desc: "SemOS crawl jobs"}); err != nil {
		publisher.Close()
		return stopNothing, err
	}
	fetcher := newSelectedPageFetcher(client)
	fetcher.fallback = fallback
	fetcher.sites = newSQLCrawlSites(ApiTypes.ProjectDBHandle)
	fetcher.siteInterval = cfg.SiteInterval
	service := &crawlService{db: ApiTypes.ProjectDBHandle, ids: ids, fetcher: fetcher, recorder: newSQLCrawlRecorder(ApiTypes.ProjectDBHandle, artifactDir, stagingDir), publisher: publisher, config: cfg}
	fetcher.waitRequest = service.waitForSite
	service.beforeAttempt = func(ctx context.Context, item crawlWorkItem) error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		changed, err := service.db.ExecContext(ctx, `UPDATE kb.crawl_job_urls SET attempt_count=attempt_count+1 WHERE id=$1 AND state='running'`, item.ID)
		if err != nil {
			return err
		}
		rows, err := changed.RowsAffected()
		if err != nil {
			return err
		}
		if rows != 1 {
			return fmt.Errorf("crawl URL is no longer running (MID-20261207-65)")
		}
		return nil
	}
	workCtx, cancel := context.WithCancel(ctx)
	if !activeCrawler.CompareAndSwap(nil, service) {
		cancel()
		publisher.Close()
		return stopNothing, fmt.Errorf("crawler workers are already running (MID-20261207-73)")
	}
	if err := service.recoverRetiredSlots(workCtx); err != nil {
		activeCrawler.CompareAndSwap(service, nil)
		cancel()
		publisher.Close()
		return stopNothing, err
	}
	var workers sync.WaitGroup
	for slot := 0; slot < cfg.Concurrency; slot++ {
		workers.Add(1)
		go func(index int) { defer workers.Done(); service.runSlot(workCtx, index) }(slot)
	}
	workers.Add(1)
	go func() { defer workers.Done(); service.runOutbox(workCtx, stagingDir) }()
	// Site lists: shared through the data-sync hub; the China networks are needed
	// only where a fallback crawler can be chosen.
	workers.Add(1)
	go func() { defer workers.Done(); runCrawlSiteExchange(workCtx, service.db) }()
	if fallback != nil {
		workers.Add(1)
		go func() { defer workers.Done(); runChinaNetworkRefresh(workCtx, service.db) }()
	}
	crawlWorkerLogger.Info("crawler workers started (MID-20261207-88)", "concurrency", cfg.Concurrency, "loc", "MID-20261207-88")
	var stopOnce sync.Once
	return func() {
		stopOnce.Do(func() { cancel(); activeCrawler.CompareAndSwap(service, nil); workers.Wait(); publisher.Close() })
	}, nil
}
