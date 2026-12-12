//go:build darwin

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/chendingplano/deepdoc/server/processhealth"
)

// validUnit accepts launchd labels such as me.semos.doc-processor. Only plain
// label characters are allowed, so no path, glob or option can reach launchctl.
func validUnit(v string) bool {
	if v == "" || len(v) > 120 || v[0] == '-' || v[0] == '.' {
		return false
	}
	for _, c := range v {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// launchdTarget names the service in the current user's GUI domain, where
// LaunchAgents live. The monitor must run as a LaunchAgent of the same user.
func launchdTarget(label string) string {
	return fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
}

// observeUnit reads the job state from launchd. When launchd does not know the
// label (e.g. a dev process started via `go run` or manually), it falls back to
// checking for a live process matching a valid health report in reportsDir.
func observeUnit(ctx context.Context, reportsDir string, s processhealth.Service) (processhealth.Observation, int) {
	if s.Unit == "" {
		return observeUnunitService(ctx, reportsDir, s)
	}
	o := processhealth.Observation{Service: s}
	unitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := exec.CommandContext(unitCtx, "launchctl", "print", launchdTarget(s.Unit)).Output()
	if err != nil {
		if fallback, pid, ok := observeLiveReport(ctx, reportsDir, s); ok {
			return fallback, pid
		}
		if !s.RequiresReport {
			if fallback, pid, ok := observeLiveProcess(ctx, s); ok {
				return fallback, pid
			}
		}
		o.UnitError = fmt.Errorf("launchd service %q is not available: %w (MID-20261210-49)", s.Unit, err)
		return o, 0
	}
	st := parseLaunchctlPrint(string(data))
	o.ActiveState, o.SubState, o.UnitError = st.systemdState()
	o.PID = st.PID
	o.Restarts = st.Runs
	if o.PID > 0 {
		o.RunningFor = populateRunningFor(ctx, o.PID)
	}
	return o, o.PID
}

// restartUnit kills and restarts the job; kickstart returns without waiting for the new process.
func restartUnit(ctx context.Context, unit string) error {
	return exec.CommandContext(ctx, "launchctl", "kickstart", "-k", launchdTarget(unit)).Run()
}
