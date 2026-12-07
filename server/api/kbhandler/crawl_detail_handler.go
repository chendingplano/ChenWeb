package kbhandler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

type crawlJobPage struct {
	RequestedURLs []string `json:"requested_urls"`
	RequestedURL  string   `json:"requested_url"`
	CanonicalURL  string   `json:"canonical_url"`
	State         string   `json:"state"`
	Reason        string   `json:"reason"`
	InputID       *int64   `json:"input_id"`
}

// GetCrawlJob exposes a job only to its creator, including every URL outcome.
func GetCrawlJob(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261207-632")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil || strings.TrimSpace(user.UserId) == "" || user.UserId == "-" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261207-31)"})
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid crawl job ID (MID-20261207-35)"})
	}
	db := ApiTypes.ProjectDBHandle
	if db == nil {
		rc.GetLogger().Error("crawl jobs database unavailable (MID-20261207-39)", "loc", "MID-20261207-39")
		return c.JSON(http.StatusServiceUnavailable, errorResponse{Status: false, ErrorMsg: "crawl jobs database unavailable (MID-20261207-40)"})
	}
	var job crawlJobSummary
	var completed sql.NullTime
	err = db.QueryRowContext(c.Request().Context(), `SELECT id, knowledge_store_id, status, created_at, completed_at FROM kb.crawl_jobs WHERE id = $1 AND user_id = $2`, id, strings.TrimSpace(user.UserId)).Scan(&job.ID, &job.KnowledgeStoreID, &job.Status, &job.CreatedAt, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return c.JSON(http.StatusNotFound, errorResponse{Status: false, ErrorMsg: "crawl job not found (MID-20261207-46)"})
	}
	if err != nil {
		rc.GetLogger().Error("read crawl job failed (MID-20261207-49)", "error", err, "loc", "MID-20261207-49")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not read crawl job (MID-20261207-50)"})
	}
	if completed.Valid {
		job.CompletedAt = &completed.Time
	}
	rows, err := db.QueryContext(c.Request().Context(), `SELECT requested_url, canonical_url, state, reason, input_id, requested_urls FROM kb.crawl_job_urls WHERE crawl_job_id = $1 ORDER BY id`, id)
	if err != nil {
		rc.GetLogger().Error("list crawl job URLs failed (MID-20261207-57)", "error", err, "loc", "MID-20261207-57")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not read crawl job URLs (MID-20261207-58)"})
	}
	defer rows.Close()
	pages := []crawlJobPage{}
	counts := map[string]int{"pending": 0, "running": 0, "collected": 0, "unchanged": 0, "rejected": 0, "robots_blocked": 0, "failed": 0}
	for rows.Next() {
		var page crawlJobPage
		var inputID sql.NullInt64
		var aliases []byte
		if err := rows.Scan(&page.RequestedURL, &page.CanonicalURL, &page.State, &page.Reason, &inputID, &aliases); err != nil {
			rc.GetLogger().Error("scan crawl job URL failed (MID-20261207-68)", "error", err, "loc", "MID-20261207-68")
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not read crawl job URL (MID-20261207-69)"})
		}
		if err := json.Unmarshal(aliases, &page.RequestedURLs); err != nil {
			page.RequestedURLs = []string{page.RequestedURL}
		}
		if len(page.RequestedURLs) == 0 {
			page.RequestedURLs = []string{page.RequestedURL}
		}
		if inputID.Valid {
			page.InputID = &inputID.Int64
		}
		counts[page.State]++
		pages = append(pages, page)
	}
	if err := rows.Err(); err != nil {
		rc.GetLogger().Error("iterate crawl job URLs failed (MID-20261207-84)", "error", err, "loc", "MID-20261207-84")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not finish reading crawl job URLs (MID-20261207-85)"})
	}
	rc.GetLogger().Info("crawl job retrieved (MID-20261207-87)", "job_id", id, "user_id", user.UserId, "loc", "MID-20261207-87")
	return c.JSON(http.StatusOK, map[string]any{"status": true, "job": job, "urls": pages, "counts": counts})
}
