package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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

func processMatchesCommand(service, command string) bool {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return false
	}
	base := filepath.Base(fields[0])
	switch service {
	case "kratos":
		return len(fields) >= 2 && base == "kratos" && fields[1] == "serve"
	case "nats":
		return base == "nets-server" || base == "nats-server"
	case "caddy":
		return len(fields) >= 2 && base == "caddy" && fields[1] == "run"
	case "pdf-parser":
		return len(fields) >= 2 && strings.HasPrefix(base, "python") && filepath.Base(fields[1]) == "pdf_parser.py"
	case "deepseek-watcher":
		for _, f := range fields {
			if filepath.Base(f) == "deepseek-traffic-watch.sh" {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// observeLiveProcess scans running OS processes via ps for services that are
// started outside launchd/systemd or do not write functional health reports.
func observeLiveProcess(ctx context.Context, s processhealth.Service) (processhealth.Observation, int, bool) {
	psCtx, psCancel := context.WithTimeout(ctx, 5*time.Second)
	defer psCancel()
	out, err := exec.CommandContext(psCtx, "ps", "-ax", "-o", "pid=", "-o", "command=").Output()
	if err != nil {
		return processhealth.Observation{}, 0, false
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || pid <= 0 {
			continue
		}
		cmd := strings.Join(fields[1:], " ")
		if !processMatchesCommand(s.Name, cmd) || !processAlive(pid) {
			continue
		}
		o := processhealth.Observation{
			Service:     s,
			ActiveState: "active",
			SubState:    "running",
			PID:         pid,
			RunningFor:  populateRunningFor(ctx, pid),
		}
		return o, pid, true
	}
	return processhealth.Observation{}, 0, false
}

// observeUnunitService checks a service that has no launchd/systemd unit.
// When not running, it reports inactive (without a unit error) so the dashboard
// shows it as not running without raising false service_state_unavailable alarms.
func observeUnunitService(ctx context.Context, reportsDir string, s processhealth.Service) (processhealth.Observation, int) {
	if fallback, pid, ok := observeLiveReport(ctx, reportsDir, s); ok {
		return fallback, pid
	}
	if fallback, pid, ok := observeLiveProcess(ctx, s); ok {
		return fallback, pid
	}
	return processhealth.Observation{
		Service:     s,
		ActiveState: "inactive",
		SubState:    "dead",
	}, 0
}
