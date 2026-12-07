// Package app wires the Cloud File driver together: sign-in, key storage, the running driver with
// its local page and icon, the terminal commands, the service install and updates (openspec
// cloud-file-driver, sync-driver-app).
package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Set at build time with -ldflags -X (mise build-sync-driver). ServerURL comes from
// SEMOS_SYNC_SERVER_URL in the untracked mise.local.toml; no address is committed.
var (
	Version          = "0.0.0"
	BuildTime        = ""
	ServerURL        = ""
	AllowHTTPUpdates = "" // "1" only in builds for the LAN test server
)

// Config is the driver's settings, kept in config.json in the config folder. It holds no key.
type Config struct {
	Server      string `json:"server"`
	Folder      string `json:"folder"`
	DeviceName  string `json:"device_name"`
	DeviceID    int64  `json:"device_id"`
	Updates     string `json:"updates"` // on or off
	SkipVersion string `json:"skip_version,omitempty"`
}

// UpdatesOn reports whether automatic updates are on (the default).
func (c Config) UpdatesOn() bool { return c.Updates != "off" }

// ConfigDir is <user config dir>/semos-sync, or SEMOS_SYNC_CONFIG_DIR when set (tests, and more
// than one driver per user).
func ConfigDir() (string, error) {
	if d := os.Getenv("SEMOS_SYNC_CONFIG_DIR"); d != "" {
		return d, os.MkdirAll(d, 0o700)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(base, "semos-sync")
	return d, os.MkdirAll(d, 0o700)
}

// LoadConfig reads config.json; a missing file is an empty config.
func LoadConfig(dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	return c, json.Unmarshal(b, &c)
}

// SaveConfig writes config.json (mode 0600) in one step.
func SaveConfig(dir string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, "config.json"), b, 0o600)
}

func writeFileAtomic(p string, b []byte, mode os.FileMode) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
