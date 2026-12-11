package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/clickhouseconn"
	"github.com/chendingplano/deepdoc/server/processhealth"
)

func TestRemoteClickHouseAlarmsRecoveryAndNeverRestarts(t *testing.T) {
	fail := false
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail {
			w.WriteHeader(403)
			return
		}
		fmt.Fprintln(w, `{"version":"test","uptime":20}`)
	}))
	defer s.Close()
	cfg := clickhouseconn.Config{URL: s.URL}
	state, _ := processhealth.LoadState("")
	now := time.Now().UTC()
	policy := processhealth.DefaultPolicy()
	for _, bad := range []bool{false, true, false} {
		fail = bad
		o := observeClickHouse(context.Background(), cfg)
		alarms, restarts := processhealth.Evaluate(&state, []processhealth.Observation{o}, now, policy)
		if len(restarts) != 0 || o.Service.Unit != "" {
			t.Fatal("remote database attempted local restart")
		}
		if state.Services["clickhouse"].Healthy == bad {
			t.Fatal("wrong health")
		}
		if bad && (len(alarms) != 1 || alarms[0].Type != "alarm") {
			t.Fatal("missing failure alarm")
		}
		if !bad && len(alarms) > 0 && alarms[0].Type != "recovered" {
			t.Fatal("missing recovery")
		}
		now = now.Add(time.Second)
	}
}

func TestDisabledClickHouseClosesPreviousIncident(t *testing.T) {
	now := time.Now().UTC()
	state := processhealth.MonitorState{Services: map[string]processhealth.ServiceStatus{"clickhouse": {Service: "clickhouse"}}, Incidents: map[string]*processhealth.Incident{"one": {Service: "clickhouse"}}}
	if len(disableClickHouse(&state, true, now)) != 0 || state.Incidents["one"].ResolvedAt != nil {
		t.Fatal("enabled monitoring changed")
	}
	if len(disableClickHouse(&state, false, now)) != 1 || len(state.Services) != 0 || state.Incidents["one"].ResolvedAt == nil {
		t.Fatal("disabled monitoring retained stale incident")
	}
	if len(disableClickHouse(&state, false, now)) != 0 {
		t.Fatal("closed incident repeated")
	}
}
