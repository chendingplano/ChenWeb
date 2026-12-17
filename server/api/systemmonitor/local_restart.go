package systemmonitor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func restartAvailable(id string, deploy bool) bool {
	_, ok := restartTargets[id]
	if id == "mirage" {
		return mirageToken() != ""
	}
	return ok && !(deploy && (id == "caddy" || id == "deepseek-watcher" || strings.HasSuffix(id, "-gateway")))
}

func localProcessMatches(id, command string) bool {
	f := strings.Fields(command)
	if len(f) == 0 {
		return false
	}
	switch id {
	case "claude-code-gateway", "codex-gateway", "pi-harness-gateway", "gemini-gateway", "deepseek-harness-gateway":
		if filepath.Base(f[0]) != "bun" {
			return false
		}
		if len(f) == 3 && f[1] == "run" {
			f = append(f[:1], f[2])
		}
		return len(f) == 2 && (f[1] == "server.ts" || f[1] == "./server.ts" || (filepath.IsAbs(f[1]) && filepath.Base(f[1]) == "server.ts"))
	case "nats":
		return filepath.Base(f[0]) == "nets-server"
	case "caddy":
		return len(f) >= 2 && filepath.Base(f[0]) == "caddy" && f[1] == "run"
	case "pdf-parser":
		return len(f) >= 2 && strings.HasPrefix(filepath.Base(f[0]), "python") && filepath.Base(f[1]) == "pdf_parser.py"
	case "deepseek-watcher":
		for _, arg := range f {
			if filepath.Base(arg) == "deepseek-traffic-watch.sh" {
				return true
			}
		}
		return false
	}
	return false
}

// localServicePIDs only returns processes launched in the configured workspace.
func localServicePIDs(ctx context.Context, id, dir string) ([]int, error) {
	out, err := exec.CommandContext(ctx, "ps", "-ax", "-o", "pid=", "-o", "command=").Output()
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || !localProcessMatches(id, strings.Join(fields[1:], " ")) {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		cwd, err := exec.CommandContext(ctx, "lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn").Output()
		if err != nil {
			return nil, fmt.Errorf("cannot identify %s process directory: %w (MID-20261206-56)", id, err)
		}
		for _, row := range strings.Split(string(cwd), "\n") {
			if strings.HasPrefix(row, "n") {
				actual, err := filepath.EvalSymlinks(row[1:])
				matches := err == nil && actual == dir
				if strings.HasSuffix(id, "-gateway") {
					script := fields[len(fields)-1]
					if filepath.IsAbs(script) {
						resolved, err := filepath.EvalSymlinks(script)
						matches = err == nil && resolved == filepath.Join(dir, "server.ts")
					}
				}
				if matches {
					pids = append(pids, pid)
				}
			}
		}
	}
	return pids, nil
}

// restartLocalService starts replacements detached from the request and captures their output.
func restartLocalService(ctx context.Context, root, id string) ([]byte, error) {
	return launchLocalService(ctx, root, id, true)
}

