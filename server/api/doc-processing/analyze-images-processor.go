package docprocessing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chendingplano/deepdoc/server/api/llmrun"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/imagedescription"
	llmclients "github.com/chendingplano/shared/go/api/llm"
	"github.com/chendingplano/shared/go/api/loggerutil"
	toml "github.com/pelletier/go-toml/v2"
)

const (
	defaultAnalyzeImagesConcurrency = 4
	defaultAnalyzeImagesTimeout     = 90 * time.Second
)

// AnalyzeImagesConfig holds runtime configuration for the analyze_images processor.
type AnalyzeImagesConfig struct {
	VisionModel string
	// FallbackModel is the backup vision profile (ANALYZE_IMAGES_MODEL_FALLBACK), used for an
	// image whose primary provider stays unavailable after its retries (ChenWeb#146).
	FallbackModel string
	PromptRef     string
	IncludeTypes  map[string]bool
	Concurrency   int
	Timeout       time.Duration
	MaxBytes      int64
	Reasoning     string
}

// ImageVisionRequest describes one image analysis request to a vision backend.
type ImageVisionRequest struct {
	RecordID       int64
	UserID         string
	RunID          int64
	VisionModel    string
	PromptRef      string
	Reasoning      string
	Timeout        time.Duration
	Language       string
	SourceLineType string
	PageNumber     *int
	Caption        string
	Footnote       string
	RelativePath   string
	ImageBytes     []byte
}

// ImageVisionResult is the normalized structured response from a vision backend.
type ImageVisionResult struct {
	ImageType        string
	Title            string
	Description      string
	VisibleText      string
	DominantColors   []string
	Keywords         []string
	UncertaintyNotes string
	Objects          []DocImageObjectRecord
	Relations        []DocImageObjectRelationRecord
	RawJSON          string
}

// ImageVisionAnalyzer abstracts vision-model invocation for production and tests.
type ImageVisionAnalyzer interface {
	Analyze(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error)
}

// AnalyzeImagesProcessor is the Phase B doc processor that analyzes document images.
type AnalyzeImagesProcessor struct {
	InputStore     DocMetadataStore
	Store          DocImageStore
	Analyzer       ImageVisionAnalyzer
	ConfigLoader   func() (AnalyzeImagesConfig, error)
	RunIDAllocator func(context.Context) int64
	Logger         ApiTypes.JimoLogger
	ProcLogger     DocProcLogger
}

// NewAnalyzeImagesProcessor constructs the production analyze_images processor.
func NewAnalyzeImagesProcessor(inputStore DocMetadataStore, db *sql.DB, logger ApiTypes.JimoLogger) *AnalyzeImagesProcessor {
	if logger == nil {
		logger = loggerutil.CreateDefaultLogger("20261207-512")
	}
	return &AnalyzeImagesProcessor{
		InputStore:   inputStore,
		Store:        DocImageSQLStore{DB: db},
		Analyzer:     OpenAIVisionAnalyzer{Logger: logger},
		ConfigLoader: LoadAnalyzeImagesConfig,
		Logger:       logger,
		ProcLogger:   DocProcLogger{DB: db},
	}
}

func (p *AnalyzeImagesProcessor) Name() string { return "analyze_images" }

