package desktop

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

var allowedItemTypes = map[string]bool{
	"weather":  true,
	"calendar": true,
	"shortcut": true,
}

var allowedDesktopStyles = map[string]bool{
	"mac": true,
}

// Handler serves /api/v1/desktop/* endpoints.
type Handler struct {
	db            *sql.DB
	weatherClient *http.Client
	resolveOwner  func(c echo.Context) string
}

// NewHandler creates a Handler using the provided database handle (or
// ApiTypes.ProjectDBHandle when db is nil).
func NewHandler(db *sql.DB) *Handler {
	return &Handler{db: db}
}

func (h *Handler) store() *Store {
	db := h.db
	if db == nil {
		db = ApiTypes.ProjectDBHandle
	}
	return NewStore(db)
}

func (h *Handler) ownerID(c echo.Context) string {
	if h.resolveOwner != nil {
		return strings.TrimSpace(h.resolveOwner(c))
	}
	rc := EchoFactory.NewFromEcho(c, "desktop")
	user := rc.IsAuthenticated()
	if user == nil {
		return ""
	}
	if id := strings.TrimSpace(user.UserId); id != "" {
		return id
	}
	return strings.TrimSpace(user.Email)
}

// ListItems handles GET /api/v1/desktop/items?style=mac.
func (h *Handler) ListItems(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-411")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("List desktop items rejected: unauthenticated", "loc", "MID-20261216-67")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to load desktop items (MID-20261216-67)",
		})
	}

	style := normalizeStyle(c.QueryParam("style"))
	if !allowedDesktopStyles[style] {
		logger.Warn("List desktop items rejected: unsupported style", "style", style, "loc", "MID-20261216-75")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Unsupported desktop style (MID-20261216-75)",
		})
	}

	items, err := h.store().List(c.Request().Context(), owner, style)
	if err != nil {
		logger.Error("List desktop items failed", "owner_id", owner, "style", style, "error", err, "loc", "MID-20261216-83")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to load desktop items (MID-20261216-83)",
		})
	}

	logger.Info("Listed desktop items", "owner_id", owner, "style", style, "count", len(items))
	return c.JSON(http.StatusOK, map[string]any{
		"desktop_style": style,
		"items":         items,
	})
}

// CreateItem handles POST /api/v1/desktop/items.
func (h *Handler) CreateItem(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-412")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Create desktop item rejected: unauthenticated", "loc", "MID-20261216-01")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to create desktop items (MID-20261216-01)",
		})
	}

	var in CreateItemInput
	if err := c.Bind(&in); err != nil {
		logger.Warn("Create desktop item rejected: invalid JSON", "error", err, "loc", "MID-20261216-09")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop item payload (MID-20261216-09)",
		})
	}

	in.DesktopStyle = normalizeStyle(in.DesktopStyle)
	if !allowedDesktopStyles[in.DesktopStyle] {
		logger.Warn("Create desktop item rejected: unsupported style", "style", in.DesktopStyle, "loc", "MID-20261216-17")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Unsupported desktop style (MID-20261216-17)",
		})
	}

	in.ItemType = strings.ToLower(strings.TrimSpace(in.ItemType))
	if !allowedItemTypes[in.ItemType] {
		logger.Warn("Create desktop item rejected: unsupported item_type", "item_type", in.ItemType, "loc", "MID-20261216-25")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Unsupported desktop item type; expected weather, calendar, or shortcut (MID-20261216-25)",
		})
	}

	item, err := h.store().Create(c.Request().Context(), owner, in)
	if err != nil {
		logger.Error("Create desktop item failed", "owner_id", owner, "item_type", in.ItemType, "error", err, "loc", "MID-20261216-33")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to save desktop item (MID-20261216-33)",
		})
	}

	logger.Info("Created desktop item", "owner_id", owner, "id", item.ID, "item_type", item.ItemType)
	return c.JSON(http.StatusCreated, map[string]any{"item": item})
}

