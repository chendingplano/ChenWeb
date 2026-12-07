//go:build !windows

package app

import (
	"os"
	"syscall"
)

// runInNewProgram replaces this process with `semos-sync run`, keeping the terminal. A fresh
// program is needed because on macOS the sign-in window has already used the main thread, which
// the icon needs next.
func runInNewProgram(noTray bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{exe, "run"}
	if noTray {
		args = append(args, "--no-tray")
	}
	return syscall.Exec(exe, args, os.Environ())
}
