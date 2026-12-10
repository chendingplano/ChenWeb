//go:build !darwin

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/processhealth"
)

// validUnit restricts units to plain systemd service names: no arbitrary unit
// type, path, glob, command options or template expansion in a root command.
func validUnit(v string) bool { return validName(v) }

// observeUnit reads the unit state from systemd. When systemd reports the unit
// inactive or unavailable (e.g. a process started manually), it falls back to
// checking for a live process matching a valid health report in reportsDir.
// The second result is the PID the service's health report must carry.
func observeUnit(ctx context.Context, reportsDir string, s processhealth.Service) (processhealth.Observation, int) {
	if s.Unit == "" {
		return observeUnunitService(ctx, reportsDir, s)
	}
	o := processhealth.Observation{Service: s}
	unitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := exec.CommandContext(unitCtx, "systemctl", "show", s.Unit, "-p", "ActiveState", "-p", "SubState", "-p", "MainPID", "-p", "ExecMainPID", "-p", "NRestarts", "-p", "ActiveEnterTimestampMonotonic").Output()
	o.UnitError = err
	var startedMicros int64
	var execPID int
	for _, line := range strings.Split(string(data), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "ActiveState":
			o.ActiveState = value
		case "SubState":
			o.SubState = value
		case "MainPID":
			o.PID, _ = strconv.Atoi(value)
		case "ExecMainPID":
			execPID, _ = strconv.Atoi(value)
		case "NRestarts":
			o.Restarts, _ = strconv.ParseUint(value, 10, 64)
		case "ActiveEnterTimestampMonotonic":
			startedMicros, _ = strconv.ParseInt(value, 10, 64)
		}
	}
	if o.UnitError == nil && o.ActiveState == "" {
		o.UnitError = fmt.Errorf("systemd returned no service state")
	}
	if o.UnitError != nil || o.ActiveState == "inactive" {
		if fallback, pid, ok := observeLiveReport(ctx, reportsDir, s); ok {
			return fallback, pid
		}
		if !s.RequiresReport {
			if fallback, pid, ok := observeLiveProcess(ctx, s); ok {
				return fallback, pid
			}
		}
	}
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(data))
		if len(fields) > 0 {
			seconds, _ := strconv.ParseFloat(fields[0], 64)
			o.RunningFor = time.Duration(seconds*float64(time.Second)) - time.Duration(startedMicros)*time.Microsecond
		}
	}
	reportPID := o.PID
	if reportPID == 0 {
		reportPID = execPID
	}
	return o, reportPID
}

// stopAgentIfOwned does nothing here: on Linux the monitor must keep running when the server is
// down, because that is a failure it exists to report.
func stopAgentIfOwned(context.Context, string, int, loggerLike) {}

// restartUnit schedules a restart. --no-block avoids waiting through service drain.
func restartUnit(ctx context.Context, unit string) error {
	return exec.CommandContext(ctx, "systemctl", "--no-block", "restart", unit).Run()
}
