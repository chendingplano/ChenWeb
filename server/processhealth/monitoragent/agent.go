// Package monitoragent keeps the process monitor running on macOS without any manual step.
// The server calls Start when it launches. Start installs the monitor as a per-user
// LaunchAgent that launchd runs every 15 seconds, and loads it when it is not loaded. The job
// file names the server's process ID: when that process is gone the monitor unloads itself,
// so a stopped server never leaves a checker raising false alarms. Linux does not need this
// package: systemd timers run the monitor there, and it must keep running when the server is down.
package monitoragent

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"text/template"
	"time"

	"github.com/chendingplano/deepdoc/server/processhealth"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// Label is the launchd label of the monitor agent.
const Label = "me.semos.process-monitor"

//go:embed services.darwin.json
var defaultServices []byte

// Runner runs an external command. Tests replace it.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Config holds every path and command Ensure uses.
type Config struct {
	HealthRoot    string // reports/, monitor/ and the service list live here
	MonitorBin    string // the built process-monitor executable
	AgentDir      string // normally ~/Library/LaunchAgents
	UID           int
	ParentPID     int               // the server's process ID; the monitor stops when it is gone
	AppDir        string            // application directory with .env and config.toml; enables alert table delivery
	ClickHouseEnv map[string]string // optional remote endpoint; plist is private
	Run           Runner
}

func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// DefaultConfig finds the monitor next to the running server executable (mise build-server
// builds both into .cache); PROCESS_MONITOR_BIN overrides it.
func DefaultConfig() (Config, error) {
	root := processhealth.DefaultRoot()
	if root == "" {
		return Config{}, fmt.Errorf("no per-user health folder is available (MID-20261210-51)")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Config{}, err
	}
	bin := os.Getenv("PROCESS_MONITOR_BIN")
	if bin == "" {
		exe, err := os.Executable()
		if err != nil {
			return Config{}, err
		}
		bin = filepath.Join(filepath.Dir(exe), "process-monitor")
	}
	// The server runs from the application directory (it loads ./.env from there).
	appDir, _ := os.Getwd()
	if _, err := os.Stat(filepath.Join(appDir, ".env")); err != nil {
		appDir = ""
	}
	return Config{HealthRoot: root, MonitorBin: bin, AgentDir: filepath.Join(home, "Library", "LaunchAgents"), UID: os.Getuid(), ParentPID: os.Getpid(), AppDir: appDir, ClickHouseEnv: clickHouseEnvironment(), Run: execRunner}, nil
}