func (p *AnalyzeImagesProcessor) HandleEvent(ctx context.Context, payload []byte) (procErr error) {
	evt, err := ParseLineFileGeneratedEvent(payload)
	if err != nil {
		return err
	}
	if ShouldSkipLineFileGeneratedEvent(evt) {
		return nil
	}
	if p.InputStore == nil || p.Store == nil || p.Analyzer == nil {
		return fmt.Errorf("analyze_images processor is not configured (MID-20261207-22)")
	}
	rec, err := p.InputStore.GetInputRecord(ctx, evt.RecordID)
	if err != nil {
		return err
	}

	start := time.Now()
	var cfg AnalyzeImagesConfig
	totalImages, analyzedCount, skippedCount, totalObjects, totalRelations := 0, 0, 0, 0, 0

	runID := llmRunIDFromContext(ctx)
	if _, hasRunID := ctx.Value(llmRunIDKey{}).(int64); !hasRunID {
		alloc := p.RunIDAllocator
		if alloc == nil {
			alloc = llmrun.Next
		}
		runID = alloc(ctx)
		ctx = withLLMRunID(ctx, runID)
	}

	p.Logger.Info("analyze_images started", "record_id", rec.ID, "run_id", runID, "loc", "MID-20261207-46")
	defer func() {
		if isCtxStopped(ctx) {
			procErr = ErrPipelineStopped
		} else if procErr == nil && ctx.Err() != nil {
			procErr = ctx.Err()
		}
		state := "success"
		if procErr != nil {
			state = "failed"
		}
		if errors.Is(procErr, ErrPipelineStopped) {
			state = "stopped"
		}
		finishCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		progress := fmt.Sprintf("%d/%d", analyzedCount+skippedCount, totalImages)
		if totalImages == 0 && state == "success" {
			progress = "100%"
		}
		if err := p.persistStatus(finishCtx, rec.ID, start, state, progress, cfg.VisionModel, totalImages, analyzedCount, skippedCount, totalObjects, totalRelations, procErr); err != nil {
			procErr = errors.Join(procErr, fmt.Errorf("persist analyze_images status: %w (MID-20261207-54)", err))
		}
		ms := time.Since(start).Milliseconds()
		extra := mustJSONString(map[string]any{
			"vision_model":  cfg.VisionModel,
			"num_images":    totalImages,
			"num_analyzed":  analyzedCount,
			"num_skipped":   skippedCount,
			"num_objects":   totalObjects,
			"num_relations": totalRelations,
			"proc_status":   state,
		}, map[string]any{})
		var errorText *string
		if procErr != nil {
			s := procErr.Error()
			errorText = &s
		}
		if p.ProcLogger.DB != nil {
			if err := p.ProcLogger.LogSummary(finishCtx, EntryTypeDocProcSummary, DocProcLogRecord{
				DocProcName:   p.Name(),
				RecordID:      &rec.ID,
				ExtraInfoJSON: &extra,
				Errors:        errorText,
				MSUsed:        &ms,
			}, "20261207-513"); err != nil {
				p.Logger.Warn("analyze_images summary log write failed", "record_id", rec.ID, "error", err, "loc", "MID-20261207-79")
			}
		}
		p.Logger.Info("analyze_images finished",
			"record_id", rec.ID,
			"run_id", runID,
			"vision_model", cfg.VisionModel,
			"proc_status", state,
			"num_images", totalImages,
			"num_analyzed", analyzedCount,
			"num_skipped", skippedCount,
			"num_objects", totalObjects,
			"num_relations", totalRelations,
			"ms_used", ms,
			"error", procErr,
			"loc", "MID-20261207-93",
		)
	}()

	loader := p.ConfigLoader
	if loader == nil {
		loader = LoadAnalyzeImagesConfig
	}
	cfg, err = loader()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	lineFilePath, err := ResolveInputFilePath(evt, rec.ResultFilename, rec.ParserName, rec.StagingFilename)
	if err != nil {
		return fmt.Errorf("resolve line file for analyze_images: %w (MID-20261207-11)", err)
	}
	recordDir := filepath.Dir(lineFilePath)

	discoverStart := time.Now()
	discovered, err := discoverDocumentImages(lineFilePath, recordDir, cfg.IncludeTypes, cfg.MaxBytes)
	recordProcessorStep(ctx, "1_discover_images", discoverStart, err, map[string]int{"num_images": len(discovered)})
	if err != nil {
		return err
	}

	totalImages = len(discovered)
	if err := p.persistStatus(ctx, rec.ID, start, "active", fmt.Sprintf("0/%d", totalImages), cfg.VisionModel, totalImages, 0, 0, 0, 0, nil); err != nil {
		return err
	}

	if totalImages == 0 {
		saveStart := time.Now()
		saveErr := p.Store.Replace(ctx, rec.ID, nil)
		recordProcessorStep(ctx, "5_save_artifacts", saveStart, saveErr, map[string]int{"num_artifacts": 0})
		return saveErr
	}

	langName := resolveImageAnalysisLanguage(rec.SourceLanguage)
	var existingByPath map[string]DocImageBundle
	if !evt.Force {
		existingByPath, err = p.Store.LoadExistingByRecord(ctx, rec.ID)
		if err != nil {
			p.Logger.Warn("failed to load existing doc images for reuse; proceeding with full analysis", "record_id", rec.ID, "error", err, "loc", "MID-20261207-39")
		}
	}

	bundles := make([]DocImageBundle, len(discovered))
	var completedAtomic atomic.Int64
	var analyzedAtomic atomic.Int64
	var skippedAtomic atomic.Int64

	workCtx, cancelWork := context.WithCancel(ctx)
	defer cancelWork()

	sem := make(chan struct{}, cfg.Concurrency)
	var wg sync.WaitGroup
	var errOnce sync.Once
	var firstErr error
	var statusMu sync.Mutex

	analyzeStart := time.Now()
	for idx, item := range discovered {
		seqNo := idx + 1
		imageID := fmt.Sprintf("%d_img_%d", rec.ID, seqNo)

		// Tables and formulas are already parsed by the PDF parser (HTML/LaTeX);
		// record their metadata for the Image Listing UI without calling the vision model.
		if !requiresVisionAnalysis(item.SourceLineType) {
			bundles[idx] = buildSkippedImageBundle(rec.ID, seqNo, imageID, item, langName)
			done := int(completedAtomic.Add(1))
			skippedAtomic.Add(1)
			statusMu.Lock()
			_ = p.persistStatus(ctx, rec.ID, start, "active", fmt.Sprintf("%d/%d", done, totalImages), cfg.VisionModel, totalImages, int(analyzedAtomic.Load()), int(skippedAtomic.Load()), 0, 0, nil)
			statusMu.Unlock()
			continue
		}

		// Non-forced rerun reuse when image bytes, model, prompt, and language all match.
		if !evt.Force && existingByPath != nil {
			if prev, ok := existingByPath[item.RelativePath]; ok &&
				prev.Image.AnalysisStatus == "success" &&
				prev.Image.FileSHA256 == item.FileSHA256 &&
				prev.Image.VisionModel == cfg.VisionModel &&
				prev.Image.PromptRef == cfg.PromptRef &&
				prev.Image.Language == langName {
				bundles[idx] = reuseImageBundle(rec.ID, seqNo, imageID, item, prev)
				done := int(completedAtomic.Add(1))
				analyzedAtomic.Add(1)
				statusMu.Lock()
				_ = p.persistStatus(ctx, rec.ID, start, "active", fmt.Sprintf("%d/%d", done, totalImages), cfg.VisionModel, totalImages, int(analyzedAtomic.Load()), int(skippedAtomic.Load()), 0, 0, nil)
				statusMu.Unlock()
				continue
			}
		}

		wg.Add(1)
		go func(i int, seq int, imgID string, disc discoveredImage) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-workCtx.Done():
				errOnce.Do(func() { firstErr = workCtx.Err() })
				return
			}
			if err := workCtx.Err(); err != nil {
				errOnce.Do(func() { firstErr = err })
				return
			}

			res, callErr := p.analyzeImageWithRecovery(workCtx, ImageVisionRequest{
				RecordID:       rec.ID,
				UserID:         evt.UserID,
				RunID:          runID,
				VisionModel:    cfg.VisionModel,
				PromptRef:      cfg.PromptRef,
				Reasoning:      cfg.Reasoning,
				Timeout:        cfg.Timeout,
				Language:       langName,
				SourceLineType: disc.SourceLineType,
				PageNumber:     disc.PageNumber,
				Caption:        disc.Caption,
				Footnote:       disc.Footnote,
				RelativePath:   disc.RelativePath,
				ImageBytes:     disc.Bytes,
			}, cfg.FallbackModel)
			if callErr != nil {
				errOnce.Do(func() {
					firstErr = fmt.Errorf("analyze image %q: %w (MID-20261207-24)", disc.RelativePath, callErr)
					cancelWork()
				})
				return
			}

			bundles[i] = buildAnalyzedImageBundle(rec.ID, seq, imgID, disc, cfg, langName, res)
			done := int(completedAtomic.Add(1))
			analyzedAtomic.Add(1)
			statusMu.Lock()
			_ = p.persistStatus(ctx, rec.ID, start, "active", fmt.Sprintf("%d/%d", done, totalImages), cfg.VisionModel, totalImages, int(analyzedAtomic.Load()), int(skippedAtomic.Load()), 0, 0, nil)
			statusMu.Unlock()
		}(idx, seqNo, imageID, item)
	}
	wg.Wait()
	recordProcessorStep(ctx, "2_analyze_images", analyzeStart, firstErr, map[string]int{
		"num_images":   totalImages,
		"num_analyzed": int(analyzedAtomic.Load()),
		"num_skipped":  int(skippedAtomic.Load()),
	})
	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	saveStart := time.Now()
	saveErr := p.Store.Replace(ctx, rec.ID, bundles)
	recordProcessorStep(ctx, "5_save_artifacts", saveStart, saveErr, map[string]int{"num_artifacts": len(bundles)})
	if saveErr != nil {
		return saveErr
	}

	analyzedCount = int(analyzedAtomic.Load())
	skippedCount = int(skippedAtomic.Load())
	for _, b := range bundles {
		totalObjects += len(b.Objects)
		totalRelations += len(b.Relations)
	}
	return nil
}

