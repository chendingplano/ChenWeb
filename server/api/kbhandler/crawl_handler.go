package kbhandler

import (
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

type crawlJobSummary struct {
	ID               int64      `json:"id"`
	KnowledgeStoreID int64      `json:"knowledge_store_id"`
	Status           string     `json:"status"`
	CreatedAt        time.Time  `json:"created_at"`
	CompletedAt      *time.Time `json:"completed_at"`
}

// ListCrawlJobs returns only the caller's own jobs.
func ListCrawlJobs(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261207-529")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil || strings.TrimSpace(user.UserId) == "" || user.UserId == "-" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261207-28)"})
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		rc.GetLogger().Error("crawl jobs database unavailable (MID-20261207-32)", "loc", "MID-20261207-32")
		return c.JSON(http.StatusServiceUnavailable, errorResponse{Status: false, ErrorMsg: "crawl jobs database unavailable (MID-20261207-33)"})
	}
	rows, err := db.QueryContext(c.Request().Context(), `SELECT id, knowledge_store_id, status, created_at, completed_at FROM kb.crawl_jobs WHERE user_id = $1 ORDER BY created_at DESC, id DESC`, strings.TrimSpace(user.UserId))
	if err != nil {
		rc.GetLogger().Error("list crawl jobs failed (MID-20261207-37)", "error", err, "loc", "MID-20261207-37")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not list crawl jobs (MID-20261207-38)"})
	}
	defer rows.Close()
	jobs := []crawlJobSummary{}
	for rows.Next() {
		var job crawlJobSummary
		var completed sql.NullTime
		if err := rows.Scan(&job.ID, &job.KnowledgeStoreID, &job.Status, &job.CreatedAt, &completed); err != nil {
			rc.GetLogger().Error("scan crawl job failed (MID-20261207-46)", "error", err, "loc", "MID-20261207-46")
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not read crawl jobs (MID-20261207-47)"})
		}
		if completed.Valid {
			job.CompletedAt = &completed.Time
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		rc.GetLogger().Error("iterate crawl jobs failed (MID-20261207-55)", "error", err, "loc", "MID-20261207-55")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not finish reading crawl jobs (MID-20261207-56)"})
	}
	rc.GetLogger().Info("crawl jobs listed (MID-20261207-58)", "user_id", user.UserId, "count", len(jobs), "loc", "MID-20261207-58")
	return c.JSON(http.StatusOK, map[string]any{"status": true, "jobs": jobs})
}
