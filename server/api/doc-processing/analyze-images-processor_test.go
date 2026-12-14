package docprocessing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chendingplano/shared/go/api/loggerutil"
)

type fakeDocImageInputStore struct {
	mu      sync.Mutex
	rec     DocMetadataInputRecord
	updates []DocMetadataUpdate
}

func (f *fakeDocImageInputStore) GetInputRecord(_ context.Context, _ int64) (DocMetadataInputRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rec, nil
}

func (f *fakeDocImageInputStore) UpdateInputMetadata(_ context.Context, _ int64, upd DocMetadataUpdate) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, upd)
	f.rec.StatusRaw = upd.StatusRaw
	return nil
}

type fakeDocImageStore struct {
	mu           sync.Mutex
	existing     map[string]DocImageBundle
	replaced     []DocImageBundle
	replaceCalls int
	replaceErr   error
}

func (f *fakeDocImageStore) LoadExistingByRecord(_ context.Context, _ int64) (map[string]DocImageBundle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.existing == nil {
		return map[string]DocImageBundle{}, nil
	}
	return f.existing, nil
}

func (f *fakeDocImageStore) Replace(_ context.Context, _ int64, bundles []DocImageBundle) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replaceCalls++
	if f.replaceErr != nil {
		return f.replaceErr
	}
	f.replaced = append([]DocImageBundle(nil), bundles...)
	return nil
}

type fakeVisionAnalyzer struct {
	mu    sync.Mutex
	calls []ImageVisionRequest
	fn    func(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error)
}

func (f *fakeVisionAnalyzer) Analyze(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error) {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	fn := f.fn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return ImageVisionResult{
		ImageType:      "diagram",
		Title:          "Test Diagram",
		Description:    "A test diagram showing two connected boxes.",
		VisibleText:    "Box A -> Box B",
		DominantColors: []string{"blue", "white"},
		Keywords:       []string{"diagram", "boxes"},
		Objects: []DocImageObjectRecord{
			{LocalID: "obj_1", ObjectName: "Box A", ObjectType: "component", Description: "Left box", Color: "blue"},
			{LocalID: "obj_2", ObjectName: "Box B", ObjectType: "component", Description: "Right box", Color: "white"},
		},
		Relations: []DocImageObjectRelationRecord{
			{SourceLocalID: "obj_1", TargetLocalID: "obj_2", RelationType: "connects_to", Description: "Arrow from A to B"},
		},
		RawJSON: `{"image_type":"diagram","description":"A test diagram showing two connected boxes."}`,
	}, nil
}

func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func writeTestDocImagesFixture(t *testing.T, lineFileContent string, files map[string][]byte) (string, string) {
	t.Helper()
	dir := t.TempDir()
	for rel, data := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
	lineFile := filepath.Join(dir, "sample_mineru.txt")
	if err := os.WriteFile(lineFile, []byte(lineFileContent), 0o644); err != nil {
		t.Fatalf("write line file: %v", err)
	}
	return dir, lineFile
}

