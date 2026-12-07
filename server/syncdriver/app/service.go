package app

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const serviceLabel = "com.semos.sync"

// serviceFile is the file that starts the driver at login on this system, and its content.
func serviceFile(goos, exe, home, configDir string) (string, string) {
	env := map[string]string{"SEMOS_SYNC_SERVICE": "1"}
	if d := os.Getenv("SEMOS_SYNC_CONFIG_DIR"); d != "" {
		env["SEMOS_SYNC_CONFIG_DIR"] = d
	}
	switch goos {
	case "darwin":
		var envXML strings.Builder
		for k, v := range env {
			fmt.Fprintf(&envXML, "\t\t<key>%s</key><string>%s</string>\n", xmlEscape(k), xmlEscape(v))
		}
		logPath := filepath.Join(configDir, "logs", "service.log")
		return filepath.Join(home, "Library", "LaunchAgents", serviceLabel+".plist"), `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + serviceLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(exe) + `</string>
		<string>run</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
` + envXML.String() + `	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ProcessType</key><string>Interactive</string>
	<key>StandardOutPath</key><string>` + xmlEscape(logPath) + `</string>
	<key>StandardErrorPath</key><string>` + xmlEscape(logPath) + `</string>
</dict>
</plist>
`
	case "windows":
		var set strings.Builder
		for k, v := range env {
			fmt.Fprintf(&set, "set \"%s=%s\"\r\n", k, v)
		}
		return filepath.Join(os.Getenv("APPDATA"), "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "semos-sync.cmd"),
			"@echo off\r\n" + set.String() + "start \"\" /min \"" + exe + "\" run\r\n"
	default:
		var lines strings.Builder
		for k, v := range env {
			fmt.Fprintf(&lines, "Environment=%s=%s\n", k, systemdQuote(v))
		}
		return filepath.Join(home, ".config", "systemd", "user", "semos-sync.service"), `[Unit]
Description=SemOS Cloud File sync
After=network-online.target

[Service]
ExecStart=` + systemdQuote(exe) + ` run
` + lines.String() + `Restart=always
RestartSec=5

[Install]
WantedBy=default.target
`
	}
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func systemdQuote(s string) string {
	if !strings.ContainsAny(s, " \t\"'\\") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s (MID-20261207-91)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ServiceInstall makes the driver start at login and starts it now.
func ServiceInstall(dir string, t *Term) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	p, content := serviceFile(runtime.GOOS, exe, home, dir)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		return err
	}
	switch runtime.GOOS {
	case "darwin":
		domain := "gui/" + strconv.Itoa(os.Getuid())
		_ = run("launchctl", "bootout", domain+"/"+serviceLabel)
		if err := run("launchctl", "bootstrap", domain, p); err != nil {
			return err
		}
	case "windows":
		cmd := exec.Command(exe, "run")
		cmd.Env = append(os.Environ(), "SEMOS_SYNC_SERVICE=1")
		if err := cmd.Start(); err != nil {
			return err
		}
	default:
		if err := run("systemctl", "--user", "daemon-reload"); err != nil {
			return err
		}
		if err := run("systemctl", "--user", "enable", "--now", "semos-sync.service"); err != nil {
			return err
		}
	}
	t.Say("service_installed")
	if runtime.GOOS == "linux" {
		name := os.Getenv("USER")
		if u, err := user.Current(); err == nil {
			name = u.Username
		}
		t.Say("service_linger", "user", name)
	}
	return nil
}

// ServiceUninstall stops the driver started at login and removes the file that starts it.
func ServiceUninstall(dir string, t *Term) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	p, _ := serviceFile(runtime.GOOS, "", home, dir)
	switch runtime.GOOS {
	case "darwin":
		_ = run("launchctl", "bootout", "gui/"+strconv.Itoa(os.Getuid())+"/"+serviceLabel)
	case "windows":
		_, _ = callDriver(dir, "POST", "/api/quit", nil)
	default:
		_ = run("systemctl", "--user", "disable", "--now", "semos-sync.service")
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	if runtime.GOOS == "linux" {
		_ = run("systemctl", "--user", "daemon-reload")
	}
	t.Say("service_removed")
	return nil
}
