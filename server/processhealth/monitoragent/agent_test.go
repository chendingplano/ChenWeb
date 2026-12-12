package monitoragent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type call struct {
	name string
	args []string
}

// fakeLaunchctl records calls; loaded decides whether `print` succeeds.
type fakeLaunchctl struct {
	loaded    bool
	bootstrap error
	calls     []call
}

func (f *fakeLaunchctl) run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, call{name, args})
	switch args[0] {
	case "print":
		if !f.loaded {
			return []byte("Could not find service"), errors.New("exit status 113")
		}
	case "bootstrap":
		if f.bootstrap != nil {
			return []byte("Bootstrap failed"), f.bootstrap
		}
		f.loaded = true
	case "bootout":
		f.loaded = false
	}
	return nil, nil
}

func (f *fakeLaunchctl) verbs() string {
	var v []string
	for _, c := range f.calls {
		v = append(v, c.args[0])
	}
	return strings.Join(v, ",")
}

func testConfig(t *testing.T, f *fakeLaunchctl) Config {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "process-monitor")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Config{HealthRoot: filepath.Join(dir, "health"), MonitorBin: bin, AgentDir: filepath.Join(dir, "agents"), UID: 501, Run: f.run}
}

func TestEnsureInstallsAndLoadsWhenMissing(t *testing.T) {
	f := &fakeLaunchctl{}
	c := testConfig(t, f)
	changed, err := Ensure(context.Background(), c)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if f.verbs() != "print,bootstrap" {
		t.Fatalf("launchctl calls: %s", f.verbs())
	}
	plist, err := os.ReadFile(filepath.Join(c.AgentDir, Label+".plist"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<string>" + c.MonitorBin + "</string>", filepath.Join(c.HealthRoot, "reports"), "<integer>15</integer>", Label} {
		if !strings.Contains(string(plist), want) {
			t.Errorf("plist lacks %q", want)
		}
	}
	services, err := os.ReadFile(filepath.Join(c.HealthRoot, "process-monitor.json"))
	if err != nil || !strings.Contains(string(services), "me.semos.doc-processor") {
		t.Fatalf("services file: %v %s", err, services)
	}
}

func TestEnsureIsIdempotentWhenCurrentAndLoaded(t *testing.T) {
	f := &fakeLaunchctl{}
	c := testConfig(t, f)
	if _, err := Ensure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	changed, err := Ensure(context.Background(), c)
	if err != nil || changed {
		t.Fatalf("second run changed=%v err=%v", changed, err)
	}
	if f.verbs() != "print" {
		t.Fatalf("a current agent must cost one launchctl call, got %s", f.verbs())
	}
}

func TestEnsureReloadsWhenPlistChanges(t *testing.T) {
	f := &fakeLaunchctl{}
	c := testConfig(t, f)
	if _, err := Ensure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	c.MonitorBin = filepath.Join(filepath.Dir(c.MonitorBin), "other")
	if err := os.WriteFile(c.MonitorBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	changed, err := Ensure(context.Background(), c)
	if err != nil || !changed || f.verbs() != "print,bootout,bootstrap" {
		t.Fatalf("changed=%v err=%v calls=%s", changed, err, f.verbs())
	}
}

func TestEnsureReloadsAfterAgentWasUnloaded(t *testing.T) {
	f := &fakeLaunchctl{}
	c := testConfig(t, f)
	if _, err := Ensure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	f.loaded, f.calls = false, nil
	changed, err := Ensure(context.Background(), c)
	if err != nil || !changed || f.verbs() != "print,bootstrap" {
		t.Fatalf("changed=%v err=%v calls=%s", changed, err, f.verbs())
	}
}

func TestEnsureReportsMissingMonitorBinaryWithoutTouchingLaunchd(t *testing.T) {
	f := &fakeLaunchctl{}
	c := testConfig(t, f)
	c.MonitorBin = filepath.Join(t.TempDir(), "absent")
	if _, err := Ensure(context.Background(), c); err == nil || !strings.Contains(err.Error(), "mise build-server") {
		t.Fatalf("error: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("launchctl called: %s", f.verbs())
	}
}

func TestEnsureReportsBootstrapFailure(t *testing.T) {
	f := &fakeLaunchctl{bootstrap: errors.New("exit status 5")}
	if _, err := Ensure(context.Background(), testConfig(t, f)); err == nil || !strings.Contains(err.Error(), "Bootstrap failed") {
		t.Fatalf("error: %v", err)
	}
}

func TestPlistIsIndependentOfServerPIDAndReloadsWhenAppDirChanges(t *testing.T) {
	f := &fakeLaunchctl{}
	c := testConfig(t, f)
	c.AppDir = filepath.Join(t.TempDir(), "app")
	if _, err := Ensure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	plist, _ := os.ReadFile(filepath.Join(c.AgentDir, Label+".plist"))
	if !strings.Contains(string(plist), "<string>--app-dir</string><string>"+c.AppDir+"</string>") {
		t.Errorf("plist lacks --app-dir:\n%s", plist)
	}
	for _, absent := range []string{"--parent", "--agent-plist"} {
		if strings.Contains(string(plist), absent) {
			t.Errorf("plist must not couple monitor to server PID (%q):\n%s", absent, plist)
		}
	}
	// Reloads when configuration actually changes.
	c.AppDir = filepath.Join(t.TempDir(), "app2")
	f.calls = nil
	changed, err := Ensure(context.Background(), c)
	if err != nil || !changed || f.verbs() != "print,bootout,bootstrap" {
		t.Fatalf("changed=%v err=%v calls=%s", changed, err, f.verbs())
	}
}

func TestPlistOmitsParentAndAppDirWhenUnset(t *testing.T) {
	f := &fakeLaunchctl{}
	c := testConfig(t, f)
	if _, err := Ensure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	plist, _ := os.ReadFile(filepath.Join(c.AgentDir, Label+".plist"))
	for _, absent := range []string{"--parent", "--agent-plist", "--app-dir"} {
		if strings.Contains(string(plist), absent) {
			t.Errorf("plist has %q", absent)
		}
	}
}

func TestClickHouseCredentialsForwardedInPrivatePlist(t *testing.T) {
	t.Setenv("CLICKHOUSE_HOST", "db.test")
	t.Setenv("CLICKHOUSE_PORT", "8123")
	t.Setenv("CLICKHOUSE_USERNAME", "admin")
	t.Setenv("CLICKHOUSE_PASSWORD", "secret<&value")
	c := testConfig(t, &fakeLaunchctl{})
	c.ClickHouseEnv = clickHouseEnvironment()
	if _, err := Ensure(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.AgentDir, Label+".plist")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "secret&lt;&amp;value") || !strings.Contains(string(data), "<key>CLICKHOUSE_HOST</key><string>db.test</string>") {
		t.Fatal("credentials not forwarded or escaped")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatalf("plist permissions %o", info.Mode().Perm())
	}
}