func requiresVisionAnalysis(sourceLineType string) bool {
	switch strings.ToLower(strings.TrimSpace(sourceLineType)) {
	case "table-image", "equation-image":
		return false
	default:
		return true
	}
}

func buildSkippedImageBundle(recordID int64, seqNo int, imageID string, item discoveredImage, lang string) DocImageBundle {
	imgType := "other"
	switch item.SourceLineType {
	case "table-image":
		imgType = "table"
	case "equation-image":
		imgType = "formula"
	}
	return DocImageBundle{
		Image: DocImageRecord{
			ImageID:          imageID,
			InputRecordID:    recordID,
			ImageSeqNo:       seqNo,
			RelativePath:     item.RelativePath,
			FileSHA256:       item.FileSHA256,
			MIMEType:         item.MIMEType,
			FileSizeBytes:    item.FileSizeBytes,
			Width:            item.Width,
			Height:           item.Height,
			SourceLineType:   item.SourceLineType,
			SourceLineNumber: item.SourceLineNumber,
			PageNumber:       item.PageNumber,
			PageBBoxJSON:     item.PageBBoxJSON,
			Caption:          item.Caption,
			Footnote:         item.Footnote,
			ImageType:        imgType,
			Title:            item.Caption,
			Language:         lang,
			AnalysisStatus:   "skipped",
		},
	}
}

func reuseImageBundle(recordID int64, seqNo int, imageID string, item discoveredImage, prev DocImageBundle) DocImageBundle {
	img := prev.Image
	img.ID = 0
	img.ImageID = imageID
	img.InputRecordID = recordID
	img.ImageSeqNo = seqNo
	img.Width = item.Width
	img.Height = item.Height
	img.SourceLineType = item.SourceLineType
	img.SourceLineNumber = item.SourceLineNumber
	img.PageNumber = item.PageNumber
	img.PageBBoxJSON = item.PageBBoxJSON
	img.Caption = item.Caption
	img.Footnote = item.Footnote

	objs := make([]DocImageObjectRecord, len(prev.Objects))
	for i, o := range prev.Objects {
		o.ID = 0
		o.DocImageID = 0
		o.InputRecordID = recordID
		o.ObjectSeqNo = i + 1
		objs[i] = o
	}
	rels := make([]DocImageObjectRelationRecord, len(prev.Relations))
	for i, r := range prev.Relations {
		r.ID = 0
		r.DocImageID = 0
		r.InputRecordID = recordID
		r.SourceObjectID = 0
		r.TargetObjectID = 0
		rels[i] = r
	}
	return DocImageBundle{Image: img, Objects: objs, Relations: rels}
}

func buildAnalyzedImageBundle(recordID int64, seqNo int, imageID string, item discoveredImage, cfg AnalyzeImagesConfig, lang string, res ImageVisionResult) DocImageBundle {
	var rawPtr *string
	if strings.TrimSpace(res.RawJSON) != "" {
		s := res.RawJSON
		rawPtr = &s
	}
	objs := make([]DocImageObjectRecord, len(res.Objects))
	for i, o := range res.Objects {
		o.InputRecordID = recordID
		o.ObjectSeqNo = i + 1
		objs[i] = o
	}
	rels := make([]DocImageObjectRelationRecord, len(res.Relations))
	for i, r := range res.Relations {
		r.InputRecordID = recordID
		rels[i] = r
	}
	return DocImageBundle{
		Image: DocImageRecord{
			ImageID:          imageID,
			InputRecordID:    recordID,
			ImageSeqNo:       seqNo,
			RelativePath:     item.RelativePath,
			FileSHA256:       item.FileSHA256,
			MIMEType:         item.MIMEType,
			FileSizeBytes:    item.FileSizeBytes,
			Width:            item.Width,
			Height:           item.Height,
			SourceLineType:   item.SourceLineType,
			SourceLineNumber: item.SourceLineNumber,
			PageNumber:       item.PageNumber,
			PageBBoxJSON:     item.PageBBoxJSON,
			Caption:          item.Caption,
			Footnote:         item.Footnote,
			ImageType:        res.ImageType,
			Title:            res.Title,
			Description:      res.Description,
			VisibleText:      res.VisibleText,
			DominantColors:   res.DominantColors,
			Keywords:         res.Keywords,
			UncertaintyNotes: res.UncertaintyNotes,
			Language:         lang,
			VisionModel:      cfg.VisionModel,
			PromptRef:        cfg.PromptRef,
			AnalysisStatus:   "success",
			RawResponseJSON:  rawPtr,
		},
		Objects:   objs,
		Relations: rels,
	}
}

