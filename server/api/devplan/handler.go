package devplan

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

type errorResponse struct {
	Error string `json:"error"`
}

func resolveDB(override *sql.DB) *sql.DB {
	if override != nil {
		return override
	}
	return ApiTypes.ProjectDBHandle
}

func parseIntParam(c echo.Context, name string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(c.Param(name)), 10, 64)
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

func resolveDisplayName(rc ApiTypes.RequestContext, cache map[string]string, userID string) string {
	if userID == "" {
		return ""
	}
	if name, found := cache[userID]; found {
		return name
	}
	var name string
	if user, ok := rc.GetUserInfoByUserID(userID); ok && user != nil {
		name = strings.TrimSpace(user.FirstName + " " + user.LastName)
		if name == "" {
			name = strings.TrimSpace(user.UserName)
		}
		if name == "" {
			name = strings.TrimSpace(user.Email)
		}
	}
	cache[userID] = name
	return name
}

func populateCreatorNames(rc ApiTypes.RequestContext, plans []DevPlan) {
	cache := make(map[string]string)
	for i := range plans {
		plans[i].CreatorName = resolveDisplayName(rc, cache, plans[i].Creator)
	}
}

func populateActorNames(rc ApiTypes.RequestContext, activities []DevPlanActivity) {
	cache := make(map[string]string)
	for i := range activities {
		activities[i].ActorName = resolveDisplayName(rc, cache, activities[i].Actor)
	}
}

// HandleList handles GET /api/v1/research/dev-plans.
func HandleList(c echo.Context) error {
	return listWithDB(c, nil)
}

func listWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-501")
	defer rc.Close()
	logger := rc.GetLogger()

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-89")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-89)"})
	}

	plans, err := List(c.Request().Context(), db, c.QueryParam("q"), c.QueryParam("plan_type"), c.QueryParam("status"))
	if err != nil {
		logger.Error("failed to list development plans", "loc", "MID-20261211-95", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list development plans (MID-20261211-95)"})
	}

	populateCreatorNames(rc, plans)
	if uid := authenticatedUserID(rc); uid != "" {
		if drafts, derr := AutosavedPlanIDs(c.Request().Context(), db, uid); derr == nil {
			for i := range plans {
				plans[i].HasAutosave = drafts[plans[i].ID]
			}
		}
	}
	logger.Info("listed development plans", "count", len(plans))
	return c.JSON(http.StatusOK, plans)
}

// HandleGet handles GET /api/v1/research/dev-plans/:id.
func HandleGet(c echo.Context) error {
	return getWithDB(c, nil)
}

func getWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-502")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		logger.Warn("invalid development plan id", "loc", "MID-20261211-16", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-16)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-22")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-22)"})
	}

	plan, err := Get(c.Request().Context(), db, id)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Development plan not found (MID-20261211-27)"})
	}
	if err != nil {
		logger.Error("failed to get development plan", "loc", "MID-20261211-31", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to load development plan (MID-20261211-31)"})
	}

	slice := []DevPlan{*plan}
	populateCreatorNames(rc, slice)
	plan.CreatorName = slice[0].CreatorName
	if uid := authenticatedUserID(rc); uid != "" {
		if a, aerr := GetAutosave(c.Request().Context(), db, plan.ID, uid); aerr == nil && a != nil {
			plan.HasAutosave = true
		}
	}
	return c.JSON(http.StatusOK, plan)
}

// HandleCreate handles POST /api/v1/research/dev-plans.
func HandleCreate(c echo.Context) error {
	return createWithDB(c, nil, "")
}

func createWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-503")
	defer rc.Close()
	logger := rc.GetLogger()

	actor := strings.TrimSpace(userIDOverride)
	if actor == "" {
		actor = authenticatedUserID(rc)
	}
	if actor == "" {
		logger.Warn("unauthenticated development plan create request", "loc", "MID-20261211-56")
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-56)"})
	}

	var input DevPlanInput
	if err := c.Bind(&input); err != nil {
		logger.Warn("invalid development plan create payload", "loc", "MID-20261211-62", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-62)"})
	}
	if strings.TrimSpace(input.Name) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Name is required (MID-20261211-65)"})
	}
	if strings.TrimSpace(input.Title) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Title is required (MID-20261211-68)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-74")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-74)"})
	}

	plan, err := Create(c.Request().Context(), db, actor, input)
	if err != nil {
		logger.Error("failed to create development plan", "loc", "MID-20261211-80", "actor", actor, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to create development plan (MID-20261211-80)"})
	}

	logger.Info("created development plan", "id", plan.ID, "name", plan.Name, "actor", actor)
	slice := []DevPlan{*plan}
	populateCreatorNames(rc, slice)
	plan.CreatorName = slice[0].CreatorName
	_, _ = RecordVersion(c.Request().Context(), db, plan, "page", actor)
	_, _ = MirrorWrite(MirrorDir(), plan)
	return c.JSON(http.StatusCreated, plan)
}

// HandleUpdate handles PUT /api/v1/research/dev-plans/:id.
func HandleUpdate(c echo.Context) error {
	return updateWithDB(c, nil, "")
}

func updateWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-504")
	defer rc.Close()
	logger := rc.GetLogger()

	actor := strings.TrimSpace(userIDOverride)
	if actor == "" {
		actor = authenticatedUserID(rc)
	}
	if actor == "" {
		logger.Warn("unauthenticated development plan update request", "loc", "MID-20261211-06")
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-06)"})
	}

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		logger.Warn("invalid development plan id on update", "loc", "MID-20261211-12", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-12)"})
	}

	var input DevPlanInput
	if err := c.Bind(&input); err != nil {
		logger.Warn("invalid development plan update payload", "loc", "MID-20261211-18", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-18)"})
	}
	if strings.TrimSpace(input.Name) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Name is required (MID-20261211-21)"})
	}
	if strings.TrimSpace(input.Title) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Title is required (MID-20261211-24)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-30")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-30)"})
	}

	prev, _ := Get(c.Request().Context(), db, id)
	plan, err := Update(c.Request().Context(), db, id, actor, input)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Development plan not found (MID-20261211-35)"})
	}
	if err != nil {
		logger.Error("failed to update development plan", "loc", "MID-20261211-39", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to update development plan (MID-20261211-39)"})
	}

	_ = DeleteAutosave(c.Request().Context(), db, plan.ID, actor)
	slice := []DevPlan{*plan}
	populateCreatorNames(rc, slice)
	plan.CreatorName = slice[0].CreatorName
	_, _ = RecordVersion(c.Request().Context(), db, plan, "page", actor)
	dir := MirrorDir()
	if prev != nil && Filename(prev) != Filename(plan) {
		MirrorDelete(dir, prev)
	}
	_, _ = MirrorWrite(dir, plan)
	logger.Info("updated development plan", "id", plan.ID, "actor", actor)
	return c.JSON(http.StatusOK, plan)
}

// HandleDelete handles DELETE /api/v1/research/dev-plans/:id.
func HandleDelete(c echo.Context) error {
	return deleteWithDB(c, nil)
}

func deleteWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-505")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		logger.Warn("invalid development plan id on delete", "loc", "MID-20261211-62", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-62)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-68")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-68)"})
	}

	prev, _ := Get(c.Request().Context(), db, id)
	err = Delete(c.Request().Context(), db, id)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Development plan not found (MID-20261211-73)"})
	}
	if err != nil {
		logger.Error("failed to delete development plan", "loc", "MID-20261211-77", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to delete development plan (MID-20261211-77)"})
	}

	if prev != nil {
		MirrorDelete(MirrorDir(), prev)
	}
	logger.Info("deleted development plan", "id", id)
	return c.JSON(http.StatusOK, map[string]bool{"deleted": true})
}

// HandleListActivities handles GET /api/v1/research/dev-plans/:id/activities.
func HandleListActivities(c echo.Context) error {
	return listActivitiesWithDB(c, nil)
}

func listActivitiesWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-506")
	defer rc.Close()
	logger := rc.GetLogger()

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		logger.Warn("invalid development plan id on list activities", "loc", "MID-20261211-97", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-97)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-03")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-03)"})
	}

	activities, err := ListActivities(c.Request().Context(), db, id)
	if err != nil {
		logger.Error("failed to list development plan activities", "loc", "MID-20261211-09", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list activities (MID-20261211-09)"})
	}

	populateActorNames(rc, activities)
	return c.JSON(http.StatusOK, activities)
}

// HandleAddComment handles POST /api/v1/research/dev-plans/:id/comments.
func HandleAddComment(c echo.Context) error {
	return addCommentWithDB(c, nil, "")
}

func addCommentWithDB(c echo.Context, dbOverride *sql.DB, userIDOverride string) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-507")
	defer rc.Close()
	logger := rc.GetLogger()

	actor := strings.TrimSpace(userIDOverride)
	if actor == "" {
		actor = authenticatedUserID(rc)
	}
	if actor == "" {
		logger.Warn("unauthenticated comment create request", "loc", "MID-20261211-32")
		return c.JSON(http.StatusUnauthorized, errorResponse{Error: "Authenticated user is required (MID-20261211-32)"})
	}

	id, err := parseIntParam(c, "id")
	if err != nil || id <= 0 {
		logger.Warn("invalid development plan id on comment", "loc", "MID-20261211-38", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-38)"})
	}

	var input CommentInput
	if err := c.Bind(&input); err != nil {
		logger.Warn("invalid comment payload", "loc", "MID-20261211-44", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261211-44)"})
	}
	if strings.TrimSpace(input.Content) == "" {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Comment content is required (MID-20261211-47)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-53")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-53)"})
	}

	activity, err := AddComment(c.Request().Context(), db, id, actor, input.Content)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Development plan not found (MID-20261211-58)"})
	}
	if err != nil {
		logger.Error("failed to add comment to development plan", "loc", "MID-20261211-62", "id", id, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to add comment (MID-20261211-62)"})
	}

	logger.Info("added comment to development plan", "plan_id", id, "activity_id", activity.ID, "actor", actor)
	slice := []DevPlanActivity{*activity}
	populateActorNames(rc, slice)
	activity.ActorName = slice[0].ActorName
	return c.JSON(http.StatusCreated, activity)
}

// HandleDeleteComment handles DELETE /api/v1/research/dev-plans/:id/activities/:activityId.
func HandleDeleteComment(c echo.Context) error {
	return deleteCommentWithDB(c, nil)
}

func deleteCommentWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261211-508")
	defer rc.Close()
	logger := rc.GetLogger()

	planID, err := parseIntParam(c, "id")
	if err != nil || planID <= 0 {
		logger.Warn("invalid development plan id on delete comment", "loc", "MID-20261211-85", "id", c.Param("id"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid development plan ID (MID-20261211-85)"})
	}
	activityID, err := parseIntParam(c, "activityId")
	if err != nil || activityID <= 0 {
		logger.Warn("invalid activity id on delete comment", "loc", "MID-20261211-90", "activity_id", c.Param("activityId"))
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid activity ID (MID-20261211-90)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261211-96")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261211-96)"})
	}

	err = DeleteComment(c.Request().Context(), db, planID, activityID)
	if errors.Is(err, ErrNotFound) {
		return c.JSON(http.StatusNotFound, errorResponse{Error: "Comment not found (MID-20261211-01)"})
	}
	if err != nil {
		logger.Error("failed to delete comment", "loc", "MID-20261211-05", "plan_id", planID, "activity_id", activityID, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to delete comment (MID-20261211-05)"})
	}

	logger.Info("deleted comment from development plan", "plan_id", planID, "activity_id", activityID)
	return c.JSON(http.StatusOK, map[string]bool{"deleted": true})
}
