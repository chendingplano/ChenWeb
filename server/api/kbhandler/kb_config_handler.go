package kbhandler

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	appconfig "github.com/chendingplano/deepdoc/server/cmd/config"
)

type kbFrontendConfig struct {
	TopicTypes             []string            `json:"topic_types"`
	SupportedLanguages     []string            `json:"supported_languages"`
	DefaultLanguage        []string            `json:"default_language"`
	MandatoryProcessors    []string            `json:"mandatory_processors"`
	AvailableProcessors    []string            `json:"available_processors"`
	RequiredProcessors     []string            `json:"required_processors"`
	DefaultProcessors      []string            `json:"default_processors"`
	DefaultProcessingMode  string              `json:"default_processing_mode"`
	ProcessorPackages      map[string][]string `json:"processor_packages"`
	MaxDocProcessPipelines int                 `json:"max_doc_process_pipelines"`
	ImageGenerationModels  []string            `json:"image_generation_models"`
}

type kbFrontendConfigResponse struct {
	Status bool             `json:"status"`
	Config kbFrontendConfig `json:"config"`
}

// mandatoryProcessorIDs are always executed regardless of config or event operation list.
// "blocking" is excluded here because it is rendered as a separate always-on row in the UI.
var mandatoryProcessorIDs = []string{"static_analyzer", "chunking", "extract_doc_metadata"}

// GetKbFrontendConfig reads the [frontend] and [doc-processing] sections from config.toml
// and returns frontend configuration. The config file path is resolved via the
// KB_CONFIG_FILE env var, falling back to ./config.toml.
func GetKbFrontendConfig(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_CFG_001")
	defer rc.Close()

	cfg, err := LoadKbFrontendConfig()
	if err != nil {
		rc.GetLogger().Warn("load kb frontend config failed", "err", err)
		return c.JSON(http.StatusOK, kbFrontendConfigResponse{
			Status: true,
			Config: kbFrontendConfig{
				TopicTypes:             []string{},
				SupportedLanguages:     defaultSupportedLanguages(),
				DefaultLanguage:        defaultLanguageList(),
				MandatoryProcessors:    mandatoryProcessorIDs,
				AvailableProcessors:    availableSelectableProcessors(nil),
				RequiredProcessors:     []string{},
				DefaultProcessors:      []string{},
				DefaultProcessingMode:  "auto_offpeak",
				ProcessorPackages:      map[string][]string{},
				MaxDocProcessPipelines: maxDocProcessPipelinesFromEnv(),
				ImageGenerationModels:  appconfig.GetImageGenerationModels(),
			},
		})
	}

	return c.JSON(http.StatusOK, kbFrontendConfigResponse{Status: true, Config: cfg})
}

type rawKbFrontendSection struct {
	Frontend struct {
		TopicTypes         []string `toml:"topic_types"`
		SupportedLanguages []string `toml:"supported_languages"`
		DefaultLanguage    []string `toml:"default_language"`
	} `toml:"frontend"`
	DocProcessing struct {
		RequiredProcessors []string `toml:"required_processors"`
		DefaultProcessors  []string `toml:"default_processors"`
	} `toml:"doc-processing"`
	ProcessorPackages map[string][]string `toml:"doc-processing-packages"`
}

// LoadKbFrontendConfig reads the [frontend] and [doc-processing] sections from
// config.toml. Exported so other packages (e.g. doc-reviews, for on-demand
// finding translation) can reuse the same config source.
func LoadKbFrontendConfig() (kbFrontendConfig, error) {
	path := resolveKbConfigFilePath()
	body, err := os.ReadFile(path)
	if err != nil {
		return kbFrontendConfig{}, err
	}
	var raw rawKbFrontendSection
	if err := toml.Unmarshal(body, &raw); err != nil {
		return kbFrontendConfig{}, err
	}
	localPath := filepath.Join(filepath.Dir(path), "config.local.toml")
	if filepath.Clean(localPath) != filepath.Clean(path) {
		if localBody, localErr := os.ReadFile(localPath); localErr == nil {
			if err := toml.Unmarshal(localBody, &raw); err != nil {
				return kbFrontendConfig{}, err
			}
		} else if !os.IsNotExist(localErr) {
			return kbFrontendConfig{}, localErr
		}
	}
	types := raw.Frontend.TopicTypes
	if types == nil {
		types = []string{}
	}
	supportedLanguages := raw.Frontend.SupportedLanguages
	if len(supportedLanguages) == 0 {
		supportedLanguages = defaultSupportedLanguages()
	}
	defaultLanguage := raw.Frontend.DefaultLanguage
	if len(defaultLanguage) == 0 {
		defaultLanguage = defaultLanguageList()
	}
	reqProcs := raw.DocProcessing.RequiredProcessors
	if reqProcs == nil {
		reqProcs = []string{}
	}
	defaultProcs := raw.DocProcessing.DefaultProcessors
	if defaultProcs == nil {
		defaultProcs = []string{}
	}
	packages := raw.ProcessorPackages
	if packages == nil {
		packages = map[string][]string{}
	}
	// The system default processors are the Default package.
	if ids := defaultPackageProcessors(packages); len(ids) > 0 {
		defaultProcs = ids
	}
	mode := "auto_offpeak"
	if defaults, err := docprocessing.LoadPipelineDefaults(docprocessing.PipelineDefaultsPath()); err == nil {
		if strings.TrimSpace(defaults.Mode) != "" {
			mode = defaults.Mode
		}
		if defaults.RequiredProcessors != nil {
			reqProcs = append([]string(nil), (*defaults.RequiredProcessors)...)
		}
		if defaults.DefaultProcessors != nil {
			defaultProcs = append([]string(nil), (*defaults.DefaultProcessors)...)
			setDefaultPackageProcessors(packages, defaultProcs)
		}
	}
	return kbFrontendConfig{
		DefaultProcessingMode:  mode,
		TopicTypes:             types,
		SupportedLanguages:     supportedLanguages,
		DefaultLanguage:        defaultLanguage,
		MandatoryProcessors:    mandatoryProcessorIDs,
		AvailableProcessors:    availableSelectableProcessors(reqProcs),
		RequiredProcessors:     reqProcs,
		DefaultProcessors:      defaultProcs,
		ProcessorPackages:      packages,
		MaxDocProcessPipelines: maxDocProcessPipelinesFromEnv(),
		ImageGenerationModels:  appconfig.GetImageGenerationModels(),
	}, nil
}