func TestAnalyzeImagesProcessor_FiguresAnalyzedAndTablesFormulasSkipped(t *testing.T) {
	pngA := makeTestPNG(t, 16, 12, color.RGBA{R: 10, G: 20, B: 200, A: 255})
	pngTbl := makeTestPNG(t, 20, 10, color.RGBA{R: 200, G: 200, B: 200, A: 255})
	pngEq := makeTestPNG(t, 10, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	pngExtra := makeTestPNG(t, 8, 8, color.RGBA{R: 0, G: 180, B: 0, A: 255})

	lines := strings.Join([]string{
		"1\t1\timage-caption\tArial\t10\t[100, 100, 500, 120]\tFigure 1: Architecture",
		"2\t1\timage\tArial\t10\t[100, 130, 500, 400]\timages/fig1.png",
		"3\t1\timage-footnote\tArial\t9\t[100, 410, 500, 430]\tNote: Simplified view",
		"4\t2\ttable-caption\tArial\t10\t[100, 100, 500, 120]\tTable 1: Metrics",
		"5\t2\ttable-image\tArial\t10\t[100, 130, 500, 300]\timages/tbl1.png",
		"6\t2\ttable\tArial\t10\t[100, 130, 500, 300]\t<table><tr><td>1</td></tr></table>",
		"7\t3\tequation-image\tArial\t10\t[100, 200, 300, 240]\timages/eq1.png",
	}, "\n") + "\n"

	_, lineFile := writeTestDocImagesFixture(t, lines, map[string][]byte{
		"images/fig1.png":  pngA,
		"images/tbl1.png":  pngTbl,
		"images/eq1.png":   pngEq,
		"images/extra.png": pngExtra,
	})

	inputStore := &fakeDocImageInputStore{
		rec: DocMetadataInputRecord{ID: 42, ParserName: "mineru", SourceLanguage: "en"},
	}
	imgStore := &fakeDocImageStore{}
	analyzer := &fakeVisionAnalyzer{}

	proc := &AnalyzeImagesProcessor{
		InputStore: inputStore,
		Store:      imgStore,
		Analyzer:   analyzer,
		ConfigLoader: func() (AnalyzeImagesConfig, error) {
			return AnalyzeImagesConfig{
				VisionModel:  "test-vision-model",
				PromptRef:    "prompt-analyze-images-v1.md",
				IncludeTypes: map[string]bool{"image": true, "table-image": true, "equation-image": true},
				Concurrency:  2,
				MaxBytes:     10 << 20,
				Reasoning:    "off",
			}, nil
		},
		Logger: loggerutil.CreateDefaultLogger("20261207-999"),
	}

	payload, _ := json.Marshal(map[string]any{"record_id": 42, "filename": lineFile, "force": true})
	if err := proc.HandleEvent(context.Background(), payload); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}

	// Only fig1.png (image) and extra.png (directory_scan) should call the vision model.
	if len(analyzer.calls) != 2 {
		t.Fatalf("expected 2 vision calls (figure + directory_scan), got %d", len(analyzer.calls))
	}
	if imgStore.replaceCalls != 1 {
		t.Fatalf("expected 1 Replace call, got %d", imgStore.replaceCalls)
	}
	if len(imgStore.replaced) != 4 {
		t.Fatalf("expected 4 doc_images rows, got %d", len(imgStore.replaced))
	}

	fig := imgStore.replaced[0]
	if fig.Image.ImageID != "42_img_1" || fig.Image.AnalysisStatus != "success" || fig.Image.Caption != "Figure 1: Architecture" || fig.Image.Footnote != "Note: Simplified view" {
		t.Fatalf("unexpected figure row: %+v", fig.Image)
	}
	if fig.Image.Width == nil || *fig.Image.Width != 16 || fig.Image.Height == nil || *fig.Image.Height != 12 {
		t.Fatalf("unexpected dimensions: %v x %v", fig.Image.Width, fig.Image.Height)
	}
	if len(fig.Objects) != 2 || len(fig.Relations) != 1 {
		t.Fatalf("expected 2 objects and 1 relation, got %d objects, %d relations", len(fig.Objects), len(fig.Relations))
	}

	tbl := imgStore.replaced[1]
	if tbl.Image.SourceLineType != "table-image" || tbl.Image.AnalysisStatus != "skipped" || tbl.Image.ImageType != "table" || tbl.Image.VisionModel != "" {
		t.Fatalf("unexpected table-image row: %+v", tbl.Image)
	}

	eq := imgStore.replaced[2]
	if eq.Image.SourceLineType != "equation-image" || eq.Image.AnalysisStatus != "skipped" || eq.Image.ImageType != "formula" || eq.Image.VisionModel != "" {
		t.Fatalf("unexpected equation-image row: %+v", eq.Image)
	}

	extra := imgStore.replaced[3]
	if extra.Image.SourceLineType != "directory_scan" || extra.Image.AnalysisStatus != "success" || extra.Image.PageNumber != nil {
		t.Fatalf("unexpected directory_scan row: %+v", extra.Image)
	}
}

