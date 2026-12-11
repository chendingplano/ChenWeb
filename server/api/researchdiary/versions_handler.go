package researchdiary

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

type keepVersionRequest struct {
	Kept bool `json:"kept"`
}

func parseVersionIDParam(c echo.Context) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(c.Param("versionId")), 10, 64)
}

// HandleGetAutosave handles GET /api/v1/research/diaries/:id/autosave.
func HandleGetAutosave(c echo.Context) error {
	return getAutosaveWithDB(c, nil, "")
}

func getAutosaveWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-601")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-43)"})
	}

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-48)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-54")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-54)"})
	}

	autosave, err := GetAutosave(c.Request().Context(), db, id, userID)
	if err != nil {
		logger.Error("failed to load diary autosave", "loc", "MID-20261211-60", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to load autosave (MID-20261211-60)"})
	}
	if autosave == nil {
		return c.NoContent(http.StatusNoContent)
	}
	return c.JSON(http.StatusOK, autosave)
}

// HandleSaveAutosave handles PUT /api/v1/research/diaries/:id/autosave.
func HandleSaveAutosave(c echo.Context) error {
	return saveAutosaveWithDB(c, nil, "")
}

func saveAutosaveWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-602")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-84)"})
	}

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-89)"})
	}

	var input DiaryInput
	if err := c.Bind(&input); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-94)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-00")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-00)"})
	}

	if _, err := Get(c.Request().Context(), db, id); errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Research diary not found (MID-20261211-05)"})
	} else if err != nil {
		logger.Error("failed to verify diary before autosave", "loc", "MID-20261211-08", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to save autosave (MID-20261211-08)"})
	}

	if imgsDir := ImagesDir(); imgsDir != "" {
		if rewritten, ierr := ExtractAndStoreImages(input.Content, imgsDir); ierr == nil {
			input.Content = rewritten
		}
	}

	autosave, err := UpsertAutosave(c.Request().Context(), db, id, userID, input)
	if err != nil {
		logger.Error("failed to upsert diary autosave", "loc", "MID-20261211-14", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to save autosave (MID-20261211-14)"})
	}
	return c.JSON(http.StatusOK, autosave)
}

// HandleDeleteAutosave handles DELETE /api/v1/research/diaries/:id/autosave.
func HandleDeleteAutosave(c echo.Context) error {
	return deleteAutosaveWithDB(c, nil, "")
}

func deleteAutosaveWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-603")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-36)"})
	}

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-41)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-47")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-47)"})
	}

	if err := DeleteAutosave(c.Request().Context(), db, id, userID); err != nil {
		logger.Error("failed to delete diary autosave", "loc", "MID-20261211-53", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to discard autosave (MID-20261211-53)"})
	}
	return c.JSON(http.StatusOK, map[string]bool{"deleted": true})
}

// HandleListVersions handles GET /api/v1/research/diaries/:id/versions.
func HandleListVersions(c echo.Context) error {
	return listVersionsWithDB(c, nil)
}

func listVersionsWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-604")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-71)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-77")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-77)"})
	}

	versions, err := ListVersions(c.Request().Context(), db, id)
	if err != nil {
		logger.Error("failed to list diary versions", "loc", "MID-20261211-83", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list versions (MID-20261211-83)"})
	}

	names := make(map[string]string)
	for i := range versions {
		uid := versions[i].UserID
		if uid == "" {
			continue
		}
		name, ok := names[uid]
		if !ok {
			if user, found := rc.GetUserInfoByUserID(uid); found && user != nil {
				name = strings.TrimSpace(user.FirstName + " " + user.LastName)
				if name == "" {
					name = strings.TrimSpace(user.UserName)
				}
				if name == "" {
					name = strings.TrimSpace(user.Email)
				}
			}
			names[uid] = name
		}
		versions[i].UserName = name
	}
	return c.JSON(http.StatusOK, map[string]any{"versions": versions})
}

// HandleGetVersion handles GET /api/v1/research/diaries/:id/versions/:versionId.
func HandleGetVersion(c echo.Context) error {
	return getVersionWithDB(c, nil)
}

func getVersionWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-605")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-23)"})
	}
	vid, err := parseVersionIDParam(c)
	if err != nil || vid <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid version ID (MID-20261211-27)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-33")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-33)"})
	}

	v, err := GetVersion(c.Request().Context(), db, vid)
	if errors.Is(err, ErrVersionNotFound) || (v != nil && v.DiaryID != id) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Version not found (MID-20261211-39)"})
	}
	if err != nil {
		logger.Error("failed to load diary version", "loc", "MID-20261211-43", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to load version (MID-20261211-43)"})
	}
	return c.JSON(http.StatusOK, v)
}

// HandleRestoreVersion handles POST /api/v1/research/diaries/:id/versions/:versionId/restore.
func HandleRestoreVersion(c echo.Context) error {
	return restoreVersionWithDB(c, nil, "")
}

func restoreVersionWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-606")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-64)"})
	}

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-69)"})
	}
	vid, err := parseVersionIDParam(c)
	if err != nil || vid <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid version ID (MID-20261211-73)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-79")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-79)"})
	}

	prev, _ := Get(c.Request().Context(), db, id)
	v, err := GetVersion(c.Request().Context(), db, vid)
	if errors.Is(err, ErrVersionNotFound) || (v != nil && v.DiaryID != id) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Version not found (MID-20261211-86)"})
	}
	if err != nil {
		logger.Error("failed to read diary version for restore", "loc", "MID-20261211-90", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to restore version (MID-20261211-90)"})
	}

	updated, newVer, err := RestoreVersion(c.Request().Context(), db, vid, userID)
	if err != nil {
		logger.Error("failed to restore diary version", "loc", "MID-20261211-96", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to restore version (MID-20261211-96)"})
	}

	dir := MirrorDir()
	if prev != nil && Filename(prev) != Filename(updated) {
		MirrorDelete(dir, prev)
	}
	_, _ = MirrorWrite(dir, updated)

	authorDiary := []ResearchDiary{*updated}
	populateAuthorNames(rc, authorDiary)
	updated.UserName = authorDiary[0].UserName
	logger.Info("restored research diary version", "id", id, "from_version_id", vid, "user_id", userID)
	return c.JSON(http.StatusOK, map[string]any{"diary": updated, "version": newVer})
}

// HandleKeepVersion handles POST /api/v1/research/diaries/:id/versions/:versionId/keep.
func HandleKeepVersion(c echo.Context) error {
	return keepVersionWithDB(c, nil)
}

func keepVersionWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-607")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261211-26)"})
	}
	vid, err := parseVersionIDParam(c)
	if err != nil || vid <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid version ID (MID-20261211-30)"})
	}

	var req keepVersionRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-35)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-41")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-41)"})
	}

	existing, err := GetVersion(c.Request().Context(), db, vid)
	if errors.Is(err, ErrVersionNotFound) || (existing != nil && existing.DiaryID != id) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Version not found (MID-20261211-47)"})
	}
	if err != nil {
		logger.Error("failed to read diary version for keep", "loc", "MID-20261211-51", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to update version (MID-20261211-51)"})
	}

	updated, err := KeepVersion(c.Request().Context(), db, vid, req.Kept)
	if err != nil {
		logger.Error("failed to keep diary version", "loc", "MID-20261211-57", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to update version (MID-20261211-57)"})
	}
	return c.JSON(http.StatusOK, updated)
}
