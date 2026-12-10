package processhealth

import (
	"os"
	"path/filepath"
	"runtime"
)

// DefaultRoot is the per-user health folder on macOS, where there is no systemd drop-in to
// set the health paths. It is empty elsewhere. PROCESS_HEALTH_ROOT overrides it.
func DefaultRoot() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	if v := os.Getenv("PROCESS_HEALTH_ROOT"); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Apps", "ProcessHealth")
}

// SetDefaultDirs points PROCESS_HEALTH_DIR and PROCESS_HEALTH_MONITOR_STATE at the default
// folder when they are unset, so a service started by hand still publishes health reports and
// the web application finds the monitor's incidents. Call it before NewReporter. It does
// nothing on Linux, where the systemd drop-ins set both variables.
func SetDefaultDirs() {
	root := DefaultRoot()
	if root == "" {
		return
	}
	reports := filepath.Join(root, "reports")
	_ = os.MkdirAll(reports, 0o755)
	if os.Getenv("PROCESS_HEALTH_DIR") == "" {
		os.Setenv("PROCESS_HEALTH_DIR", reports)
	}
	if os.Getenv("PROCESS_HEALTH_MONITOR_STATE") == "" {
		os.Setenv("PROCESS_HEALTH_MONITOR_STATE", filepath.Join(root, "monitor", "state.json"))
	}
}
