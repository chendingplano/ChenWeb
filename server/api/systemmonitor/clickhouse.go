package systemmonitor

import (
	"context"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/clickhouseconn"
)

var clickhouseCache struct {
	sync.Mutex
	config clickhouseconn.Config
	status clickhouseconn.Status
	at     time.Time
}

func currentClickHouseStatus(ctx context.Context) clickhouseconn.Status {
	cfg := clickhouseconn.FromEnv()
	clickhouseCache.Lock()
	defer clickhouseCache.Unlock()
	if cfg == clickhouseCache.config && time.Since(clickhouseCache.at) < 2*time.Second {
		return clickhouseCache.status
	}
	st := cfg.Check(ctx)
	if ctx.Err() == nil {
		clickhouseCache.config, clickhouseCache.status, clickhouseCache.at = cfg, st, time.Now()
	}
	return st
}

func clickHouseHealth(st clickhouseconn.Status) *mirageHealth {
	return &mirageHealth{URL: st.URL, OK: st.OK, Version: st.Version, Uptime: st.Uptime, Error: st.Error, CheckedAt: st.CheckedAt}
}