// SeedDefaults handles POST /api/v1/desktop/items/defaults?style=mac.
func (h *Handler) SeedDefaults(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-413")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Seed default desktop items rejected: unauthenticated", "loc", "MID-20261216-48")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to seed default desktop items (MID-20261216-48)",
		})
	}

	style := normalizeStyle(c.QueryParam("style"))
	if !allowedDesktopStyles[style] {
		logger.Warn("Seed default desktop items rejected: unsupported style", "style", style, "loc", "MID-20261216-56")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Unsupported desktop style (MID-20261216-56)",
		})
	}

	items, err := h.store().SeedDefaults(c.Request().Context(), owner, style)
	if err != nil {
		logger.Error("Seed default desktop items failed", "owner_id", owner, "style", style, "error", err, "loc", "MID-20261216-64")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to create default desktop items (MID-20261216-64)",
		})
	}

	logger.Info("Seeded default desktop items", "owner_id", owner, "style", style, "count", len(items))
	return c.JSON(http.StatusCreated, map[string]any{"items": items})
}

// UpdateItem handles PATCH /api/v1/desktop/items/:id.
func (h *Handler) UpdateItem(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-414")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Update desktop item rejected: unauthenticated", "loc", "MID-20261216-79")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to update desktop items (MID-20261216-79)",
		})
	}

	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		logger.Warn("Update desktop item rejected: invalid id", "id", c.Param("id"), "loc", "MID-20261216-87")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop item id (MID-20261216-87)",
		})
	}

	var in UpdateItemInput
	if err := c.Bind(&in); err != nil {
		logger.Warn("Update desktop item rejected: invalid JSON", "error", err, "loc", "MID-20261216-95")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop item update payload (MID-20261216-95)",
		})
	}

	item, err := h.store().Update(c.Request().Context(), owner, id, in)
	if errors.Is(err, ErrNotFound) {
		logger.Warn("Update desktop item: not found", "owner_id", owner, "id", id, "loc", "MID-20261216-03")
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "Desktop item not found (MID-20261216-03)",
		})
	}
	if err != nil {
		logger.Error("Update desktop item failed", "owner_id", owner, "id", id, "error", err, "loc", "MID-20261216-09")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to update desktop item (MID-20261216-09)",
		})
	}

	logger.Info("Updated desktop item", "owner_id", owner, "id", item.ID)
	return c.JSON(http.StatusOK, map[string]any{"item": item})
}

// DeleteItem handles DELETE /api/v1/desktop/items/:id.
func (h *Handler) DeleteItem(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-415")
	owner := h.ownerID(c)
	if owner == "" {
		logger.Warn("Delete desktop item rejected: unauthenticated", "loc", "MID-20261216-24")
		return c.JSON(http.StatusUnauthorized, map[string]string{
			"error": "Authentication required to delete desktop items (MID-20261216-24)",
		})
	}

	id, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || id <= 0 {
		logger.Warn("Delete desktop item rejected: invalid id", "id", c.Param("id"), "loc", "MID-20261216-32")
		return c.JSON(http.StatusBadRequest, map[string]string{
			"error": "Invalid desktop item id (MID-20261216-32)",
		})
	}

	err = h.store().Delete(c.Request().Context(), owner, id)
	if errors.Is(err, ErrNotFound) {
		logger.Warn("Delete desktop item: not found", "owner_id", owner, "id", id, "loc", "MID-20261216-40")
		return c.JSON(http.StatusNotFound, map[string]string{
			"error": "Desktop item not found (MID-20261216-40)",
		})
	}
	if err != nil {
		logger.Error("Delete desktop item failed", "owner_id", owner, "id", id, "error", err, "loc", "MID-20261216-46")
		return c.JSON(http.StatusInternalServerError, map[string]string{
			"error": "Failed to delete desktop item (MID-20261216-46)",
		})
	}

	logger.Info("Deleted desktop item", "owner_id", owner, "id", id)
	return c.JSON(http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// GetWeather handles GET /api/v1/desktop/weather?city=Chicago&unit=F.
func (h *Handler) GetWeather(c echo.Context) error {
	logger := loggerutil.CreateDefaultLogger("20261216-416")
	city := strings.TrimSpace(c.QueryParam("city"))
	unit := strings.TrimSpace(c.QueryParam("unit"))
	snapshot := FetchWeather(c.Request().Context(), h.weatherClient, city, unit)
	logger.Info("Served desktop weather snapshot", "city", snapshot.City, "unit", snapshot.Unit, "source", snapshot.Source)
	return c.JSON(http.StatusOK, snapshot)
}
