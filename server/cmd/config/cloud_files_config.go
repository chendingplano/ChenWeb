package config

import (
	"runtime"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/cloudfiles/syncrules"
)

// ExplorerConfigSection holds the Chat Explorer's settings, from [explorer] in
// config.toml / config.local.toml (openspec chat-file-explorer). Read it through
// GetExplorerConfig, which fills in the defaults.
type ExplorerConfigSection struct {
	// PreviewDir is where PDFs made from Office and Typst files are cached by
	// fingerprint. Empty: Office and Typst previews are not offered.
	PreviewDir string `mapstructure:"preview_dir"`
	// Hide lists name patterns (path.Match syntax) that are never listed or
	// served, on top of names that start with a dot.
	Hide                  []string `mapstructure:"hide"`
	PreviewMaxMB          int      `mapstructure:"preview_max_mb"`
	EditMaxMB             int      `mapstructure:"edit_max_mb"`
	UploadMaxMB           int      `mapstructure:"upload_max_mb"`
	ConvertTimeoutSeconds int      `mapstructure:"convert_timeout_seconds"`
	// OfficeConverter is the LibreOffice program. On a Mac it is not on the
	// search path: /Applications/LibreOffice.app/Contents/MacOS/soffice.
	OfficeConverter string `mapstructure:"office_converter"`
	DraftSeconds    int    `mapstructure:"draft_seconds"`
}

// CloudFilesConfigSection holds the file service's settings, from [cloud_files]
// in config.toml / config.local.toml. Read it through GetCloudFilesConfig.
type CloudFilesConfigSection struct {
	// StoreDir holds each file root's trash and versions, as <root id>/trash/
	// and <root id>/versions/. It must lie outside every file root. Empty: the
	// file service is not set up.
	StoreDir             string `mapstructure:"store_dir"`
	NameMaxChars         int    `mapstructure:"name_max_chars"`
	PathMaxChars         int    `mapstructure:"path_max_chars"`
	TrashDays            int    `mapstructure:"trash_days"`
	VersionWindowMinutes int    `mapstructure:"version_window_minutes"`
	VersionDays          int    `mapstructure:"version_days"`
	VersionMax           int    `mapstructure:"version_max"`

	// Settings of the sync service (openspec cloud-file-sync-service). Devices fetch them
	// from the server when they connect.

	// SharedSyncDefault is whether a folder newly shared with someone syncs to their
	// computers: "auto-sync" or "not-sync".
	SharedSyncDefault string `mapstructure:"shared_sync_default"`
	// StableSeconds is how long a file's size and modified time must stay the same before
	// it is synced.
	StableSeconds int `mapstructure:"stable_seconds"`
	// FullScanMinutes is how often a driver compares its whole SemOS folder.
	FullScanMinutes int `mapstructure:"full_scan_minutes"`
	// ServerScanMinutes is how often the server compares the file roots on disk with its index.
	ServerScanMinutes  int `mapstructure:"server_scan_minutes"`
	LockDefaultMinutes int `mapstructure:"lock_default_minutes"`
	LockMaxHours       int `mapstructure:"lock_max_hours"`
	LockWarningMinutes int `mapstructure:"lock_warning_minutes"`
	HistoryDays        int `mapstructure:"history_days"`
	// Ignore lists name patterns (path.Match syntax) that are never synced, on top of names
	// that start with a dot.
	Ignore []string `mapstructure:"ignore"`
	// DriverDir holds the Cloud File driver's release files and their signed SHA256SUMS, which
	// the server offers for download and the drivers update from (openspec cloud-file-driver).
	// Empty: the driver is not published on this server.
	DriverDir string `mapstructure:"driver_dir"`
}

// Values of [cloud_files].shared_sync_default.
const (
	SharedSyncAuto = "auto-sync"
	SharedSyncNot  = "not-sync"
)

// DefaultSyncIgnore is the ignore list used when [cloud_files].ignore is unset.
var DefaultSyncIgnore = syncrules.DefaultIgnore

// DefaultExplorerHide is the hide list used when [explorer].hide is unset.
var DefaultExplorerHide = []string{"*.local.toml", "*.pem", "*.key", "node_modules"}

func positiveOr(value, fallback int) int {
	if value > 0 {
		return value
	}
	return fallback
}

// GetExplorerConfig returns [explorer] with defaults for unset values.
func GetExplorerConfig() ExplorerConfigSection {
	c := AppConfig.Explorer
	c.PreviewDir = strings.TrimSpace(c.PreviewDir)
	if c.Hide == nil {
		c.Hide = DefaultExplorerHide
	}
	c.PreviewMaxMB = positiveOr(c.PreviewMaxMB, 1)
	c.EditMaxMB = positiveOr(c.EditMaxMB, 2)
	c.UploadMaxMB = positiveOr(c.UploadMaxMB, 100)
	c.ConvertTimeoutSeconds = positiveOr(c.ConvertTimeoutSeconds, 60)
	c.OfficeConverter = strings.TrimSpace(c.OfficeConverter)
	if c.OfficeConverter == "" {
		c.OfficeConverter = "soffice"
	}
	c.DraftSeconds = positiveOr(c.DraftSeconds, 2)
	return c
}