func launchLocalService(ctx context.Context, root, id string, replace bool) ([]byte, error) {
	dir := root
	args := []string{"exec", "--", "caddy", "run", "--config", "Caddyfile"}
	port := "127.0.0.1:2019"
	s := source{id: "caddy", env: "CADDY_LOG_FILE", fallback: "caddy.log"}
	switch id {
	case "claude-code-gateway", "codex-gateway", "pi-harness-gateway", "gemini-gateway", "deepseek-harness-gateway":
		gateway := map[string]struct{ dir, portEnv, defaultPort, logEnv string }{
			"claude-code-gateway":      {"claude-code", "CLAUDE_CODE_GATEWAY_PORT", "4318", "CLAUDE_CODE_GATEWAY_LOG_FILE"},
			"codex-gateway":            {"codex", "CODEX_GATEWAY_PORT", "4319", "CODEX_GATEWAY_LOG_FILE"},
			"gemini-gateway":           {"gemini", "GEMINI_GATEWAY_PORT", "4322", "GEMINI_GATEWAY_LOG_FILE"},
			"pi-harness-gateway":       {"pi", "PI_HARNESS_GATEWAY_PORT", "4321", "PI_HARNESS_GATEWAY_LOG_FILE"},
			"deepseek-harness-gateway": {"deepseek-harness", "DEEPSEEK_HARNESS_GATEWAY_PORT", "4320", "DEEPSEEK_HARNESS_GATEWAY_LOG_FILE"},
		}[id]
		dir = filepath.Join(root, "gateways", gateway.dir)
		args = []string{"exec", "--", "bun", "run", "server.ts"}
		p := os.Getenv(gateway.portEnv)
		if p == "" {
			p = gateway.defaultPort
		}
		port = net.JoinHostPort("127.0.0.1", p)
		s = source{id: id, env: gateway.logEnv, fallback: id + ".log"}
	case "nats":
		dir = filepath.Join(filepath.Dir(root), "shared", "go", "cmd", "nets-server")
		args = []string{"run", "nets-server-run-userpass"}
		port = "127.0.0.1:4222"
		s = source{id: "nats", env: "NATS_LOG_FILE", fallback: "nats.log"}
	case "pdf-parser":
		dir = filepath.Join(root, "python", "pdf-parser")
		args = []string{"run", "ocr-service-start-sync"}
		port = ""
		s = source{id: "pdf-parser", env: "PDF_PARSER_LOG_FILE", fallback: "pdf-parser.log"}
	case "deepseek-watcher":
		dir = root
		args = nil
		port = ""
		s = source{id: "deepseek-watcher", env: "DEEPSEEK_WATCH_LOG", fallback: "deepseek-traffic.log"}
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("%s directory unavailable: %w (MID-20261206-90)", id, err)
	}
	if id != "deepseek-watcher" {
		if _, err := exec.LookPath("mise"); err != nil {
			return nil, fmt.Errorf("mise unavailable: %w (MID-20261206-93)", err)
		}
	}
	pids, err := localServicePIDs(ctx, id, dir)
	if err != nil {
		return nil, err
	}
	if !replace && len(pids) > 0 {
		return nil, fmt.Errorf("%s is already running (MID-20261217-54)", id)
	}
	for _, pid := range pids {
		if err := signalTerm(pid); err != nil && !errors.Is(err, syscall.ESRCH) {
			return nil, err
		}
		if err := waitGone(ctx, pid); err != nil {
			return nil, fmt.Errorf("%s did not stop: %w (MID-20261206-13)", id, err)
		}
	}
	if port != "" {
		if c, err := net.DialTimeout("tcp", port, 300*time.Millisecond); err == nil {
			c.Close()
			return nil, fmt.Errorf("%s is already in use (MID-20261206-19)", port)
		}
	}
	_ = archiveSourceLog(id, time.Now())
	_ = writeRestartMarker(id, true)
	logPath := sourcePath(s)
	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	var cmd *exec.Cmd
	if id == "deepseek-watcher" {
		cmd = exec.Command("bash", filepath.Join(dir, "scripts", "deepseek-traffic-watch.sh"))
		cmd.Stdout = io.Discard
	} else {
		cmd = exec.Command("mise", args...)
		cmd.Stdout = log
	}
	cmd.Dir = dir
	cmd.Stderr = log
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	started := false
	defer func() {
		if !started {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		}
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(startWait)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			return nil, fmt.Errorf("%s exited during startup: %v (MID-20261206-43)", id, err)
		default:
		}
		ready := false
		if port != "" {
			if c, err := net.DialTimeout("tcp", port, 300*time.Millisecond); err == nil {
				c.Close()
				ready = true
				if strings.HasSuffix(id, "-gateway") {
					_, portNumber, _ := net.SplitHostPort(port)
					out, err := exec.CommandContext(ctx, "lsof", "-nP", "-t", "-iTCP:"+portNumber, "-sTCP:LISTEN").Output()
					ready = false
					if err == nil {
						for _, field := range strings.Fields(string(out)) {
							pid, err := strconv.Atoi(field)
							if err == nil {
								pgid, err := syscall.Getpgid(pid)
								if err == nil && pgid == cmd.Process.Pid {
									ready = true
								}
							}
						}
					}
				}
			}
		} else {
			p, err := localServicePIDs(ctx, id, dir)
			ready = err == nil && len(p) > 0
		}
		if ready {
			if err := sleepCtx(ctx, startupSettle); err != nil {
				return nil, err
			}
			select {
			case err := <-done:
				return nil, fmt.Errorf("%s exited during startup: %v (MID-20261206-62)", id, err)
			default:
			}
			started = true
			return []byte(id + " started\n"), nil
		}
		if err := sleepCtx(ctx, pollInterval); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%s did not start within %s (MID-20261206-72)", id, startWait)
}
