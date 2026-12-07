//go:build windows

package app

import (
	"os"
	"os/exec"
)

// runInNewProgram runs `semos-sync run` in the same console and waits for it (Windows cannot
// replace a running process).
func runInNewProgram(noTray bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{"run"}
	if noTray {
		args = append(args, "--no-tray")
	}
	cmd := exec.Command(exe, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
