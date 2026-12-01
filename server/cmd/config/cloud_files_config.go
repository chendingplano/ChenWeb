package config

import "strings"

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
}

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
	return c
}
