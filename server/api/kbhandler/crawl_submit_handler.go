package kbhandler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// SubmitCrawlJob never accepts work without a live durable worker. The caller
// cannot choose fetch settings, scripts, hooks, credentials or robots policy.
func SubmitCrawlJob(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261207-457")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil || strings.TrimSpace(user.UserId) == "" || strings.TrimSpace(user.UserId) == "-" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261207-21)"})
	}
	if !canManageStoreAccess(user) {
		return c.JSON(http.StatusForbidden, errorResponse{Status: false, ErrorMsg: "only administrators may start crawl jobs (MID-20261207-24)"})
	}
	var request struct {
		KnowledgeStoreID int64    `json:"knowledge_store_id"`
		URLs             []string `json:"urls"`
		// ConfirmNotCollectable: the user saw the not-collectable sites and submits anyway.
		ConfirmNotCollectable bool `json:"confirm_not_collectable"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response().Writer, c.Request().Body, 1024*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "invalid crawl job request (MID-20261207-33)"})
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "crawl job request must contain one JSON object (MID-20261207-36)"})
	}
	service := activeCrawler.Load()
	limit := defaultCrawlMaxURLs
	if service != nil {
		limit = service.config.MaxURLs
	}
	pages, err := prepareCrawlURLs(request.URLs, limit)
	if err != nil {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: err.Error()})
	}
	if request.KnowledgeStoreID <= 0 {
		return c.JSON(http.StatusBadRequest, errorResponse{Status: false, ErrorMsg: "a knowledge store is required (MID-20261207-48)"})
	}
	if !service.available() {
		return c.JSON(http.StatusServiceUnavailable, errorResponse{Status: false, ErrorMsg: "crawler worker is not available (MID-20261207-51)"})
	}
	if err := requireUsableStores(c.Request().Context(), service.db, user, []int64{request.KnowledgeStoreID}); err != nil {
		var denied *storeAccessError
		if errors.As(err, &denied) {
			return c.JSON(denied.Status, errorResponse{Status: false, ErrorMsg: "you cannot write to the selected knowledge store (MID-20261207-56)"})
		}
		rc.GetLogger().Error("crawl store access check failed (MID-20261207-58)", "error", err, "loc", "MID-20261207-58")
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not check crawl knowledge store access (MID-20261207-59)"})
	}
	if !request.ConfirmNotCollectable {
		matches, err := notCollectableMatches(c.Request().Context(), service.db, pages)
		if err != nil {
			rc.GetLogger().Error("not-collectable check failed (MID-20261208-69)", "error", err, "loc", "MID-20261208-69")
			return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not check the not-collectable sites (MID-20261208-70)"})
		}
		if len(matches) > 0 {
			return c.JSON(http.StatusConflict, map[string]any{"status": false, "error_msg": "some addresses are on sites that could not be collected before; confirm to submit them anyway (MID-20261208-73)", "not_collectable": matches})
		}
	}
	id, err := allocateCrawlJobID(c.Request().Context(), service.ids)
	if err != nil {
		rc.GetLogger().Error("crawl job ID allocation failed (MID-20261207-63)", "error", err, "loc", "MID-20261207-63")
		return c.JSON(http.StatusServiceUnavailable, errorResponse{Status: false, ErrorMsg: "could not allocate crawl job ID (MID-20261207-64)"})
	}
	if err := createCrawlJob(c.Request().Context(), service.db, id, request.KnowledgeStoreID, strings.TrimSpace(user.UserId), pages); err != nil {
		return c.JSON(http.StatusInternalServerError, errorResponse{Status: false, ErrorMsg: "could not save crawl job (MID-20261207-67)"})
	}
	rc.GetLogger().Info("crawl job submitted (MID-20261207-69)", "job_id", id, "url_count", len(pages), "loc", "MID-20261207-69")
	return c.JSON(http.StatusAccepted, map[string]any{"status": true, "job_id": id})
}

type crawlNotCollectableMatch struct {
	URL        string    `json:"url"`
	Host       string    `json:"host"`
	Reason     string    `json:"reason"`
	Note       string    `json:"note"`
	UpdateTime time.Time `json:"update_time"`
}

// notCollectableMatches lists each submitted address (as the user wrote it)
// whose site is on the active not-collectable list.
func notCollectableMatches(ctx context.Context, db *sql.DB, pages []crawlURL) ([]crawlNotCollectableMatch, error) {
	keys := make([]string, 0, len(pages))
	for _, page := range pages {
		keys = append(keys, crawlSiteKey(crawlURLHost(page.Canonical)))
	}
	entries, err := activeNotCollectable(ctx, db, keys)
	if err != nil || len(entries) == 0 {
		return nil, err
	}
	var matches []crawlNotCollectableMatch
	for i, page := range pages {
		if entry, ok := entries[keys[i]]; ok {
			for _, alias := range page.Aliases {
				matches = append(matches, crawlNotCollectableMatch{URL: alias, Host: entry.Host, Reason: entry.Reason, Note: entry.Note, UpdateTime: entry.UpdateTime})
			}
		}
	}
	return matches, nil
}
