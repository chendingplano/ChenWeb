package kbhandler

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeTestConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write test config: %v", err)
	}
	return path
}

func TestLoadKbFrontendConfigReadsDefaultLanguageList(t *testing.T) {
	path := writeTestConfig(t, `
[frontend]
topic_types = ["fact"]
supported_languages = ["en", "zh-cn", "ja"]
default_language = ["zh-cn"]
`)
	t.Setenv("KB_CONFIG_FILE", path)

	cfg, err := LoadKbFrontendConfig()
	if err != nil {
		t.Fatalf("LoadKbFrontendConfig: %v", err)
	}
	if len(cfg.DefaultLanguage) != 1 || cfg.DefaultLanguage[0] != "zh-cn" {
		t.Fatalf("DefaultLanguage = %#v, want [zh-cn]", cfg.DefaultLanguage)
	}
	if len(cfg.SupportedLanguages) != 3 || cfg.SupportedLanguages[2] != "ja" {
		t.Fatalf("SupportedLanguages = %#v", cfg.SupportedLanguages)
	}
}

func TestLoadKbFrontendConfigDefaultsDefaultLanguageToEnWhenAbsent(t *testing.T) {
	path := writeTestConfig(t, `
[frontend]
supported_languages = ["en", "zh-cn"]
`)
	t.Setenv("KB_CONFIG_FILE", path)

	cfg, err := LoadKbFrontendConfig()
	if err != nil {
		t.Fatalf("LoadKbFrontendConfig: %v", err)
	}
	if len(cfg.DefaultLanguage) != 1 || cfg.DefaultLanguage[0] != "en" {
		t.Fatalf("DefaultLanguage = %#v, want [en]", cfg.DefaultLanguage)
	}
}

func TestLoadKbFrontendConfigDefaultProcessorsAreTheDefaultPackage(t *testing.T) {
	path := writeTestConfig(t, `
[doc-processing-packages]
Default = ["extract_metrics"]
Minimal = ["extract_products"]

[doc-processing]
required_processors = ["extract_metrics", "extract_products"]
default_processors = ["extract_products"]
`)
	t.Setenv("KB_CONFIG_FILE", path)

	cfg, err := LoadKbFrontendConfig()
	if err != nil {
		t.Fatalf("LoadKbFrontendConfig: %v", err)
	}
	if len(cfg.DefaultProcessors) != 1 || cfg.DefaultProcessors[0] != "extract_metrics" {
		t.Fatalf("DefaultProcessors = %#v, want the Default package [extract_metrics]", cfg.DefaultProcessors)
	}
	if got, want := cfg.ProcessorPackages["Default"], []string{"extract_metrics"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ProcessorPackages[Default] = %#v, want %v", got, want)
	}
}

func TestLoadKbFrontendConfigMergesSiblingLocalConfig(t *testing.T) {
	dir := t.TempDir()
	basePath := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(basePath, []byte("[frontend]\ntopic_types = [\"fact\"]\n"), 0o644); err != nil {
		t.Fatalf("write base config: %v", err)
	}
	localBody := "[doc-processing-packages]\nDefault = [\"extract_metrics\"]\n\n[doc-processing]\nrequired_processors = [\"extract_metrics\", \"extract_products\"]\ndefault_processors = [\"extract_metrics\"]\n"
	if err := os.WriteFile(filepath.Join(dir, "config.local.toml"), []byte(localBody), 0o644); err != nil {
		t.Fatalf("write local config: %v", err)
	}
	t.Setenv("KB_CONFIG_FILE", basePath)

	cfg, err := LoadKbFrontendConfig()
	if err != nil {
		t.Fatalf("LoadKbFrontendConfig: %v", err)
	}
	if got, want := cfg.RequiredProcessors, []string{"extract_metrics", "extract_products"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("RequiredProcessors = %#v, want %v", got, want)
	}
	if got, want := cfg.ProcessorPackages["Default"], []string{"extract_metrics"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ProcessorPackages[Default] = %#v, want %v", got, want)
	}
}

func TestDefaultUploadProcessingModeUsesSavedSetting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KB_CONFIG_FILE", filepath.Join(dir, "config.toml"))
	if got := defaultUploadProcessingMode(); got != "auto" {
		t.Fatalf("fallback = %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "doc-pipeline-defaults.json"), []byte(`{"mode":"upload_only"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if got := defaultUploadProcessingMode(); got != "upload_only" {
		t.Fatalf("saved mode = %q", got)
	}
}

func TestLoadKbFrontendConfigAppliesSavedDocProcessorDefaults(t *testing.T) {
	path := writeTestConfig(t, `
[doc-processing-packages]
Default = ["extract_metrics"]
Minimal = ["extract_products"]

[doc-processing]
required_processors = ["extract_metrics", "extract_products"]
default_processors = ["extract_metrics"]
`)
	t.Setenv("KB_CONFIG_FILE", path)

	overridePath := filepath.Join(filepath.Dir(path), "doc-pipeline-defaults.json")
	overrideBody := `{"mode":"auto","required_processors":["extract_products","extract_references"],"default_processors":["extract_references"]}`
	if err := os.WriteFile(overridePath, []byte(overrideBody), 0o644); err != nil {
		t.Fatalf("write override: %v", err)
	}

	cfg, err := LoadKbFrontendConfig()
	if err != nil {
		t.Fatalf("LoadKbFrontendConfig: %v", err)
	}
	if got, want := cfg.RequiredProcessors, []string{"extract_products", "extract_references"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("RequiredProcessors = %#v, want %v", got, want)
	}
	if got, want := cfg.DefaultProcessors, []string{"extract_references"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("DefaultProcessors = %#v, want %v", got, want)
	}
	if got, want := cfg.ProcessorPackages["Default"], []string{"extract_references"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ProcessorPackages[Default] = %#v, want %v", got, want)
	}
	if got, want := cfg.ProcessorPackages["Minimal"], []string{"extract_products"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ProcessorPackages[Minimal] = %#v, want %v", got, want)
	}
	if len(cfg.AvailableProcessors) == 0 {
		t.Fatal("expected non-empty AvailableProcessors")
	}
}
