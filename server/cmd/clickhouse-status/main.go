package main

import (
	"context"
	"os"

	"github.com/chendingplano/deepdoc/server/clickhouseconn"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

func main() {
	logger := loggerutil.CreateDefaultLogger("20261211-681")
	defer logger.Close()
	cfg := clickhouseconn.FromEnv()
	if !cfg.Enabled() {
		logger.Error("ClickHouse is not configured (MID-20261211-16)")
		os.Exit(2)
	}
	st := cfg.Check(context.Background())
	if !st.OK {
		logger.Error(st.Error)
		os.Exit(1)
	}
	logger.Info("ClickHouse authenticated query succeeded (MID-20261211-24)", "url", st.URL, "version", st.Version, "uptime", st.Uptime)
}
