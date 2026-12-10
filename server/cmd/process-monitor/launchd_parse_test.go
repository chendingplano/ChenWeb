package main

import (
	"testing"
	"time"
)

const runningJob = "gui/501/me.semos.x = {\n\tactive count = 1\n\tstate = running\n\targuments = {\n\t\tstate = nested\n\t}\n\truns = 3\n\tpid = 4242\n\tlast exit code = (never exited)\n}\n"

func TestParseLaunchctlPrintReadsOnlyTopLevelKeys(t *testing.T) {
	st := parseLaunchctlPrint(runningJob)
	if st.State != "running" || st.PID != 4242 || st.Runs != 3 || st.LastExit != "(never exited)" {
		t.Fatalf("parsed %+v", st)
	}
	active, sub, err := st.systemdState()
	if err != nil || active != "active" || sub != "running" {
		t.Fatalf("state %q %q %v", active, sub, err)
	}
}

func TestLaunchdStateMapping(t *testing.T) {
	cases := []struct {
		in   launchdStatus
		want string
		bad  bool
	}{
		{launchdStatus{State: "not running", LastExit: "(never exited)"}, "inactive", false},
		{launchdStatus{State: "not running", LastExit: "0"}, "inactive", false},
		{launchdStatus{State: "not running", LastExit: "1"}, "failed", false},
		{launchdStatus{State: "not running", LastExit: "78: EX_CONFIG"}, "failed", false},
		{launchdStatus{State: "spawn scheduled"}, "activating", false},
		{launchdStatus{State: "surprise"}, "", true},
	}
	for _, c := range cases {
		got, _, err := c.in.systemdState()
		if (err != nil) != c.bad || got != c.want {
			t.Errorf("%+v: got %q err %v, want %q bad=%v", c.in, got, err, c.want, c.bad)
		}
	}
}

func TestParseEtime(t *testing.T) {
	cases := map[string]time.Duration{
		"00:07":       7 * time.Second,
		"12:34":       12*time.Minute + 34*time.Second,
		"01:02:03":    time.Hour + 2*time.Minute + 3*time.Second,
		"23-01:03:53": 23*24*time.Hour + time.Hour + 3*time.Minute + 53*time.Second,
	}
	for in, want := range cases {
		got, err := parseEtime(in)
		if err != nil || got != want {
			t.Errorf("%q: got %v err %v, want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "5", "a:b", "1-2"} {
		if _, err := parseEtime(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
