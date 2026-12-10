package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAllowlistRejectsCommandInjectionAndTemplates(t *testing.T) {
	for _, unit := range []string{"--help", "../../nginx", "worker@instance.service", "nginx.service;touch /tmp/unsafe", "*.service"} {
		path := filepath.Join(t.TempDir(), "services.json")
		if err := os.WriteFile(path, []byte(`[{"name":"worker","unit":"`+unit+`"}]`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readServices(path); err == nil {
			t.Fatalf("unsafe unit accepted %q", unit)
		}
	}
}

func TestMonitorLockExcludesConcurrentRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "monitor.lock")
	unlock, err := lock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if second, err := lock(path); err == nil {
		second()
		t.Fatal("concurrent monitor entered critical section")
	}
}

func TestProcessAliveSeesLiveAndFinishedProcesses(t *testing.T) {
	if !processAlive(os.Getpid()) {
		t.Fatal("the running test process must be alive")
	}
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Skip("cannot run a helper process:", err)
	}
	if processAlive(cmd.Process.Pid) {
		t.Fatalf("finished process %d reported alive", cmd.Process.Pid)
	}
}
