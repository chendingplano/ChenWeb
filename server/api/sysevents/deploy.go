package sysevents

import (
	"fmt"
	"time"
)

const deployService = "deploy-runner"

// DeployInProgressEvent is written after a deployment is claimed and before its script runs.
func DeployInProgressEvent(deploymentID int64, buildNumber, previousBuild, archive, requestedBy string) Event {
	return Event{
		Category: CategoryDeployment, Type: TypeDeployInProgress, Service: deployService,
		BuildNumber: buildNumber,
		Message:     fmt.Sprintf("Deployment of build %s is in progress", buildNumber),
		Details: map[string]any{"deployment_id": deploymentID, "previous_build": previousBuild,
			"archive": archive, "requested_by": requestedBy},
	}
}

// DeployFinishedEvent is written when a deployment ends, whether it succeeded or failed.
func DeployFinishedEvent(deploymentID int64, buildNumber, archive, status, errorMessage string, exitCode int, took time.Duration) Event {
	e := Event{
		Category: CategoryDeployment, Type: TypeDeployFinished, Service: deployService,
		BuildNumber: buildNumber, Severity: SeverityInfo,
		Message: fmt.Sprintf("Deployment of build %s finished: %s", buildNumber, status),
		Details: map[string]any{"deployment_id": deploymentID, "archive": archive, "status": status,
			"exit_code": exitCode, "duration_sec": int(took.Seconds())},
	}
	if status != "succeeded" {
		e.Severity = SeverityError
		e.Details["error"] = errorMessage
	}
	return e
}
