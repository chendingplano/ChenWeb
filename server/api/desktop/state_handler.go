package desktop

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

// GetState handles GET /api/v1/desktop/state?style=mac.
func (h *Handler) GetState(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-417")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Get desktop state rejected: unauthenticated", "loc", "MID-20261216-19")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to load desktop state (MID-20261216-19)",
		})
	}

	style := normalizeStyle(c.QueryParam("style"))
	if !allowedDesktopStyles[style] {
		logger.Warn("Get desktop state rejected: unsupported style", "style", style, "loc", "MID-20261216-27")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Unsupported desktop style (MID-20261216-27)",
		})
	}

	st, err := h.store().GetState(c.Request().Context(), owner, style)
	if err != nil {
		logger.Error("Get desktop state failed", "owner_id", owner, "style", style, "error", err, "loc", "MID-20261216-35")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to load desktop state (MID-20261216-35)",
		})
	}

	logger.Info("Loaded desktop state", "owner_id", owner, "style", style)
	return c.JSON(http.StatusOK, map[string]any{
		"desktop_style": st.DesktopStyle,
		"state":         st.State,
	})
}

// PatchState handles PATCH /api/v1/desktop/state?style=mac.
func (h *Handler) PatchState(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-418")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Patch desktop state rejected: unauthenticated", "loc", "MID-20261216-53")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to save desktop state (MID-20261216-53)",
		})
	}

	style := normalizeStyle(c.QueryParam("style"))
	if !allowedDesktopStyles[style] {
		logger.Warn("Patch desktop state rejected: unsupported style", "style", style, "loc", "MID-20261216-61")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Unsupported desktop style (MID-20261216-61)",
		})
	}

	body, err := io.ReadAll(io.LimitReader(c.Request().Body, 256*1024))
	if err != nil {
		logger.Warn("Patch desktop state rejected: read body failed", "error", err, "loc", "MID-20261216-69")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Failed to read desktop state payload (MID-20261216-69)",
		})
	}

	var envelope struct {
		State json.RawMessage `json:"state"`
	}
	patch := json.RawMessage(body)
	if err := json.Unmarshal(body, &envelope); err == nil && len(envelope.State) > 0 {
		patch = envelope.State
	}

	if _, err := normalizeStateJSON(patch); err != nil {
		logger.Warn("Patch desktop state rejected: invalid JSON object", "error", err, "loc", "MID-20261216-84")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop state payload; expected JSON object (MID-20261216-84)",
		})
	}

	st, err := h.store().PatchState(c.Request().Context(), owner, style, patch)
	if err != nil {
		logger.Error("Patch desktop state failed", "owner_id", owner, "style", style, "error", err, "loc", "MID-20261216-92")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to save desktop state (MID-20261216-92)",
		})
	}

	logger.Info("Saved desktop state", "owner_id", owner, "style", style)
	return c.JSON(http.StatusOK, map[string]any{
		"desktop_style": st.DesktopStyle,
		"state":         st.State,
	})
}
