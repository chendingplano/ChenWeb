package systemmonitor

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/chendingplano/deepdoc/server/api/deployment"
	"github.com/chendingplano/deepdoc/server/buildinfo"
	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

// restartTarget is a service this machine can restart: its directory holds the mise
// tasks <name>-stop and <name>-start, and it answers build-info requests as <name>.
type restartTarget struct {
	dir  string // relative to the ChenWeb root
	name string
}

// restartTargets is the allowlist of services with supported restart paths.
var restartTargets = map[string]restartTarget{
	"chenweb":                  {"", "chenweb"},
	"kratos":                   {"", "kratos"},
	"nats":                     {"", "nats-server"},
	"pdf-parser":               {"", "pdf-parser"},
	"caddy":                    {"", "caddy"},
	"doc-processor":            {"server/cmd/doc-processor", "doc-processor"},
	"doc-service":              {"server/cmd/doc-service", "doc-service"},
	"parser-result-converter":  {"server/cmd/parser-result-converter", "parser-result-converter"},
	"deepseek-watcher":         {"", "deepseek-watcher"},
	"claude-code-gateway":      {"", "claude-code-gateway"},
	"codex-gateway":            {"", "codex-gateway"},
	"gemini-gateway":           {"", "gemini-gateway"},
	"pi-harness-gateway":       {"", "pi-harness-gateway"},
	"deepseek-harness-gateway": {"", "deepseek-harness-gateway"},
	"mirage":                   {"", "mirage"}, // restarted over HTTP; see mirage.go
}

// restartLogNames maps restartable source IDs to the process names shown in restart log markers.
var restartLogNames = map[string]string{
	"chenweb":                  "ChenWeb",
	"doc-processor":            "Doc Processor",
	"kratos":                   "Kratos",
	"nats":                     "NATS",
	"doc-service":              "Doc Service",
	"pdf-parser":               "pdf-parser",
	"caddy":                    "Caddy",
	"parser-result-converter":  "parser-result-converter",
	"deepseek-watcher":         "deepseek-watcher",
	"claude-code-gateway":      "Claude Code",
	"codex-gateway":            "Codex",
	"gemini-gateway":           "Google Gemini",
	"pi-harness-gateway":       "Pi",
	"deepseek-harness-gateway": "DeepSeek Harness",
}

// restartLocks serialises restarts per source; a second request while one runs gets 409.
var restartLocks = func() map[string]*sync.Mutex {
	locks := make(map[string]*sync.Mutex, len(restartTargets))
	for id := range restartTargets {
		locks[id] = &sync.Mutex{}
	}
	return locks
}()

var (
	restartTimeout = 3 * time.Minute
	stopWait       = 20 * time.Second
	startWait      = 2 * time.Minute // the start task compiles with `go run` first
	startupSettle  = 3 * time.Second // a worker answers build-info before it subscribes
	pollInterval   = 500 * time.Millisecond
	runMise        = func(ctx context.Context, dir string, task string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "mise", "run", task)
		cmd.Dir = dir
		// Detach into a new session so backgrounded workers (doc-processor, etc.)
		// do not share server.exe's process group and get killed when air reloads it.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return cmd.CombinedOutput()
	}
	pidAlive = func(pid int) bool {
		err := syscall.Kill(pid, 0)
		return err == nil || err == syscall.EPERM
	}
	listInstances = func(ctx context.Context, executable string) ([]buildinfo.Process, error) {
		return buildinfo.ListInstances(ctx, executable, 750*time.Millisecond)
	}
	hostOS      = runtime.GOOS
	processName = func(pid int) string {
		out, err := exec.Command("ps", "-o", "comm=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return ""
		}
		return string(out)
	}
	processCommand = func(pid int) string {
		out, err := exec.Command("ps", "-o", "args=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return ""
		}
		return string(out)
	}
	signalTerm = func(pid int) error { return syscall.Kill(pid, syscall.SIGTERM) }
	parentPID  = func(pid int) int {
		out, err := exec.Command("ps", "-o", "ppid=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return 0
		}
		parent, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		return parent
	}
)

var ansiEscape = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func chenwebRoot() string {
	if dir := appconfig.GetConfigDir(); dir != "" {
		return dir
	}
	dir, _ := os.Getwd()
	return dir
}

func readPID(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return pid
}

