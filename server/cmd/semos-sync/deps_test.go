package main

import (
	"os/exec"
	"strings"
	"testing"
)

// TestDriverStaysOffTheServer keeps the driver free of the server: it may use the shared naming
// rules (syncrules) but nothing else of the Cloud File Service, no NATS, and no SQLite other than
// the pure-Go one (openspec cloud-file-driver, design 1 and 19).
func TestDriverStaysOffTheServer(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skipf("go list unavailable: %v", err)
	}
	for _, dep := range strings.Fields(string(out)) {
		switch {
		case strings.Contains(dep, "/server/api/cloudfiles") && !strings.HasSuffix(dep, "/cloudfiles/syncrules"):
			t.Errorf("the driver imports %s", dep)
		case strings.Contains(dep, "nats-io"), strings.Contains(dep, "mattn/go-sqlite3"),
			strings.Contains(dep, "/server/api/") && !strings.Contains(dep, "/cloudfiles/syncrules"):
			t.Errorf("the driver imports %s", dep)
		}
	}
}
