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
	viper.Set("doc-processing-packages.default", []string{"extract_metrics"})
	t.Cleanup(func() {
		viper.Set("doc-processing.default_processors", nil)
		viper.Set("doc-processing-packages.default", nil)
	})
	if got, want := configuredDefaultNames(), []string{"extract_metrics"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want the Default package %v", got, want)
	}
	viper.Set("doc-processing-packages.default", nil)
	if got, want := configuredDefaultNames(), []string{"extract_products"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("without a Default package got %v, want default_processors %v", got, want)
	}
}