func (p *AnalyzeImagesProcessor) persistStatus(
	ctx context.Context,
	recordID int64,
	start time.Time,
	state, progress, visionModel string,
	totalImages, analyzedCount, skippedCount, totalObjects, totalRelations int,
	procErr error,
) error {
	return updateInputStatusAtomic(ctx, p.InputStore, recordID, func(raw string) (DocMetadataUpdate, error) {
		updated, err := upsertProcessorRuntimeStatus(raw, start, p.Name(), state, progress)
		if err != nil {
			return DocMetadataUpdate{}, err
		}
		entries := decodeDocMetaStatus(updated)
		for _, entry := range entries {
			if asString(entry["operation"]) == p.Name() {
				entry["record_id"] = strconv.FormatInt(recordID, 10)
				entry["vision_model"] = visionModel
				entry["num_images"] = totalImages
				entry["num_analyzed"] = analyzedCount
				entry["num_skipped"] = skippedCount
				entry["num_objects"] = totalObjects
				entry["num_relations"] = totalRelations
				entry["ms_used"] = time.Since(start).Milliseconds()
				if procErr != nil {
					entry["error"] = procErr.Error()
				}
			}
		}
		body, err := json.Marshal(entries)
		return DocMetadataUpdate{StatusRaw: string(body)}, err
	})
}

type discoveredImage struct {
	RelativePath     string
	AbsPath          string
	Bytes            []byte
	FileSHA256       string
	MIMEType         string
	FileSizeBytes    int64
	Width            *int
	Height           *int
	SourceLineType   string
	SourceLineNumber *int
	PageNumber       *int
	PageBBoxJSON     *string
	Caption          string
	Footnote         string
}

func discoverDocumentImages(lineFilePath, recordDir string, includeTypes map[string]bool, maxBytes int64) ([]discoveredImage, error) {
	raw, err := os.ReadFile(lineFilePath)
	if err != nil {
		return nil, fmt.Errorf("read line file %q: %w (MID-20261207-50)", lineFilePath, err)
	}
	lines, err := ParseInputLinesIncludingTOC(raw)
	if err != nil {
		return nil, fmt.Errorf("parse line file %q: %w (MID-20261207-54)", lineFilePath, err)
	}

	var out []discoveredImage
	seenPaths := make(map[string]bool)

	for i, line := range lines {
		lt := strings.ToLower(strings.TrimSpace(line.LineType))
		if !includeTypes[lt] {
			continue
		}
		relPath := strings.TrimSpace(line.Content)
		if relPath == "" {
			continue
		}
		caption, footnote := collectAdjacentAnnotations(lines, i, lt, line.PageNo)
		item, err := loadAndValidateImageFile(recordDir, relPath, maxBytes)
		if err != nil {
			return nil, fmt.Errorf("validate line %d image %q: %w (MID-20261207-72)", line.LineNo, relPath, err)
		}
		lineNo := line.LineNo
		pageNo := line.PageNo
		item.SourceLineType = lt
		item.SourceLineNumber = &lineNo
		if pageNo > 0 {
			item.PageNumber = &pageNo
		}
		if bboxJSON := normalizeBBoxJSON(line.Coordinate); bboxJSON != "" {
			item.PageBBoxJSON = &bboxJSON
		}
		item.Caption = caption
		item.Footnote = footnote

		seenPaths[item.RelativePath] = true
		out = append(out, item)
	}

	// Secondary fallback: scan <recordDir>/images/ for raster files not referenced in Line File.
	imagesDir := filepath.Join(recordDir, "images")
	if info, err := os.Stat(imagesDir); err == nil && info.IsDir() {
		var extras []string
		walkErr := filepath.WalkDir(imagesDir, func(path string, d fs.DirEntry, wErr error) error {
			if wErr != nil || d.IsDir() {
				return wErr
			}
			rel, err := filepath.Rel(recordDir, path)
			if err != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			if seenPaths[rel] || !hasSupportedImageExt(rel) {
				return nil
			}
			extras = append(extras, rel)
			return nil
		})
		if walkErr != nil {
			return nil, fmt.Errorf("scan images directory %q: %w (MID-20261207-11)", imagesDir, walkErr)
		}
		sort.Strings(extras)
		for _, rel := range extras {
			item, err := loadAndValidateImageFile(recordDir, rel, maxBytes)
			if err != nil {
				return nil, fmt.Errorf("validate scanned image %q: %w (MID-20261207-17)", rel, err)
			}
			item.SourceLineType = "directory_scan"
			seenPaths[item.RelativePath] = true
			out = append(out, item)
		}
	}

	return out, nil
}

func collectAdjacentAnnotations(lines []Line, idx int, lineType string, pageNo int) (caption, footnote string) {
	captionType := "image-caption"
	footnoteType := "image-footnote"
	if lineType == "table-image" {
		captionType = "table-caption"
		footnoteType = "table-footnote"
	}

	var captions, footnotes []string
	// Look backward for immediately preceding captions on the same page.
	for j := idx - 1; j >= 0 && idx-j <= 3; j-- {
		if lines[j].PageNo != pageNo {
			break
		}
		lt := strings.ToLower(strings.TrimSpace(lines[j].LineType))
		if lt == captionType {
			if c := strings.TrimSpace(lines[j].Content); c != "" {
				captions = append([]string{c}, captions...)
			}
			continue
		}
		break
	}
	// Look forward for trailing captions/footnotes on the same page.
	for j := idx + 1; j < len(lines) && j-idx <= 4; j++ {
		if lines[j].PageNo != pageNo {
			break
		}
		lt := strings.ToLower(strings.TrimSpace(lines[j].LineType))
		switch lt {
		case captionType:
			if c := strings.TrimSpace(lines[j].Content); c != "" {
				captions = append(captions, c)
			}
		case footnoteType:
			if f := strings.TrimSpace(lines[j].Content); f != "" {
				footnotes = append(footnotes, f)
			}
		case "table", "equation", "formula":
			// table-image is often followed by table body, then table-footnote
			continue
		default:
			j = len(lines)
		}
	}
	return strings.Join(captions, "\n"), strings.Join(footnotes, "\n")
}

