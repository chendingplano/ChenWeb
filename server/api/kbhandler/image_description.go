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

func describeUploadedImage(ctx context.Context, path, userID string, logger ApiTypes.JimoLogger) (string, error) {
	ref := strings.TrimSpace(os.Getenv("IMAGE_DESCRIPTION_MODEL_NAME"))
	if ref == "" {
		return "", fmt.Errorf("set IMAGE_DESCRIPTION_MODEL_NAME to a vision-capable model profile (MID-20261202-20)")
	}
	modelsPath, err := docprocessing.ResolveModelsFilePath("MODEL_DEF_FILE")
	if err != nil {
		return "", err
	}
	raw, err := os.ReadFile(modelsPath)
	if err != nil {
		return "", err
	}
	models := ApiTypes.LLMModelsFile{}
	if err := docprocessing.ParseTOMLMap(raw, &models); err != nil {
		return "", err
	}
	def, ok := models[ref]
	if !ok || strings.TrimSpace(def.ModelName) == "" || def.TimeoutSec <= 0 {
		return "", fmt.Errorf("image description model profile is missing or incomplete (MID-20261202-36)")
	}
	// Image descriptions are ordinary multimodal chat, not decision questions.
	pc := llm.ProviderConfig{
		ID:          llm.ProviderOpenAICompatible,
		BaseURL:     strings.TrimSpace(def.BaseURL),
		APIKey:      strings.TrimSpace(def.APIKey),
		ProfileName: ref,
	}
	client, err := llm.NewClient(pc, logger)
	if err != nil {
		return "", err
	}
	promptRef := strings.TrimSpace(os.Getenv("IMAGE_DESCRIPTION_PROMPT"))
	if promptRef == "" {
		promptRef = "prompt-image-description-v1.md"
	}
	prompt, promptRef, _, err := docprocessing.LoadPromptByRef(promptRef)
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, imagedescription.MaxBytes+1))
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(def.TimeoutSec)*time.Second)
	defer cancel()
	return imagedescription.Describe(ctx, client, llm.Request{Model: def.ModelName, UserID: userID, PromptName: promptRef, CallReason: "image_description", CallLoc: "MID-20261202-68"}, data, prompt)
}