var plistTemplate = template.Must(template.New("plist").Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>{{.Label}}</string>
  <key>ProgramArguments</key>
  <array>
    <string>{{.Bin}}</string>
    <string>--reports</string><string>{{.Reports}}</string>
    <string>--state</string><string>{{.State}}</string>
    <string>--services</string><string>{{.Services}}</string>
{{- if .ParentPID}}
    <string>--parent</string><string>{{.ParentPID}}</string>
    <string>--agent-plist</string><string>{{.Plist}}</string>
{{- end}}
{{- if .AppDir}}
    <string>--app-dir</string><string>{{.AppDir}}</string>
{{- end}}
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>SHARED_LIB_CONFIG_DIR</key><string>{{.LibConfig}}</string>
    <key>FILE_LOGGER</key><string>lumberjack</string>
    <key>LOG_FILE_DIR</key><string>{{.Logs}}</string>
    <key>MAX_AGE_IN_DAYS</key><string>7</string>
    <key>MAX_SIZE_IN_MB</key><string>10</string>
    <key>NUM_LOG_FILES</key><string>3</string>
{{- range $key, $value := .ClickHouseEnv}}
    <key>{{$key}}</key><string>{{$value}}</string>
{{- end}}
  </dict>
  <key>StartInterval</key><integer>15</integer>
  <key>RunAtLoad</key><true/>
</dict>
</plist>
`))

func parentArg(pid int) string {
	if pid <= 0 {
		return ""
	}
	return strconv.Itoa(pid)
}

func (c Config) renderPlist() ([]byte, error) {
	esc := html.EscapeString
	var b bytes.Buffer
	err := plistTemplate.Execute(&b, map[string]any{
		"ClickHouseEnv": escapedClickHouseEnvironment(c.ClickHouseEnv),
		"Label":         Label,
		"Bin":           esc(c.MonitorBin),
		"Reports":       esc(filepath.Join(c.HealthRoot, "reports")),
		"State":         esc(filepath.Join(c.HealthRoot, "monitor")),
		"Services":      esc(filepath.Join(c.HealthRoot, "process-monitor.json")),
		"LibConfig":     esc(filepath.Join(c.HealthRoot, "libconfig.toml")),
		"Logs":          esc(filepath.Join(c.HealthRoot, "monitor", "logs")),
		"Plist":         esc(filepath.Join(c.AgentDir, Label+".plist")),
		"AppDir":        esc(c.AppDir),
		"ParentPID":     parentArg(c.ParentPID),
	})
	return b.Bytes(), err
}

// writeIfChanged writes data and reports whether the file changed.
func writeIfChanged(path string, data []byte) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return false, nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, path)
}

// Ensure makes the agent installed and loaded, and returns whether it had to change anything.
// It is idempotent: a loaded agent whose files are current costs one launchctl call.
func Ensure(ctx context.Context, c Config) (bool, error) {
	if _, err := os.Stat(c.MonitorBin); err != nil {
		return false, fmt.Errorf("process monitor executable %s is missing; run mise build-server: %w (MID-20261210-26)", c.MonitorBin, err)
	}
	for _, dir := range []string{filepath.Join(c.HealthRoot, "reports"), filepath.Join(c.HealthRoot, "monitor", "logs"), c.AgentDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return false, err
		}
	}
	changed, err := writeIfChanged(filepath.Join(c.HealthRoot, "process-monitor.json"), defaultServices)
	if err != nil {
		return false, err
	}
	// The monitor's logger must not depend on application configuration files.
	libConfig := filepath.Join(c.HealthRoot, "libconfig.toml")
	if _, err := os.Stat(libConfig); err != nil {
		if err := os.WriteFile(libConfig, []byte("# Independent monitor logger; defaults are sufficient.\n"), 0o644); err != nil {
			return false, err
		}
	}
	plist, err := c.renderPlist()
	if err != nil {
		return false, err
	}
	plistPath := filepath.Join(c.AgentDir, Label+".plist")
	plistChanged, err := writeIfChanged(plistPath, plist)
	if err != nil {
		return false, err
	}
	target := fmt.Sprintf("gui/%d", c.UID)
	_, printErr := c.Run(ctx, "launchctl", "print", target+"/"+Label)
	loaded := printErr == nil
	if loaded && !changed && !plistChanged {
		return false, nil
	}
	if loaded {
		_, _ = c.Run(ctx, "launchctl", "bootout", target+"/"+Label)
	}
	if out, err := c.Run(ctx, "launchctl", "bootstrap", target, plistPath); err != nil {
		return false, fmt.Errorf("load %s: %w: %s (MID-20261210-63)", Label, err, bytes.TrimSpace(out))
	}
	return true, nil
}

// Start installs and loads the monitor in the background on macOS. A failure is logged and
// never stops the server; the next server start tries again.
func Start(ctx context.Context, logger ApiTypes.JimoLogger) {
	if runtime.GOOS != "darwin" {
		return
	}
	go func() {
		ensureCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cfg, err := DefaultConfig()
		if err == nil {
			var changed bool
			if changed, err = Ensure(ensureCtx, cfg); err == nil {
				logger.Info("process monitor agent ready", "label", Label, "installed_or_reloaded", changed)
				return
			}
		}
		logger.Error("process monitor agent could not be started; health checks are not running (MID-20261210-85)", "label", Label, "error", err)
	}()
}

// Only these settings are forwarded; the agent never inherits the application's whole environment.
func clickHouseEnvironment() map[string]string {
	result := map[string]string{}
	for _, key := range []string{"CLICKHOUSE_HOST", "CLICKHOUSE_PORT", "CLICKHOUSE_USERNAME", "CLICKHOUSE_PASSWORD", "CLICKHOUSE_HTTP_URL", "CLICKHOUSE_USER"} {
		if value, ok := os.LookupEnv(key); ok {
			result[key] = value
		}
	}
	return result
}
func escapedClickHouseEnvironment(values map[string]string) map[string]string {
	result := map[string]string{}
	for k, v := range values {
		result[k] = html.EscapeString(v)
	}
	return result
}