// GetCloudFilesConfig returns [cloud_files] with defaults for unset values.
func GetCloudFilesConfig() CloudFilesConfigSection {
	c := AppConfig.CloudFiles
	c.StoreDir = strings.TrimSpace(c.StoreDir)
	c.NameMaxChars = positiveOr(c.NameMaxChars, 80)
	c.PathMaxChars = positiveOr(c.PathMaxChars, 200)
	c.TrashDays = positiveOr(c.TrashDays, 30)
	c.VersionWindowMinutes = positiveOr(c.VersionWindowMinutes, 10)
	c.VersionDays = positiveOr(c.VersionDays, 30)
	c.VersionMax = positiveOr(c.VersionMax, 100)
	c.SharedSyncDefault = strings.TrimSpace(c.SharedSyncDefault)
	if c.SharedSyncDefault != SharedSyncNot {
		// Unset or unknown: the documented default. CheckCloudFilesConfig reports unknown values.
		c.SharedSyncDefault = SharedSyncAuto
	}
	c.StableSeconds = positiveOr(c.StableSeconds, 5)
	c.FullScanMinutes = positiveOr(c.FullScanMinutes, 10)
	c.ServerScanMinutes = positiveOr(c.ServerScanMinutes, 10)
	c.LockDefaultMinutes = positiveOr(c.LockDefaultMinutes, 60)
	c.LockMaxHours = positiveOr(c.LockMaxHours, 24)
	c.LockWarningMinutes = positiveOr(c.LockWarningMinutes, 5)
	c.HistoryDays = positiveOr(c.HistoryDays, 90)
	if c.Ignore == nil {
		c.Ignore = DefaultSyncIgnore
	}
	c.DriverDir = strings.TrimSpace(c.DriverDir)
	return c
}

// CheckCloudFilesConfig returns the problems in the raw [cloud_files] values, so the server can
// log them at start; GetCloudFilesConfig has already replaced them by defaults. Each message
// ends with its LOC.
func CheckCloudFilesConfig() []string {
	c := AppConfig.CloudFiles
	var out []string
	if v := strings.TrimSpace(c.SharedSyncDefault); v != "" && v != SharedSyncAuto && v != SharedSyncNot {
		out = append(out, "[cloud_files] shared_sync_default must be auto-sync or not-sync; using auto-sync (MID-20261206-37)")
	}
	if c.LockDefaultMinutes > 0 && c.LockMaxHours > 0 && c.LockDefaultMinutes > c.LockMaxHours*60 {
		out = append(out, "[cloud_files] lock_default_minutes is longer than lock_max_hours (MID-20261206-40)")
	}
	if c.LockWarningMinutes > 0 && c.LockDefaultMinutes > 0 && c.LockWarningMinutes >= c.LockDefaultMinutes {
		out = append(out, "[cloud_files] lock_warning_minutes is not shorter than lock_default_minutes (MID-20261206-43)")
	}
	return out
}

// HostWorkspace is one [[workspaces.host]] entry: a folder on this computer that its one owner,
// a SemOS developer, uses as a workspace (openspec chat-workspaces).
type HostWorkspace struct {
	Name  string `mapstructure:"name"`
	Path  string `mapstructure:"path"`
	Owner string `mapstructure:"owner"`
}

// WorkspacesConfigSection holds the Chat workspaces' settings, from [workspaces] in
// config.toml / config.local.toml. Read it through GetWorkspacesConfig.
type WorkspacesConfigSection struct {
	MaxPerUser int `mapstructure:"max_per_user"`
	MaxGB      int `mapstructure:"max_gb"`
	// SessionPrompt is the file in prompts/ sent to the assistants as SemOS's guidance.
	SessionPrompt string `mapstructure:"session_prompt"`
	// WalledSessionPrompt is the guidance for a walled session (openspec walled-off-sessions): it
	// also names the shared items the assistant cannot reach.
	WalledSessionPrompt string `mapstructure:"walled_session_prompt"`
	// GuideTemplate is the file in prompts/ that each new workspace's CLAUDE.md starts as.
	GuideTemplate string          `mapstructure:"guide_template"`
	Host          []HostWorkspace `mapstructure:"host"`
}

// GetWorkspacesConfig returns [workspaces] with defaults for unset values.
func GetWorkspacesConfig() WorkspacesConfigSection {
	c := AppConfig.Workspaces
	c.MaxPerUser = positiveOr(c.MaxPerUser, 5)
	c.MaxGB = positiveOr(c.MaxGB, 10)
	c.SessionPrompt = strings.TrimSpace(c.SessionPrompt)
	if c.SessionPrompt == "" {
		c.SessionPrompt = "prompt-semos-session-v1.md"
	}
	c.WalledSessionPrompt = strings.TrimSpace(c.WalledSessionPrompt)
	if c.WalledSessionPrompt == "" {
		c.WalledSessionPrompt = "prompt-semos-walled-session-v1.md"
	}
	c.GuideTemplate = strings.TrimSpace(c.GuideTemplate)
	if c.GuideTemplate == "" {
		c.GuideTemplate = "prompt-workspace-guide-v1.md"
	}
	return c
}

// WalledSessionsConfigSection holds [walled_sessions] (openspec walled-off-sessions): whether Chat
// sessions in server workspaces run walled off in containers. The gateways must be started walled
// too (SEMOS_WALLED=1). Linux only.
type WalledSessionsConfigSection struct {
	Enabled bool `mapstructure:"enabled"`
}

// WalledSessionsRequested reports whether [walled_sessions] enabled is set, on any system.
func WalledSessionsRequested() bool { return AppConfig.WalledSessions.Enabled }

// WalledSessionsOn reports whether walled sessions are on: enabled, and the server runs Linux.
// On another system the setting is ignored; the server logs an error at start.
func WalledSessionsOn() bool { return AppConfig.WalledSessions.Enabled && runtime.GOOS == "linux" }
