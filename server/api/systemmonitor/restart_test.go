package systemmonitor

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/deepdoc/server/buildinfo"
	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

func TestGatewayRestartTargets(t *testing.T) {
	for _, id := range []string{"claude-code-gateway", "codex-gateway", "pi-harness-gateway", "gemini-gateway", "deepseek-harness-gateway"} {
		t.Run(id, func(t *testing.T) {
			if !restartAvailable(id, false) || restartAvailable(id, true) {
				t.Fatal("gateway restart must be available locally only")
			}
			if !localProcessMatches(id, "/usr/local/bin/bun run server.ts") || localProcessMatches(id, "bun run gateway") || localProcessMatches(id, "bun run other.ts") {
				t.Fatal("gateway process matching is incorrect")
			}
			if !localProcessMatches(id, "bun ./server.ts") || !localProcessMatches(id, "bun run ./server.ts") {
				t.Fatal("direct gateway process matching is incorrect")
			}
			if _, ok := selectSources(id); !ok {
				t.Fatal("gateway log source is missing")
			}
		})
	}
}

func TestCodexGatewayRestartStopsExistingListener(t *testing.T) {
	for _, tool := range []string{"bun", "ps", "lsof"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s unavailable", tool)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()
	root := t.TempDir()
	dir := filepath.Join(root, "gateways", "codex")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.ts"), []byte(`Bun.serve({hostname: "127.0.0.1", port: Number(process.env.CODEX_GATEWAY_PORT), fetch: () => new Response("ok")});`), 0644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte("#!/bin/sh\nshift 2\nexec \"$@\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CODEX_GATEWAY_PORT", port)
	t.Setenv("CODEX_GATEWAY_LOG_FILE", filepath.Join(root, "gateway.log"))
	oldStart, oldSettle, oldPoll := startWait, startupSettle, pollInterval
	startWait, startupSettle, pollInterval = 10*time.Second, 100*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { startWait, startupSettle, pollInterval = oldStart, oldSettle, oldPoll })
	old := exec.Command("bun", "./server.ts")
	old.Dir = dir
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	go old.Wait()
	t.Cleanup(func() {
		_ = old.Process.Kill()
		actualDir, _ := filepath.EvalSymlinks(dir)
		pids, _ := localServicePIDs(context.Background(), "codex-gateway", actualDir)
		for _, pid := range pids {
			_ = signalTerm(pid)
		}
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("old gateway did not start")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if out, err := restartLocalService(context.Background(), root, "codex-gateway"); err != nil {
		t.Fatalf("restart: %v %s", err, out)
	}
	if pidAlive(old.Process.Pid) {
		t.Fatal("old gateway is still running")
	}
	actualDir, _ := filepath.EvalSymlinks(dir)
	pids, err := localServicePIDs(context.Background(), "codex-gateway", actualDir)
	if err != nil || len(pids) != 1 || pids[0] == old.Process.Pid {
		t.Fatalf("replacement: %v %v", pids, err)
	}
}

// fakeMachine stands in for a development machine: its processes, the instances that
// answer build-info requests over NATS, and the mise tasks.
type fakeMachine struct {
	root       string
	names      map[int]string // ps command name of each live pid
	answering  map[int]bool   // pids that answer build-info requests
	ignoreTerm map[int]bool   // pids that do not exit on SIGTERM
	signals    []int
	tasks      []string
	onStart    func(m *fakeMachine) // what the start task launches
}

func newFakeMachine(t *testing.T) *fakeMachine {
	t.Helper()
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", t.TempDir())
	m := &fakeMachine{root: t.TempDir(), names: map[int]string{}, answering: map[int]bool{}, ignoreTerm: map[int]bool{}}
	if err := os.MkdirAll(filepath.Join(m.root, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldRun, oldAlive, oldList, oldName, oldTerm := runMise, pidAlive, listInstances, processName, signalTerm
	oldStop, oldStart, oldSettle, oldPoll := stopWait, startWait, startupSettle, pollInterval
	t.Cleanup(func() {
		runMise, pidAlive, listInstances, processName, signalTerm = oldRun, oldAlive, oldList, oldName, oldTerm
		stopWait, startWait, startupSettle, pollInterval = oldStop, oldStart, oldSettle, oldPoll
	})
	stopWait, startWait, startupSettle, pollInterval = 100*time.Millisecond, 200*time.Millisecond, 0, time.Millisecond

	listInstances = func(_ context.Context, executable string) ([]buildinfo.Process, error) {
		var out []buildinfo.Process
		for pid := range m.answering {
			out = append(out, buildinfo.Process{Executable: executable, Status: "running", PID: pid})
		}
		slices.SortFunc(out, func(a, b buildinfo.Process) int { return a.PID - b.PID })
		return out, nil
	}
	processName = func(pid int) string { return m.names[pid] }
	pidAlive = func(pid int) bool { _, ok := m.names[pid]; return ok }
	signalTerm = func(pid int) error {
		m.signals = append(m.signals, pid)
		if !m.ignoreTerm[pid] {
			delete(m.names, pid)
			delete(m.answering, pid)
		}
		return nil
	}
	runMise = func(_ context.Context, _ string, task string) ([]byte, error) {
		m.tasks = append(m.tasks, task)
		if strings.HasSuffix(task, "-start") && m.onStart != nil {
			m.onStart(m)
		}
		return []byte(task + " ok\n"), nil
	}
	return m
}

func (m *fakeMachine) run(pid int, name string, answers bool) {
	m.names[pid] = name
	if answers {
		m.answering[pid] = true
	}
}

func (m *fakeMachine) writePIDFile(t *testing.T, name string, pid int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(m.root, ".cache", name+".pid"), []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// startsInstance makes the start task launch a `go run` wrapper (pid file) and the
// service binary under it.
func startsInstance(t *testing.T, name string, wrapper, pid int) func(*fakeMachine) {
	return func(m *fakeMachine) {
		m.writePIDFile(t, name, wrapper)
		m.run(wrapper, "go", false)
		m.run(pid, "/var/folders/kz/T/go-build2/b001/exe/"+name, true)
	}
}

// An instance started from a terminal (start.sh → `mise doc-processor-run`) writes no
// pid file; the restart must still stop it instead of starting a second one.
func TestRestartStopsInstanceStartedOutsideMise(t *testing.T) {
	m := newFakeMachine(t)
	m.run(501, "/var/folders/kz/T/go-build1/b001/exe/doc-processor", true)
	m.onStart = startsInstance(t, "doc-processor", 700, 777)

	out, err := restartService(context.Background(), m.root, restartTargets["doc-processor"])
	if err != nil {
		t.Fatalf("restart: %v\n%s", err, out)
	}
	if !slices.Equal(m.signals, []int{501}) {
		t.Fatalf("signals = %v, want SIGTERM to the running binary 501", m.signals)
	}
	if !slices.Equal(m.tasks, []string{"doc-processor-stop", "doc-processor-start"}) {
		t.Fatalf("tasks = %v", m.tasks)
	}
	if !strings.Contains(string(out), "pid 777") {
		t.Fatalf("output does not name the new instance:\n%s", out)
	}
}

// An earlier broken restart can leave several instances running; all are stopped.
func TestRestartStopsEveryRunningInstance(t *testing.T) {
	m := newFakeMachine(t)
	m.run(501, "/var/folders/kz/T/go-build1/b001/exe/doc-service", true)
	m.run(502, "/Users/me/ChenWeb/.cache/doc-service.exe", true)
	m.onStart = startsInstance(t, "doc-service", 700, 777)

	if out, err := restartService(context.Background(), m.root, restartTargets["doc-service"]); err != nil {
		t.Fatalf("restart: %v\n%s", err, out)
	}
	if !slices.Equal(m.signals, []int{501, 502}) {
		t.Fatalf("signals = %v", m.signals)
	}
}

func TestRestartStartsServiceThatIsNotRunning(t *testing.T) {
	m := newFakeMachine(t)
	m.writePIDFile(t, "parser-result-converter", 4242) // stale
	m.onStart = startsInstance(t, "parser-result-converter", 700, 777)

	if out, err := restartService(context.Background(), m.root, restartTargets["parser-result-converter"]); err != nil {
		t.Fatalf("restart: %v\n%s", err, out)
	}
	if len(m.signals) != 0 {
		t.Fatalf("signals = %v, want none", m.signals)
	}
	if !slices.Equal(m.tasks, []string{"parser-result-converter-stop", "parser-result-converter-start"}) {
		t.Fatalf("tasks = %v", m.tasks)
	}
}

// The start task returns as soon as it has launched the process in the background, so
// a process that exits during startup must be reported as a failure, with its log.
func TestRestartReportsInstanceThatExitsDuringStartup(t *testing.T) {
	m := newFakeMachine(t)
	m.onStart = func(m *fakeMachine) {
		m.writePIDFile(t, "doc-processor", 700) // the wrapper has already exited
		log := "\x1b[91mERROR\x1b[0m subscribe failed: consumer is already bound to a subscription\ndoc processor stopped\n"
		if err := os.WriteFile(filepath.Join(m.root, ".cache", "doc-processor.log"), []byte(log), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out, err := restartService(context.Background(), m.root, restartTargets["doc-processor"])
	if err == nil {
		t.Fatalf("restart succeeded although the new instance exited:\n%s", out)
	}
	if !strings.Contains(string(out), "ERROR subscribe failed: consumer is already bound") {
		t.Fatalf("output lacks the startup log:\n%s", out)
	}
	if strings.Contains(string(out), "\x1b") {
		t.Fatalf("output keeps terminal colour codes:\n%q", out)
	}
}

func TestRestartReportsInstanceThatExitsAfterAnswering(t *testing.T) {
	m := newFakeMachine(t)
	m.onStart = func(m *fakeMachine) {
		m.writePIDFile(t, "doc-processor", 700)
		m.run(700, "go", false)
		m.answering[777] = true // answers once, but is no longer alive
	}
	if out, err := restartService(context.Background(), m.root, restartTargets["doc-processor"]); err == nil {
		t.Fatalf("restart succeeded although the new instance exited:\n%s", out)
	}
}

// A NATS reply names a pid; only a local process of that service may be signalled.
func TestRestartRefusesPIDOfAnotherProgram(t *testing.T) {
	m := newFakeMachine(t)
	m.run(501, "/usr/bin/vim", true)

	if _, err := restartService(context.Background(), m.root, restartTargets["doc-processor"]); err == nil {
		t.Fatal("restart succeeded although the reported pid is not doc-processor")
	}
	if len(m.signals) != 0 || len(m.tasks) != 0 {
		t.Fatalf("signals = %v, tasks = %v; want neither", m.signals, m.tasks)
	}
}

func TestRestartServiceWaitsForOldProcess(t *testing.T) {
	m := newFakeMachine(t)
	m.run(99, "/var/folders/kz/T/go-build1/b001/exe/doc-processor", true)
	m.ignoreTerm[99] = true // still finishing in-flight work

	if _, err := restartService(context.Background(), m.root, restartTargets["doc-processor"]); err == nil {
		t.Fatal("restart succeeded while the old process was still alive")
	}
	if len(m.tasks) != 0 {
		t.Fatalf("tasks ran after a failed stop wait: %v", m.tasks)
	}
}

func TestSameExecutable(t *testing.T) {
	cases := []struct {
		comm, executable string
		want             bool
	}{
		{"/var/folders/kz/T/go-build1/b001/exe/doc-processor", "doc-processor", true},
		{"/Users/me/ChenWeb/.cache/doc-processor.exe", "doc-processor", true},
		{"doc-processor\n", "doc-processor", true},
		{"parser-result-c", "parser-result-converter", true}, // Linux truncates to 15
		{"doc-processor.e", "doc-processor", true},           // Linux, .exe build
		{"doc-processor-old", "doc-processor", false},
		{"doc-service", "doc-processor", false},
		{"/usr/bin/vim", "doc-processor", false},
		{"", "doc-processor", false},
	}
	for _, c := range cases {
		if got := sameExecutable(c.comm, c.executable); got != c.want {
			t.Errorf("sameExecutable(%q, %q) = %v, want %v", c.comm, c.executable, got, c.want)
		}
	}
}

func TestRestartTargetsAreNotTheWholeList(t *testing.T) {
	for _, id := range []string{"sshd", "doc-service;rm"} {
		if _, ok := restartTargets[id]; ok {
			t.Errorf("%q should not be restartable from the monitor", id)
		}
	}
	for id, target := range restartTargets {
		if _, ok := restartLocks[id]; !ok {
			t.Errorf("no restart lock for %q", id)
		}
		if target.name != id && id != "nats" {
			t.Errorf("%q: task prefix %q must match the source id", id, target.name)
		}
	}
}

func TestRestartServiceOnDeploymentMachine(t *testing.T) {
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", t.TempDir())
	dir := t.TempDir()
	sudo := filepath.Join(dir, "sudo")
	if err := os.WriteFile(sudo, []byte("#!/bin/sh\nprintf '%s\n' \"$*\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	oldRole := appconfig.AppConfig.Deployment.Role
	appconfig.AppConfig.Deployment.Role = "deploy"
	t.Cleanup(func() { appconfig.AppConfig.Deployment.Role = oldRole })
	out, err := restartService(context.Background(), t.TempDir(), restartTargets["doc-processor"])
	if err != nil {
		t.Fatalf("restart: %v", err)
	}
	if string(out) != "-n /bin/systemctl restart doc-processor\n" {
		t.Fatalf("output = %q", out)
	}
}

func TestAdditionalRestartTargets(t *testing.T) {
	for _, id := range []string{"chenweb", "kratos", "nats", "pdf-parser"} {
		if _, ok := restartTargets[id]; !ok {
			t.Errorf("%s must be restartable", id)
		}
	}
}

func TestKratosProcessIdentification(t *testing.T) {
	for _, tc := range []struct {
		command string
		want    bool
	}{
		{"./src/kratos/kratos serve --config ./kratos/kratos.yml --dev", true},
		{"/usr/bin/kratos migrate sql", false},
		{"/usr/bin/other serve kratos", false},
	} {
		if got := isKratosServer(tc.command); got != tc.want {
			t.Errorf("%q: got %v", tc.command, got)
		}
	}
}

func TestDeploymentRestartUsesCorrectUnits(t *testing.T) {
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	old := appconfig.AppConfig.Deployment.Role
	appconfig.AppConfig.Deployment.Role = "deploy"
	t.Cleanup(func() { appconfig.AppConfig.Deployment.Role = old })
	for id, unit := range map[string]string{"kratos": "kratos", "nats": "nats-server", "pdf-parser": "pdf-parser"} {
		out, err := restartService(context.Background(), t.TempDir(), restartTargets[id])
		if err != nil || string(out) != "-n /bin/systemctl restart "+unit+"\n" {
			t.Errorf("%s: %q %v", id, out, err)
		}
	}
}

func TestAirSupervisorMayBeBehindShell(t *testing.T) {
	oldName, oldCmd, oldParent := processName, processCommand, parentPID
	t.Cleanup(func() { processName, processCommand, parentPID = oldName, oldCmd, oldParent })
	processName = func(pid int) string { return map[int]string{10: "sh", 20: "air", 30: "init"}[pid] }
	processCommand = func(pid int) string { return map[int]string{10: "sh", 20: "air", 30: "init"}[pid] }
	parentPID = func(pid int) int { return map[int]int{10: 20, 20: 30}[pid] }
	if !underAir(10) {
		t.Fatal("Air behind shell was not found")
	}
	if underAir(30) {
		t.Fatal("unrelated supervisor accepted")
	}
}

func TestAirSupervisorViaGoToolAir(t *testing.T) {
	oldName, oldCmd, oldParent := processName, processCommand, parentPID
	t.Cleanup(func() { processName, processCommand, parentPID = oldName, oldCmd, oldParent })
	processName = func(pid int) string {
		return map[int]string{
			10: "/Users/dev/.cache/go-build/a0/a0c3bad78d4cf63707b9f1a3279ff7a2e624e3e80d0cf93",
			20: "go",
			30: "zsh",
		}[pid]
	}
	processCommand = func(pid int) string {
		return map[int]string{
			10: "/Users/dev/.cache/go-build/a0/a0c3bad78d4cf63707b9f1a3279ff7a2e624e3e80d0cf93",
			20: "/usr/local/go/bin/go tool air",
			30: "zsh",
		}[pid]
	}
	parentPID = func(pid int) int { return map[int]int{10: 20, 20: 30}[pid] }
	if !underAir(10) {
		t.Fatal("go tool air supervisor was not found")
	}
	if underAir(30) {
		t.Fatal("unrelated shell accepted")
	}
}

func TestSystemdRestartOverrides(t *testing.T) {
	oldOS := hostOS
	hostOS = "linux"
	t.Cleanup(func() { hostOS = oldOS })
	t.Setenv("SYSTEM_MONITOR_SYSTEMD_SERVICES", "kratos,nats")
	if !usesSystemd("kratos") || !usesSystemd("nats") {
		t.Fatal("configured systemd services not selected")
	}
	if usesSystemd("chenweb") || usesSystemd("unknown") {
		t.Fatal("unconfigured unit selected")
	}
}

func TestSystemdRestartIgnoredOffLinux(t *testing.T) {
	oldOS := hostOS
	hostOS = "darwin"
	t.Cleanup(func() { hostOS = oldOS })
	t.Setenv("SYSTEM_MONITOR_SYSTEMD_SERVICES", "kratos,nats,caddy,pdf-parser")
	for _, id := range []string{"kratos", "nats", "caddy", "pdf-parser"} {
		if usesSystemd(id) {
			t.Fatalf("usesSystemd(%q) should be false on %s", id, hostOS)
		}
	}
}

func TestConfiguredLinuxSystemdRestartsUseMappedUnit(t *testing.T) {
	oldOS := hostOS
	hostOS = "linux"
	t.Cleanup(func() { hostOS = oldOS })
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", t.TempDir())
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("SYSTEM_MONITOR_SYSTEMD_SERVICES", "kratos,nats")
	old := appconfig.AppConfig.Deployment.Role
	appconfig.AppConfig.Deployment.Role = "build"
	t.Cleanup(func() { appconfig.AppConfig.Deployment.Role = old })
	for id, unit := range map[string]string{"kratos": "kratos", "nats": "nats-server"} {
		out, err := restartService(context.Background(), t.TempDir(), restartTargets[id])
		if err != nil || string(out) != "-n /bin/systemctl restart "+unit+"\n" {
			t.Errorf("%s: %q %v", id, out, err)
		}
	}
}

func TestKratosDir(t *testing.T) {
	t.Setenv("KRATOS_DIR", "")
	if got, want := kratosDir("/workspace/ChenWeb"), "/workspace/Kratos"; got != want {
		t.Fatalf("kratosDir default = %q, want %q", got, want)
	}

	t.Setenv("KRATOS_DIR", "  /opt/custom/Kratos  ")
	if got, want := kratosDir("/workspace/ChenWeb"), "/opt/custom/Kratos"; got != want {
		t.Fatalf("kratosDir override = %q, want %q", got, want)
	}
}

func TestLocalMonitorServicesAreRestartable(t *testing.T) {
	for _, id := range []string{"nats", "pdf-parser", "caddy"} {
		if !restartAvailable(id, false) {
			t.Errorf("%s should be restartable locally", id)
		}
	}
	if restartAvailable("caddy", true) {
		t.Fatal("Caddy is not installed on production")
	}
}

func TestLocalServiceProcessMatching(t *testing.T) {
	for _, tc := range []struct {
		id, command string
		want        bool
	}{
		{"nats", "/tmp/nets-server --user example", true},
		{"nats", "/usr/bin/nats-server -js", false},
		{"caddy", "caddy run --config Caddyfile", true},
		{"caddy", "caddy version", false},
		{"pdf-parser", "./.venv/bin/python ./pdf_parser.py", true},
		{"pdf-parser", "python unrelated.py", false},
	} {
		if got := localProcessMatches(tc.id, tc.command); got != tc.want {
			t.Errorf("%s %q: got %v", tc.id, tc.command, got)
		}
	}
}

func TestPDFParserRestartRunsInBackground(t *testing.T) {
	for _, tool := range []string{"python3", "ps", "lsof"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s unavailable", tool)
		}
	}
	root := t.TempDir()
	dir := filepath.Join(root, "python", "pdf-parser")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pdf_parser.py"), []byte("import time\nwhile True: time.sleep(1)\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dir, _ = filepath.EvalSymlinks(dir)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "mise"), []byte("#!/bin/sh\nexec python3 ./pdf_parser.py\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("PDF_PARSER_LOG_FILE", filepath.Join(root, "parser.log"))
	oldStart, oldSettle, oldPoll := startWait, startupSettle, pollInterval
	startWait, startupSettle, pollInterval = 10*time.Second, 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() {
		startWait, startupSettle, pollInterval = oldStart, oldSettle, oldPoll
		pids, _ := localServicePIDs(context.Background(), "pdf-parser", dir)
		for _, pid := range pids {
			_ = signalTerm(pid)
		}
	})
	if out, err := restartLocalService(context.Background(), root, "pdf-parser"); err != nil {
		t.Fatalf("start: %v %s", err, out)
	}
	first, err := localServicePIDs(context.Background(), "pdf-parser", dir)
	if err != nil || len(first) != 1 {
		t.Fatalf("first: %v %v", first, err)
	}
	if out, err := restartLocalService(context.Background(), root, "pdf-parser"); err != nil {
		t.Fatalf("restart: %v %s", err, out)
	}
	second, err := localServicePIDs(context.Background(), "pdf-parser", dir)
	if err != nil || len(second) != 1 || second[0] == first[0] {
		t.Fatalf("replacement: %v %v (old %v)", second, err, first)
	}
}

func TestRestartWritesBeginAndFinishedMarkers(t *testing.T) {
	m := newFakeMachine(t)
	logRoot := os.Getenv("SYSTEM_MONITOR_LOG_ROOT")
	t.Setenv("DOC_PROCESSOR_LOG_DIR", filepath.Join(logRoot, "doc-processor"))
	logFile := filepath.Join(logRoot, "doc-processor", "app.log")
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logFile, []byte("prior log line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.onStart = func(m *fakeMachine) {
		startsInstance(t, "doc-processor", 700, 777)(m)
		f, err := os.OpenFile(logFile, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("new instance started\n")
		_ = f.Close()
	}

	if out, err := restartService(context.Background(), m.root, restartTargets["doc-processor"]); err != nil {
		t.Fatalf("restart: %v\n%s", err, out)
	}
	got, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	want := "\n===== Restart Doc Processor begin =====\n\nnew instance started\n===== Restart Doc Processor finished - Servier is ready! =====\n\n"
	if string(got) != want {
		t.Fatalf("active log content:\ngot:  %q\nwant: %q", string(got), want)
	}
	tabs := listLogTabs("doc-processor")
	if len(tabs) != 1 {
		t.Fatalf("expected 1 archived tab, got %d", len(tabs))
	}
	archived, err := os.ReadFile(filepath.Join(historyDir("doc-processor"), tabs[0].ID+".log"))
	if err != nil {
		t.Fatal(err)
	}
	wantArchived := "prior log line\n\n===== Restart Doc Processor begin =====\n\n"
	if string(archived) != wantArchived {
		t.Fatalf("archived log content:\ngot:  %q\nwant: %q", string(archived), wantArchived)
	}
}

func TestRestartMarkersFormattingAndTargets(t *testing.T) {
	logRoot := t.TempDir()
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", logRoot)
	t.Setenv("NATS_LOG_FILE", filepath.Join(logRoot, "nats.log"))

	// An unlisted process does not get markers.
	if err := writeRestartMarker("unlisted", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(logRoot, "nats.log")); !os.IsNotExist(err) {
		t.Fatalf("nats.log should not be created, got err=%v", err)
	}

	// File not ending in newline still gets an empty line before begin and after finished.
	caddyLog := filepath.Join(logRoot, "caddy.log")
	t.Setenv("CADDY_LOG_FILE", caddyLog)
	if err := os.WriteFile(caddyLog, []byte("no-trailing-nl"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeRestartMarker("caddy", true); err != nil {
		t.Fatal(err)
	}
	if err := writeRestartMarker("caddy", false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(caddyLog)
	if err != nil {
		t.Fatal(err)
	}
	want := "no-trailing-nl\n\n===== Restart Caddy begin =====\n\n===== Restart Caddy finished - Servier is ready! =====\n\n"
	if string(got) != want {
		t.Fatalf("caddy log:\ngot:  %q\nwant: %q", string(got), want)
	}

	// All 7 requested processes map to their expected names.
	expected := map[string]string{
		"chenweb":                 "ChenWeb",
		"doc-processor":           "Doc Processor",
		"kratos":                  "Kratos",
		"doc-service":             "Doc Service",
		"pdf-parser":              "pdf-parser",
		"caddy":                   "Caddy",
		"parser-result-converter": "parser-result-converter",
	}
	for id, name := range expected {
		if gotName := restartLogNames[id]; gotName != name {
			t.Errorf("restartLogNames[%q] = %q, want %q", id, gotName, name)
		}
	}
}

func TestChenWebFinishPendingRestart(t *testing.T) {
	logRoot := t.TempDir()
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", logRoot)
	t.Setenv("GO_BACKEND_LOG_DIR", filepath.Join(logRoot, "chenweb"))
	root := t.TempDir()
	t.Chdir(root)

	if err := writeRestartMarker("chenweb", true); err != nil {
		t.Fatal(err)
	}
	if err := markChenWebRestartPending(root); err != nil {
		t.Fatal(err)
	}
	FinishPendingRestart()
	if _, err := os.Stat(chenwebRestartPendingPath(root)); !os.IsNotExist(err) {
		t.Fatalf("pending marker should be removed, err=%v", err)
	}
	got, err := os.ReadFile(filepath.Join(logRoot, "chenweb", "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	want := "\n===== Restart ChenWeb begin =====\n\n===== Restart ChenWeb finished - Servier is ready! =====\n\n"
	if string(got) != want {
		t.Fatalf("chenweb log:\ngot:  %q\nwant: %q", string(got), want)
	}
}

func TestDeepseekWatcherRestartableAndRoleGated(t *testing.T) {
	if !restartAvailable("deepseek-watcher", false) {
		t.Fatal("deepseek-watcher should be restartable on local dev")
	}
	if restartAvailable("deepseek-watcher", true) {
		t.Fatal("deepseek-watcher should not be restartable in deploy mode")
	}
	if !localProcessMatches("deepseek-watcher", "bash /Users/cding/Workspace/ChenWeb/scripts/deepseek-traffic-watch.sh") {
		t.Fatal("expected deepseek-traffic-watch.sh command to match")
	}
	if localProcessMatches("deepseek-watcher", "bash /tmp/other.sh") {
		t.Fatal("unexpected match for unrelated script")
	}
	if hasRole(&ApiTypes.UserInfo{Roles: []string{"admin"}}, "semos_dev") {
		t.Fatal("admin alone should not satisfy semos_dev")
	}
	if !hasRole(&ApiTypes.UserInfo{Roles: []string{"semos_dev"}}, "semos_dev") {
		t.Fatal("semos_dev role should satisfy hasRole")
	}
}

func TestGeminiMonitorColdStart(t *testing.T) {
	if _, err := exec.LookPath("bun"); err != nil {
		t.Skip("requires bun")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()
	root := t.TempDir()
	dir := filepath.Join(root, "gateways", "gemini")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.ts"), []byte(`Bun.serve({hostname:"127.0.0.1",port:Number(process.env.GEMINI_GATEWAY_PORT),fetch:()=>Response.json({status:"ok",harness:"gemini"})});`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "mise"), []byte("#!/bin/sh\nshift 2\nexec \"$@\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GEMINI_GATEWAY_PORT", port)
	t.Setenv("GEMINI_GATEWAY_LOG_FILE", filepath.Join(root, "gemini.log"))
	t.Setenv("GEMINI_GATEWAY_URL", "http://127.0.0.1:"+port)
	t.Setenv("GEMINI_GATEWAY_SECRET", "fixture")
	ctx := context.Background()
	const id = "gemini-gateway"
	actual, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pids, _ := localServicePIDs(ctx, id, actual)
		for _, pid := range pids {
			_ = signalTerm(pid)
		}
	})
	if _, err := launchLocalService(ctx, root, id, false); err != nil {
		t.Fatal(err)
	}
	if !geminiGatewayHealth(ctx).OK {
		t.Fatal("test gateway failed health check")
	}
	pids, err := localServicePIDs(ctx, id, actual)
	if err != nil || len(pids) != 1 {
		t.Fatalf("expected one service, got %v %v", pids, err)
	}
	if _, err := launchLocalService(ctx, root, id, false); err == nil || !pidAlive(pids[0]) {
		t.Fatal("duplicate start must leave the running service alone")
	}
}
