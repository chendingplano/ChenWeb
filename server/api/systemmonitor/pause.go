package systemmonitor

import (
	"github.com/chendingplano/deepdoc/server/api/pausedwork"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
	"net/http"
)

// SetProcessingPause changes whether a worker saves new requests for later.
func SetProcessingPause(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261125-631")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]any{"status": false})
	}
	if !isAdmin(user) {
		return c.JSON(http.StatusForbidden, map[string]any{"status": false})
	}
	id := c.Param("source")
	if id != "doc-processor" && id != "pdf-parser" {
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false})
	}
	var req struct {
		Paused *bool `json:"paused"`
	}
	if err := c.Bind(&req); err != nil || req.Paused == nil {
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false})
	}
	if err := pausedwork.SetPaused(c.Request().Context(), ApiTypes.ProjectDBHandle, id, *req.Paused); err != nil {
		rc.GetLogger().Error("processing pause change failed", "service", id, "error", err)
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false})
	}
	rc.GetLogger().Info("processing pause changed", "service", id, "paused", *req.Paused, "user", user.Email)
	return c.JSON(http.StatusOK, map[string]any{"status": true, "paused": *req.Paused})
}
