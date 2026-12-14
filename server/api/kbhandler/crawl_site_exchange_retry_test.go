package kbhandler

import (
	"context"
	"errors"
	"testing"
	"time"
)

// A momentary hub restart answers 502; one more try a minute later should
// complete the exchange instead of waiting an hour (ChenWeb#153).
func TestExchangeCrawlSitesRetriesOnce(t *testing.T) {
	saved := crawlSiteRetryDelay
	crawlSiteRetryDelay = 0
	t.Cleanup(func() { crawlSiteRetryDelay = saved })
	busy := errors.New("data-sync hub answered HTTP 502 to the site-list exchange (MID-20261208-12)")
	for _, tc := range []struct {
		name      string
		results   []error
		wantCalls int
		wantErr   bool
	}{
		{"first try works", []error{nil}, 1, false},
		{"hub restarting, then works", []error{busy, nil}, 2, false},
		{"hub down for both tries", []error{busy, busy}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			changed, err := exchangeCrawlSitesWithRetry(context.Background(), func() (int, error) {
				calls++
				return calls, tc.results[calls-1]
			})
			if calls != tc.wantCalls || (err != nil) != tc.wantErr || (err == nil && changed != calls) {
				t.Fatalf("calls=%d changed=%d err=%v; want calls=%d error=%v", calls, changed, err, tc.wantCalls, tc.wantErr)
			}
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	crawlSiteRetryDelay = time.Hour
	calls := 0
	if _, err := exchangeCrawlSitesWithRetry(ctx, func() (int, error) { calls++; return 0, busy }); err == nil || calls != 1 {
		t.Fatalf("canceled context: calls=%d err=%v; want one call and its error", calls, err)
	}
}
