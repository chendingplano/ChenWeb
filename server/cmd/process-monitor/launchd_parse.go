package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// launchdStatus holds the fields of `launchctl print <domain>/<label>` the
// monitor needs. It is parsed on every platform so the logic is tested everywhere.
type launchdStatus struct {
	State    string
	PID      int
	Runs     uint64
	LastExit string
}

// parseLaunchctlPrint reads the job's own top-level keys, which are indented by
// exactly one tab. Deeper lines (environment, arguments, endpoints) are ignored.
func parseLaunchctlPrint(out string) launchdStatus {
	var st launchdStatus
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "\t\t") {
			continue
		}
		key, value, ok := strings.Cut(strings.TrimPrefix(line, "\t"), " = ")
		if !ok {
			continue
		}
		switch key {
		case "state":
			st.State = value
		case "pid":
			st.PID, _ = strconv.Atoi(value)
		case "runs":
			st.Runs, _ = strconv.ParseUint(value, 10, 64)
		case "last exit code":
			st.LastExit = value
		}
	}
	return st
}

// systemdState maps a launchd job state onto the ActiveState values the
// evaluator understands. A job that is not running and never failed counts as
// "inactive" (intentionally stopped); a non-zero exit counts as "failed".
func (st launchdStatus) systemdState() (active, sub string, err error) {
	switch st.State {
	case "running":
		return "active", "running", nil
	case "spawn scheduled", "xpcproxy":
		return "activating", st.State, nil
	case "not running", "waiting":
		code, _, _ := strings.Cut(st.LastExit, ":")
		if n, convErr := strconv.Atoi(strings.TrimSpace(code)); convErr == nil && n != 0 {
			return "failed", st.State, nil
		}
		return "inactive", st.State, nil
	}
	return "", "", fmt.Errorf("unrecognised launchd state %q (MID-20261210-61)", st.State)
}

// parseEtime reads `ps -o etime=` output: [[dd-]hh:]mm:ss.
func parseEtime(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	days := 0
	if d, rest, ok := strings.Cut(v, "-"); ok {
		n, err := strconv.Atoi(d)
		if err != nil {
			return 0, fmt.Errorf("invalid elapsed time %q (MID-20261210-71)", v)
		}
		days, v = n, rest
	}
	parts := strings.Split(v, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, fmt.Errorf("invalid elapsed time %q (MID-20261210-77)", v)
	}
	secs := 0
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("invalid elapsed time %q (MID-20261210-83)", v)
		}
		secs = secs*60 + n
	}
	return time.Duration(days)*24*time.Hour + time.Duration(secs)*time.Second, nil
}
