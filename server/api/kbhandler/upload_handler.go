package kbhandler

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	docprocessing "github.com/chendingplano/deepdoc/server/api/doc-processing"
	fileconverters "github.com/chendingplano/deepdoc/server/api/file-converters"
	"github.com/chendingplano/deepdoc/server/api/llmrun"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/imagedescription"
	"github.com/labstack/echo/v4"
)

var allowedUploadParsers = map[string]struct{}{
	"paddleocr": {},
	"opendata":  {},
	"mineru":    {},
	"docling":   {},
}

var allowedUploadTypes = map[string]struct{}{
	"pdf":      {},
	"image":    {},
	"zip":      {},
	"doc":      {},
	"docx":     {},
	"excel":    {},
	"ppt":      {},
	"text":     {},
	"json":     {},
	"xml":      {},
	"markdown": {},
	"typst":    {},
}

var allowedProcessingModes = map[string]struct{}{
	"auto":         {},
	"auto_offpeak": {},
	"upload_only":  {},
	"pdf_parsing":  {},
}

type uploadInputsResponse struct {
	Status bool    `json:"status"`
	Count  int     `json:"count"`
	IDs    []int64 `json:"ids"`
	// JoinedIDs are existing documents with the same content; the upload added its stores to
	// them instead of creating new documents.
	JoinedIDs []int64 `json:"joined_ids"`
}

