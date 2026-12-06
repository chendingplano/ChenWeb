package kbhandler

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// pendingFileSuffix marks a file in the staging directory as placed there
// directly (not through the upload API) and not yet claimed by an admin. The
// staging poller (server/cmd/service-pdf-parser) ignores any file with this
// suffix.
const pendingFileSuffix = ".pending"

// pendingTypeExtensions mirrors kb-import-view.svelte's typeExtensions so a
// claimed pending file's `type` is derived the same way a multi-file browser
// upload derives it from each file's extension.
var pendingTypeExtensions = map[string][]string{
	"pdf":      {".pdf"},
	"doc":      {".doc", ".docx"},
	"excel":    {".xls", ".xlsx"},
	"ppt":      {".ppt", ".pptx"},
	"text":     {".txt"},
	"json":     {".json"},
	"xml":      {".xml"},
	"markdown": {".md", ".markdown"},
	"typst":    {".typ"},
	"zip":      {".zip"},
}

func typeFromExtension(name string) string {
	lower := strings.ToLower(name)
	for docType, exts := range pendingTypeExtensions {
		for _, ext := range exts {
			if strings.HasSuffix(lower, ext) {
				return docType
			}
		}
	}
	return ""
}

func requirePendingFilesAdmin(c echo.Context, loc string) (ApiTypes.RequestContext, error) {
	rc := EchoFactory.NewFromEcho(c, loc)
	user := rc.IsAuthenticated()
	if user == nil {
		return rc, c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (" + loc + ")"})
	}
	userID := strings.TrimSpace(user.UserId)
	if userID == "" || userID == "-" {
		return rc, c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authenticated user has no valid ID (" + loc + ")"})
	}
	admin := user.IsOwner || user.Admin
	if !admin {
		for _, role := range user.Roles {
			role = strings.ToLower(strings.TrimSpace(role))
			if role == "admin" || role == "root" {
				admin = true
				break
			}
		}
	}
	if !admin {
		return rc, c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "admin access required (" + loc + ")"})
	}
	return rc, nil
}

func pendingFilesStagingDir() (string, error) {
	dir := strings.TrimSpace(os.Getenv("UPLOAD_FILE_STAGING_DIR"))
	if dir == "" {
		return "", fmt.Errorf("UPLOAD_FILE_STAGING_DIR is not configured")
	}
	return dir, nil
}

type pendingFileEntry struct {
	Name        string `json:"name"`
	PendingName string `json:"pending_name"`
	ModTime     string `json:"mod_time"`
}

type listPendingFilesResponse struct {
	Status bool               `json:"status"`
	Files  []pendingFileEntry `json:"files"`
}

// ListPendingFiles handles GET /api/v1/kb/pending-files.
func ListPendingFiles(c echo.Context) error {
	rc, authErr := requirePendingFilesAdmin(c, "CWB_KB_PF_001")
	if authErr != nil {
		rc.Close()
		return authErr
	}
	defer rc.Close()
	logger := rc.GetLogger()

	stagingDir, err := pendingFilesStagingDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: err.Error() + " (CWB_KB_PF_002)"})
	}

	files, err := listPendingFilesInDir(stagingDir)
	if err != nil {
		logger.Error("read staging dir failed (ChenWeb#113)", "staging_dir", stagingDir, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to read staging directory (CWB_KB_PF_003) (ChenWeb#113)"})
	}

	return c.JSON(http.StatusOK, listPendingFilesResponse{Status: true, Files: files})
}

func listPendingFilesInDir(stagingDir string) ([]pendingFileEntry, error) {
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []pendingFileEntry{}, nil
		}
		return nil, err
	}

	type candidate struct {
		name string
		size int64
		mod  time.Time
	}
	var candidates []candidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), pendingFileSuffix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		candidates = append(candidates, candidate{name: entry.Name(), size: info.Size(), mod: info.ModTime()})
	}

	files := make([]pendingFileEntry, 0, len(candidates))
	if len(candidates) > 0 {
		// One fixed delay per request (not per file) to skip files still
		// mid-copy: a candidate whose size changed between the two reads is
		// still being written and is excluded from the list.
		time.Sleep(2 * time.Second)

		for _, cand := range candidates {
			info, err := os.Stat(filepath.Join(stagingDir, cand.name))
			if err != nil || info.Size() != cand.size {
				continue
			}
			files = append(files, pendingFileEntry{
				Name:        strings.TrimSuffix(cand.name, pendingFileSuffix),
				PendingName: cand.name,
				ModTime:     cand.mod.UTC().Format(time.RFC3339),
			})
		}
	}

	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

