package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/deepdoc/server/processhealth"
)

func populateRunningFor(ctx context.Context, pid int) time.Duration {
	psCtx, psCancel := context.WithTimeout(ctx, 5*time.Second)
	defer psCancel()
	out, err := exec.CommandContext(psCtx, "ps", "-o", "etime=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return 0
	}
	d, err := parseEtime(strings.TrimSpace(string(out)))
	if err != nil {
		return 0
	}
	return d
}

// observeLiveReport scans reportsDir for <service>-<pid>.json whose PID is still
// alive, picking the most recently observed report. This allows manually started
// processes (outside launchd or systemd) to be monitored.
func observeLiveReport(ctx context.Context, reportsDir string, s processhealth.Service) (processhealth.Observation, int, bool) {
	if reportsDir == "" {
		return processhealth.Observation{}, 0, false
	}
	entries, err := os.ReadDir(reportsDir)
	if err != nil {
		return processhealth.Observation{}, 0, false
	}
	prefix := s.Name + "-"
	var best processhealth.Report
	found := false
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".json") {
			continue
		}
		pidStr := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".json")
		pid, err := strconv.Atoi(pidStr)
		if err != nil || pid <= 0 || !processAlive(pid) {
			continue
		}
		r, err := processhealth.ReadReport(reportsDir, s.Name, pid)
		if err != nil {
			continue
		}
		if !found || r.ObservedAt.After(best.ObservedAt) {
			best = r
			found = true
		}
	}
	if !found {
		return processhealth.Observation{}, 0, false
	}
	o := processhealth.Observation{
		Service:     s,
		ActiveState: "active",
		SubState:    "running",
		PID:         best.PID,
		RunningFor:  populateRunningFor(ctx, best.PID),
	}
	return o, best.PID, true
}
