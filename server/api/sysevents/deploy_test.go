package sysevents

import (
	"testing"
	"time"
)

func TestDeployEvents(t *testing.T) {
	in := DeployInProgressEvent(7, "20261129054354", "20261128035618", "a.tar.gz", "admin")
	if in.Type != "deploying-in-progress" || in.Category != CategoryDeployment || in.BuildNumber != "20261129054354" || in.Details["previous_build"] != "20261128035618" {
		t.Fatalf("in-progress event = %+v", in)
	}
	ok := DeployFinishedEvent(7, "b", "a.tar.gz", "succeeded", "", 0, 200*time.Second)
	if ok.Type != "deploy-finished" || ok.Severity != SeverityInfo || ok.Details["duration_sec"] != 200 {
		t.Fatalf("success event = %+v", ok)
	}
	bad := DeployFinishedEvent(7, "b", "a.tar.gz", "failed", "step 3 failed", 1, time.Second)
	if bad.Type != "deploy-finished" || bad.Severity != SeverityError || bad.Details["error"] != "step 3 failed" || bad.Details["status"] != "failed" {
		t.Fatalf("failure event must still be a deploy-finished entry: %+v", bad)
	}
}
