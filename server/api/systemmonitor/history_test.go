package systemmonitor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestArchiveSourceLogAndListTabs(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", root)
	t.Setenv("KRATOS_LOG_FILE", "")

	logPath := filepath.Join(root, "kratos.log")
	if err := os.WriteFile(logPath, []byte("cycle 1 log\n"), 0644); err != nil {
		t.Fatal(err)
	}

	t1 := time.Date(2026, 12, 14, 4, 6, 15, 0, time.Local)
	if err := archiveSourceLog("kratos", t1); err != nil {
		t.Fatalf("archiveSourceLog: %v", err)
	}

	activeData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read active log: %v", err)
	}
	if len(activeData) != 0 {
		t.Fatalf("expected empty active log after archive, got %q", string(activeData))
	}

	if err := os.WriteFile(logPath, []byte("cycle 2 log\n"), 0644); err != nil {
		t.Fatal(err)
	}
	t2 := time.Date(2026, 12, 14, 5, 12, 30, 0, time.Local)
	if err := archiveSourceLog("kratos", t2); err != nil {
		t.Fatalf("archiveSourceLog second: %v", err)
	}

	tabs := listLogTabs("kratos")
	if len(tabs) != 2 {
		t.Fatalf("expected 2 tabs, got %d", len(tabs))
	}
	if tabs[0].ID != "20261214-051230" || tabs[0].Label != "20261214 0512" {
		t.Fatalf("unexpected newest tab: %+v", tabs[0])
	}
	if tabs[1].ID != "20261214-040615" || tabs[1].Label != "20261214 0406" {
		t.Fatalf("unexpected older tab: %+v", tabs[1])
	}

	content, _, err := readTail(filepath.Join(historyDir("kratos"), tabs[1].ID+".log"), maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if content != "cycle 1 log\n" {
		t.Fatalf("got %q, want %q", content, "cycle 1 log\n")
	}
}

func TestArchiveSourceLogCollisionSameSecond(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", root)
	t.Setenv("NATS_LOG_FILE", "")

	logPath := filepath.Join(root, "nats.log")
	now := time.Date(2026, 12, 14, 8, 30, 0, 0, time.Local)

	for _, msg := range []string{"first\n", "second\n"} {
		if err := os.WriteFile(logPath, []byte(msg), 0644); err != nil {
			t.Fatal(err)
		}
		if err := archiveSourceLog("nats", now); err != nil {
			t.Fatal(err)
		}
	}

	tabs := listLogTabs("nats")
	if len(tabs) != 2 {
		t.Fatalf("expected 2 tabs on same-second restart, got %d", len(tabs))
	}
	if tabs[0].ID != "20261214-083000-01" || tabs[1].ID != "20261214-083000" {
		t.Fatalf("unexpected collision IDs: %+v", tabs)
	}
}

func TestCleanupExpiredLogsDefault30Days(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SYSTEM_MONITOR_LOG_ROOT", root)
	t.Setenv(retentionEnv, "")

	if got := logRetention(); got != 30*24*time.Hour {
		t.Fatalf("default retention = %v, want %v", got, 30*24*time.Hour)
	}

	dir := historyDir("caddy")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	expired := now.Add(-31 * 24 * time.Hour)
	recent := now.Add(-29 * 24 * time.Hour)

	expiredFile := filepath.Join(dir, expired.Format("20060102-150405")+".log")
	recentFile := filepath.Join(dir, recent.Format("20060102-150405")+".log")
	if err := os.WriteFile(expiredFile, []byte("old\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(recentFile, []byte("new\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cleanupExpiredLogs(root, logRetention(), now)

	if _, err := os.Stat(expiredFile); !os.IsNotExist(err) {
		t.Fatalf("expected expired log %s to be deleted, err=%v", expiredFile, err)
	}
	if _, err := os.Stat(recentFile); err != nil {
		t.Fatalf("expected recent log %s to remain, err=%v", recentFile, err)
	}
}

func TestValidTabIDPattern(t *testing.T) {
	valid := []string{"20261214-040605", "20261214-040605-01"}
	for _, id := range valid {
		if !validTabIDPattern.MatchString(id) {
			t.Errorf("expected %q to be valid", id)
		}
	}
	invalid := []string{"../etc/passwd", "20261214-040605/foo", "active", "20261214", "20261214-040605.log"}
	for _, id := range invalid {
		if validTabIDPattern.MatchString(id) {
			t.Errorf("expected %q to be invalid", id)
		}
	}
}
