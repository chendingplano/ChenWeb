package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/chendingplano/deepdoc/server/processhealth"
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

func TestAllowlistAllowsEmptyUnitForProcessWatchedServices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "services.json")
	body := `[{"name":"kratos","unit":"","requires_report":false},{"name":"nats","unit":"","requires_report":false}]`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	services, err := readServices(path)
	if err != nil {
		t.Fatalf("expected empty-unit services to be accepted, got %v", err)
	}
	if len(services) != 2 {
		t.Fatalf("expected 2 services, got %d", len(services))
	}
}

func TestProcessMatchesCommand(t *testing.T) {
	cases := []struct {
		service string
		cmd     string
		want    bool
	}{
		{"kratos", "./src/kratos/kratos serve --config ./kratos/kratos.yml --dev", true},
		{"kratos", "/usr/bin/kratos migrate sql", false},
		{"nats", "/Users/cding/.cache/go-build/xx/nets-server --user admin", true},
		{"nats", "/usr/local/bin/nats-server -c /etc/nats.conf", true},
		{"caddy", "caddy run --config Caddyfile", true},
		{"caddy", "caddy version", false},
		{"pdf-parser", "./.venv/bin/python ./pdf_parser.py", true},
		{"deepseek-watcher", "bash scripts/deepseek-traffic-watch.sh", true},
		{"unknown", "kratos serve", false},
	}
	for _, tc := range cases {
		if got := processMatchesCommand(tc.service, tc.cmd); got != tc.want {
			t.Errorf("processMatchesCommand(%q, %q) = %v, want %v", tc.service, tc.cmd, got, tc.want)
		}
	}
}

func TestObserveUnunitServiceReportsActiveAndInactive(t *testing.T) {
	bin := t.TempDir()
	psScript := fmt.Sprintf("#!/bin/sh\nprintf '  %d ./src/kratos/kratos serve --dev\\n'\n", os.Getpid())
	if err := os.WriteFile(filepath.Join(bin, "ps"), []byte(psScript), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")

	o, pid := observeUnunitService(context.Background(), t.TempDir(), processhealth.Service{Name: "kratos", RequiresReport: false})
	if o.UnitError != nil || o.ActiveState != "active" || pid != os.Getpid() {
		t.Fatalf("expected active kratos observation, got %+v pid=%d", o, pid)
	}

	o, pid = observeUnunitService(context.Background(), t.TempDir(), processhealth.Service{Name: "caddy", RequiresReport: false})
	if o.UnitError != nil || o.ActiveState != "inactive" || pid != 0 {
		t.Fatalf("expected inactive caddy observation, got %+v pid=%d", o, pid)
	}
}
