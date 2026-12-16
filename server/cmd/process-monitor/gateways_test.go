package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/processhealth"
)

func TestGatewayHealthFailureAndRecovery(t *testing.T) {
	for _, cfg := range gatewayConfigs() {
		t.Run(cfg.id, func(t *testing.T) {
			bad := false
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/health" || r.Header.Get("Authorization") != "Bearer test-secret" || bad {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				fmt.Fprintf(w, `{"status":"ok","harness":%q}`, cfg.harness)
			}))
			defer s.Close()
			cfg.url, cfg.secret = s.URL, "test-secret"
			state := processhealth.NewMonitorState()
			for i, failed := range []bool{false, true, false} {
				bad = failed
				obs := observeGateway(context.Background(), cfg)
				alarms, restarts := processhealth.Evaluate(&state, []processhealth.Observation{obs}, time.Now().Add(time.Duration(i)*time.Second), processhealth.DefaultPolicy())
				if state.Services[cfg.id].Healthy == failed || len(restarts) != 0 {
					t.Fatalf("incorrect health or restart: %+v", state.Services[cfg.id])
				}
				if failed && (len(alarms) != 1 || alarms[0].Type != "alarm") {
					t.Fatal("missing failure alarm")
				}
				if i == 2 && (len(alarms) != 1 || alarms[0].Type != "recovered") {
					t.Fatal("missing recovery")
				}
			}
		})
	}
}