func loadAndValidateImageFile(recordDir, relPath string, maxBytes int64) (discoveredImage, error) {
	cleanedRel := filepath.ToSlash(filepath.Clean(strings.TrimSpace(relPath)))
	if cleanedRel == "" || cleanedRel == "." || strings.HasPrefix(cleanedRel, "/") || strings.HasPrefix(cleanedRel, "../") || strings.Contains(cleanedRel, "/../") || filepath.IsAbs(relPath) {
		return discoveredImage{}, fmt.Errorf("image path %q escapes record directory (MID-20261207-79)", relPath)
	}
	absRecordDir, err := filepath.EvalSymlinks(recordDir)
	if err != nil {
		return discoveredImage{}, fmt.Errorf("resolve record directory: %w (MID-20261207-83)", err)
	}
	candidate := filepath.Join(absRecordDir, filepath.FromSlash(cleanedRel))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return discoveredImage{}, fmt.Errorf("resolve image path %q: %w (MID-20261207-88)", cleanedRel, err)
	}
	relCheck, err := filepath.Rel(absRecordDir, resolved)
	if err != nil || strings.HasPrefix(relCheck, "..") || filepath.IsAbs(relCheck) {
		return discoveredImage{}, fmt.Errorf("resolved image path %q escapes record directory (MID-20261207-92)", cleanedRel)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return discoveredImage{}, fmt.Errorf("stat image %q: %w (MID-20261207-96)", cleanedRel, err)
	}
	if info.IsDir() {
		return discoveredImage{}, fmt.Errorf("image path %q is a directory (MID-20261207-99)", cleanedRel)
	}
	if info.Size() <= 0 || info.Size() > maxBytes {
		return discoveredImage{}, fmt.Errorf("image %q size %d bytes outside allowed range 1..%d (MID-20261207-02)", cleanedRel, info.Size(), maxBytes)
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return discoveredImage{}, fmt.Errorf("read image %q: %w (MID-20261207-06)", cleanedRel, err)
	}
	mimeType := http.DetectContentType(data)
	switch mimeType {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
	default:
		return discoveredImage{}, fmt.Errorf("unsupported image MIME type %q for %q (MID-20261207-12)", mimeType, cleanedRel)
	}

	var widthPtr, heightPtr *int
	if cfg, _, decErr := image.DecodeConfig(bytes.NewReader(data)); decErr == nil && cfg.Width > 0 && cfg.Height > 0 {
		w, h := cfg.Width, cfg.Height
		widthPtr, heightPtr = &w, &h
	}
	sum := sha256.Sum256(data)
	return discoveredImage{
		RelativePath:  cleanedRel,
		AbsPath:       resolved,
		Bytes:         data,
		FileSHA256:    hex.EncodeToString(sum[:]),
		MIMEType:      mimeType,
		FileSizeBytes: int64(len(data)),
		Width:         widthPtr,
		Height:        heightPtr,
	}, nil
}

func hasSupportedImageExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	default:
		return false
	}
}

func normalizeBBoxJSON(coord string) string {
	trimmed := strings.TrimSpace(coord)
	if trimmed == "" {
		return ""
	}
	var vals []float64
	if err := json.Unmarshal([]byte(trimmed), &vals); err != nil || len(vals) != 4 {
		return ""
	}
	bs, err := json.Marshal(vals)
	if err != nil {
		return ""
	}
	return string(bs)
}

func resolveImageAnalysisLanguage(sourceLang string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(sourceLang)), "zh") {
		return "Simplified Chinese"
	}
	return "English"
}

type imageProcessingTOML struct {
	ImageProcessing struct {
		VisionModels []string `toml:"vision-models"`
	} `toml:"image-processing"`
}