func defaultSupportedLanguages() []string {
	return []string{"en", "zh-cn"}
}

func defaultLanguageList() []string {
	return []string{"en"}
}

func maxDocProcessPipelinesFromEnv() int {
	raw := strings.TrimSpace(os.Getenv("MAX_DOC_PROCESS_PIPELINES"))
	if raw == "" {
		return 10
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 10
	}
	return n
}

func resolveKbConfigFilePath() string {
	if v := strings.TrimSpace(os.Getenv("KB_CONFIG_FILE")); v != "" {
		return v
	}
	// Walk up from the current working directory looking for config.toml
	cur, _ := os.Getwd()
	for i := 0; i < 6; i++ {
		candidate := filepath.Join(cur, "config.toml")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "./config.toml"
}

// defaultPackageProcessors returns the processors of the package named
// "Default" (any letter case), or nil when there is none.
func defaultPackageProcessors(packages map[string][]string) []string {
	for name, ids := range packages {
		if strings.EqualFold(strings.TrimSpace(name), "default") {
			return ids
		}
	}
	return nil
}

// setDefaultPackageProcessors updates the existing case-insensitive "Default"
// package entry in place, or inserts "Default" when absent.
func setDefaultPackageProcessors(packages map[string][]string, ids []string) {
	copied := append([]string(nil), ids...)
	for name := range packages {
		if strings.EqualFold(strings.TrimSpace(name), "default") {
			packages[name] = copied
			return
		}
	}
	packages["Default"] = copied
}

// availableSelectableProcessors returns all optional doc processors known to
// the runtime plus any non-mandatory IDs already present in required_processors.
func availableSelectableProcessors(reqProcs []string) []string {
	mandatory := make(map[string]bool, len(mandatoryProcessorIDs)+1)
	mandatory["blocking"] = true
	for _, id := range mandatoryProcessorIDs {
		mandatory[id] = true
	}
	seen := make(map[string]bool)
	out := make([]string, 0)
	for _, id := range docprocessing.SelectableOptionalProcessorNames() {
		if mandatory[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	for _, raw := range reqProcs {
		id := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "-", "_"))
		if id == "" || mandatory[id] || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

type putDocProcessorDefaultsRequest struct {
	RequiredProcessors []string `json:"required_processors"`
	DefaultProcessors  []string `json:"default_processors"`
}

// PutDocProcessorDefaults saves the administrator's configured visible
// (required_processors) and default (default_processors) doc processors.
func PutDocProcessorDefaults(c echo.Context) error {
	rc, err := requirePendingFilesAdmin(c, "20261207-411")
	if err != nil {
		rc.Close()
		return err
	}
	defer rc.Close()
	var req putDocProcessorDefaultsRequest
	if err := c.Bind(&req); err != nil {
		rc.GetLogger().Warn("invalid doc processor defaults payload", "loc", "MID-20261207-73", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid doc processor configuration (MID-20261207-73)"})
	}
	if err := docprocessing.SaveDocProcessorDefaults(docprocessing.PipelineDefaultsPath(), req.RequiredProcessors, req.DefaultProcessors); err != nil {
		rc.GetLogger().Warn("save doc processor defaults failed", "loc", "MID-20261207-76", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	rc.GetLogger().Info("saved doc processor defaults", "loc", "MID-20261207-79", "required_count", len(req.RequiredProcessors), "default_count", len(req.DefaultProcessors))
	cfg, cfgErr := LoadKbFrontendConfig()
	if cfgErr != nil {
		return c.JSON(http.StatusOK, map[string]any{"status": true})
	}
	return c.JSON(http.StatusOK, kbFrontendConfigResponse{Status: true, Config: cfg})
}

// PutPipelineDefaults saves the administrator's default processing mode for
// future runs. The default processors come from the Default package in config.
func PutPipelineDefaults(c echo.Context) error {
	rc, err := requirePendingFilesAdmin(c, "CWB_PIPE_CFG_001")
	if err != nil {
		rc.Close()
		return err
	}
	defer rc.Close()
	var defaults docprocessing.PipelineDefaults
	if err := c.Bind(&defaults); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid configuration"})
	}
	if err := docprocessing.SavePipelineDefaults(docprocessing.PipelineDefaultsPath(), defaults); err != nil {
		rc.GetLogger().Warn("save pipeline defaults failed", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true})
}

func defaultUploadProcessingMode() string {
	cfg, err := docprocessing.LoadPipelineDefaults(docprocessing.PipelineDefaultsPath())
	if err == nil {
		if _, ok := allowedProcessingModes[cfg.Mode]; ok {
			return cfg.Mode
		}
	}
	return "auto"
}
