package docprocessing

import (
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var allowedAnalyzeImageIncludeTypes = map[string]bool{
	"image":          true,
	"table-image":    true,
	"equation-image": true,
}

var analyzeImagesConfigKeys = map[string]string{
	"ANALYZE_IMAGES_MODEL_NAME":    "text",
	"ANALYZE_IMAGES_PROMPT":        "text",
	"ANALYZE_IMAGES_INCLUDE_TYPES": "include_types",
	"ANALYZE_IMAGES_CONCURRENCY":   "int",
	"ANALYZE_IMAGES_TIMEOUT":       "duration",
	"ANALYZE_IMAGES_MAX_BYTES":     "int64",
	"ANALYZE_IMAGES_REASONING":     "on_off",
}

// AnalyzeImagesConfigPath returns the operator override file path alongside config.toml.
func AnalyzeImagesConfigPath() string {
	return filepath.Join(filepath.Dir(PipelineDefaultsPath()), "analyze-images-config.json")
}

// LoadAnalyzeImagesSavedConfig reads operator-saved overrides for analyze_images.
// Missing file returns an empty map so environment and config.toml defaults apply.
func LoadAnalyzeImagesSavedConfig() (ProductsConfig, error) {
	return LoadProductsConfig(AnalyzeImagesConfigPath())
}

// SaveAnalyzeImagesConfig validates and atomically persists operator overrides for analyze_images.
// Blank values remove the override so the runtime inherits from env or config.local.toml.
func SaveAnalyzeImagesConfig(c ProductsConfig) error {
	if c == nil {
		return fmt.Errorf("analyze_images config payload is required (MID-20261207-42)")
	}
	cleaned := make(ProductsConfig, len(c))
	for k, raw := range c {
		kind, ok := analyzeImagesConfigKeys[k]
		if !ok {
			return fmt.Errorf("unknown analyze_images setting %q (MID-20261207-48)", k)
		}
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		switch kind {
		case "int":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				return fmt.Errorf("invalid %s %q: must be a positive integer (MID-20261207-58)", k, v)
			}
			v = strconv.Itoa(n)
		case "int64":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 1 {
				return fmt.Errorf("invalid %s %q: must be a positive integer (MID-20261207-64)", k, v)
			}
			v = strconv.FormatInt(n, 10)
		case "duration":
			d, err := parsePositiveDuration(v)
			if err != nil {
				return fmt.Errorf("invalid %s %q: must be a positive duration such as 90s or 2m (MID-20261207-71)", k, v)
			}
			// Normalize bare integer seconds (e.g. "180") to explicit Go duration ("180s").
			if _, parseErr := strconv.ParseInt(v, 10, 64); parseErr == nil {
				v = fmt.Sprintf("%ds", int64(d/time.Second))
			}
		case "on_off":
			v = strings.ToLower(v)
			if v != "on" && v != "off" {
				return fmt.Errorf("invalid %s %q: must be on or off (MID-20261207-75)", k, v)
			}
		case "include_types":
			normalized, err := normalizeAnalyzeImageIncludeTypes(v)
			if err != nil {
				return err
			}
			v = normalized
		}
		cleaned[k] = v
	}
	return saveProcessorConfig(AnalyzeImagesConfigPath(), cleaned, analyzeImagesConfigKeys)
}

func normalizeAnalyzeImageIncludeTypes(raw string) (string, error) {
	seen := make(map[string]bool)
	out := make([]string, 0, 3)
	for _, tok := range strings.Split(raw, ",") {
		t := strings.ToLower(strings.TrimSpace(tok))
		if t == "" {
			continue
		}
		if !allowedAnalyzeImageIncludeTypes[t] {
			return "", fmt.Errorf("invalid ANALYZE_IMAGES_INCLUDE_TYPES entry %q: allowed values are image, table-image, equation-image (MID-20261207-98)", t)
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return "", fmt.Errorf("ANALYZE_IMAGES_INCLUDE_TYPES must specify at least one line type (MID-20261207-06)")
	}
	return strings.Join(out, ","), nil
}

// parsePositiveDuration parses a Go duration string (e.g. "90s", "2m") or bare
// positive integer seconds (e.g. "180") into a positive time.Duration.
func parsePositiveDuration(raw string) (time.Duration, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return 0, fmt.Errorf("empty duration (MID-20261207-21)")
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs <= 0 || secs > math.MaxInt64/int64(time.Second) {
			return 0, fmt.Errorf("duration must be positive seconds (MID-20261207-25)")
		}
		return time.Duration(secs) * time.Second, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("invalid positive duration (MID-20261207-31)")
	}
	return d, nil
}