type claimPendingFilesRequest struct {
	Filenames         []string `json:"filenames"`
	ProcessingMode    string   `json:"processing_mode"`
	ParserName        string   `json:"parser_name"`
	KnowledgeStoreIDs []int64  `json:"knowledge_store_ids"`
	TenantID          string   `json:"tenant_id"`
	RequestedPipeline string   `json:"requested_pipeline"`
}

type claimResult struct {
	Filename string `json:"filename"`
	Status   bool   `json:"status"`
	ID       int64  `json:"id,omitempty"`
	// Joined is true when the file's content was already a document, which gained the stores.
	Joined   bool   `json:"joined,omitempty"`
	ErrorMsg string `json:"error_msg,omitempty"`
}

type claimPendingFilesResponse struct {
	Status  bool          `json:"status"`
	Results []claimResult `json:"results"`
}

// ClaimPendingFiles handles POST /api/v1/kb/pending-files/claim.
func ClaimPendingFiles(c echo.Context) error {
	rc, authErr := requirePendingFilesAdmin(c, "CWB_KB_PF_010")
	if authErr != nil {
		rc.Close()
		return authErr
	}
	defer rc.Close()
	logger := rc.GetLogger()

	var req claimPendingFilesRequest
	if err := decodeStrictJSON(c, &req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid request body (CWB_KB_PF_011)"})
	}

	if len(req.Filenames) == 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "at least one filename is required (CWB_KB_PF_012)"})
	}
	storeIDs, err := parseStoreIDList(int64Strings(req.KnowledgeStoreIDs))
	if err != nil || len(storeIDs) == 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "at least one knowledge store is required in knowledge_store_ids (CWB_KB_PF_013)"})
	}
	// The active knowledge store's tenant_id is unrelated; kb.inputs.user_id
	// records the authenticated requester.
	userID := strings.TrimSpace(rc.IsAuthenticated().UserId)
	processingMode := strings.ToLower(strings.TrimSpace(req.ProcessingMode))
	if processingMode == "" {
		processingMode = defaultUploadProcessingMode()
	}
	if _, ok := allowedProcessingModes[processingMode]; !ok {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid processing_mode (CWB_KB_PF_015)"})
	}
	parserName := strings.ToLower(strings.TrimSpace(req.ParserName))
	if _, ok := allowedUploadParsers[parserName]; !ok {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid parser_name (CWB_KB_PF_016)"})
	}

	stagingDir, err := pendingFilesStagingDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: err.Error() + " (CWB_KB_PF_017)"})
	}

	db := ApiTypes.ProjectDBHandle
	inputTable, err := resolveInputTable(db)
	if err != nil {
		logger.Error("resolve kb input table failed", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to resolve kb input table (CWB_KB_PF_018)"})
	}
	if err := requireUsableStores(c.Request().Context(), db, rc.IsAuthenticated(), storeIDs); err != nil {
		if refused, ok := err.(*storeAccessError); ok {
			return c.JSON(refused.Status, errorResponse{Status: false, ErrorMsg: refused.Message + " (CWB_KB_PF_019)"})
		}
		logger.Error("resolve claim knowledge stores failed", "knowledge_store_ids", storeIDs, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "failed to resolve knowledge stores (CWB_KB_PF_019)"})
	}

	requestedPipeline := normalizeOptionalString(req.RequestedPipeline)

	results := make([]claimResult, 0, len(req.Filenames))
	for _, rawName := range req.Filenames {
		name := filepath.Base(strings.TrimSpace(rawName))
		if name == "" || name == "." || !strings.HasSuffix(name, pendingFileSuffix) {
			results = append(results, claimResult{Filename: rawName, Status: false, ErrorMsg: "invalid pending filename"})
			continue
		}

		finalName := strings.TrimSuffix(name, pendingFileSuffix)
		docType := typeFromExtension(finalName)
		if docType == "" {
			results = append(results, claimResult{Filename: name, Status: false, ErrorMsg: "unrecognized file extension"})
			continue
		}

		pendingPath := filepath.Join(stagingDir, name)
		finalPath := filepath.Join(stagingDir, finalName)

		md5Hex, err := fileMD5Hex(pendingPath)
		if err != nil {
			results = append(results, claimResult{Filename: name, Status: false, ErrorMsg: "file no longer available"})
			continue
		}

		id, joined, err := claimOnePendingFile(db, inputTable, storeIDs, uploadedInputInsert{
			UserID:               userID,
			HomeKnowledgeStoreID: storeIDs[0],
			Type:                 docType,
			RequestedPipeline:    requestedPipeline,
			ProcessingMode:       processingMode,
			ParserName:           parserName,
			StagingName:          finalName,
			StagingAbsPath:       finalPath,
			MD5:                  &md5Hex,
		}, pendingPath, finalPath)
		if err != nil {
			logger.Warn("claim pending file failed", "filename", name, "err", err)
			results = append(results, claimResult{Filename: name, Status: false, ErrorMsg: err.Error()})
			continue
		}

		results = append(results, claimResult{Filename: name, Status: true, ID: id, Joined: joined})
	}

	return c.JSON(http.StatusOK, claimPendingFilesResponse{Status: true, Results: results})
}

