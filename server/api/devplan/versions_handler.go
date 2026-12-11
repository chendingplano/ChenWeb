package devplan

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

type keepVersionRequest struct {
	Kept bool `json:"kept"`
}

// HandleGetAutosave handles GET /api/v1/research/dev-plans/:id/autosave.
func HandleGetAutosave(c echo.Context) error {
	return getAutosaveWithDB(c, nil, "")
}

func getAutosaveWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-701")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-32)"})
	}

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-37)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-43")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-43)"})
	}

	autosave, err := GetAutosave(c.Request().Context(), db, id, userID)
	if err != nil {
		logger.Error("failed to load dev plan autosave", "loc", "MID-20261211-49", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to load autosave (MID-20261211-49)"})
	}
	if autosave == nil {
		return c.NoContent(http.StatusNoContent)
	}
	return c.JSON(http.StatusOK, autosave)
}

// HandleSaveAutosave handles PUT /api/v1/research/dev-plans/:id/autosave.
func HandleSaveAutosave(c echo.Context) error {
	return saveAutosaveWithDB(c, nil, "")
}

func saveAutosaveWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-702")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-72)"})
	}

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-77)"})
	}

	var input DevPlanInput
	if err := c.Bind(&input); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-82)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-88")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-88)"})
	}

	if _, err := Get(c.Request().Context(), db, id); errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Development plan not found (MID-20261211-93)"})
	} else if err != nil {
		logger.Error("failed to verify dev plan before autosave", "loc", "MID-20261211-96", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to save autosave (MID-20261211-96)"})
	}

	autosave, err := UpsertAutosave(c.Request().Context(), db, id, userID, input)
	if err != nil {
		logger.Error("failed to upsert dev plan autosave", "loc", "MID-20261211-02", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to save autosave (MID-20261211-02)"})
	}
	return c.JSON(http.StatusOK, autosave)
}

// HandleDeleteAutosave handles DELETE /api/v1/research/dev-plans/:id/autosave.
func HandleDeleteAutosave(c echo.Context) error {
	return deleteAutosaveWithDB(c, nil, "")
}

func deleteAutosaveWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-703")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-24)"})
	}

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-29)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-35")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-35)"})
	}

	if err := DeleteAutosave(c.Request().Context(), db, id, userID); err != nil {
		logger.Error("failed to delete dev plan autosave", "loc", "MID-20261211-41", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to discard autosave (MID-20261211-41)"})
	}
	return c.JSON(http.StatusOK, map[string]bool{"deleted": true})
}

// HandleListVersions handles GET /api/v1/research/dev-plans/:id/versions.
func HandleListVersions(c echo.Context) error {
	return listVersionsWithDB(c, nil)
}

func listVersionsWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-704")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-59)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-65")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-65)"})
	}

	versions, err := ListVersions(c.Request().Context(), db, id)
	if err != nil {
		logger.Error("failed to list dev plan versions", "loc", "MID-20261211-71", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list versions (MID-20261211-71)"})
	}

	cache := make(map[string]string)
	for i := range versions {
		versions[i].UserName = resolveDisplayName(rc, cache, versions[i].UserID)
	}
	return c.JSON(http.StatusOK, map[string]any{"versions": versions})
}

// HandleGetVersion handles GET /api/v1/research/dev-plans/:id/versions/:versionId.
func HandleGetVersion(c echo.Context) error {
	return getVersionWithDB(c, nil)
}

func getVersionWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-705")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-94)"})
	}
	vid, err := parseIntParam(c, "versionId")
	if err != nil || vid <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid version ID (MID-20261211-98)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-04")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-04)"})
	}

	v, err := GetVersion(c.Request().Context(), db, vid)
	if errors.Is(err, ErrVersionNotFound) || (v != nil && v.DevPlanID != id) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Version not found (MID-20261211-10)"})
	}
	if err != nil {
		logger.Error("failed to load dev plan version", "loc", "MID-20261211-14", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to load version (MID-20261211-14)"})
	}
	return c.JSON(http.StatusOK, v)
}

// HandleRestoreVersion handles POST /api/v1/research/dev-plans/:id/versions/:versionId/restore.
func HandleRestoreVersion(c echo.Context) error {
	return restoreVersionWithDB(c, nil, "")
}

func restoreVersionWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-706")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-35)"})
	}

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-40)"})
	}
	vid, err := parseIntParam(c, "versionId")
	if err != nil || vid <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid version ID (MID-20261211-44)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-50")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-50)"})
	}

	prev, _ := Get(c.Request().Context(), db, id)
	v, err := GetVersion(c.Request().Context(), db, vid)
	if errors.Is(err, ErrVersionNotFound) || (v != nil && v.DevPlanID != id) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Version not found (MID-20261211-57)"})
	}
	if err != nil {
		logger.Error("failed to read dev plan version for restore", "loc", "MID-20261211-61", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to restore version (MID-20261211-61)"})
	}

	updated, newVer, err := RestoreVersion(c.Request().Context(), db, vid, userID)
	if err != nil {
		logger.Error("failed to restore dev plan version", "loc", "MID-20261211-67", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to restore version (MID-20261211-67)"})
	}

	dir := MirrorDir()
	if prev != nil && Filename(prev) != Filename(updated) {
		MirrorDelete(dir, prev)
	}
	_, _ = MirrorWrite(dir, updated)

	slice := []DevPlan{*updated}
	populateCreatorNames(rc, slice)
	updated.CreatorName = slice[0].CreatorName
	logger.Info("restored development plan version", "id", id, "from_version_id", vid, "user_id", userID)
	return c.JSON(http.StatusOK, map[string]any{"plan": updated, "version": newVer})
}

// HandleKeepVersion handles POST /api/v1/research/dev-plans/:id/versions/:versionId/keep.
func HandleKeepVersion(c echo.Context) error {
	return keepVersionWithDB(c, nil)
}

func keepVersionWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-707")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-97)"})
	}
	vid, err := parseIntParam(c, "versionId")
	if err != nil || vid <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid version ID (MID-20261211-01)"})
	}

	var req keepVersionRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-06)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-12")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-12)"})
	}

	existing, err := GetVersion(c.Request().Context(), db, vid)
	if errors.Is(err, ErrVersionNotFound) || (existing != nil && existing.DevPlanID != id) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Version not found (MID-20261211-18)"})
	}
	if err != nil {
		logger.Error("failed to read dev plan version for keep", "loc", "MID-20261211-22", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to update version (MID-20261211-22)"})
	}

	updated, err := KeepVersion(c.Request().Context(), db, vid, req.Kept)
	if err != nil {
		logger.Error("failed to keep dev plan version", "loc", "MID-20261211-28", "version_id", vid, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to update version (MID-20261211-28)"})
	}
	return c.JSON(http.StatusOK, updated)
}
