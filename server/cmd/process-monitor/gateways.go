package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/processhealth"
)

type gatewayConfig struct{ id, harness, prefix, url, secret string }

func gatewayConfigs() []gatewayConfig {
	configs := []gatewayConfig{
		{id: "claude-code-gateway", harness: "claude-code", prefix: "CLAUDE_CODE"},
		{id: "codex-gateway", harness: "codex", prefix: "CODEX"},
		{id: "gemini-gateway", harness: "gemini", prefix: "GEMINI"},
		{id: "pi-harness-gateway", harness: "pi", prefix: "PI_HARNESS"},
		{id: "deepseek-harness-gateway", harness: "deepseek-harness", prefix: "DEEPSEEK_HARNESS"},
	}
	for i := range configs {
		configs[i].url = os.Getenv(configs[i].prefix + "_GATEWAY_URL")
		configs[i].secret = os.Getenv(configs[i].prefix + "_GATEWAY_SECRET")
	}
	return configs
}

func observeGateway(ctx context.Context, cfg gatewayConfig) processhealth.Observation {
	reporter, _ := processhealth.NewReporterAt("", cfg.id)
	message := "Gateway health check failed (MID-20261216-35)"
	base, err := url.Parse(cfg.url)
	if err == nil && (base.Scheme == "http" || base.Scheme == "https") && base.Host != "" && base.User == nil && cfg.secret != "" {
		base.Path = strings.TrimRight(base.Path, "/") + "/health"
		base.RawQuery, base.Fragment = "", ""
		req, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
		if requestErr == nil {
			req.Header.Set("Authorization", "Bearer "+cfg.secret)
			client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			resp, requestErr := client.Do(req)
			if requestErr == nil {
				var body struct {
					Status  string `json:"status"`
					Harness string `json:"harness"`
				}
				decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK && decodeErr == nil && body.Status == "ok" && body.Harness == cfg.harness {
					_ = reporter.Set(processhealth.Healthy, "", "", "Gateway health check passed (MID-20261216-53)", processhealth.None)
					return processhealth.Observation{Service: processhealth.Service{Name: cfg.id, RequiresReport: true}, ActiveState: "active", PID: reporter.Snapshot().PID, RunningFor: 24 * time.Hour, Report: reporter.Snapshot()}
				}
				message = fmt.Sprintf("Gateway health check returned an invalid response (HTTP %d) (MID-20261216-56)", resp.StatusCode)
			}
		}
	} else {
		message = fmt.Sprintf("Configure %s_GATEWAY_URL and %s_GATEWAY_SECRET for gateway health checks (MID-20261216-60)", cfg.prefix, cfg.prefix)
	}
	_ = reporter.Set(processhealth.Degraded, "gateway_health_failed", "", message, processhealth.OperatorAction)
	report := reporter.Snapshot()
	return processhealth.Observation{Service: processhealth.Service{Name: cfg.id, RequiresReport: true}, ActiveState: "active", PID: report.PID, RunningFor: 24 * time.Hour, Report: report}
}
