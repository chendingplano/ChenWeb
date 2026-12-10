//go:build !darwin

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chendingplano/deepdoc/server/processhealth"
)

func TestObserveReadsReportForSystemdProcess(t *testing.T) {
	reports := t.TempDir()
	reporter, err := processhealth.NewReporterAt(reports, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if err := reporter.Set(processhealth.Blocked, "configuration_invalid", "config", "bad configuration", processhealth.OperatorAction); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	systemctl := filepath.Join(bin, "systemctl")
	script := fmt.Sprintf("#!/bin/sh\nprintf 'ActiveState=failed\\nMainPID=0\\nExecMainPID=%d\\n'\n", os.Getpid())
	if err := os.WriteFile(systemctl, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	o := observe(context.Background(), reports, processhealth.Service{Name: "worker", Unit: "worker.service", RequiresReport: true})
	if o.ReportError != nil || o.Report.PID != os.Getpid() || o.Report.Reason != "configuration_invalid" {
		t.Fatalf("report: %+v, error: %v", o.Report, o.ReportError)
	}
}

func fakeSystemctl(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\n"+script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
}

func TestObserveFallsBackToLiveReportWhenSystemdInactive(t *testing.T) {
	reports := t.TempDir()
	reporter, err := processhealth.NewReporterAt(reports, "worker")
	if err != nil {
		t.Fatal(err)
	}
	if err := reporter.Set(processhealth.Healthy, "", "", "Functional checks passed", processhealth.None); err != nil {
		t.Fatal(err)
	}
	fakeSystemctl(t, "printf 'ActiveState=inactive\\nSubState=dead\\nMainPID=0\\nExecMainPID=0\\n'\n")
	o := observe(context.Background(), reports, processhealth.Service{Name: "worker", Unit: "worker.service", RequiresReport: true})
	if o.UnitError != nil || o.ActiveState != "active" || o.PID != os.Getpid() {
		t.Fatalf("expected live fallback observation, got %+v", o)
	}
	if o.ReportError != nil || o.Report.State != processhealth.Healthy {
		t.Fatalf("expected healthy report, got %+v, err=%v", o.Report, o.ReportError)
	}
}

func TestObserveKeepsInactiveWhenNoLiveReport(t *testing.T) {
	fakeSystemctl(t, "printf 'ActiveState=inactive\\nSubState=dead\\nMainPID=0\\nExecMainPID=0\\n'\n")
	o := observe(context.Background(), t.TempDir(), processhealth.Service{Name: "worker", Unit: "worker.service", RequiresReport: true})
	if o.UnitError != nil || o.ActiveState != "inactive" {
		t.Fatalf("expected inactive without live report, got %+v", o)
	}
}