// waitGone waits until pid has exited so the new instance does not start on a busy port.
func waitGone(ctx context.Context, pid int) error {
	deadline := time.Now().Add(stopWait)
	for pidAlive(pid) {
		if time.Now().After(deadline) {
			return context.DeadlineExceeded
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return nil
}

// sameExecutable reports whether ps's command name belongs to executable. Linux cuts
// the name to 15 characters, and builds in .cache carry an .exe suffix.
func sameExecutable(comm, executable string) bool {
	name := filepath.Base(strings.TrimSpace(comm))
	for _, want := range []string{executable, executable + ".exe"} {
		if name == want || (len(name) == 15 && strings.HasPrefix(want, name)) {
			return true
		}
	}
	return false
}

// stopInstances stops every instance of name running on this machine and waits for
// each to exit. Instances are found by asking them over NATS, so one started any way
// (start.sh in a terminal, mise, go run) is found, and the pid is the service binary's
// own: SIGTERM to a `go run` wrapper exits the wrapper and leaves the binary running.
// It asks again after each round, since an earlier broken restart may have left more
// than one instance.
func stopInstances(ctx context.Context, name string, out *bytes.Buffer) error {
	for range 5 {
		instances, err := listInstances(ctx, name)
		if err != nil {
			return fmt.Errorf("find running %s over NATS: %w", name, err)
		}
		if len(instances) == 0 {
			return nil
		}
		for _, p := range instances {
			if p.PID <= 0 || !sameExecutable(processName(p.PID), name) {
				return fmt.Errorf("%s answered with pid %d, which is not a %s process on this machine; stop it where it runs", name, p.PID, name)
			}
		}
		for _, p := range instances {
			if err := signalTerm(p.PID); err != nil && !errors.Is(err, syscall.ESRCH) {
				return fmt.Errorf("stop %s (pid %d): %w", name, p.PID, err)
			}
			fmt.Fprintf(out, "stopping %s (pid %d)\n", name, p.PID)
		}
		for _, p := range instances {
			if err := waitGone(ctx, p.PID); err != nil {
				return fmt.Errorf("%s (pid %d) has not exited after %s; it may still be finishing in-flight work, so try again once it exits: %w", name, p.PID, stopWait, err)
			}
		}
	}
	return fmt.Errorf("%s is still running after five stop rounds", name)
}

// waitStarted waits until the new instance answers over NATS and is still alive
// startupSettle later, since a worker answers before it subscribes and can exit then.
// The start task's pid file names the `go run` wrapper, which exits with the service.
func waitStarted(ctx context.Context, root, name string) (int, error) {
	wrapper := readPID(filepath.Join(root, ".cache", name+".pid"))
	deadline := time.Now().Add(startWait)
	for {
		instances, err := listInstances(ctx, name)
		if err == nil && len(instances) > 0 {
			pid := instances[0].PID
			if err := sleepCtx(ctx, startupSettle); err != nil {
				return 0, err
			}
			if !pidAlive(pid) {
				return 0, fmt.Errorf("%s (pid %d) exited during startup", name, pid)
			}
			return pid, nil
		}
		if wrapper > 0 && !pidAlive(wrapper) {
			return 0, fmt.Errorf("%s exited during startup", name)
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("%s did not answer within %s of starting", name, startWait)
		}
		if err := sleepCtx(ctx, pollInterval); err != nil {
			return 0, err
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// logTail returns the last lines of the start task's log without terminal colours.
func logTail(path string, lines int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	all := strings.Split(strings.TrimRight(ansiEscape.ReplaceAllString(string(data), ""), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return "--- last lines of " + path + " ---\n" + strings.Join(all, "\n") + "\n"
}

func chenwebRestartPendingPath(root string) string {
	return filepath.Join(root, ".cache", "chenweb-restarting")
}

func markChenWebRestartPending(root string) error {
	p := chenwebRestartPendingPath(root)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(time.Now().Format(time.RFC3339Nano)), 0644)
}

func clearChenWebRestartPending(root string) {
	_ = os.Remove(chenwebRestartPendingPath(root))
}

// FinishPendingRestart writes the ChenWeb restart-finished marker if a restart
// was initiated via the system monitor before this process started.
func FinishPendingRestart() {
	p := chenwebRestartPendingPath(chenwebRoot())
	if _, err := os.Stat(p); err != nil {
		return
	}
	_ = os.Remove(p)
	_ = writeRestartMarker("chenweb", false)
}

func writeRestartMarker(id string, begin bool) error {
	displayName, ok := restartLogNames[id]
	if !ok {
		return nil
	}
	selected, ok := selectSources(id)
	if !ok || len(selected) == 0 {
		return nil
	}
	logPath := sourcePath(selected[0])
	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	defer f.Close()

	endsWithNewline := true
	if st, err := f.Stat(); err == nil && st.Size() > 0 {
		var last [1]byte
		if n, err := f.ReadAt(last[:], st.Size()-1); err == nil && n == 1 {
			endsWithNewline = last[0] == '\n'
		}
	}

	var line string
	if begin {
		if endsWithNewline {
			line = fmt.Sprintf("\n===== Restart %s begin =====\n\n", displayName)
		} else {
			line = fmt.Sprintf("\n\n===== Restart %s begin =====\n\n", displayName)
		}
	} else {
		if endsWithNewline {
			line = fmt.Sprintf("===== Restart %s finished - Servier is ready! =====\n\n", displayName)
		} else {
			line = fmt.Sprintf("\n===== Restart %s finished - Servier is ready! =====\n\n", displayName)
		}
	}
	_, err = f.WriteString(line)
	return err
}

// restartService stops the service, waits for its old process to exit and starts it
// again, reporting success only once the new instance is running.
func restartService(ctx context.Context, root string, t restartTarget) ([]byte, error) {
	_ = writeRestartMarker(restartSourceID(t), true)
	out, err := runRestartService(ctx, root, t)
	if err == nil {
		_ = writeRestartMarker(restartSourceID(t), false)
	}
	return out, err
}

func restartSourceID(t restartTarget) string {
	if t.name == "nats-server" {
		return "nats"
	}
	return t.name
}

func runRestartService(ctx context.Context, root string, t restartTarget) ([]byte, error) {
	if t.name == "mirage" {
		_ = archiveSourceLog("mirage", time.Now())
		return restartMirage(ctx)
	}
	if isDeploy() || usesSystemd(t.name) || (t.name == "nats-server" && usesSystemd("nats")) {
		_ = archiveSourceLog(restartSourceID(t), time.Now())
		_ = writeRestartMarker(restartSourceID(t), true)
		return deployment.RestartUnit(ctx, t.name)
	}
	if t.name == "caddy" || t.name == "nats-server" || t.name == "pdf-parser" || t.name == "deepseek-watcher" || strings.HasSuffix(t.name, "-gateway") {
		return restartLocalService(ctx, root, restartSourceID(t))
	}
	if t.name == "kratos" {
		return restartKratos(ctx, root)
	}
	var out bytes.Buffer
	if err := stopInstances(ctx, t.name, &out); err != nil {
		return out.Bytes(), err
	}
	// The stop task removes the pid file of an earlier start, so the start task does not
	// take the exiting `go run` wrapper for a running service.
	dir := filepath.Join(root, t.dir)
	taskOut, err := runMise(ctx, dir, t.name+"-stop")
	out.Write(taskOut)
	if err != nil {
		return out.Bytes(), err
	}
	_ = archiveSourceLog(restartSourceID(t), time.Now())
	_ = writeRestartMarker(restartSourceID(t), true)
	taskOut, err = runMise(ctx, dir, t.name+"-start")
	out.Write(taskOut)
	if err != nil {
		return out.Bytes(), err
	}
	pid, err := waitStarted(ctx, root, t.name)
	if err != nil {
		out.WriteString(logTail(filepath.Join(root, ".cache", t.name+".log"), 20))
		return out.Bytes(), err
	}
	fmt.Fprintf(&out, "%s is running (pid %d)\n", t.name, pid)
	return out.Bytes(), nil
}

// isKratosServer restricts process discovery to the Kratos serve command.
func isKratosServer(command string) bool {
	fields := strings.Fields(command)
	return len(fields) >= 2 && filepath.Base(fields[0]) == "kratos" && fields[1] == "serve"
}

func kratosDir(root string) string {
	if dir := strings.TrimSpace(os.Getenv("KRATOS_DIR")); dir != "" {
		return dir
	}
	return filepath.Join(filepath.Dir(root), "Kratos")
}

func restartKratos(ctx context.Context, root string) ([]byte, error) {
	dir := kratosDir(root)
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("Kratos directory is unavailable: %w (MID-20261205-84) (ChenWeb#112)", err)
	}
	out, err := exec.CommandContext(ctx, "ps", "-ax", "-o", "pid=", "-o", "command=").Output()
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || !isKratosServer(strings.Join(fields[1:], " ")) {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || !sameExecutable(processName(pid), "kratos") {
			continue
		}
		cwd, err := exec.CommandContext(ctx, "lsof", "-a", "-p", strconv.Itoa(pid), "-d", "cwd", "-Fn").Output()
		if err != nil {
			return nil, fmt.Errorf("cannot identify Kratos working directory: %w (MID-20261205-01)", err)
		}
		matched := false
		for _, row := range strings.Split(string(cwd), "\n") {
			if strings.HasPrefix(row, "n") {
				actual, err := filepath.EvalSymlinks(row[1:])
				matched = err == nil && actual == dir
			}
		}
		if !matched {
			continue
		}
		if err := signalTerm(pid); err != nil && !errors.Is(err, syscall.ESRCH) {
			return nil, err
		}
		if err := waitGone(ctx, pid); err != nil {
			return nil, err
		}
	}
	if conn, err := net.DialTimeout("tcp", "127.0.0.1:4433", 300*time.Millisecond); err == nil {
		conn.Close()
		return nil, fmt.Errorf("Kratos port 4433 is already in use by another process (MID-20261205-22)")
	}
	_ = archiveSourceLog("kratos", time.Now())
	_ = writeRestartMarker("kratos", true)
	logPath := sourcePath(source{id: "kratos", env: "KRATOS_LOG_FILE", fallback: "kratos.log"})
	if err := os.MkdirAll(filepath.Dir(logPath), 0755); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	defer log.Close()
	cmd := exec.Command("mise", "run", "start-kratos")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Dir = dir
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(startWait)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", "127.0.0.1:4433", 300*time.Millisecond)
		if err == nil {
			conn.Close()
			select {
			case err := <-done:
				return nil, fmt.Errorf("Kratos exited during startup: %v (MID-20261205-50)", err)
			default:
			}
			return []byte("Kratos is listening on port 4433\n"), nil
		}
		select {
		case err := <-done:
			return nil, fmt.Errorf("Kratos exited during startup: %v (MID-20261205-57)", err)
		default:
		}
		if err := sleepCtx(ctx, pollInterval); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("Kratos did not start within %s (MID-20261205-64)", startWait)
}

func isGoToolAir(command string) bool {
	fields := strings.Fields(command)
	return len(fields) >= 3 && filepath.Base(fields[0]) == "go" && fields[1] == "tool" && fields[2] == "air"
}

// underAir accepts Air behind a shell wrapper, a direct Air binary, or `go tool air`.
func underAir(pid int) bool {
	for i := 0; i < 8 && pid > 1; i++ {
		name := filepath.Base(strings.TrimSpace(processName(pid)))
		if name == "air" {
			return true
		}
		cmd := strings.TrimSpace(processCommand(pid))
		if isGoToolAir(cmd) {
			return true
		}
		if name != "sh" && name != "bash" && name != "zsh" && !strings.Contains(cmd, "go-build") {
			return false
		}
		next := parentPID(pid)
		if next == pid {
			return false
		}
		pid = next
	}
	return false
}

// usesSystemd permits only known systemd services explicitly configured by the operator on Linux.
func usesSystemd(id string) bool {
	if hostOS != "linux" {
		return false
	}
	if id != "kratos" && id != "nats" && id != "pdf-parser" && id != "caddy" {
		return false
	}
	for _, configured := range strings.Split(os.Getenv("SYSTEM_MONITOR_SYSTEMD_SERVICES"), ",") {
		if strings.TrimSpace(configured) == id {
			return true
		}
	}
	return false
}

func isDeploy() bool {
	return strings.TrimSpace(appconfig.AppConfig.Deployment.Role) == deployment.RoleDeploy
}

// hasRole reports whether the user holds the given role (case-insensitive).
func hasRole(user *ApiTypes.UserInfo, role string) bool {
	if user == nil {
		return false
	}
	for _, r := range user.Roles {
		if strings.EqualFold(strings.TrimSpace(r), role) {
			return true
		}
	}
	return false
}

// isAdmin reports whether the user may use the system monitor.
func isAdmin(user *ApiTypes.UserInfo) bool {
	admin := user.Admin || user.IsOwner
	for _, role := range user.Roles {
		role = strings.ToLower(strings.TrimSpace(role))
		if role == "admin" || role == "root" {
			admin = true
		}
	}
	return admin
}

// stoppedBySelfRestart reports that the restart command was ended by SIGTERM. When the
// service restarts its own unit, systemd stops the service and this command with it, so
// the restart is taking effect (ChenWeb#150).
func stoppedBySelfRestart(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGTERM
}

// Restart handles POST /system-admin/system-monitor/:source/restart.
func Restart(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261116-901")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]any{"status": false})
	}
	if !isAdmin(user) {
		return c.JSON(http.StatusForbidden, map[string]any{"status": false})
	}
	id := c.Param("source")
	if id == "deepseek-watcher" && !hasRole(user, "semos_dev") {
		return c.JSON(http.StatusForbidden, map[string]any{"status": false, "error_msg": "semos_dev role required (MID-20261210-53)"})
	}
	target, ok := restartTargets[id]
	if !ok || !restartAvailable(id, isDeploy()) {
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error_msg": "this service cannot be restarted from the monitor"})
	}
	lock := restartLocks[id]
	if !lock.TryLock() {
		return c.JSON(http.StatusConflict, map[string]any{"status": false, "error_msg": "a restart is already in progress"})
	}
	defer lock.Unlock()

	if id == "chenweb" {
		if !isDeploy() && !underAir(os.Getppid()) {
			return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error_msg": "ChenWeb is not running under Air (MID-20261205-40)"})
		}
		logger.Info("system monitor: ChenWeb restart scheduled (MID-20261205-42)", "loc", "MID-20261205-42")
		_ = writeRestartMarker("chenweb", true)
		_ = archiveSourceLog("chenweb", time.Now())
		_ = writeRestartMarker("chenweb", true)
		_ = markChenWebRestartPending(chenwebRoot())
		go func() {
			logger := loggerutil.CreateDefaultLogger("20261205-394")
			defer logger.Close()
			time.Sleep(500 * time.Millisecond)
			if isDeploy() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				if _, err := deployment.RestartUnit(ctx, "chenweb"); err != nil {
					if stoppedBySelfRestart(err) {
						logger.Info("system monitor: ChenWeb is stopping for its restart (ChenWeb#150) (MID-20261214-04)", "loc", "MID-20261214-04")
						return
					}
					clearChenWebRestartPending(chenwebRoot())
					logger.Error("system monitor: ChenWeb restart failed (MID-20261205-51)", "loc", "MID-20261205-51", "error", err)
				}
				return
			}
			path := filepath.Join(chenwebRoot(), "server", "api", "systemmonitor", "restart-trigger.tpl")
			if err := os.WriteFile(path, []byte(time.Now().Format(time.RFC3339Nano)), 0644); err != nil {
				clearChenWebRestartPending(chenwebRoot())
				logger.Error("system monitor: Air restart failed (MID-20261205-57)", "loc", "MID-20261205-57", "error", err)
			}
		}()
		return c.JSON(http.StatusAccepted, map[string]any{"status": true, "scheduled": true})
	}

	who := user.Email
	if who == "" {
		who = user.UserName
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), restartTimeout)
	defer cancel()
	if id == "gemini-gateway" && c.QueryParam("start_only") == "true" {
		logger.Info("Starting Google Gemini gateway (MID-20261217-54)", "loc", "MID-20261217-54", "user", who)
		if _, err := launchLocalService(ctx, chenwebRoot(), id, false); err != nil {
			logger.Error("Google Gemini gateway start failed (MID-20261217-56)", "loc", "MID-20261217-56", "error", err)
			return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error_msg": err.Error()})
		}
		_ = writeRestartMarker(id, false)
		return c.JSON(http.StatusOK, map[string]any{"status": true})
	}
	logger.Info("system monitor: restarting service", "service", id, "user", who)
	out, err := restartService(ctx, chenwebRoot(), target)
	if err != nil {
		logger.Error("system monitor: restart failed", "service", id, "user", who, "error", err, "output", string(out))
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error_msg": strings.TrimSpace(err.Error() + "\n" + string(out))})
	}
	logger.Info("system monitor: restarted service", "service", id, "user", who)
	return c.JSON(http.StatusOK, map[string]any{"status": true, "output": strings.TrimSpace(string(out))})
}