// UploadInputs handles POST /api/v1/kb/inputs/upload.
func UploadInputs(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "CWB_KB_U_001")
	defer rc.Close()
	logger := rc.GetLogger()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (CWB_KB_U_027)"})
	}
	userID := strings.TrimSpace(user.UserId)
	if userID == "" || userID == "-" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authenticated user has no valid ID (CWB_KB_U_028)"})
	}

	stagingDir := strings.TrimSpace(os.Getenv("UPLOAD_FILE_STAGING_DIR"))
	if stagingDir == "" {
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "UPLOAD_FILE_STAGING_DIR is not configured (CWB_KB_U_010)",
		})
	}

	docType := strings.ToLower(strings.TrimSpace(c.FormValue("type")))
	if _, ok := allowedUploadTypes[docType]; !ok {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: "invalid type (CWB_KB_U_011)",
		})
	}

	parserName := strings.ToLower(strings.TrimSpace(c.FormValue("parser_name")))
	if _, ok := allowedUploadParsers[parserName]; !ok {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: "invalid parser_name (CWB_KB_U_012)",
		})
	}

	form, err := c.MultipartForm()
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: "invalid multipart form (CWB_KB_U_015)",
		})
	}

	// The stores the files go into, in order; the first is the home store of new documents.
	storeIDs, err := parseStoreIDList(form.Value["knowledge_store_ids"])
	if err != nil || len(storeIDs) == 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: "at least one knowledge store is required in knowledge_store_ids (CWB_KB_U_013)",
		})
	}

	files := form.File["files"]
	if len(files) == 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: "at least one file is required (CWB_KB_U_016)",
		})
	}

	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		logger.Error("create staging dir failed", "staging_dir", stagingDir, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to prepare staging directory (CWB_KB_U_017)",
		})
	}

	db := ApiTypes.ProjectDBHandle
	inputTable, err := resolveInputTable(db)
	if err != nil {
		logger.Error("resolve kb input table failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to resolve kb input table (CWB_KB_U_018)",
		})
	}

	ctx := c.Request().Context()
	if err := requireUsableStores(ctx, db, user, storeIDs); err != nil {
		if refused, ok := err.(*storeAccessError); ok {
			return c.JSON(refused.Status, errorResponse{Status: false, ErrorMsg: refused.Message + " (CWB_KB_U_026)"})
		}
		logger.Error("resolve upload knowledge stores failed", "knowledge_store_ids", storeIDs, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to resolve knowledge stores (CWB_KB_U_026)",
		})
	}

	title := normalizeOptionalString(c.FormValue("title"))
	docNo := normalizeOptionalString(c.FormValue("doc_no"))
	authors := normalizeOptionalString(c.FormValue("authors"))
	publicInfo, err := jsonStringOrNil(c.FormValue("public_info"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: "invalid public_info (CWB_KB_U_019)",
		})
	}
	privateInfo, err := jsonStringOrNil(c.FormValue("private_info"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{
			Status:   false,
			ErrorMsg: "invalid private_info (CWB_KB_U_020)",
		})
	}
	notes := normalizeOptionalString(c.FormValue("notes"))
	requestedPipeline := normalizeOptionalString(c.FormValue("requested_pipeline"))
	processingMode := strings.ToLower(strings.TrimSpace(c.FormValue("processing_mode")))
	if processingMode == "" {
		processingMode = defaultUploadProcessingMode()
	}
	if _, ok := allowedProcessingModes[processingMode]; !ok {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid processing_mode (CWB_KB_U_025)"})
	}

	tx, err := db.Begin()
	if err != nil {
		logger.Error("begin upload transaction failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to begin upload transaction (CWB_KB_U_021)",
		})
	}

	savedPaths := make([]string, 0, len(files))
	filesToPublish := make([]stagedUploadFile, 0, len(files))
	artifactDirs := []string{}
	recordIDs := make([]int64, 0, len(files))
	joinedIDs := make([]int64, 0)
	rollback := func() {
		_ = tx.Rollback()
		for _, dir := range artifactDirs {
			_ = os.RemoveAll(dir)
		}
		for _, path := range savedPaths {
			_ = os.Remove(path)
		}
	}

	for _, fileHeader := range files {
		destPath, stageName, fileMD5, err := stageUploadFile(stagingDir, fileHeader)
		if err != nil {
			rollback()
			logger.Error("stage upload file failed", "filename", fileHeader.Filename, "err", err)
			return c.JSON(http.StatusInternalServerError, errorResponse{
				Status:   false,
				ErrorMsg: "failed to save uploaded file (CWB_KB_U_022)",
			})
		}
		// A non-image, non-ZIP file whose content is already a document joins that document:
		// it gains this upload's stores and is not parsed, processed or indexed again. ZIP
		// archives are always extracted, since a second archive may hold other files.
		// Image uploads always create a new kb.inputs record; if a record with the same MD5
		// already exists, the new record is marked as duplicated instead of running image
		// description again.
		var dupOfID int64
		var isDupImage bool
		if docType != "zip" {
			existingID, found, err := findInputByMD5(ctx, tx, fileMD5)
			if err != nil {
				_ = os.Remove(destPath)
				rollback()
				logger.Error("check existing kb input by md5 failed", "filename", fileHeader.Filename, "md5", fileMD5, "err", err, "loc", "MID-20261202-34")
				return c.JSON(http.StatusInternalServerError, errorResponse{
					Status:   false,
					ErrorMsg: "failed to check existing document by md5 (MID-20261202-34)",
				})
			}
			if found && docType == "image" {
				dupOfID = existingID
				isDupImage = true
			} else if found {
				if err := addStoreMemberships(ctx, tx, existingID, storeIDs, userID); err != nil {
					_ = os.Remove(destPath)
					rollback()
					logger.Error("join existing kb input failed", "filename", fileHeader.Filename, "md5", fileMD5, "err", err)
					return c.JSON(http.StatusInternalServerError, errorResponse{
						Status:   false,
						ErrorMsg: "failed to add stores to the existing document (CWB_KB_U_029)",
					})
				}
				_ = os.Remove(destPath)
				logger.Info("upload joined existing kb input", "filename", fileHeader.Filename, "input_id", existingID, "knowledge_store_ids", storeIDs)
				joinedIDs = append(joinedIDs, existingID)
				continue
			}
		}
		if !isDupImage {
			savedPaths = append(savedPaths, destPath)
		}

		recordID, err := insertUploadedInputRecord(
			tx,
			inputTable,
			uploadedInputInsert{
				UserID:               userID,
				HomeKnowledgeStoreID: storeIDs[0],
				Type:                 docType,
				Title:                title,
				DocNo:                docNo,
				Authors:              authors,
				PublicInfo:           publicInfo,
				PrivateInfo:          privateInfo,
				Notes:                notes,
				RequestedPipeline:    requestedPipeline,
				ProcessingMode:       processingMode,
				ParserName:           parserName,
				StagingName:          stageName,
				StagingAbsPath:       filepath.Join(stagingDir, stageName),
				MD5:                  &fileMD5,
			},
		)
		if err == nil && docType == "image" && isDupImage {
			err = markDuplicateImageRecord(ctx, tx, inputTable, recordID, dupOfID, destPath, logger)
			if err == nil {
				_ = os.Remove(destPath)
			}
		} else if err == nil && docType == "image" {
			runID := llmrun.Next(ctx)
			if runID == 0 {
				err = fmt.Errorf("failed to allocate image description run ID (MID-20261202-67)")
			}
			var description, chinese string
			if err == nil {
				description, chinese, err = describeUploadedImage(ctx, destPath, userID, recordID, runID, logger)
			}
			if err != nil {
				rollback()
				logger.Error("image description failed", "err", err, "run_id", runID, "loc", "MID-20261202-76")
				return c.JSON(http.StatusBadGateway, errorResponse{Status: false, ErrorMsg: fmt.Sprintf("image description failed: %v (MID-20261202-76)", err)})
			}
			root := strings.TrimSpace(os.Getenv("ARTIFACT_DIR"))
			if root == "" {
				err = fmt.Errorf("ARTIFACT_DIR is required for image artifacts (MID-20261202-75)")
			} else {
				dir := filepath.Join(root, strconv.FormatInt(recordID/1000, 10), strconv.FormatInt(recordID, 10))
				var artifacts imagedescription.Artifacts
				artifacts, err = imagedescription.WriteLocalizedArtifacts(dir, destPath, description, chinese)
				if err == nil {
					artifactDirs = append(artifactDirs, dir)
					metadata, _ := json.Marshal(map[string]string{"image_description": description, "image_description_zh_cn": chinese})
					_, err = tx.ExecContext(ctx, fmt.Sprintf(`UPDATE %s SET
                        doc_metadata = COALESCE(doc_metadata, '{}'::jsonb) || $1::jsonb,
                        result_filename = $2, parser_name = 'image',
                        status = '[{"operation":"parsed","proc_status":"success"},{"operation":"converted","proc_status":"success"}]'::jsonb
                        WHERE id = $3`, inputTable), string(metadata), artifacts.JSON, recordID)
					logger.Info("image artifacts generated", "record_id", recordID, "directory", dir)
				}
			}
		}
		if err == nil && docType == "typst" {
			root := strings.TrimSpace(os.Getenv("ARTIFACT_DIR"))
			if root == "" {
				err = fmt.Errorf("ARTIFACT_DIR is required for Typst artifacts (MID-20261206-24)")
			} else {
				parent := filepath.Join(root, strconv.FormatInt(recordID/1000, 10))
				dir := filepath.Join(parent, strconv.FormatInt(recordID, 10))
				err = os.MkdirAll(parent, 0o755)
				if err == nil {
					err = os.Mkdir(dir, 0o755)
				}
				if err == nil {
					artifactDirs = append(artifactDirs, dir)
					var src, dst *os.File
					src, err = os.Open(destPath)
					if err == nil {
						dst, err = os.OpenFile(filepath.Join(dir, stageName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
						if err == nil {
							_, err = io.Copy(dst, src)
							if closeErr := dst.Close(); err == nil {
								err = closeErr
							}
						}
						_ = src.Close()
					}
				}
			}
		}
		if err == nil {
			err = addStoreMemberships(ctx, tx, recordID, storeIDs, userID)
		}
		if err != nil {
			rollback()
			logger.Error("insert uploaded kb input failed (MID-20261203-25)", "filename", fileHeader.Filename, "err", err, "loc", "MID-20261203-25")
			return c.JSON(http.StatusInternalServerError, errorResponse{
				Status:   false,
				ErrorMsg: "failed to create kb input record (CWB_KB_U_023) (ChenWeb#94) (MID-20261203-28)",
			})
		}
		recordIDs = append(recordIDs, recordID)
		if !isDupImage {
			filesToPublish = append(filesToPublish, stagedUploadFile{
				pendingPath: destPath,
				finalPath:   filepath.Join(stagingDir, stageName),
			})
		}
	}

	if err := tx.Commit(); err != nil {
		rollback()
		logger.Error("commit upload transaction failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{
			Status:   false,
			ErrorMsg: "failed to finalize upload (CWB_KB_U_024)",
		})
	}
	for _, file := range filesToPublish {
		if err := publishStagedUpload(file); err != nil {
			logger.Error("publish uploaded file failed (MID-20261203-50)", "filename", filepath.Base(file.finalPath), "err", err, "loc", "MID-20261203-50")
			return c.JSON(http.StatusInternalServerError, errorResponse{
				Status:   false,
				ErrorMsg: "failed to publish uploaded file (CWB_KB_U_030) (ChenWeb#94) (MID-20261203-53)",
			})
		}
	}
	if docType == "typst" && processingMode != "upload_only" {
		for _, id := range append(recordIDs, joinedIDs...) {
			force := false
			payload, err := json.Marshal(fileconverters.ConvertRequest{RecordID: id, Type: "typst", Status: "success", UserID: userID, Force: &force})
			if err == nil {
				err = publishTypstConversion(ctx, payload)
			}
			if err != nil {
				logger.Error("Typst conversion event failed", "record_id", id, "error", err, "loc", "MID-20261206-95")
				return c.JSON(http.StatusBadGateway, errorResponse{Status: false, ErrorMsg: "Upload saved but Typst conversion could not be queued (MID-20261206-95)"})
			}
		}
	}

	return c.JSON(http.StatusOK, uploadInputsResponse{
		Status:    true,
		Count:     len(recordIDs),
		IDs:       recordIDs,
		JoinedIDs: joinedIDs,
	})
}