// LoadAnalyzeImagesConfig resolves configuration from saved operator overrides, env, and config.toml/config.local.toml.
func LoadAnalyzeImagesConfig() (AnalyzeImagesConfig, error) {
	saved, err := LoadAnalyzeImagesSavedConfig()
	if err != nil {
		return AnalyzeImagesConfig{}, fmt.Errorf("load saved analyze_images config: %w (MID-20261207-75)", err)
	}
	overrideOrEnv := func(key string) string {
		if v := strings.TrimSpace(saved[key]); v != "" {
			return v
		}
		return strings.TrimSpace(os.Getenv(key))
	}

	promptRef := strings.TrimSpace(saved["ANALYZE_IMAGES_PROMPT"])
	if promptRef == "" {
		promptRef = promptRefFromEnv("ANALYZE_IMAGES_PROMPT", "")
	}

	cfg := AnalyzeImagesConfig{
		PromptRef:    promptRef,
		IncludeTypes: map[string]bool{"image": true, "table-image": true, "equation-image": true},
		Concurrency:  defaultAnalyzeImagesConcurrency,
		MaxBytes:     imagedescription.MaxBytes,
		Reasoning:    "off",
	}
	if cfg.PromptRef == "" {
		return AnalyzeImagesConfig{}, fmt.Errorf("missing ANALYZE_IMAGES_PROMPT: set ANALYZE_IMAGES_PROMPT to the prompt filename (MID-20261207-97)")
	}

	if rawTypes := overrideOrEnv("ANALYZE_IMAGES_INCLUDE_TYPES"); rawTypes != "" {
		cfg.IncludeTypes = make(map[string]bool)
		for _, tok := range strings.Split(rawTypes, ",") {
			tok = strings.ToLower(strings.TrimSpace(tok))
			if tok != "" {
				cfg.IncludeTypes[tok] = true
			}
		}
		if len(cfg.IncludeTypes) == 0 {
			return AnalyzeImagesConfig{}, fmt.Errorf("ANALYZE_IMAGES_INCLUDE_TYPES must specify at least one line type (MID-20261207-09)")
		}
	}

	if rawConc := overrideOrEnv("ANALYZE_IMAGES_CONCURRENCY"); rawConc != "" {
		n, err := strconv.Atoi(rawConc)
		if err != nil || n <= 0 {
			return AnalyzeImagesConfig{}, fmt.Errorf("invalid ANALYZE_IMAGES_CONCURRENCY %q: must be positive integer (MID-20261207-16)", rawConc)
		}
		cfg.Concurrency = n
	}

	if rawTimeout := overrideOrEnv("ANALYZE_IMAGES_TIMEOUT"); rawTimeout != "" {
		d, err := parsePositiveDuration(rawTimeout)
		if err != nil {
			return AnalyzeImagesConfig{}, fmt.Errorf("invalid ANALYZE_IMAGES_TIMEOUT %q: must be positive duration (MID-20261207-24)", rawTimeout)
		}
		cfg.Timeout = d
	}

	if rawMax := overrideOrEnv("ANALYZE_IMAGES_MAX_BYTES"); rawMax != "" {
		n, err := strconv.ParseInt(rawMax, 10, 64)
		if err != nil || n <= 0 {
			return AnalyzeImagesConfig{}, fmt.Errorf("invalid ANALYZE_IMAGES_MAX_BYTES %q: must be positive integer (MID-20261207-32)", rawMax)
		}
		cfg.MaxBytes = n
	}

	if rawReasoning := strings.ToLower(overrideOrEnv("ANALYZE_IMAGES_REASONING")); rawReasoning != "" {
		switch rawReasoning {
		case "on", "off":
			cfg.Reasoning = rawReasoning
		default:
			return AnalyzeImagesConfig{}, fmt.Errorf("invalid ANALYZE_IMAGES_REASONING %q: must be on or off (MID-20261207-42)", rawReasoning)
		}
	}

	if envModel := overrideOrEnv("ANALYZE_IMAGES_MODEL_NAME"); envModel != "" {
		cfg.VisionModel = envModel
	} else {
		models, err := LoadVisionModelsFromConfig()
		if err != nil {
			return AnalyzeImagesConfig{}, err
		}
		if len(models) == 0 {
			return AnalyzeImagesConfig{}, fmt.Errorf("no vision model configured: set ANALYZE_IMAGES_MODEL_NAME or [image-processing].vision-models in config.local.toml (MID-20261207-54)")
		}
		cfg.VisionModel = models[0]
	}
	cfg.FallbackModel = strings.TrimSpace(os.Getenv("ANALYZE_IMAGES_MODEL_FALLBACK"))

	return cfg, nil
}

