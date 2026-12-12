package main

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const serviceLabel = "me.semos.otel-collector"

func serviceFile(goos, home, root, mise, state string) (string, string, error) {
	if strings.ContainsAny(root+mise+state, "\r\n") {
		return "", "", fmt.Errorf("invalid service path (MID-20261211-20)")
	}
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", serviceLabel+".plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>Label</key><string>` + serviceLabel + `</string>
<key>ProgramArguments</key><array><string>` + html.EscapeString(mise) + `</string><string>run</string><string>obs-run</string></array>
<key>WorkingDirectory</key><string>` + html.EscapeString(root) + `</string>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>10</integer>
<key>StandardOutPath</key><string>` + html.EscapeString(filepath.Join(state, "collector.log")) + `</string>
<key>StandardErrorPath</key><string>` + html.EscapeString(filepath.Join(state, "collector.log")) + `</string>
</dict></plist>
`, nil
	case "linux":
		quote := func(s string) string { return strconv.Quote(strings.ReplaceAll(s, "%", "%%")) }
		return filepath.Join(home, ".config", "systemd", "user", serviceLabel+".service"), `[Unit]
Description=ChenWeb native OpenTelemetry Collector
After=network-online.target

[Service]
WorkingDirectory=` + quote(root) + `
ExecStart=` + quote(mise) + ` run obs-run
Restart=on-failure
RestartSec=10
UMask=0077

[Install]
WantedBy=default.target
`, nil
	}
	return "", "", fmt.Errorf("collector service requires macOS or Linux (MID-20261211-52)")
}

func command(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func loaded(goos string) bool {
	var cmd *exec.Cmd
	if goos == "darwin" {
		cmd = exec.Command("launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), serviceLabel))
	} else {
		cmd = exec.Command("systemctl", "--user", "is-active", "--quiet", serviceLabel+".service")
	}
	return cmd.Run() == nil
}

func startService(goos, home, root, state string) error {
	mise, err := exec.LookPath("mise")
	if err != nil {
		return err
	}
	path, body, err := serviceFile(goos, home, root, mise, state)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err = os.MkdirAll(state, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(path, []byte(body), 0600); err != nil {
		return err
	}
	if goos == "darwin" {
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		if loaded(goos) {
			if err = command("launchctl", "bootout", domain+"/"+serviceLabel); err != nil {
				return err
			}
		}
		if err = command("launchctl", "bootstrap", domain, path); err != nil {
			return err
		}
	} else {
		if err = command("systemctl", "--user", "daemon-reload"); err != nil {
			return err
		}
		if err = command("systemctl", "--user", "enable", serviceLabel+".service"); err != nil {
			return err
		}
		if err = command("systemctl", "--user", "restart", serviceLabel+".service"); err != nil {
			return err
		}
	}
	for i := 0; i < 40; i++ {
		resp, e := (&http.Client{Timeout: time.Second}).Get("http://127.0.0.1:13134/")
		if e == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 && loaded(goos) {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("collector did not become ready; inspect mise obs-logs (MID-20261211-23)")
}

func stopService(goos, home string) error {
	path, _, err := serviceFile(goos, home, "", "", "")
	if err != nil {
		return err
	}
	if _, err = os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	if goos == "darwin" {
		if loaded(goos) {
			if err = command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), serviceLabel)); err != nil {
				return err
			}
		}
	} else if err = command("systemctl", "--user", "disable", "--now", serviceLabel+".service"); err != nil {
		return err
	}
	if err = os.Remove(path); err != nil {
		return err
	}
	if goos == "linux" {
		return command("systemctl", "--user", "daemon-reload")
	}
	return nil
}