var publishTypstConversion = func(ctx context.Context, payload []byte) error {
	url := strings.TrimSpace(os.Getenv("NATS_URL"))
	if url == "" {
		url = "nats://127.0.0.1:4222"
	}
	sub, err := fileconverters.NewNATSSubscriber(url)
	if err != nil {
		return err
	}
	defer sub.Close()
	return sub.PublishDurable(ctx, "kb.pdf.parsed", payload)
}

type stagedUploadFile struct {
	pendingPath string
	finalPath   string
}

func publishStagedUpload(file stagedUploadFile) error {
	if err := os.Link(file.pendingPath, file.finalPath); err != nil {
		return err
	}
	if err := os.Remove(file.pendingPath); err != nil {
		_ = os.Remove(file.finalPath)
		return err
	}
	return nil
}

type uploadedInputInsert struct {
	UserID               string
	HomeKnowledgeStoreID int64
	Type                 string
	Title                *string
	DocNo                *string
	Authors              *string
	PublicInfo           *string
	PrivateInfo          *string
	Notes                *string
	RequestedPipeline    *string
	ProcessingMode       string
	ParserName           string
	StagingName          string
	StagingAbsPath       string
	MD5                  *string
}

// findInputByMD5 finds the document with this content, preferring one that is not itself
// stamped as a duplicate, then the oldest.
func findInputByMD5(ctx context.Context, tx *sql.Tx, md5Hex string) (int64, bool, error) {
	if strings.TrimSpace(md5Hex) == "" {
		return 0, false, nil
	}
	var id int64
	err := tx.QueryRowContext(ctx, `
SELECT id FROM kb.inputs
WHERE md5 = $1
ORDER BY (COALESCE(status, '[]'::jsonb) @> '[{"proc_status":"duplicated"}]'::jsonb), id
LIMIT 1`, md5Hex).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// markDuplicateImageRecord marks a newly inserted image record as duplicated of dupOfID,
// copying artifact paths and image description metadata when the original is parsed_success.
func markDuplicateImageRecord(ctx context.Context, tx *sql.Tx, inputTable string, recordID, dupOfID int64, destPath string, logger ApiTypes.JimoLogger) error {
	statusJSON, err := json.Marshal([]map[string]any{{
		"operation":   "parsed",
		"proc_status": "duplicated",
		"dup_rcd_id":  dupOfID,
		"start_time":  time.Now().Format("2006-01-02 15:04:05"),
	}})
	if err != nil {
		return err
	}

	var resultFilename, fileName, docMetadata sql.NullString
	err = tx.QueryRowContext(ctx, fmt.Sprintf(`
SELECT result_filename, file_name, doc_metadata::text
FROM %s
WHERE id = $1 AND parse_state = 'parsed_success'`, inputTable), dupOfID).Scan(&resultFilename, &fileName, &docMetadata)
	if err != nil && err != sql.ErrNoRows {
		return err
	}

	if err == nil {
		var metaParam any
		if docMetadata.Valid && strings.TrimSpace(docMetadata.String) != "" {
			metaParam = docMetadata.String
		}
		_, execErr := tx.ExecContext(ctx, fmt.Sprintf(`
UPDATE %s SET
	status = $1::jsonb,
	parser_name = 'image',
	result_filename = $2,
	file_name = $3,
	doc_metadata = COALESCE(doc_metadata, '{}'::jsonb) || COALESCE($4::jsonb, '{}'::jsonb),
	modify_time = NOW()
WHERE id = $5`, inputTable), string(statusJSON), resultFilename, fileName, metaParam, recordID)
		if execErr == nil {
			logger.Info("image upload marked duplicated with copied metadata", "record_id", recordID, "dup_rcd_id", dupOfID, "loc", "MID-20261202-26")
		}
		return execErr
	}

	_, execErr := tx.ExecContext(ctx, fmt.Sprintf(`
UPDATE %s SET
	status = $1::jsonb,
	parser_name = 'image',
	modify_time = NOW()
WHERE id = $2`, inputTable), string(statusJSON), recordID)
	if execErr == nil {
		logger.Info("image upload marked duplicated", "record_id", recordID, "dup_rcd_id", dupOfID, "loc", "MID-20261202-38")
	}
	return execErr
}

func insertUploadedInputRecord(tx *sql.Tx, inputTable string, req uploadedInputInsert) (int64, error) {
	if docprocessing.IsUserIDUnset(req.UserID) {
		docprocessing.AlarmMissingUserIDAtInsert(context.Background(), "kbhandler.UploadInputs")
	}

	query := fmt.Sprintf(`
INSERT INTO %s (
    user_id,
    home_knowledge_store_id,
    requested_pipeline,
    processing_mode,
    type,
    title,
    doc_no,
    authors,
    public_info,
    private_info,
    notes,
    parser_name,
    staging_filename,
    file_name,
    md5,
    status
) VALUES (
    $1,
    $2,
    $3,
    $4,
    $5,
    $6,
    $7,
    $8::jsonb,
    $9::jsonb,
    $10,
    $11,
    $12,
    $13,
    $14,
    $15,
    '[]'::jsonb
)
RETURNING id`, inputTable)

	var id int64
	if err := tx.QueryRow(
		query,
		req.UserID,
		req.HomeKnowledgeStoreID,
		req.RequestedPipeline,
		req.ProcessingMode,
		req.Type,
		req.Title,
		req.DocNo,
		req.Authors,
		req.PublicInfo,
		req.PrivateInfo,
		req.Notes,
		req.ParserName,
		req.StagingName,
		req.StagingAbsPath,
		req.MD5,
	).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

func stageUploadFile(stagingDir string, fileHeader *multipart.FileHeader) (destPath string, savedName string, md5Hex string, err error) {
	baseName := filepath.Base(strings.TrimSpace(fileHeader.Filename))
	if baseName == "" || baseName == "." {
		return "", "", "", fmt.Errorf("invalid filename")
	}

	var finalPath string
	var dst *os.File
	for {
		finalPath, err = uniqueStagePath(stagingDir, baseName)
		if err != nil {
			return "", "", "", err
		}
		destPath = filepath.Join(stagingDir, ".uploading", filepath.Base(finalPath))
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return "", "", "", err
		}
		dst, err = os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", "", "", err
		}
		break
	}

	src, err := fileHeader.Open()
	if err != nil {
		_ = dst.Close()
		_ = os.Remove(destPath)
		return "", "", "", err
	}
	defer src.Close()
	defer func() {
		_ = dst.Close()
		if err != nil {
			_ = os.Remove(destPath)
		}
	}()

	h := md5.New()
	if _, err := io.Copy(io.MultiWriter(dst, h), src); err != nil {
		return "", "", "", err
	}

	return destPath, filepath.Base(finalPath), hex.EncodeToString(h.Sum(nil)), nil
}

func uniqueStagePath(dir, fileName string) (string, error) {
	base := filepath.Base(strings.TrimSpace(fileName))
	if base == "" || base == "." {
		return "", fmt.Errorf("invalid filename")
	}

	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem = "file"
	}

	candidate := filepath.Join(dir, base)
	available, err := stagePathAvailable(candidate)
	if err != nil {
		return "", err
	}
	if available {
		return candidate, nil
	}

	for i := 1; ; i++ {
		candidate = filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, i, ext))
		available, err = stagePathAvailable(candidate)
		if err != nil {
			return "", err
		}
		if available {
			return candidate, nil
		}
	}
}

func stagePathAvailable(path string) (bool, error) {
	for _, candidate := range []string{
		path,
		filepath.Join(filepath.Dir(path), ".uploading", filepath.Base(path)),
	} {
		if _, err := os.Stat(candidate); err == nil {
			return false, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
	}
	return true, nil
}

func normalizeOptionalString(value string) *string {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

func jsonStringOrNil(value string) (*string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return nil, nil
	}
	encoded, err := json.Marshal(trimmed)
	if err != nil {
		return nil, err
	}
	s := string(encoded)
	return &s, nil
}