// LoadVisionModelsFromConfig reads [image-processing].vision-models from config.toml and config.local.toml.
func LoadVisionModelsFromConfig() ([]string, error) {
	configPath := strings.TrimSpace(os.Getenv("KB_CONFIG_FILE"))
	if configPath == "" {
		for _, candidate := range []string{"config.toml", "../config.toml", "../../config.toml", "../../../config.toml"} {
			if _, err := os.Stat(candidate); err == nil {
				configPath = candidate
				break
			}
		}
		if configPath == "" {
			configPath = "config.toml"
		}
	}

	var parsed imageProcessingTOML
	if body, err := os.ReadFile(configPath); err == nil {
		if err := toml.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("parse %s: %w (MID-20261207-63)", configPath, err)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("read %s: %w (MID-20261207-66)", configPath, err)
	}

	localPath := filepath.Join(filepath.Dir(configPath), "config.local.toml")
	if filepath.Clean(localPath) != filepath.Clean(configPath) {
		if body, err := os.ReadFile(localPath); err == nil {
			if err := toml.Unmarshal(body, &parsed); err != nil {
				return nil, fmt.Errorf("parse %s: %w (MID-20261207-73)", localPath, err)
			}
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read %s: %w (MID-20261207-76)", localPath, err)
		}
	}

	out := make([]string, 0, len(parsed.ImageProcessing.VisionModels))
	for _, m := range parsed.ImageProcessing.VisionModels {
		if trimmed := strings.TrimSpace(m); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out, nil
}

// OpenAIVisionAnalyzer invokes OpenAI-compatible vision profiles via shared imagedescription + llm.Client.
type OpenAIVisionAnalyzer struct {
	Logger ApiTypes.JimoLogger
}

func (a OpenAIVisionAnalyzer) Analyze(ctx context.Context, req ImageVisionRequest) (ImageVisionResult, error) {
	logger := a.Logger
	if logger == nil {
		logger = loggerutil.CreateDefaultLogger("20261207-514")
	}
	if strings.EqualFold(strings.TrimSpace(req.VisionModel), "mirage") {
		return ImageVisionResult{}, fmt.Errorf("mirage vision backend is not yet supported for structured analyze_images; configure an OpenAI-compatible vision profile (MID-20261207-00)")
	}

	modelsPath, err := ResolveModelsFilePath("MODEL_DEF_FILE")
	if err != nil {
		return ImageVisionResult{}, fmt.Errorf("resolve model definitions: %w (MID-20261207-05)", err)
	}
	rawModels, err := os.ReadFile(modelsPath)
	if err != nil {
		return ImageVisionResult{}, fmt.Errorf("read model definitions: %w (MID-20261207-09)", err)
	}
	models := ApiTypes.LLMModelsFile{}
	if err := ParseTOMLMap(rawModels, &models); err != nil {
		return ImageVisionResult{}, fmt.Errorf("parse model definitions: %w (MID-20261207-13)", err)
	}
	def, ok := models[req.VisionModel]
	if !ok || strings.TrimSpace(def.ModelName) == "" {
		return ImageVisionResult{}, fmt.Errorf("vision model profile %q is missing or incomplete in MODEL_DEF_FILE (MID-20261207-17)", req.VisionModel)
	}

	thinking := "disabled"
	if strings.EqualFold(strings.TrimSpace(req.Reasoning), "on") {
		thinking = "enabled"
	}
	client, err := llmclients.NewClient(llmclients.ProviderConfig{
		ID:          llmclients.ProviderOpenAICompatible,
		BaseURL:     strings.TrimSpace(def.BaseURL),
		APIKey:      strings.TrimSpace(def.APIKey),
		ProfileName: req.VisionModel,
		Extra:       map[string]string{"thinking_type": thinking},
	}, logger)
	if err != nil {
		return ImageVisionResult{}, fmt.Errorf("create vision llm client: %w (MID-20261207-32)", err)
	}

	promptText, resolvedPromptRef, _, err := LoadPromptByRef(req.PromptRef)
	if err != nil {
		return ImageVisionResult{}, fmt.Errorf("load analyze_images prompt %q: %w (MID-20261207-37)", req.PromptRef, err)
	}
	renderedPrompt := renderAnalyzeImagesPrompt(promptText, req)

	timeout := req.Timeout
	if timeout <= 0 {
		if def.TimeoutSec > 0 {
			timeout = time.Duration(def.TimeoutSec) * time.Second
		} else {
			timeout = defaultAnalyzeImagesTimeout
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	runID := req.RunID
	if runID == 0 {
		runID = llmRunIDFromContext(ctx)
	}

	rawResp, err := imagedescription.Describe(reqCtx, client, llmclients.Request{
		Model:      def.ModelName,
		UserID:     req.UserID,
		RecordID:   req.RecordID,
		RunID:      runID,
		PromptName: resolvedPromptRef,
		CallReason: "analyze_images",
		CallLoc:    "MID-20261207-96",
	}, req.ImageBytes, renderedPrompt)
	if err != nil {
		return ImageVisionResult{}, err
	}

	return parseAndValidateImageVisionJSON(rawResp, logger)
}

// analyzeImagesProviderRetryDelays are the waits before retrying an image whose vision
// provider was temporarily unavailable, such as a proxy's 522 (ChenWeb#146).
var analyzeImagesProviderRetryDelays = []time.Duration{20 * time.Second, 60 * time.Second}

// analyzeImageWithRecovery retries an image whose provider was temporarily unavailable. If the
// provider is still unavailable after the retries, it sends the image once to the backup model,
// when one is configured, and records the primary failure when the backup succeeds. Alerts of
// recovered attempts are dropped (ChenWeb#146).
func (p *AnalyzeImagesProcessor) analyzeImageWithRecovery(ctx context.Context, req ImageVisionRequest, fallbackModel string) (ImageVisionResult, error) {
	ctx = withLLMRunID(withLLMRecordID(ctx, req.RecordID), req.RunID)
	ctx, recovery := startLLMFallback(ctx)
	defer recovery.flush()
	res, attempts, err := retryLLMTransient(ctx, analyzeImagesProviderRetryDelays, func(attemptCtx context.Context) (ImageVisionResult, error) {
		return p.Analyzer.Analyze(attemptCtx, req)
	})
	if err == nil {
		return res, nil
	}
	if attempts > 1 {
		err = fmt.Errorf("the vision provider was still unavailable after %d attempts (ChenWeb#146) (MID-20261214-1028): %w", attempts, err)
	}
	fallbackModel = strings.TrimSpace(fallbackModel)
	if ctx.Err() != nil || !isTransientProviderError(err) || fallbackModel == "" || fallbackModel == req.VisionModel {
		return res, err
	}
	recovery.warn(p.Logger, "vision provider still unavailable; trying the backup model (ChenWeb#146) (MID-20261214-1034)",
		"record_id", req.RecordID, "image", req.RelativePath, "model_name", req.VisionModel, "fallback_model", fallbackModel, "error", err, "loc", "MID-20261214-1034")
	fallbackReq := req
	fallbackReq.VisionModel = fallbackModel
	res, fallbackErr := p.Analyzer.Analyze(ctx, fallbackReq)
	if fallbackErr != nil {
		return res, fmt.Errorf("the backup vision model %q also failed: %v; primary: %w (ChenWeb#146) (MID-20261214-1040)", fallbackModel, fallbackErr, err)
	}
	recovery.record(p.Logger, "analyze_images", req.PromptRef, req.VisionModel, fallbackModel, err)
	return res, nil
}

func renderAnalyzeImagesPrompt(template string, req ImageVisionRequest) string {
	var ctxLines []string
	if req.SourceLineType != "" {
		ctxLines = append(ctxLines, "Source type: "+req.SourceLineType)
	}
	if req.PageNumber != nil && *req.PageNumber > 0 {
		ctxLines = append(ctxLines, fmt.Sprintf("Page number: %d", *req.PageNumber))
	}
	if strings.TrimSpace(req.Caption) != "" {
		ctxLines = append(ctxLines, "Document caption: "+strings.TrimSpace(req.Caption))
	}
	if strings.TrimSpace(req.Footnote) != "" {
		ctxLines = append(ctxLines, "Document footnote: "+strings.TrimSpace(req.Footnote))
	}
	contextBlock := ""
	if len(ctxLines) > 0 {
		contextBlock = "Document context:\n" + strings.Join(ctxLines, "\n")
	}
	out := strings.ReplaceAll(template, "{language}", req.Language)
	out = strings.ReplaceAll(out, "{context}", contextBlock)
	return out
}

type visionJSONPayload struct {
	ImageType        string             `json:"image_type"`
	Title            string             `json:"title"`
	Description      string             `json:"description"`
	VisibleText      string             `json:"visible_text"`
	DominantColors   []string           `json:"dominant_colors"`
	Keywords         []string           `json:"keywords"`
	UncertaintyNotes string             `json:"uncertainty_notes"`
	Objects          []visionJSONObject `json:"objects"`
	Relations        []visionJSONRel    `json:"relations"`
}

type visionJSONObject struct {
	LocalID     string         `json:"local_id"`
	Name        string         `json:"name"`
	ObjectType  string         `json:"object_type"`
	Description string         `json:"description"`
	Color       visionColor    `json:"color"`
	Attributes  map[string]any `json:"attributes"`
	BBox        []float64      `json:"bbox"`
	Confidence  *float64       `json:"confidence"`
}

// visionColor accepts an object color as one string or as a list of color
// names, which the model returns for multi-colored objects (ChenWeb#144).
// A list is joined into one value, such as "black, white".
type visionColor string

func (c *visionColor) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		*c = visionColor(strings.TrimSpace(s))
		return nil
	}
	var list []*string
	if err := json.Unmarshal(b, &list); err != nil {
		return fmt.Errorf("object color must be a string or a list of strings, got %s (ChenWeb#144) (MID-20261214-1064)", b)
	}
	names := make([]string, 0, len(list))
	for _, p := range list {
		if p != nil && strings.TrimSpace(*p) != "" {
			names = append(names, strings.TrimSpace(*p))
		}
	}
	*c = visionColor(strings.Join(names, ", "))
	return nil
}

type visionJSONRel struct {
	SourceLocalID string   `json:"source_local_id"`
	TargetLocalID string   `json:"target_local_id"`
	RelationType  string   `json:"relation_type"`
	Description   string   `json:"description"`
	Confidence    *float64 `json:"confidence"`
}

var allowedImageTypes = map[string]bool{
	"figure": true, "diagram": true, "chart": true, "photo": true,
	"table": true, "formula": true, "screenshot": true, "schematic": true,
	"map": true, "logo": true, "other": true,
}

func parseAndValidateImageVisionJSON(raw string, logger ApiTypes.JimoLogger) (ImageVisionResult, error) {
	cleaned := strings.TrimSpace(raw)
	if repaired, ok := llmclients.RepairLLMJSON(cleaned); ok {
		cleaned = repaired
	}
	var payload visionJSONPayload
	if err := json.Unmarshal([]byte(cleaned), &payload); err != nil {
		return ImageVisionResult{}, fmt.Errorf("parse vision JSON response: %w (MID-20261207-34)", err)
	}
	desc := strings.TrimSpace(payload.Description)
	if desc == "" {
		return ImageVisionResult{}, fmt.Errorf("vision response missing required non-empty description (MID-20261207-38)")
	}

	imgType := strings.ToLower(strings.TrimSpace(payload.ImageType))
	if !allowedImageTypes[imgType] {
		imgType = "other"
	}

	validObjects := make([]DocImageObjectRecord, 0, len(payload.Objects))
	seenLocalIDs := make(map[string]bool, len(payload.Objects))
	for _, o := range payload.Objects {
		lid := strings.TrimSpace(o.LocalID)
		name := strings.TrimSpace(o.Name)
		if lid == "" || name == "" || seenLocalIDs[lid] {
			if logger != nil {
				logger.Warn("dropping invalid or duplicate image object", "local_id", lid, "name", name, "loc", "MID-20261207-53")
			}
			continue
		}
		seenLocalIDs[lid] = true
		var bboxPtr *string
		if len(o.BBox) == 4 {
			if bs, err := json.Marshal(o.BBox); err == nil {
				s := string(bs)
				bboxPtr = &s
			}
		}
		validObjects = append(validObjects, DocImageObjectRecord{
			LocalID:       lid,
			ObjectSeqNo:   len(validObjects) + 1,
			ObjectName:    name,
			ObjectType:    strings.TrimSpace(o.ObjectType),
			Description:   strings.TrimSpace(o.Description),
			Color:         string(o.Color),
			Attributes:    o.Attributes,
			ImageBBoxJSON: bboxPtr,
			Confidence:    clampConfidence(o.Confidence),
		})
	}

	validRels := make([]DocImageObjectRelationRecord, 0, len(payload.Relations))
	resolveID := func(id string) string {
		if seenLocalIDs[id] || !strings.HasPrefix(id, "obj") || len(id) <= 3 {
			return id
		}
		for _, c := range id[3:] {
			if c < '0' || c > '9' {
				return id
			}
		}
		candidate := "obj_" + id[3:]
		if seenLocalIDs[candidate] {
			return candidate
		}
		return id
	}
	for _, r := range payload.Relations {
		src := resolveID(strings.TrimSpace(r.SourceLocalID))
		dst := resolveID(strings.TrimSpace(r.TargetLocalID))
		relType := strings.TrimSpace(r.RelationType)
		if relType == "" || !seenLocalIDs[src] || !seenLocalIDs[dst] {
			if logger != nil {
				logger.Warn("dropping dangling or invalid image object relation (ChenWeb#142) (MID-20261214-38)", "source_local_id", src, "target_local_id", dst, "relation_type", relType, "loc", "MID-20261214-38")
			}
			continue
		}
		validRels = append(validRels, DocImageObjectRelationRecord{
			SourceLocalID: src,
			TargetLocalID: dst,
			RelationType:  relType,
			Description:   strings.TrimSpace(r.Description),
			Confidence:    clampConfidence(r.Confidence),
		})
	}

	return ImageVisionResult{
		ImageType:        imgType,
		Title:            strings.TrimSpace(payload.Title),
		Description:      desc,
		VisibleText:      strings.TrimSpace(payload.VisibleText),
		DominantColors:   trimStringSlice(payload.DominantColors),
		Keywords:         trimStringSlice(payload.Keywords),
		UncertaintyNotes: strings.TrimSpace(payload.UncertaintyNotes),
		Objects:          validObjects,
		Relations:        validRels,
		RawJSON:          cleaned,
	}, nil
}

func clampConfidence(c *float64) *float64 {
	if c == nil {
		return nil
	}
	v := *c
	if v < 0 {
		v = 0
	} else if v > 1 {
		v = 1
	}
	return &v
}
