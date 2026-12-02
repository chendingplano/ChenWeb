package kbhandler

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/imagedescription"
	"github.com/chendingplano/shared/go/api/llm"
)

func describeUploadedImage(ctx context.Context, path, userID string, recordID, runID int64, logger ApiTypes.JimoLogger) (string, string, error) {
	ref := strings.TrimSpace(os.Getenv("IMAGE_DESCRIPTION_MODEL_NAME"))
	if ref == "" {
		return "", "", fmt.Errorf("set IMAGE_DESCRIPTION_MODEL_NAME to a vision-capable model profile (MID-20261202-20)")
	}
	modelsPath, err := docprocessing.ResolveModelsFilePath("MODEL_DEF_FILE")
	if err != nil {
		return "", "", err
	}
	raw, err := os.ReadFile(modelsPath)
	if err != nil {
		return "", "", err
	}
	models := ApiTypes.LLMModelsFile{}
	if err := docprocessing.ParseTOMLMap(raw, &models); err != nil {
		return "", "", err
	}
	def, ok := models[ref]
	if !ok || strings.TrimSpace(def.ModelName) == "" || def.TimeoutSec <= 0 {
		return "", "", fmt.Errorf("image description model profile is missing or incomplete (MID-20261202-36)")
	}
	reasoning := strings.ToLower(strings.TrimSpace(os.Getenv("IMAGE_DESCRIPTION_REASONING")))
	if reasoning == "" {
		reasoning = "on"
	}
	if reasoning != "on" && reasoning != "off" {
		return "", "", fmt.Errorf("IMAGE_DESCRIPTION_REASONING must be on or off (MID-20261202-43)")
	}
	thinking := "enabled"
	if reasoning == "off" {
		thinking = "disabled"
	}
	// Image descriptions are ordinary multimodal chat, not decision questions.
	pc := llm.ProviderConfig{
		ID:          llm.ProviderOpenAICompatible,
		BaseURL:     strings.TrimSpace(def.BaseURL),
		APIKey:      strings.TrimSpace(def.APIKey),
		ProfileName: ref,
		Extra:       map[string]string{"thinking_type": thinking},
	}
	client, err := llm.NewClient(pc, logger)
	if err != nil {
		return "", "", err
	}
	promptRef := strings.TrimSpace(os.Getenv("IMAGE_DESCRIPTION_PROMPT"))
	if promptRef == "" {
		promptRef = "prompt-image-description-v3.md"
	}
	prompt, promptRef, _, err := docprocessing.LoadPromptByRef(promptRef)
	if err != nil {
		return "", "", err
	}
	if !strings.Contains(prompt, "{language}") {
		return "", "", fmt.Errorf("image description prompt must contain {language} (MID-20261202-70)")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, imagedescription.MaxBytes+1))
	if err != nil {
		return "", "", err
	}
	// Use the same orientation detector as the image viewer, so diagrams are
	// reconstructed in the upright layout the user sees rather than sideways.
	rotation, known, orientationErr := detectImageRotation(ctx, path)
	if orientationErr != nil {
		logger.Warn("image orientation unavailable; using original image (MID-20261202-85)", "loc", "MID-20261202-85", "err", orientationErr)
	} else if known && rotation != 0 {
		upright, rotateErr := rotateDescriptionImage(data, rotation)
		if rotateErr != nil || len(upright) > imagedescription.MaxBytes {
			logger.Warn("image orientation correction unavailable; using original image (MID-20261202-89)", "loc", "MID-20261202-89", "err", rotateErr)
		} else {
			data = upright
			logger.Info("vision image orientation corrected (MID-20261202-92)", "loc", "MID-20261202-92", "rotation", rotation, "prompt", promptRef)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(def.TimeoutSec)*time.Second)
	defer cancel()
	req := llm.Request{Model: def.ModelName, UserID: userID, RecordID: recordID, RunID: runID, PromptName: promptRef, CallReason: "image_description", CallLoc: "MID-20261202-97"}
	english, err := imagedescription.Describe(ctx, client, req, data, strings.ReplaceAll(prompt, "{language}", "English"))
	if err != nil {
		return "", "", err
	}
	chinese, err := imagedescription.Describe(ctx, client, req, data, strings.ReplaceAll(prompt, "{language}", "Simplified Chinese"))
	return english, chinese, err
}
