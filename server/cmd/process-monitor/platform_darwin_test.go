//go:build darwin

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chendingplano/deepdoc/server/processhealth"
)

func fakeLaunchctl(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "launchctl"), []byte("#!/bin/sh\n"+script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
}

func TestObserveReadsReportForLaunchdProcess(t *testing.T) {
	reports := t.TempDir()
	reporter, err := processhealth.NewReporterAt(reports, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if err := reporter.Set(processhealth.Blocked, "configuration_invalid", "config", "bad configuration", processhealth.OperatorAction); err != nil {
		t.Fatal(err)
	}
	fakeLaunchctl(t, fmt.Sprintf("printf 'x = {\\n\\tstate = running\\n\\truns = 2\\n\\tpid = %d\\n}\\n'\n", os.Getpid()))
	o := observe(context.Background(), reports, processhealth.Service{Name: "worker", Unit: "me.semos.worker", RequiresReport: true})
	if o.UnitError != nil || o.ActiveState != "active" || o.Restarts != 2 {
		t.Fatalf("observation %+v", o)
	}
	if o.ReportError != nil || o.Report.PID != os.Getpid() || o.Report.Reason != "configuration_invalid" {
		t.Fatalf("report: %+v, error: %v", o.Report, o.ReportError)
	}
}

func TestObserveReportsUnloadedLaunchdService(t *testing.T) {
	fakeLaunchctl(t, "echo 'Could not find service' >&2\nexit 113\n")
	o := observe(context.Background(), t.TempDir(), processhealth.Service{Name: "worker", Unit: "me.semos.worker"})
	if o.UnitError == nil {
		t.Fatal("an unloaded service must be a unit error so it alarms")
	}
}

func TestObserveFallsBackToLiveReportWhenNotInLaunchd(t *testing.T) {
	reports := t.TempDir()
	reporter, err := processhealth.NewReporterAt(reports, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if err := reporter.Set(processhealth.Healthy, "", "", "Functional checks passed", processhealth.None); err != nil {
		t.Fatal(err)
	}
	fakeLaunchctl(t, "echo 'Could not find service' >&2\nexit 113\n")
	o := observe(context.Background(), reports, processhealth.Service{Name: "worker", Unit: "me.semos.worker", RequiresReport: true})
	if o.UnitError != nil || o.ActiveState != "active" || o.PID != os.Getpid() {
		t.Fatalf("expected live fallback observation, got %+v", o)
	}
	if o.ReportError != nil || o.Report.State != processhealth.Healthy {
		t.Fatalf("expected healthy report, got %+v, err=%v", o.Report, o.ReportError)
	}
}

func TestObserveIgnoresDeadPIDReportWhenNotInLaunchd(t *testing.T) {
	reports := t.TempDir()
	deadBody := `{"service":"worker","pid":999999,"generation":"999999-1","state":"healthy","message":"ok","recovery":"none","since":"2026-12-10T14:00:00Z","observed_at":"2026-12-10T14:00:00Z"}`
	if err := os.WriteFile(filepath.Join(reports, "worker-999999.json"), []byte(deadBody), 0644); err != nil {
		t.Fatal(err)
	}
	fakeLaunchctl(t, "echo 'Could not find service' >&2\nexit 113\n")
	o := observe(context.Background(), reports, processhealth.Service{Name: "worker", Unit: "me.semos.worker", RequiresReport: true})
	if o.UnitError == nil {
		t.Fatal("dead PID report must not suppress unit error")
	}
}

func TestDarwinAcceptsLabelsRejectsUnsafeUnits(t *testing.T) {
	for _, ok := range []string{"me.semos.doc-processor", "worker"} {
		if !validUnit(ok) {
			t.Errorf("rejected %q", ok)
		}
	}
	for _, bad := range []string{"", "-x", ".x", "a/b", "a b", "a;b", "a*"} {
		if validUnit(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}
