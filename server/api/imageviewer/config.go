package imageviewer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
)

const defaultMirageAPIURL = "http://192.168.29.96:8090"

type imageViewerTOML struct {
	ImageProcessing struct {
		VisionModels []string `toml:"vision-models"`
	} `toml:"image-processing"`
}

// ResolveConfigPath returns the base config.toml path using KB_CONFIG_FILE or
// common working-directory locations.
func ResolveConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("KB_CONFIG_FILE")); p != "" {
		return p
	}
	for _, candidate := range []string{"config.toml", "../config.toml", "../../config.toml", "../../../config.toml"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return "config.toml"
}

// LoadVisionModels reads [image-processing].vision-models from config.toml and
// overlays config.local.toml from the same directory.
func LoadVisionModels(configPath string) ([]string, error) {
	if strings.TrimSpace(configPath) == "" {
		configPath = ResolveConfigPath()
	}
	var parsed imageViewerTOML
	if body, err := os.ReadFile(configPath); err == nil {
		if err := toml.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("parse %s: %w (MID-20261207-46)", configPath, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w (MID-20261207-49)", configPath, err)
	}

	localPath := filepath.Join(filepath.Dir(configPath), "config.local.toml")
	if filepath.Clean(localPath) != filepath.Clean(configPath) {
		if localBody, err := os.ReadFile(localPath); err == nil {
			if err := toml.Unmarshal(localBody, &parsed); err != nil {
				return nil, fmt.Errorf("parse %s: %w (MID-20261207-57)", localPath, err)
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read %s: %w (MID-20261207-60)", localPath, err)
		}
	}

	out := make([]string, 0, len(parsed.ImageProcessing.VisionModels))
	seen := make(map[string]struct{}, len(parsed.ImageProcessing.VisionModels))
	for _, m := range parsed.ImageProcessing.VisionModels {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if _, exists := seen[m]; exists {
			continue
		}
		seen[m] = struct{}{}
		out = append(out, m)
	}
	return out, nil
}

// ResolveHomeDir returns IMAGE_VIEWER_HOME_DIR from the environment.
func ResolveHomeDir() (string, error) {
	dir := strings.TrimSpace(os.Getenv("IMAGE_VIEWER_HOME_DIR"))
	if dir == "" {
		return "", fmt.Errorf("IMAGE_VIEWER_HOME_DIR is not set (MID-20261207-84)")
	}
	return filepath.Clean(dir), nil
}

// ResolveMirageURL returns MIRAGE_API_URL or the default linux-96 Mirage endpoint.
func ResolveMirageURL() string {
	if u := strings.TrimSpace(os.Getenv("MIRAGE_API_URL")); u != "" {
		return strings.TrimRight(u, "/")
	}
	return defaultMirageAPIURL
}
