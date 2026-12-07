package kbhandler

import (
	"net/http"
	"strings"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

const defaultCrawlMaxURLs = 200

// GetCrawlConfig reports rollout availability separately from role permission.
// Submission is available only while an explicitly enabled worker holds a
// database slot and its durable processing publisher is connected.
func GetCrawlConfig(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261207-249")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil || strings.TrimSpace(user.UserId) == "" || strings.TrimSpace(user.UserId) == "-" {
		return c.JSON(http.StatusUnauthorized, errorResponse{Status: false, ErrorMsg: "authentication required (MID-20261207-21)"})
	}
	rc.GetLogger().Info("crawler availability read (MID-20261207-23)", "user_id", user.UserId, "loc", "MID-20261207-23")
	service := activeCrawler.Load()
	limit := defaultCrawlMaxURLs
	if service != nil {
		limit = service.config.MaxURLs
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status": true, "user_id": strings.TrimSpace(user.UserId), "available": service.available(), "can_submit": canManageStoreAccess(user), "max_urls": limit,
	})
}