func TestAnalyzeImagesProcessor_ZeroImagesSucceeds(t *testing.T) {
	lines := "1\t1\tparagraph\tArial\t11\t[10, 10, 100, 30]\tText only document.\n"
	_, lineFile := writeTestDocImagesFixture(t, lines, nil)

	inputStore := &fakeDocImageInputStore{rec: DocMetadataInputRecord{ID: 7, ParserName: "mineru"}}
	imgStore := &fakeDocImageStore{}
	analyzer := &fakeVisionAnalyzer{}

	proc := &AnalyzeImagesProcessor{
		InputStore: inputStore,
		Store:      imgStore,
		Analyzer:   analyzer,
		ConfigLoader: func() (AnalyzeImagesConfig, error) {
			return AnalyzeImagesConfig{
				VisionModel:  "test-vision-model",
				PromptRef:    "prompt-analyze-images-v1.md",
				IncludeTypes: map[string]bool{"image": true},
				Concurrency:  2,
				MaxBytes:     10 << 20,
			}, nil
		},
		Logger: loggerutil.CreateDefaultLogger("20261207-999"),
	}

	payload, _ := json.Marshal(map[string]any{"record_id": 7, "filename": lineFile, "force": true})
	if err := proc.HandleEvent(context.Background(), payload); err != nil {
		t.Fatalf("HandleEvent failed: %v", err)
	}
	if len(analyzer.calls) != 0 {
		t.Fatalf("expected 0 vision calls, got %d", len(analyzer.calls))
	}
	if imgStore.replaceCalls != 1 || len(imgStore.replaced) != 0 {
		t.Fatalf("expected Replace(nil) once, got calls=%d rows=%d", imgStore.replaceCalls, len(imgStore.replaced))
	}
}

func TestAnalyzeImagesProcessor_NonForcedReuseAndFailureRollback(t *testing.T) {
	pngA := makeTestPNG(t, 12, 12, color.RGBA{R: 50, G: 50, B: 50, A: 255})
	lines := "1\t1\timage\tArial\t10\t[10, 10, 100, 100]\timages/fig1.png\n"
	dir, lineFile := writeTestDocImagesFixture(t, lines, map[string][]byte{"images/fig1.png": pngA})

	item, err := loadAndValidateImageFile(dir, "images/fig1.png", 10<<20)
	if err != nil {
		t.Fatalf("load fixture image: %v", err)
	}

	inputStore := &fakeDocImageInputStore{rec: DocMetadataInputRecord{ID: 9, ParserName: "mineru", SourceLanguage: "en"}}
	imgStore := &fakeDocImageStore{
		existing: map[string]DocImageBundle{
			"images/fig1.png": {
				Image: DocImageRecord{
					RelativePath:   "images/fig1.png",
					FileSHA256:     item.FileSHA256,
					VisionModel:    "test-vision-model",
					PromptRef:      "prompt-analyze-images-v1.md",
					Language:       "English",
					AnalysisStatus: "success",
					ImageType:      "photo",
					Description:    "Cached description",
				},
			},
		},
	}
	analyzer := &fakeVisionAnalyzer{}

	proc := &AnalyzeImagesProcessor{
		InputStore: inputStore,
		Store:      imgStore,
		Analyzer:   analyzer,
		ConfigLoader: func() (AnalyzeImagesConfig, error) {
			return AnalyzeImagesConfig{
				VisionModel:  "test-vision-model",
				PromptRef:    "prompt-analyze-images-v1.md",
				IncludeTypes: map[string]bool{"image": true},
				Concurrency:  1,
				MaxBytes:     10 << 20,
			}, nil
		},
		Logger: loggerutil.CreateDefaultLogger("20261207-999"),
	}

	// Non-forced run should reuse cached analysis without calling analyzer.
	payload, _ := json.Marshal(map[string]any{"record_id": 9, "filename": lineFile, "force": false})
	if err := proc.HandleEvent(context.Background(), payload); err != nil {
		t.Fatalf("non-forced HandleEvent failed: %v", err)
	}
	if len(analyzer.calls) != 0 {
		t.Fatalf("expected 0 analyzer calls on non-forced reuse, got %d", len(analyzer.calls))
	}
	if len(imgStore.replaced) != 1 || imgStore.replaced[0].Image.Description != "Cached description" {
		t.Fatalf("expected cached description to be preserved, got %+v", imgStore.replaced)
	}

	// Forced run with failing analyzer must NOT call Replace.
	prevCalls := imgStore.replaceCalls
	analyzer.fn = func(_ context.Context, _ ImageVisionRequest) (ImageVisionResult, error) {
		return ImageVisionResult{}, errors.New("provider timeout")
	}
	forcePayload, _ := json.Marshal(map[string]any{"record_id": 9, "filename": lineFile, "force": true})
	if err := proc.HandleEvent(context.Background(), forcePayload); err == nil {
		t.Fatal("expected error on analyzer failure")
	}
	if imgStore.replaceCalls != prevCalls {
		t.Fatalf("Store.Replace must not be called on failure; got %d vs %d", imgStore.replaceCalls, prevCalls)
	}
}

