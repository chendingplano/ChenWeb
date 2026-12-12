package researchdiary

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// HandleListStatuses handles GET /api/v1/research/diaries/statuses.
func HandleListStatuses(c echo.Context) error {
	return listStatusesWithDB(c, nil)
}

func listStatusesWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-501")
	defer rc.Close()
	logger := rc.GetLogger()

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261212-11")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261212-11)"})
	}

	statuses, err := ListStatuses(c.Request().Context(), db)
	if err != nil {
		logger.Error("failed to list agent doc statuses", "loc", "MID-20261212-12", "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to list statuses (MID-20261212-12)"})
	}
	return c.JSON(http.StatusOK, statuses)
}

// createStatusRequest carries the labels and descriptions of a new status, keyed by locale.
type createStatusRequest struct {
	Labels       map[string]string `json:"labels"`
	Descriptions map[string]string `json:"descriptions"`
}

// HandleCreateStatus handles POST /api/v1/research/diaries/statuses.
func HandleCreateStatus(c echo.Context) error {
	return createStatusWithDB(c, nil)
}

func createStatusWithDB(c echo.Context, dbOverride *sql.DB) error {
	rc := EchoFactory.NewFromEcho(c, "20261212-502")
	defer rc.Close()
	logger := rc.GetLogger()

	var req createStatusRequest
	if err := c.Bind(&req); err != nil {
		logger.Warn("invalid create agent doc status payload", "loc", "MID-20261212-13", "err", err)
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "Invalid request payload (MID-20261212-13)"})
	}

	// Every status needs a label and a description in each configured locale, so the pulldown
	// reads the same in English and Chinese and a reader can tell what the value means.
	for _, loc := range statusLocales {
		if strings.TrimSpace(req.Labels[loc]) == "" {
			return c.JSON(http.StatusBadRequest, errorResponse{Error: "A label is required in every language (MID-20261212-14)"})
		}
		if strings.TrimSpace(req.Descriptions[loc]) == "" {
			return c.JSON(http.StatusBadRequest, errorResponse{Error: "A description is required in every language (MID-20261212-15)"})
		}
	}

	labels := make(map[string]string, len(statusLocales))
	descriptions := make(map[string]string, len(statusLocales))
	for _, loc := range statusLocales {
		labels[loc] = strings.TrimSpace(req.Labels[loc])
		descriptions[loc] = strings.TrimSpace(req.Descriptions[loc])
	}

	code := NormalizeCode(labels["en"])
	if !validCodePattern.MatchString(code) {
		return c.JSON(http.StatusBadRequest, errorResponse{Error: "The English label must contain letters or digits (MID-20261212-16)"})
	}

	db := resolveDB(dbOverride)
	if db == nil {
		logger.Error("project database handle is nil", "loc", "MID-20261212-17")
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Database unavailable (MID-20261212-17)"})
	}

	status, err := CreateStatus(c.Request().Context(), db, code, labels, descriptions)
	if errors.Is(err, ErrDuplicateOption) {
		return c.JSON(http.StatusConflict, errorResponse{Error: "Status already exists (MID-20261212-18)"})
	}
	if err != nil {
		logger.Error("failed to create agent doc status", "loc", "MID-20261212-19", "code", code, "err", err)
		return c.JSON(http.StatusInternalServerError, errorResponse{Error: "Failed to create status (MID-20261212-19)"})
	}

	logger.Info("created agent doc status", "code", status.Code)
	return c.JSON(http.StatusCreated, status)
}
