package imageviewer

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/imagedescription"
	"github.com/chendingplano/shared/go/api/llm"
)

// MaxImageBytes caps uploaded or fetched images at the shared image-description limit.
const MaxImageBytes = imagedescription.MaxBytes

// AnalyzeImage runs the selected vision model on imageBytes and returns a JSON-serializable result.
func AnalyzeImage(ctx context.Context, model, language, userID string, imageBytes []byte, logger ApiTypes.JimoLogger) (any, error) {
	if strings.EqualFold(strings.TrimSpace(model), "mirage") {
		return analyzeWithMirage(ctx, language, imageBytes)
	}
	return analyzeWithLLM(ctx, model, language, userID, imageBytes, logger)
}

func analyzeWithMirage(ctx context.Context, language string, imageBytes []byte) (any, error) {
	payload := map[string]any{
		"image_base64": base64.StdEncoding.EncodeToString(imageBytes),
	}
	if lang := strings.TrimSpace(language); lang != "" {
		payload["language"] = lang
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode mirage request: %w (MID-20261207-47)", err)
	}
	endpoint := ResolveMirageURL() + "/describe"
	reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build mirage request: %w (MID-20261207-54)", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach mirage service at %s: %w (MID-20261207-60)", endpoint, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read mirage response: %w (MID-20261207-65)", err)
	}
	var parsed any
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("invalid mirage response (status %d): %w (MID-20261207-69)", resp.StatusCode, err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("mirage service error (%d): %s (MID-20261207-72)", resp.StatusCode, string(respBody))
	}
	return parsed, nil
}

func analyzeWithLLM(ctx context.Context, modelRef, language, userID string, imageBytes []byte, logger ApiTypes.JimoLogger) (any, error) {
	modelsPath, err := docprocessing.ResolveModelsFilePath("MODEL_DEF_FILE")
	if err != nil {
		return nil, fmt.Errorf("resolve model definitions: %w (MID-20261207-80)", err)
	}
	raw, err := os.ReadFile(modelsPath)
	if err != nil {
		return nil, fmt.Errorf("read model definitions: %w (MID-20261207-84)", err)
	}
	models := ApiTypes.LLMModelsFile{}
	if err := docprocessing.ParseTOMLMap(raw, &models); err != nil {
		return nil, fmt.Errorf("parse model definitions: %w (MID-20261207-88)", err)
	}
	def, ok := models[modelRef]
	if !ok || strings.TrimSpace(def.ModelName) == "" || def.TimeoutSec <= 0 {
		return nil, fmt.Errorf("vision model profile %q is missing or incomplete (MID-20261207-92)", modelRef)
	}

	reasoning := strings.ToLower(strings.TrimSpace(os.Getenv("IMAGE_DESCRIPTION_REASONING")))
	thinking := "disabled"
	if reasoning == "on" {
		thinking = "enabled"
	}
	pc := llm.ProviderConfig{
		ID:          llm.ProviderOpenAICompatible,
		BaseURL:     strings.TrimSpace(def.BaseURL),
		APIKey:      strings.TrimSpace(def.APIKey),
		ProfileName: modelRef,
		Extra:       map[string]string{"thinking_type": thinking},
	}
	client, err := llm.NewClient(pc, logger)
	if err != nil {
		return nil, fmt.Errorf("create llm client: %w (MID-20261207-109)", err)
	}
	promptRef := strings.TrimSpace(os.Getenv("IMAGE_DESCRIPTION_PROMPT"))
	if promptRef == "" {
		promptRef = "prompt-image-description-v3.md"
	}
	prompt, promptRef, _, err := docprocessing.LoadPromptByRef(promptRef)
	if err != nil {
		return nil, fmt.Errorf("load image prompt: %w (MID-20261207-117)", err)
	}
	langName := "English"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(language)), "zh") {
		langName = "Simplified Chinese"
	}
	prompt = strings.ReplaceAll(prompt, "{language}", langName)

	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(def.TimeoutSec)*time.Second)
	defer cancel()
	req := llm.Request{
		Model:      def.ModelName,
		UserID:     userID,
		PromptName: promptRef,
		CallReason: "image_viewer",
		CallLoc:    "MID-20261207-132",
	}
	text, err := imagedescription.Describe(reqCtx, client, req, imageBytes, prompt)
	if err != nil {
		return nil, fmt.Errorf("llm image analysis failed: %w (MID-20261207-136)", err)
	}
	return map[string]any{
		"description": text,
		"model":       modelRef,
		"language":    langName,
	}, nil
}

// FetchImageURL downloads an image from an http/https URL and returns bytes + file extension.
// If the URL redirects to a Google image-results page (?imgurl=...), it extracts and fetches imgurl.
func FetchImageURL(ctx context.Context, rawURL string) ([]byte, string, error) {
	return fetchImageURLHop(ctx, rawURL, 0)
}

func fetchImageURLHop(ctx context.Context, rawURL string, hop int) ([]byte, string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", fmt.Errorf("invalid image URL; must be http or https (MID-20261207-151)")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", fmt.Errorf("build image fetch request: %w (MID-20261207-157)", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ChenWebImageViewer/1.0)")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("fetch image URL: %w (MID-20261207-162)", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("image URL returned HTTP %d (MID-20261207-166)", resp.StatusCode)
	}

	if hop == 0 && resp.Request != nil && resp.Request.URL != nil {
		if embedded := strings.TrimSpace(resp.Request.URL.Query().Get("imgurl")); embedded != "" {
			return fetchImageURLHop(ctx, embedded, hop+1)
		}
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxImageBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read image URL body: %w (MID-20261207-177)", err)
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("image URL returned empty body (MID-20261207-180)")
	}
	if len(data) > MaxImageBytes {
		return nil, "", fmt.Errorf("image exceeds %d bytes limit (MID-20261207-183)", MaxImageBytes)
	}

	detected := http.DetectContentType(data)
	headerCT := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(detected, "image/") && !strings.HasPrefix(strings.ToLower(headerCT), "image/") {
		return nil, "", fmt.Errorf("URL did not return an image (detected %s); provide a direct image URL (MID-20261207-189)", detected)
	}

	ext := inferExtension(headerCT, resp.Request.URL.Path)
	if ext == ".jpg" && strings.HasPrefix(detected, "image/") {
		ext = inferExtension(detected, resp.Request.URL.Path)
	}
	return data, ext, nil
}

func inferExtension(contentType, nameOrPath string) string {
	if contentType != "" {
		if mediaType, _, err := mime.ParseMediaType(contentType); err == nil {
			switch strings.ToLower(mediaType) {
			case "image/jpeg", "image/jpg":
				return ".jpg"
			case "image/png":
				return ".png"
			case "image/webp":
				return ".webp"
			case "image/gif":
				return ".gif"
			case "image/bmp":
				return ".bmp"
			}
		}
	}
	ext := strings.ToLower(path.Ext(nameOrPath))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp":
		return ext
	default:
		return ".jpg"
	}
}
