package docprocessing

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveAndLoadAnalyzeImagesConfigOverrides(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(base, []byte("[image-processing]\nvision-models = [\"base-vision\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KB_CONFIG_FILE", base)
	t.Setenv("ANALYZE_IMAGES_MODEL_NAME", "env-vision")
	t.Setenv("ANALYZE_IMAGES_PROMPT", "prompt-analyze-images-env.md")
	t.Setenv("ANALYZE_IMAGES_INCLUDE_TYPES", "")
	t.Setenv("ANALYZE_IMAGES_CONCURRENCY", "")
	t.Setenv("ANALYZE_IMAGES_TIMEOUT", "")
	t.Setenv("ANALYZE_IMAGES_MAX_BYTES", "")
	t.Setenv("ANALYZE_IMAGES_REASONING", "")

	// Save operator overrides that supersede env and defaults.
	err := SaveAnalyzeImagesConfig(ProductsConfig{
		"ANALYZE_IMAGES_MODEL_NAME":    "saved-vision",
		"ANALYZE_IMAGES_PROMPT":        "prompt-analyze-images-v1.md",
		"ANALYZE_IMAGES_INCLUDE_TYPES": "image, table-image",
		"ANALYZE_IMAGES_CONCURRENCY":   "6",
		"ANALYZE_IMAGES_TIMEOUT":       "2m",
		"ANALYZE_IMAGES_MAX_BYTES":     "10485760",
		"ANALYZE_IMAGES_REASONING":     "on",
	})
	if err != nil {
		t.Fatalf("SaveAnalyzeImagesConfig failed: %v", err)
	}

	cfg, err := LoadAnalyzeImagesConfig()
	if err != nil {
		t.Fatalf("LoadAnalyzeImagesConfig failed: %v", err)
	}
	if cfg.VisionModel != "saved-vision" {
		t.Fatalf("expected VisionModel saved-vision, got %q", cfg.VisionModel)
	}
	if cfg.PromptRef != "prompt-analyze-images-v1.md" {
		t.Fatalf("expected PromptRef prompt-analyze-images-v1.md, got %q", cfg.PromptRef)
	}
	if !cfg.IncludeTypes["image"] || !cfg.IncludeTypes["table-image"] || cfg.IncludeTypes["equation-image"] {
		t.Fatalf("unexpected IncludeTypes: %#v", cfg.IncludeTypes)
	}
	if cfg.Concurrency != 6 {
		t.Fatalf("expected Concurrency 6, got %d", cfg.Concurrency)
	}
	if cfg.Timeout != 2*time.Minute {
		t.Fatalf("expected Timeout 2m, got %v", cfg.Timeout)
	}
	if cfg.MaxBytes != 10485760 {
		t.Fatalf("expected MaxBytes 10485760, got %d", cfg.MaxBytes)
	}
	if cfg.Reasoning != "on" {
		t.Fatalf("expected Reasoning on, got %q", cfg.Reasoning)
	}

	// Clearing overrides falls back to env and defaults.
	if err := SaveAnalyzeImagesConfig(ProductsConfig{
		"ANALYZE_IMAGES_MODEL_NAME": "",
		"ANALYZE_IMAGES_PROMPT":     "",
	}); err != nil {
		t.Fatalf("clearing overrides failed: %v", err)
	}
	cfg, err = LoadAnalyzeImagesConfig()
	if err != nil {
		t.Fatalf("LoadAnalyzeImagesConfig after clear failed: %v", err)
	}
	if cfg.VisionModel != "env-vision" {
		t.Fatalf("expected env-vision fallback, got %q", cfg.VisionModel)
	}
	if cfg.PromptRef != "prompt-analyze-images-env.md" {
		t.Fatalf("expected prompt-analyze-images-env.md fallback, got %q", cfg.PromptRef)
	}
}

func TestSaveAnalyzeImagesConfigValidation(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(base, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KB_CONFIG_FILE", base)

	cases := []struct {
		name string
		cfg  ProductsConfig
	}{
		{"unknown key", ProductsConfig{"UNKNOWN_KEY": "1"}},
		{"zero concurrency", ProductsConfig{"ANALYZE_IMAGES_CONCURRENCY": "0"}},
		{"negative max bytes", ProductsConfig{"ANALYZE_IMAGES_MAX_BYTES": "-5"}},
		{"invalid duration", ProductsConfig{"ANALYZE_IMAGES_TIMEOUT": "not-a-duration"}},
		{"zero duration", ProductsConfig{"ANALYZE_IMAGES_TIMEOUT": "0s"}},
		{"zero bare seconds", ProductsConfig{"ANALYZE_IMAGES_TIMEOUT": "0"}},
		{"negative bare seconds", ProductsConfig{"ANALYZE_IMAGES_TIMEOUT": "-10"}},
		{"invalid reasoning", ProductsConfig{"ANALYZE_IMAGES_REASONING": "maybe"}},
		{"invalid include type", ProductsConfig{"ANALYZE_IMAGES_INCLUDE_TYPES": "image,bogus"}},
		{"empty include types tokens", ProductsConfig{"ANALYZE_IMAGES_INCLUDE_TYPES": " , "}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := SaveAnalyzeImagesConfig(tc.cfg); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestAnalyzeImagesTimeoutBareSeconds(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(base, []byte("[image-processing]\nvision-models = [\"base-vision\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KB_CONFIG_FILE", base)
	t.Setenv("ANALYZE_IMAGES_PROMPT", "prompt-analyze-images-v1.md")
	t.Setenv("ANALYZE_IMAGES_TIMEOUT", "180")

	cfg, err := LoadAnalyzeImagesConfig()
	if err != nil {
		t.Fatalf("LoadAnalyzeImagesConfig with bare seconds env failed: %v", err)
	}
	if cfg.Timeout != 180*time.Second {
		t.Fatalf("expected 180s timeout, got %v", cfg.Timeout)
	}

	if err := SaveAnalyzeImagesConfig(ProductsConfig{"ANALYZE_IMAGES_TIMEOUT": "180"}); err != nil {
		t.Fatalf("SaveAnalyzeImagesConfig with bare seconds failed: %v", err)
	}
	saved, err := LoadAnalyzeImagesSavedConfig()
	if err != nil {
		t.Fatalf("LoadAnalyzeImagesSavedConfig failed: %v", err)
	}
	if saved["ANALYZE_IMAGES_TIMEOUT"] != "180s" {
		t.Fatalf("expected normalized 180s, got %q", saved["ANALYZE_IMAGES_TIMEOUT"])
	}
}