func TestLoadAnalyzeImagesConfig(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "config.toml")
	local := filepath.Join(dir, "config.local.toml")
	if err := os.WriteFile(base, []byte("[image-processing]\nvision-models = [\"base-vision\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("[image-processing]\nvision-models = [\"local-vision\", \"mirage\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("KB_CONFIG_FILE", base)
	t.Setenv("ANALYZE_IMAGES_MODEL_NAME", "")
	t.Setenv("ANALYZE_IMAGES_PROMPT", "")
	if _, err := LoadAnalyzeImagesConfig(); err == nil {
		t.Fatal("expected error when ANALYZE_IMAGES_PROMPT is unset")
	}

	t.Setenv("ANALYZE_IMAGES_PROMPT", "prompt-analyze-images-v1.md")
	cfg, err := LoadAnalyzeImagesConfig()
	if err != nil {
		t.Fatalf("LoadAnalyzeImagesConfig failed: %v", err)
	}
	if cfg.VisionModel != "local-vision" {
		t.Fatalf("expected local-vision from config.local.toml, got %q", cfg.VisionModel)
	}
	if cfg.PromptRef != "prompt-analyze-images-v1.md" {
		t.Fatalf("expected prompt-analyze-images-v1.md from ANALYZE_IMAGES_PROMPT, got %q", cfg.PromptRef)
	}

	t.Setenv("ANALYZE_IMAGES_MODEL_NAME", "env-vision")
	cfg, err = LoadAnalyzeImagesConfig()
	if err != nil {
		t.Fatalf("LoadAnalyzeImagesConfig with env override failed: %v", err)
	}
	if cfg.VisionModel != "env-vision" {
		t.Fatalf("expected env-vision override, got %q", cfg.VisionModel)
	}
}

func TestLoadAndValidateImageFile_Security(t *testing.T) {
	recordDir := t.TempDir()
	outsideDir := t.TempDir()
	outsidePNG := filepath.Join(outsideDir, "secret.png")
	if err := os.WriteFile(outsidePNG, makeTestPNG(t, 4, 4, color.RGBA{R: 1, A: 255}), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(recordDir, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsidePNG, filepath.Join(recordDir, "images", "escape.png")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(recordDir, "images", "fake.png"), []byte("not actually a png"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := loadAndValidateImageFile(recordDir, "../secret.png", 10<<20); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}
	if _, err := loadAndValidateImageFile(recordDir, "images/escape.png", 10<<20); err == nil {
		t.Fatal("expected escaping symlink to be rejected")
	}
	if _, err := loadAndValidateImageFile(recordDir, "images/fake.png", 10<<20); err == nil {
		t.Fatal("expected non-image MIME type to be rejected")
	}
}

func TestParseAndValidateImageVisionJSON(t *testing.T) {
	raw := "```json\n" + `{
		"image_type": "DIAGRAM",
		"title": "Flow",
		"description": "Two connected steps.",
		"objects": [
			{"local_id": "obj_1", "name": "Start", "object_type": "node", "color": "green"},
			{"local_id": "obj_2", "name": "End", "object_type": "node", "color": "red"}
		],
		"relations": [
			{"source_local_id": "obj_1", "target_local_id": "obj_2", "relation_type": "flows_to"},
			{"source_local_id": "obj_1", "target_local_id": "missing_obj", "relation_type": "invalid"}
		]
	}` + "\n```"

	res, err := parseAndValidateImageVisionJSON(raw, loggerutil.CreateDefaultLogger("20261207-999"))
	if err != nil {
		t.Fatalf("parseAndValidateImageVisionJSON failed: %v", err)
	}
	if res.ImageType != "diagram" {
		t.Fatalf("expected normalized image_type=diagram, got %q", res.ImageType)
	}
	if len(res.Objects) != 2 {
		t.Fatalf("expected 2 objects, got %d", len(res.Objects))
	}
	if len(res.Relations) != 1 || res.Relations[0].TargetLocalID != "obj_2" {
		t.Fatalf("expected dangling relation to be dropped, got %+v", res.Relations)
	}

	if _, err := parseAndValidateImageVisionJSON(`{"image_type":"diagram","description":""}`, loggerutil.CreateDefaultLogger("20261207-999")); err == nil {
		t.Fatal("expected empty description to fail validation")
	}
}

func TestOpenAIVisionAnalyzer_MirageSpecialCase(t *testing.T) {
	a := OpenAIVisionAnalyzer{Logger: loggerutil.CreateDefaultLogger("20261207-999")}
	_, err := a.Analyze(context.Background(), ImageVisionRequest{VisionModel: "mirage"})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "mirage") {
		t.Fatalf("expected explicit mirage special-case error, got %v", err)
	}
}

func TestAnalyzeImagesProcessor_RunIDPropagationAndAllocation(t *testing.T) {
	pngBytes := makeTestPNG(t, 12, 10, color.RGBA{R: 10, G: 20, B: 30, A: 255})
	lineFile := strings.Join([]string{
		"1\t1\timage\tArial\t10\t[10,10,100,100]\timages/fig1.png",
		"2\t1\timage\tArial\t10\t[10,120,100,220]\timages/fig2.png",
	}, "\n") + "\n"
	_, linePath := writeTestDocImagesFixture(t, lineFile, map[string][]byte{
		"images/fig1.png": pngBytes,
		"images/fig2.png": pngBytes,
	})

	payload, err := json.Marshal(map[string]any{"record_id": 77, "user_id": "u-run", "filename": linePath, "force": true})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("allocates run_id once when absent from context", func(t *testing.T) {
		analyzer := &fakeVisionAnalyzer{}
		allocCalls := 0
		proc := &AnalyzeImagesProcessor{
			InputStore: &fakeDocImageInputStore{rec: DocMetadataInputRecord{ID: 77, StagingFilename: linePath, SourceLanguage: "en"}},
			Store:      &fakeDocImageStore{},
			Analyzer:   analyzer,
			ConfigLoader: func() (AnalyzeImagesConfig, error) {
				return AnalyzeImagesConfig{
					VisionModel:  "test-vision-model",
					PromptRef:    "prompt-analyze-images-v1.md",
					IncludeTypes: map[string]bool{"image": true, "table-image": true, "equation-image": true},
					Concurrency:  2,
					MaxBytes:     10 << 20,
					Reasoning:    "off",
				}, nil
			},
			RunIDAllocator: func(context.Context) int64 {
				allocCalls++
				return 8801
			},
			Logger: loggerutil.CreateDefaultLogger("20261207-999"),
		}

		if err := proc.HandleEvent(context.Background(), payload); err != nil {
			t.Fatalf("HandleEvent failed: %v", err)
		}
		if allocCalls != 1 {
			t.Fatalf("expected 1 RunIDAllocator call, got %d", allocCalls)
		}
		if len(analyzer.calls) != 2 {
			t.Fatalf("expected 2 vision calls, got %d", len(analyzer.calls))
		}
		for i, call := range analyzer.calls {
			if call.RunID != 8801 {
				t.Fatalf("call %d RunID = %d, want 8801", i, call.RunID)
			}
		}
	})

	t.Run("reuses pipeline llm_run_id from context", func(t *testing.T) {
		analyzer := &fakeVisionAnalyzer{}
		allocCalls := 0
		proc := &AnalyzeImagesProcessor{
			InputStore: &fakeDocImageInputStore{rec: DocMetadataInputRecord{ID: 77, StagingFilename: linePath, SourceLanguage: "en"}},
			Store:      &fakeDocImageStore{},
			Analyzer:   analyzer,
			ConfigLoader: func() (AnalyzeImagesConfig, error) {
				return AnalyzeImagesConfig{
					VisionModel:  "test-vision-model",
					PromptRef:    "prompt-analyze-images-v1.md",
					IncludeTypes: map[string]bool{"image": true, "table-image": true, "equation-image": true},
					Concurrency:  2,
					MaxBytes:     10 << 20,
					Reasoning:    "off",
				}, nil
			},
			RunIDAllocator: func(context.Context) int64 {
				allocCalls++
				return 9999
			},
			Logger: loggerutil.CreateDefaultLogger("20261207-999"),
		}

		ctx := withLLMRunID(context.Background(), 4242)
		if err := proc.HandleEvent(ctx, payload); err != nil {
			t.Fatalf("HandleEvent failed: %v", err)
		}
		if allocCalls != 0 {
			t.Fatalf("expected 0 RunIDAllocator calls when context carries llm_run_id, got %d", allocCalls)
		}
		if len(analyzer.calls) != 2 {
			t.Fatalf("expected 2 vision calls, got %d", len(analyzer.calls))
		}
		for i, call := range analyzer.calls {
			if call.RunID != 4242 {
				t.Fatalf("call %d RunID = %d, want 4242", i, call.RunID)
			}
		}
	})
}

func TestImageRelationsRepairMissingObjectIDUnderscore(t *testing.T) {
	raw := `{"description":"diagram","objects":[{"local_id":"obj_11","name":"A"},{"local_id":"obj_5","name":"B"},{"local_id":"obj_9","name":"C"},{"local_id":"obj_8","name":"D"},{"local_id":"obj_6","name":"E"},{"local_id":"obj_3","name":"F"},{"local_id":"obj_4","name":"G"},{"local_id":"obj4","name":"H"}],"relations":[{"source_local_id":"obj_11","target_local_id":"obj5","relation_type":"connects_to"},{"source_local_id":"obj_5","target_local_id":"obj9","relation_type":"branches_to"},{"source_local_id":"obj_8","target_local_id":"obj6","relation_type":"part_of"},{"source_local_id":"obj_3","target_local_id":"obj4","relation_type":"connected_to"},{"source_local_id":"obj_3","target_local_id":"obj99","relation_type":"missing"}]}`
	res, err := parseAndValidateImageVisionJSON(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Relations) != 4 {
		t.Fatalf("expected four valid relations, got %+v", res.Relations)
	}
	for i, want := range []string{"obj_5", "obj_9", "obj_6", "obj4"} {
		if got := res.Relations[i].TargetLocalID; got != want {
			t.Errorf("relation %d target = %q, want %q", i, got, want)
		}
	}
}

// ChenWeb#144: the model sometimes lists an object's colors as an array.
// Made-up response with the same shape as the production one.
func TestImageObjectColorAcceptsList(t *testing.T) {
	raw := `{"image_type":"schematic","description":"two-view drawing","dominant_colors":["black","white"],"keywords":["drawing"],"objects":[
{"local_id":"obj_1","name":"housing","object_type":"component","color":["black","white"],"attributes":{"shape":"box"},"bbox":[10,20,300,400],"confidence":0.9},
{"local_id":"obj_2","name":"terminal","color":["black"]},
{"local_id":"obj_3","name":"label","color":"red"},
{"local_id":"obj_4","name":"frame","color":null},
{"local_id":"obj_5","name":"hatch","color":[" grey ","",null]}
],"relations":[{"source_local_id":"obj_2","target_local_id":"obj_1","relation_type":"above"}]}`
	res, err := parseAndValidateImageVisionJSON(raw, nil)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	if len(res.Objects) != 5 || len(res.Relations) != 1 {
		t.Fatalf("got %d objects, %d relations", len(res.Objects), len(res.Relations))
	}
	for i, want := range []string{"black, white", "black", "red", "", "grey"} {
		if got := res.Objects[i].Color; got != want {
			t.Errorf("object %d color = %q, want %q", i, got, want)
		}
	}
}

func TestImageObjectColorRejectsObject(t *testing.T) {
	raw := `{"description":"d","objects":[{"local_id":"obj_1","name":"a","color":{"r":1}}]}`
	if _, err := parseAndValidateImageVisionJSON(raw, nil); err == nil {
		t.Fatal("expected an error for a color given as an object")
	}
}
