// process-monitor is a bounded timer task (systemd on Linux, launchd on macOS). It neither needs the
// application server nor opens a database/broker connection.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/clickhouseconn"
	"github.com/chendingplano/deepdoc/server/processhealth"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

func main() {
	logger := loggerutil.CreateDefaultLogger("20261116-671")
	defer logger.Close()
	var reports, stateDir, config, appDir, agentPlist string
	var parent int
	policy := processhealth.DefaultPolicy()
	flag.StringVar(&reports, "reports", "", "process health report directory")
	flag.StringVar(&stateDir, "state", "", "persistent monitor state directory")
	flag.StringVar(&config, "services", "", "root-owned service allowlist JSON file")
	flag.StringVar(&appDir, "app-dir", "", "application directory holding .env and config.toml; when set, incidents are also written to the alert table")
	flag.IntVar(&parent, "parent", 0, "stop when this process (the server) is no longer running (macOS)")
	flag.StringVar(&agentPlist, "agent-plist", "", "launchd job file to unload when the parent is gone (macOS)")
	flag.DurationVar(&policy.RepeatInterval, "repeat", policy.RepeatInterval, "alarm repeat interval")
	flag.DurationVar(&policy.StaleAfter, "stale", policy.StaleAfter, "health report expiry")
	flag.DurationVar(&policy.StartupGrace, "startup-grace", policy.StartupGrace, "startup allowance")
	flag.Parse()
	if reports == "" || stateDir == "" || config == "" || policy.RepeatInterval < time.Second || policy.StaleAfter < time.Second || policy.StartupGrace < time.Second {
		logger.Error("process-monitor requires directories, service allowlist and positive policy durations")
		os.Exit(2)
	}
	// On a development machine the monitor exists for the server's sake: with the server gone
	// its checks would only raise false alarms, so it unloads itself and checks nothing.
	if parent > 0 && !processAlive(parent) {
		logger.Info("server process is not running; process monitor stops (MID-20261210-42)", "parent", parent)
		stopAgentIfOwned(context.Background(), agentPlist, parent, logger)
		return
	}
	if err := os.MkdirAll(stateDir, 0755); err != nil {
		logger.Error("create monitor state directory", "error", err)
		os.Exit(1)
	}
	unlock, err := lock(filepath.Join(stateDir, "monitor.lock"))
	if err != nil {
		logger.Error("lock process monitor state", "error", err)
		os.Exit(1)
	}
	defer unlock()
	services, err := readServices(config)
	if err != nil {
		logger.Error("invalid process monitor allowlist", "error", err)
		os.Exit(1)
	}
	statePath := filepath.Join(stateDir, "state.json")
	state, err := processhealth.LoadState(statePath)
	if err != nil {
		logger.Error("refusing to reset invalid persistent monitor state", "error", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	// Register the alert log sink before anything is logged, so the alarms below reach the table
	// behind the Alert Logs page.
	alertDB := openAlertDB(logger, appDir)
	if alertDB != nil {
		defer alertDB.Close()
		installAlertSink(alertDB)
	}
	var observations []processhealth.Observation
	for _, service := range services {
		if service.Name == "clickhouse" {
			continue
		} // remote SQL check below owns this optional service
		observations = append(observations, observe(ctx, reports, service))
	}
	cfg := clickhouseconn.FromEnv()
	if cfg.Enabled() {
		observations = append(observations, observeClickHouse(ctx, cfg))
	}
	disabledAlarms := disableClickHouse(&state, cfg.Enabled(), time.Now().UTC())
	alarms, restarts := processhealth.Evaluate(&state, observations, time.Now().UTC(), policy)
	alarms = append(disabledAlarms, alarms...)
	// Persist first: monitor restart must not erase an alarm cooldown or restart
	// budget. The snapshot is also the durable source for database alarm delivery.
	if err := processhealth.SaveState(statePath, state); err != nil {
		logger.Error("persist process monitor state", "error", err)
		os.Exit(1)
	}
	if err := processhealth.AppendAlarms(filepath.Join(stateDir, "alarms.jsonl"), alarms); err != nil {
		logger.Error("append local process health alarms", "error", err)
	}
	for _, a := range alarms {
		if a.Type != "alarm" {
			logger.Info("process functional health incident closed", "outcome", a.Type, "service", a.Incident.Service, "reason", a.Incident.Reason, "incident", a.Incident.Key)
		} else {
			logger.Error("process functional health alarm", "service", a.Incident.Service, "reason", a.Incident.Reason, "resource", a.Incident.Resource, "message", a.Incident.Message, "recovery", a.Incident.Recovery, "incident", a.Incident.Key)
		}
	}
	var restartRecords []processhealth.RestartRecord
	for _, a := range restarts {
		restartCtx, restartCancel := context.WithTimeout(ctx, 15*time.Second)
		err := restartUnit(restartCtx, a.Unit)
		restartCancel()
		rec := processhealth.RestartRecord{At: time.Now().UTC(), Service: a.Service, Unit: a.Unit, Reason: a.Reason,
			Message: a.Message, IncidentKey: a.IncidentKey, Scheduled: err == nil}
		if err != nil {
			rec.Error = err.Error()
			logger.Error("functional health restart failed", "service", a.Service, "reason", a.Reason, "error", err)
		} else {
			logger.Warn("functional health restart scheduled", "service", a.Service, "reason", a.Reason, "message", a.Message, "incident", a.IncidentKey)
		}
		restartRecords = append(restartRecords, rec)
	}
	// Every restart is recorded, scheduled or not. The web application copies these lines
	// into kb.system_events (processhealthalarms.SyncRestarts).
	if err := processhealth.AppendRestarts(filepath.Join(stateDir, "restarts.jsonl"), restartRecords); err != nil {
		logger.Error("append local restart records", "error", err)
	}
	// Supervision never depends on this step: the local files above are complete without it.
	if alertDB != nil {
		deliverToAlertTable(ctx, logger, alertDB, statePath)
	}
}

func readServices(path string) ([]processhealth.Service, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var services []processhealth.Service
	if err := json.Unmarshal(data, &services); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	seenUnit := map[string]bool{}
	for _, s := range services {
		// Restrict units to plain service names: no arbitrary unit type, path,
		// glob, command options or template expansion in a root command.
		if !validName(s.Name) || seen[s.Name] {
			return nil, fmt.Errorf("invalid or duplicate service allowlist entry")
		}
		if s.Unit != "" {
			unit := strings.TrimSuffix(s.Unit, ".service")
			if !validUnit(unit) || seenUnit[unit] {
				return nil, fmt.Errorf("invalid or duplicate service allowlist entry")
			}
			seenUnit[unit] = true
		}
		seen[s.Name] = true
	}
	if len(services) == 0 {
		return nil, fmt.Errorf("empty service allowlist")
	}
	return services, nil
}

func validName(v string) bool {
	if v == "" || len(v) > 80 || v[0] == '-' {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func observe(ctx context.Context, dir string, s processhealth.Service) processhealth.Observation {
	o, reportPID := observeUnit(ctx, dir, s)
	o.Report, o.ReportError = processhealth.ReadReport(dir, s.Name, reportPID)
	return o
}

// loggerLike is the part of the logger the platform files use.
type loggerLike interface {
	Error(msg string, args ...any)
}