// claimOnePendingFile inserts the kb.inputs row first (matching what
// UploadInputs would insert for the same target file), then renames the
// pending file to its final name. Renaming after the insert closes the race
// where service-pdf-parser's poller could see the renamed file before a
// matching row exists. If the rename fails (already claimed, or gone), the
// transaction is rolled back so no orphan row is left behind.
//
// A file whose content is already a document joins it instead, like an upload: the document
// gains the stores, and the pending file is removed (joined is true). ZIP archives are always
// claimed as new documents.
func claimOnePendingFile(db *sql.DB, inputTable string, storeIDs []int64, req uploadedInputInsert, pendingPath, finalPath string) (id int64, joined bool, err error) {
	ctx := context.Background()
	tx, err := db.Begin()
	if err != nil {
		return 0, false, fmt.Errorf("begin transaction failed: %w", err)
	}

	if req.Type != "zip" && req.MD5 != nil {
		existingID, found, err := findInputByMD5(ctx, tx, *req.MD5)
		if err == nil && found {
			err = addStoreMemberships(ctx, tx, existingID, storeIDs, req.UserID)
		}
		if err != nil {
			_ = tx.Rollback()
			return 0, false, fmt.Errorf("join existing kb input failed: %w", err)
		}
		if found {
			if err := tx.Commit(); err != nil {
				return 0, false, fmt.Errorf("commit transaction failed: %w", err)
			}
			_ = os.Remove(pendingPath)
			return existingID, true, nil
		}
	}

	id, err = insertUploadedInputRecord(tx, inputTable, req)
	if err == nil {
		err = addStoreMemberships(ctx, tx, id, storeIDs, req.UserID)
	}
	if err != nil {
		_ = tx.Rollback()
		return 0, false, fmt.Errorf("insert kb input record failed: %w", err)
	}

	if err := os.Rename(pendingPath, finalPath); err != nil {
		_ = tx.Rollback()
		return 0, false, fmt.Errorf("file no longer available")
	}

	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("commit transaction failed: %w", err)
	}

	return id, false, nil
}

func int64Strings(values []int64) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, strconv.FormatInt(v, 10))
	}
	return out
}

func fileMD5Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
