package kbhandler

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/shared/go/api/imagedescription"
	"github.com/labstack/echo/v4"
)

const analyzeImagesPromptPrefix = "prompt-analyze-images-"

// GetAnalyzeImagesConfig returns saved overrides, inherited values, and
// selectable vision models and prompts for the analyze_images doc processor.
func GetAnalyzeImagesConfig(c echo.Context) error {
	rc, err := requirePendingFilesAdmin(c, "20261207-601")
	if err != nil {
		rc.Close()
		return err
	}
	defer rc.Close()

	saved, err := docprocessing.LoadAnalyzeImagesSavedConfig()
	if err != nil {
		rc.GetLogger().Warn("load analyze_images config failed", "loc", "MID-20261207-29", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "Failed to read analyze_images configuration. (MID-20261207-32)",
		})
	}

	visionModels, err := docprocessing.LoadVisionModelsFromConfig()
	if err != nil {
		rc.GetLogger().Warn("load vision models failed", "loc", "MID-20261207-38", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "Failed to read configured vision models. (MID-20261207-41)",
		})
	}

	// The model picker offers only [image-processing].vision-models: text-only
	// doc-processing models cannot analyze images.
	models := mergeUniqueStrings(visionModels)
	prompts := listAnalyzeImagesPrompts(filepath.Dir(resolveKbConfigFilePath()))

	inherited := map[string]string{
		"ANALYZE_IMAGES_MODEL_NAME":    "",
		"ANALYZE_IMAGES_PROMPT":        "",
		"ANALYZE_IMAGES_INCLUDE_TYPES": "image,table-image,equation-image",
		"ANALYZE_IMAGES_CONCURRENCY":   "4",
		"ANALYZE_IMAGES_TIMEOUT":       "90s",
		"ANALYZE_IMAGES_MAX_BYTES":     strconv.FormatInt(imagedescription.MaxBytes, 10),
		"ANALYZE_IMAGES_REASONING":     "off",
	}
	if len(visionModels) > 0 {
		inherited["ANALYZE_IMAGES_MODEL_NAME"] = visionModels[0]
	}
	for key := range inherited {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			inherited[key] = v
		}
	}

	return c.JSON(http.StatusOK, map[string]any{
		"status":        true,
		"config":        saved,
		"inherited":     inherited,
		"models":        models,
		"vision_models": visionModels,
		"prompts":       prompts,
	})
}

// PutAnalyzeImagesConfig validates and saves operator overrides for analyze_images.
func PutAnalyzeImagesConfig(c echo.Context) error {
	rc, err := requirePendingFilesAdmin(c, "20261207-602")
	if err != nil {
		rc.Close()
		return err
	}
	defer rc.Close()

	var cfg docprocessing.ProductsConfig
	if err := c.Bind(&cfg); err != nil || cfg == nil {
		rc.GetLogger().Warn("invalid analyze_images config payload", "loc", "MID-20261207-87", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: "Invalid analyze_images configuration payload. (MID-20261207-90)",
		})
	}

	if err := docprocessing.SaveAnalyzeImagesConfig(cfg); err != nil {
		rc.GetLogger().Warn("save analyze_images config failed", "loc", "MID-20261207-95", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: err.Error(),
		})
	}

	saved, err := docprocessing.LoadAnalyzeImagesSavedConfig()
	if err != nil {
		saved = cfg
	}
	rc.GetLogger().Info("saved analyze_images config", "loc", "MID-20261207-06", "override_count", len(saved))
	return c.JSON(http.StatusOK, map[string]any{
		"status": true,
		"config": saved,
	})
}

func mergeUniqueStrings(lists ...[]string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	for _, list := range lists {
		for _, item := range list {
			v := strings.TrimSpace(item)
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func listAnalyzeImagesPrompts(configDir string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	dirs := []string{
		strings.TrimSpace(os.Getenv("PROMPT_DIR")),
		filepath.Join(configDir, "prompts"),
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() && strings.HasPrefix(name, analyzeImagesPromptPrefix) && strings.HasSuffix(name, ".md") && !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}
