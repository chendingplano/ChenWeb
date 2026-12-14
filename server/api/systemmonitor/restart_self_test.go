package systemmonitor

import (
	"context"
	"errors"
	"os/exec"
	"testing"
)

// The SIGTERM that stops the service also ends its own systemctl restart
// command; that is the restart taking effect, not a failure (ChenWeb#150).
func TestStoppedBySelfRestart(t *testing.T) {
	_, terminated := exec.CommandContext(context.Background(), "sh", "-c", "kill -TERM $$").CombinedOutput()
	_, failed := exec.CommandContext(context.Background(), "sh", "-c", "exit 1").CombinedOutput()
	_, killed := exec.CommandContext(context.Background(), "sh", "-c", "kill -KILL $$").CombinedOutput()
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"stopped by SIGTERM", terminated, true},
		{"command failed", failed, false},
		{"killed by another signal", killed, false},
		{"not a process exit", errors.New("sudo: a password is required"), false},
		{"no error", nil, false},
	} {
		if got := stoppedBySelfRestart(tc.err); got != tc.want {
			t.Errorf("%s: stoppedBySelfRestart(%v) = %v, want %v", tc.name, tc.err, got, tc.want)
		}
	}
}
