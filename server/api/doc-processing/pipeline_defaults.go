package docprocessing

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PipelineDefaults holds the operator-saved processing mode and optional
// overrides for the selectable/visible and default doc processors. When
// RequiredProcessors or DefaultProcessors is nil, config.local.toml values are
// used.
type PipelineDefaults struct {
	Mode               string    `json:"mode,omitempty"`
	RequiredProcessors *[]string `json:"required_processors,omitempty"`
	DefaultProcessors  *[]string `json:"default_processors,omitempty"`
}

// PipelineDefaultsPath locates the operator defaults alongside the application config.
func PipelineDefaultsPath() string {
	path := strings.TrimSpace(os.Getenv("KB_CONFIG_FILE"))
	if path == "" {
		for _, key := range []string{"DOC_PROCESSOR_CONFIG", "EXTRACT_DOCMETA_CONFIG", "FILE_CONVERTER_CONFIG"} {
			if path = strings.TrimSpace(os.Getenv(key)); path != "" {
				break
			}
		}
	}
	if path == "" {
		dir, _ := os.Getwd()
		for i := 0; i < 6; i++ {
			candidate := filepath.Join(dir, "config.toml")
			if _, err := os.Stat(candidate); err == nil {
				path = candidate
				break
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if path == "" {
		path = "config.toml"
	}
	return filepath.Join(filepath.Dir(path), "doc-pipeline-defaults.json")
}

func LoadPipelineDefaults(path string) (PipelineDefaults, error) {
	var cfg PipelineDefaults
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(data, &cfg)
	return cfg, err
}

// SelectableOptionalProcessorNames returns all optional doc processors that
// can be configured as visible or default in the UI and runtime. Mandatory
// Phase-A processors and internal routing/facet stages are excluded.
func SelectableOptionalProcessorNames() []string {
	excluded := map[string]bool{
		"blocking":             true,
		"static_analyzer":      true,
		"chunking":             true,
		"extract_doc_metadata": true,
		"classify_document":    true,
		"facet_tier1":          true,
		"facet_tier2":          true,
	}
	seen := make(map[string]bool)
	out := make([]string, 0, len(optionalProductionProcessorOrder))
	for _, name := range optionalProductionProcessorOrder {
		norm := normalizeRuntimeName(name)
		if norm == "" || excluded[norm] || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	for _, spec := range RegisteredProcessors() {
		norm := normalizeRuntimeName(spec.Name)
		if norm == "" || excluded[norm] || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out
}

func writePipelineDefaultsAtomic(path string, cfg PipelineDefaults) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".pipeline-defaults-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0644); err == nil {
		_, err = f.Write(append(data, '\n'))
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func SavePipelineDefaults(path string, cfg PipelineDefaults) error {
	switch cfg.Mode {
	case "auto_offpeak", "auto", "upload_only", "pdf_parsing":
	default:
		return fmt.Errorf("invalid processing mode (MID-20261207-22)")
	}
	if existing, err := LoadPipelineDefaults(path); err == nil {
		if cfg.RequiredProcessors == nil {
			cfg.RequiredProcessors = existing.RequiredProcessors
		}
		if cfg.DefaultProcessors == nil {
			cfg.DefaultProcessors = existing.DefaultProcessors
		}
	}
	return writePipelineDefaultsAtomic(path, cfg)
}

// SaveDocProcessorDefaults validates and persists operator-configured visible
// (required_processors) and default (default_processors) doc processor lists,
// preserving any saved processing mode.
func SaveDocProcessorDefaults(path string, required, defaults []string) error {
	allowed := make(map[string]bool)
	for _, name := range SelectableOptionalProcessorNames() {
		allowed[name] = true
	}

	cleanReq := make([]string, 0, len(required))
	reqSet := make(map[string]bool, len(required))
	for _, raw := range required {
		name := normalizeRuntimeName(raw)
		if name == "" {
			continue
		}
		if !allowed[name] {
			return fmt.Errorf("unknown or non-configurable processor %q (MID-20261207-52)", raw)
		}
		if reqSet[name] {
			continue
		}
		reqSet[name] = true
		cleanReq = append(cleanReq, name)
	}

	cleanDef := make([]string, 0, len(defaults))
	defSet := make(map[string]bool, len(defaults))
	for _, raw := range defaults {
		name := normalizeRuntimeName(raw)
		if name == "" {
			continue
		}
		if !reqSet[name] {
			return fmt.Errorf("default processor %q must be enabled in visible processors (MID-20261207-69)", raw)
		}
		if defSet[name] {
			continue
		}
		defSet[name] = true
		cleanDef = append(cleanDef, name)
	}

	cfg := PipelineDefaults{}
	if existing, err := LoadPipelineDefaults(path); err == nil {
		cfg = existing
	}
	cfg.RequiredProcessors = &cleanReq
	cfg.DefaultProcessors = &cleanDef
	return writePipelineDefaultsAtomic(path, cfg)
}
