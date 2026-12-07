package config

import (
	"strings"
	"testing"
)

func withCloudFiles(t *testing.T, c CloudFilesConfigSection) {
	t.Helper()
	old := AppConfig.CloudFiles
	AppConfig.CloudFiles = c
	t.Cleanup(func() { AppConfig.CloudFiles = old })
}

func TestCloudFilesSyncDefaults(t *testing.T) {
	withCloudFiles(t, CloudFilesConfigSection{})
	c := GetCloudFilesConfig()
	if c.SharedSyncDefault != SharedSyncAuto || c.StableSeconds != 5 || c.FullScanMinutes != 10 ||
		c.ServerScanMinutes != 10 || c.LockDefaultMinutes != 60 || c.LockMaxHours != 24 ||
		c.LockWarningMinutes != 5 || c.HistoryDays != 90 {
		t.Fatalf("defaults wrong: %+v", c)
	}
	if len(c.Ignore) != len(DefaultSyncIgnore) {
		t.Fatalf("ignore list default missing: %v", c.Ignore)
	}
	if p := CheckCloudFilesConfig(); len(p) != 0 {
		t.Fatalf("defaults should have no problems: %v", p)
	}
}

func TestCloudFilesSyncSetValues(t *testing.T) {
	withCloudFiles(t, CloudFilesConfigSection{SharedSyncDefault: "not-sync", StableSeconds: 9, Ignore: []string{"*.bak"}})
	c := GetCloudFilesConfig()
	if c.SharedSyncDefault != SharedSyncNot || c.StableSeconds != 9 || len(c.Ignore) != 1 {
		t.Fatalf("set values lost: %+v", c)
	}
}

func TestCloudFilesSyncBadValues(t *testing.T) {
	withCloudFiles(t, CloudFilesConfigSection{SharedSyncDefault: "sometimes", LockDefaultMinutes: 3000, LockMaxHours: 24, LockWarningMinutes: 3000})
	if c := GetCloudFilesConfig(); c.SharedSyncDefault != SharedSyncAuto {
		t.Fatalf("unknown shared_sync_default should fall back to auto-sync, got %q", c.SharedSyncDefault)
	}
	p := CheckCloudFilesConfig()
	if len(p) != 3 {
		t.Fatalf("want 3 problems, got %v", p)
	}
	for _, m := range p {
		if !strings.Contains(m, "(MID-") {
			t.Errorf("message without MID: %s", m)
		}
	}
}
