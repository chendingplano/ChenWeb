package docprocessing

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/spf13/viper"
)

func TestPipelineDefaultsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "defaults.json")
	want := PipelineDefaults{Mode: "auto"}
	if err := SavePipelineDefaults(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadPipelineDefaults(path)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, %v", got, err)
	}
	if err := SavePipelineDefaults(path, PipelineDefaults{Mode: "bad"}); err == nil {
		t.Fatal("accepted invalid mode")
	}
}

func TestConfiguredDefaultsAreTheDefaultPackage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KB_CONFIG_FILE", filepath.Join(dir, "config.toml"))
	viper.Set("doc-processing.default_processors", []string{"extract_products"})
	viper.Set("doc-processing-packages.default", []string{"extract_metrics_simple"})
	t.Cleanup(func() {
		viper.Set("doc-processing.default_processors", nil)
		viper.Set("doc-processing-packages.default", nil)
	})
	if got, want := configuredDefaultNames(), []string{"extract_metrics_simple"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want the Default package %v", got, want)
	}
	viper.Set("doc-processing-packages.default", nil)
	if got, want := configuredDefaultNames(), []string{"extract_products"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("without a Default package got %v, want default_processors %v", got, want)
	}
}

func TestSaveDocProcessorDefaultsPreservesModeAndOverridesRuntime(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("KB_CONFIG_FILE", filepath.Join(dir, "config.toml"))
	path := PipelineDefaultsPath()

	if err := SavePipelineDefaults(path, PipelineDefaults{Mode: "auto_offpeak"}); err != nil {
		t.Fatalf("SavePipelineDefaults: %v", err)
	}
	if err := SaveDocProcessorDefaults(path, []string{"extract_metrics_simple", "extract_products"}, []string{"extract_products"}); err != nil {
		t.Fatalf("SaveDocProcessorDefaults: %v", err)
	}

	got, err := LoadPipelineDefaults(path)
	if err != nil {
		t.Fatalf("LoadPipelineDefaults: %v", err)
	}
	if got.Mode != "auto_offpeak" {
		t.Fatalf("Mode = %q, want auto_offpeak", got.Mode)
	}
	if got.RequiredProcessors == nil || !reflect.DeepEqual(*got.RequiredProcessors, []string{"extract_metrics_simple", "extract_products"}) {
		t.Fatalf("RequiredProcessors = %#v", got.RequiredProcessors)
	}
	if got.DefaultProcessors == nil || !reflect.DeepEqual(*got.DefaultProcessors, []string{"extract_products"}) {
		t.Fatalf("DefaultProcessors = %#v", got.DefaultProcessors)
	}
	if names := configuredNames(); !reflect.DeepEqual(names, []string{"extract_metrics_simple", "extract_products"}) {
		t.Fatalf("configuredNames() = %v", names)
	}
	if defaults := configuredDefaultNames(); !reflect.DeepEqual(defaults, []string{"extract_products"}) {
		t.Fatalf("configuredDefaultNames() = %v", defaults)
	}

	// Saving mode again must keep saved processor lists intact.
	if err := SavePipelineDefaults(path, PipelineDefaults{Mode: "upload_only"}); err != nil {
		t.Fatalf("SavePipelineDefaults update mode: %v", err)
	}
	got, err = LoadPipelineDefaults(path)
	if err != nil {
		t.Fatalf("LoadPipelineDefaults after mode update: %v", err)
	}
	if got.Mode != "upload_only" || got.DefaultProcessors == nil || !reflect.DeepEqual(*got.DefaultProcessors, []string{"extract_products"}) {
		t.Fatalf("after mode update got %#v", got)
	}

	// Validation: default must be in required, and unknown processors rejected.
	if err := SaveDocProcessorDefaults(path, []string{"extract_metrics_simple"}, []string{"extract_products"}); err == nil {
		t.Fatal("expected error when default processor is not in required")
	}
	if err := SaveDocProcessorDefaults(path, []string{"not_a_real_processor"}, nil); err == nil {
		t.Fatal("expected error for unknown processor")
	}
}
