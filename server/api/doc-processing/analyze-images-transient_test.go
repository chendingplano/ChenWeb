package docprocessing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
)

// A proxy in front of the vision provider answered 522 with an empty body (ChenWeb#146).
func visionProviderErr(status int) error {
	return &llmclients.ProviderError{Provider: llmclients.ProviderOpenAI, Model: "vision-primary", HTTPStatus: status}
}

func newTransientTestProcessor(fn func(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error)) (*AnalyzeImagesProcessor, *fakeVisionAnalyzer) {
	analyzer := &fakeVisionAnalyzer{fn: fn}
	return &AnalyzeImagesProcessor{Analyzer: analyzer, Logger: loggerutil.CreateDefaultLogger("20261214-146")}, analyzer
}

func withNoVisionRetryWait(t *testing.T) {
	saved := analyzeImagesProviderRetryDelays
	analyzeImagesProviderRetryDelays = []time.Duration{0, 0}
	t.Cleanup(func() { analyzeImagesProviderRetryDelays = saved })
}

func TestIsTransientProviderErrorRecognizesVisionHTTPStatus(t *testing.T) {
	for status, want := range map[int]bool{522: true, 503: true, 500: true, 429: true, 400: false, 401: false, 403: false} {
		err := fmt.Errorf("analyze image: %w", visionProviderErr(status))
		if got := isTransientProviderError(err); got != want {
			t.Errorf("status %d: transient = %v, want %v", status, got, want)
		}
	}
}

func TestAnalyzeImageRetriesTemporarilyUnavailableProvider(t *testing.T) {
	withNoVisionRetryWait(t)
	calls := 0
	proc, analyzer := newTransientTestProcessor(func(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error) {
		calls++
		if calls == 1 {
			return ImageVisionResult{}, visionProviderErr(522)
		}
		return ImageVisionResult{Description: "ok"}, nil
	})
	req := ImageVisionRequest{RecordID: 7, VisionModel: "vision-primary"}
	res, err := proc.analyzeImageWithRecovery(context.Background(), req, "vision-backup")
	if err != nil || res.Description != "ok" {
		t.Fatalf("got %+v, %v", res, err)
	}
	if len(analyzer.calls) != 2 || analyzer.calls[1].VisionModel != "vision-primary" {
		t.Fatalf("expected a second call to the primary model, got %+v", analyzer.calls)
	}
}

func TestAnalyzeImageFallsBackWhenProviderStaysUnavailable(t *testing.T) {
	withNoVisionRetryWait(t)
	proc, analyzer := newTransientTestProcessor(func(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error) {
		if req.VisionModel == "vision-primary" {
			return ImageVisionResult{}, visionProviderErr(522)
		}
		return ImageVisionResult{Description: "from backup"}, nil
	})
	req := ImageVisionRequest{RecordID: 7, VisionModel: "vision-primary"}
	res, err := proc.analyzeImageWithRecovery(context.Background(), req, "vision-backup")
	if err != nil || res.Description != "from backup" {
		t.Fatalf("got %+v, %v", res, err)
	}
	var models []string
	for _, c := range analyzer.calls {
		models = append(models, c.VisionModel)
	}
	if got := strings.Join(models, ","); got != "vision-primary,vision-primary,vision-primary,vision-backup" {
		t.Fatalf("call order = %s", got)
	}
}

func TestAnalyzeImageFailsWithoutBackupAfterRetries(t *testing.T) {
	withNoVisionRetryWait(t)
	proc, analyzer := newTransientTestProcessor(func(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error) {
		return ImageVisionResult{}, visionProviderErr(522)
	})
	_, err := proc.analyzeImageWithRecovery(context.Background(), ImageVisionRequest{VisionModel: "vision-primary"}, "")
	if err == nil || len(analyzer.calls) != 3 {
		t.Fatalf("expected failure after 3 calls, got %d calls, err %v", len(analyzer.calls), err)
	}
	if !strings.Contains(err.Error(), "3 attempts") || !strings.Contains(err.Error(), "ChenWeb#146") {
		t.Fatalf("error should say how many attempts were made: %v", err)
	}
}

func TestAnalyzeImageReportsBothFailuresWhenBackupFails(t *testing.T) {
	withNoVisionRetryWait(t)
	proc, _ := newTransientTestProcessor(func(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error) {
		if req.VisionModel == "vision-backup" {
			return ImageVisionResult{}, errors.New("backup refused")
		}
		return ImageVisionResult{}, visionProviderErr(503)
	})
	_, err := proc.analyzeImageWithRecovery(context.Background(), ImageVisionRequest{VisionModel: "vision-primary"}, "vision-backup")
	if err == nil || !strings.Contains(err.Error(), "backup refused") || !strings.Contains(err.Error(), "http=503") {
		t.Fatalf("error should carry both failures: %v", err)
	}
}

func TestAnalyzeImageDoesNotRetryOrFallBackOnUnreadableAnswer(t *testing.T) {
	withNoVisionRetryWait(t)
	proc, analyzer := newTransientTestProcessor(func(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error) {
		return ImageVisionResult{}, errors.New("parse vision JSON response: bad")
	})
	_, err := proc.analyzeImageWithRecovery(context.Background(), ImageVisionRequest{VisionModel: "vision-primary"}, "vision-backup")
	if err == nil || len(analyzer.calls) != 1 {
		t.Fatalf("expected one call and an error, got %d calls, err %v", len(analyzer.calls), err)
	}
}

func TestLoadAnalyzeImagesConfigReadsFallbackModel(t *testing.T) {
	t.Setenv("ANALYZE_IMAGES_PROMPT", "prompt-analyze-images-v1.md")
	t.Setenv("ANALYZE_IMAGES_MODEL_NAME", "vision-primary")
	t.Setenv("ANALYZE_IMAGES_MODEL_FALLBACK", " vision-backup ")
	t.Setenv("KB_CONFIG_FILE", t.TempDir()+"/config.toml")
	cfg, err := LoadAnalyzeImagesConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.FallbackModel != "vision-backup" {
		t.Fatalf("FallbackModel = %q", cfg.FallbackModel)
	}
}
