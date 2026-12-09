package researchdiary

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// var pkgLogger = loggerutil.CreateDefaultLogger("20261209-417")

type errorResponse struct {
	Error string `json:"error"`
}

func resolveDB(override *sql.DB) *sql.DB {
	if override != nil {
		return override
	}
	return ApiTypes.ProjectDBHandle
}

func parseIDParam(c echo.Context) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
}

func authenticatedUserID(rc ApiTypes.RequestContext) string {
	user := rc.IsAuthenticated()
	if user == nil {
		return ""
	}
	if id := strings.TrimSpace(user.UserId); id != "" {
		return id
	}
	return strings.TrimSpace(user.Email)
}

func populateAuthorNames(rc ApiTypes.RequestContext, diaries []ResearchDiary) {
	names := make(map[string]string)
	for i := range diaries {
		id := diaries[i].UserID
		name, found := names[id]
		if !found {
			if user, ok := rc.GetUserInfoByUserID(id); ok && user != nil {
				name = strings.TrimSpace(user.FirstName + " " + user.LastName)
				if name == "" {
					name = strings.TrimSpace(user.UserName)
				}
				if name == "" {
					name = strings.TrimSpace(user.Email)
				}
			}
			names[id] = name
		}
		diaries[i].UserName = name
	}
}

// HandleList handles GET /api/v1/research/diaries.
func HandleList(c echo.Context) error {
	return listWithDB(c, nil)
}

func listWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-418")
	defer rc.Close()
	logger := rc.GetLogger()

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261209-57")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261209-57)"})
	}

	query := c.QueryParam("q")
	diaries, err := List(c.Request().Context(), db, query)
	if err != nil {
		logger.Error("failed to list research diaries", "loc", "MID-20261209-64", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list research diaries (MID-20261209-64)"})
	}

	populateAuthorNames(rc, diaries)
	logger.Info("listed research diaries", "count", len(diaries))
	return c.JSON(http.StatusOK, diaries)
}

// HandleGet handles GET /api/v1/research/diaries/:id.
func HandleGet(c echo.Context) error {
	return getWithDB(c, nil)
}

func getWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-419")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		logger.Warn("invalid research diary id", "loc", "MID-20261209-84", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261209-84)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261209-90")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261209-90)"})
	}

	diary, err := Get(c.Request().Context(), db, id)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Research diary not found (MID-20261209-95)"})
	}
	if err != nil {
		logger.Error("failed to get research diary", "loc", "MID-20261209-99", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to load research diary (MID-20261209-99)"})
	}

	authorDiary := []ResearchDiary{*diary}
	populateAuthorNames(rc, authorDiary)
	diary.UserName = authorDiary[0].UserName
	return c.JSON(http.StatusOK, diary)
}

// HandleCreate handles POST /api/v1/research/diaries.
func HandleCreate(c echo.Context) error {
	return createWithDB(c, nil, "")
}

func createWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-420")
	defer rc.Close()
	logger := rc.GetLogger()

	userID := strings.TrimSpace(userIDOverride)
	if userID == "" {
		userID = authenticatedUserID(rc)
	}
	if userID == "" {
		logger.Warn("unauthenticated research diary create request", "loc", "MID-20261209-21")
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261209-21)"})
	}

	var input DiaryInput
	if err := c.Bind(&input); err != nil {
		logger.Warn("invalid research diary create payload", "loc", "MID-20261209-27", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261209-27)"})
	}
	if strings.TrimSpace(input.Title) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Title is required (MID-20261209-30)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261209-36")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261209-36)"})
	}

	diary, err := Create(c.Request().Context(), db, userID, input)
	if err != nil {
		logger.Error("failed to create research diary", "loc", "MID-20261209-42", "user_id", userID, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to create research diary (MID-20261209-42)"})
	}

	logger.Info("created research diary", "id", diary.ID, "user_id", userID)
	authorDiary := []ResearchDiary{*diary}
	populateAuthorNames(rc, authorDiary)
	diary.UserName = authorDiary[0].UserName
	return c.JSON(http.StatusCreated, diary)
}

// HandleUpdate handles PUT /api/v1/research/diaries/:id.
func HandleUpdate(c echo.Context) error {
	return updateWithDB(c, nil)
}

func updateWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-421")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		logger.Warn("invalid research diary id on update", "loc", "MID-20261209-62", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261209-62)"})
	}

	var input DiaryInput
	if err := c.Bind(&input); err != nil {
		logger.Warn("invalid research diary update payload", "loc", "MID-20261209-68", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261209-68)"})
	}
	if strings.TrimSpace(input.Title) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Title is required (MID-20261209-71)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261209-77")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261209-77)"})
	}

	diary, err := Update(c.Request().Context(), db, id, input)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Research diary not found (MID-20261209-82)"})
	}
	if err != nil {
		logger.Error("failed to update research diary", "loc", "MID-20261209-86", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to update research diary (MID-20261209-86)"})
	}

	logger.Info("updated research diary", "id", diary.ID)
	authorDiary := []ResearchDiary{*diary}
	populateAuthorNames(rc, authorDiary)
	diary.UserName = authorDiary[0].UserName
	return c.JSON(http.StatusOK, diary)
}

// HandleDelete handles DELETE /api/v1/research/diaries/:id.
func HandleDelete(c echo.Context) error {
	return deleteWithDB(c, nil)
}

func deleteWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261209-422")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIDParam(c)
	if err != nil || id <= 0 {
		logger.Warn("invalid research diary id on delete", "loc", "MID-20261209-06", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid diary ID (MID-20261209-06)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261209-12")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261209-12)"})
	}

	err = Delete(c.Request().Context(), db, id)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Research diary not found (MID-20261209-17)"})
	}
	if err != nil {
		logger.Error("failed to delete research diary", "loc", "MID-20261209-21", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to delete research diary (MID-20261209-21)"})
	}

	logger.Info("deleted research diary", "id", id)
	return c.JSON(http.StatusOK, map[string]bool{"deleted": true})
}
