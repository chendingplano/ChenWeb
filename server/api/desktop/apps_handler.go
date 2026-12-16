package desktop

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

var allowedAppTypes = map[string]bool{
	"link":        true,
	"widget":      true,
	"desktop_app": true,
}

// ListApps handles GET /api/v1/desktop/apps.
func (h *Handler) ListApps(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-511")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("List desktop apps rejected: unauthenticated", "loc", "MID-20261216-24")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to load desktop apps (MID-20261216-24)",
		})
	}

	includeDisabled := strings.EqualFold(strings.TrimSpace(c.QueryParam("include_disabled")), "true")
	st := h.store()
	categories, err := st.ListAppCategories(c.Request().Context())
	if err != nil {
		logger.Error("List desktop app categories failed", "owner_id", owner, "error", err, "loc", "MID-20261216-34")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to load desktop app categories (MID-20261216-34)",
		})
	}

	apps, err := st.ListApps(c.Request().Context(), includeDisabled)
	if err != nil {
		logger.Error("List desktop apps failed", "owner_id", owner, "error", err, "loc", "MID-20261216-42")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to load desktop apps (MID-20261216-42)",
		})
	}

	logger.Info("Listed desktop apps", "owner_id", owner, "categories", len(categories), "apps", len(apps))
	return c.JSON(http.StatusOK, map[string]any{
		"categories": categories,
		"apps":       apps,
	})
}

// CreateApp handles POST /api/v1/desktop/apps.
func (h *Handler) CreateApp(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-512")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Create desktop app rejected: unauthenticated", "loc", "MID-20261216-60")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to create desktop apps (MID-20261216-60)",
		})
	}

	var in CreateAppInput
	if err := c.Bind(&in); err != nil {
		logger.Warn("Create desktop app rejected: invalid JSON", "error", err, "loc", "MID-20261216-68")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop app payload (MID-20261216-68)",
		})
	}

	in.AppKey = strings.TrimSpace(in.AppKey)
	in.Name = strings.TrimSpace(in.Name)
	if in.AppKey == "" || in.Name == "" {
		logger.Warn("Create desktop app rejected: missing app_key or name", "loc", "MID-20261216-77")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Both app_key and name are required (MID-20261216-77)",
		})
	}

	in.AppType = strings.ToLower(strings.TrimSpace(in.AppType))
	if in.AppType == "" {
		in.AppType = "link"
	}
	if !allowedAppTypes[in.AppType] {
		logger.Warn("Create desktop app rejected: unsupported app_type", "app_type", in.AppType, "loc", "MID-20261216-89")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Unsupported desktop app type; expected link, widget, or desktop_app (MID-20261216-89)",
		})
	}

	app, err := h.store().CreateApp(c.Request().Context(), in)
	if err != nil {
		logger.Error("Create desktop app failed", "owner_id", owner, "app_key", in.AppKey, "error", err, "loc", "MID-20261216-96")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to save desktop app (MID-20261216-96)",
		})
	}

	logger.Info("Created desktop app", "owner_id", owner, "id", app.ID, "app_key", app.AppKey)
	return c.JSON(http.StatusCreated, map[string]any{"app": app})
}

// UpdateApp handles PATCH /api/v1/desktop/apps/:id.
func (h *Handler) UpdateApp(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-513")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Update desktop app rejected: unauthenticated", "loc", "MID-20261216-11")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to update desktop apps (MID-20261216-11)",
		})
	}

	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		logger.Warn("Update desktop app rejected: invalid id", "id", c.Param("id"), "loc", "MID-20261216-19")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop app id (MID-20261216-19)",
		})
	}

	var in UpdateAppInput
	if err := c.Bind(&in); err != nil {
		logger.Warn("Update desktop app rejected: invalid JSON", "error", err, "loc", "MID-20261216-27")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop app update payload (MID-20261216-27)",
		})
	}

	if in.AppType != nil {
		t := strings.ToLower(strings.TrimSpace(*in.AppType))
		if !allowedAppTypes[t] {
			logger.Warn("Update desktop app rejected: unsupported app_type", "app_type", t, "loc", "MID-20261216-37")
			return c.JSON(http.StatusBadRequest, map[string]string{
				"error": "Unsupported desktop app type; expected link, widget, or desktop_app (MID-20261216-37)",
			})
		}
	}

	app, err := h.store().UpdateApp(c.Request().Context(), id, in)
	if errors.Is(err, ErrAppNotFound) {
		logger.Warn("Update desktop app: not found", "owner_id", owner, "id", id, "loc", "MID-20261216-45")
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "Desktop app not found (MID-20261216-45)",
		})
	}
	if err != nil {
		logger.Error("Update desktop app failed", "owner_id", owner, "id", id, "error", err, "loc", "MID-20261216-51")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to update desktop app (MID-20261216-51)",
		})
	}

	logger.Info("Updated desktop app", "owner_id", owner, "id", app.ID)
	return c.JSON(http.StatusOK, map[string]any{"app": app})
}

// DeleteApp handles DELETE /api/v1/desktop/apps/:id.
func (h *Handler) DeleteApp(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-514")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Delete desktop app rejected: unauthenticated", "loc", "MID-20261216-66")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to delete desktop apps (MID-20261216-66)",
		})
	}

	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		logger.Warn("Delete desktop app rejected: invalid id", "id", c.Param("id"), "loc", "MID-20261216-74")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop app id (MID-20261216-74)",
		})
	}

	err = h.store().DeleteApp(c.Request().Context(), id)
	if errors.Is(err, ErrAppNotFound) {
		logger.Warn("Delete desktop app: not found", "owner_id", owner, "id", id, "loc", "MID-20261216-82")
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "Desktop app not found (MID-20261216-82)",
		})
	}
	if err != nil {
		logger.Error("Delete desktop app failed", "owner_id", owner, "id", id, "error", err, "loc", "MID-20261216-88")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to delete desktop app (MID-20261216-88)",
		})
	}

	logger.Info("Deleted desktop app", "owner_id", owner, "id", id)
	return c.JSON(http.StatusOK, map[string]any{"deleted": true, "id": id})
}
