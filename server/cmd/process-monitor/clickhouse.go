package main

import (
	"context"
	"time"

	"github.com/chendingplano/deepdoc/server/clickhouseconn"
	"github.com/chendingplano/deepdoc/server/processhealth"
)

// A remote database is checked through SQL. It has no local process or restart unit.
func observeClickHouse(ctx context.Context, cfg clickhouseconn.Config) processhealth.Observation {
	reporter, _ := processhealth.NewReporterAt("", "clickhouse")
	st := cfg.Check(ctx)
	if st.OK {
		_ = reporter.Set(processhealth.Healthy, "", st.URL, "ClickHouse authenticated query succeeded (MID-20261211-16)", processhealth.None)
	} else {
		_ = reporter.Set(processhealth.Degraded, "clickhouse_query_failed", st.URL, st.Error, processhealth.OperatorAction)
	}
	report := reporter.Snapshot()
	return processhealth.Observation{Service: processhealth.Service{Name: "clickhouse", RequiresReport: true}, ActiveState: "active", PID: report.PID, RunningFor: 24 * time.Hour, Report: report}
}

// Disabling optional monitoring closes its old incidents without probing the endpoint.
func disableClickHouse(state *processhealth.MonitorState, enabled bool, now time.Time) []processhealth.Alarm {
	if enabled {
		return nil
	}
	delete(state.Services, "clickhouse")
	var alarms []processhealth.Alarm
	for _, incident := range state.Incidents {
		if incident.Service == "clickhouse" && incident.ResolvedAt == nil {
			incident.ResolvedAt = &now
			alarms = append(alarms, processhealth.Alarm{Type: "superseded", At: now, Incident: *incident})
		}
	}
	return alarms
}
