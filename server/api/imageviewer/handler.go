package imageviewer

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

// Handler serves the /api/v1/image-viewer endpoints.
type Handler struct {
	Logger     ApiTypes.JimoLogger
	ConfigPath string
}

// RegisterRoutes attaches image-viewer endpoints to an authenticated /api/v1 group.
func RegisterRoutes(apiGroup *echo.Group) {
	h := &Handler{
		Logger: loggerutil.CreateDefaultLogger("20261207-101"),
	}
	g := apiGroup.Group("/image-viewer")
	g.GET("/config", h.getConfig)
	g.GET("/collections", h.listCollections)
	g.POST("/collections", h.createCollection)
	g.PUT("/collections/:name", h.renameCollection)
	g.DELETE("/collections/:name", h.deleteCollection)
	g.GET("/collections/:name/items", h.listItems)
	g.POST("/collections/:name/analyze", h.analyze)
	g.GET("/collections/:name/items/:itemId/image", h.getItemImage)
	g.DELETE("/collections/:name/items/:itemId", h.deleteItem)
}

func (h *Handler) requireUser(c echo.Context, loc string) (string, func(), bool) {
	rc := EchoFactory.NewFromEcho(c, loc)
	user := rc.IsAuthenticated()
	if user == nil || strings.TrimSpace(user.UserId) == "" {
		rc.Close()
		_ = c.JSON(http.StatusUnauthorized, map[string]any{
			"status": false,
			"error":  "Please sign in (MID-20261207-46)",
		})
		return "", nil, false
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return user.UserId, rc.Close, true
}

func writeStorageError(c echo.Context, err error) error {
	switch {
	case errors.Is(err, ErrInvalidName):
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error": err.Error()})
	case errors.Is(err, ErrNotFound):
		return c.JSON(http.StatusNotFound, map[string]any{"status": false, "error": err.Error()})
	case errors.Is(err, ErrConflict):
		return c.JSON(http.StatusConflict, map[string]any{"status": false, "error": err.Error()})
	default:
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
}

func (h *Handler) getConfig(c echo.Context) error {
	_, closeRC, ok := h.requireUser(c, "CWB_IMGV_CFG")
	if !ok {
		return nil
	}
	defer closeRC()

	models, err := LoadVisionModels(h.ConfigPath)
	if err != nil {
		h.Logger.Error("load vision models failed (MID-20261207-75)", "loc", "MID-20261207-75", "err", err)
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":        true,
		"vision_models": models,
	})
}

func (h *Handler) listCollections(c echo.Context) error {
	userID, closeRC, ok := h.requireUser(c, "CWB_IMGV_LIST")
	if !ok {
		return nil
	}
	defer closeRC()

	homeDir, err := ResolveHomeDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	cols, err := ListCollections(homeDir, userID)
	if err != nil {
		return writeStorageError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status":      true,
		"collections": cols,
	})
}

func (h *Handler) createCollection(c echo.Context) error {
	userID, closeRC, ok := h.requireUser(c, "CWB_IMGV_CREATE")
	if !ok {
		return nil
	}
	defer closeRC()

	var body struct {
		Name string `json:"name"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error": "Invalid request body (MID-20261207-116)"})
	}
	homeDir, err := ResolveHomeDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	col, err := CreateCollection(homeDir, userID, body.Name)
	if err != nil {
		return writeStorageError(c, err)
	}
	h.Logger.Info("image viewer collection created (MID-20261207-126)", "loc", "MID-20261207-126", "user_id", userID, "collection", col.Name)
	return c.JSON(http.StatusCreated, map[string]any{
		"status":     true,
		"collection": col,
	})
}

func (h *Handler) renameCollection(c echo.Context) error {
	userID, closeRC, ok := h.requireUser(c, "CWB_IMGV_RENAME")
	if !ok {
		return nil
	}
	defer closeRC()

	var body struct {
		NewName string `json:"new_name"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error": "Invalid request body (MID-20261207-144)"})
	}
	homeDir, err := ResolveHomeDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	col, err := RenameCollection(homeDir, userID, c.Param("name"), body.NewName)
	if err != nil {
		return writeStorageError(c, err)
	}
	h.Logger.Info("image viewer collection renamed (MID-20261207-154)", "loc", "MID-20261207-154", "user_id", userID, "from", c.Param("name"), "to", col.Name)
	return c.JSON(http.StatusOK, map[string]any{
		"status":     true,
		"collection": col,
	})
}

func (h *Handler) deleteCollection(c echo.Context) error {
	userID, closeRC, ok := h.requireUser(c, "CWB_IMGV_DEL")
	if !ok {
		return nil
	}
	defer closeRC()

	homeDir, err := ResolveHomeDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	if err := DeleteCollection(homeDir, userID, c.Param("name")); err != nil {
		return writeStorageError(c, err)
	}
	h.Logger.Info("image viewer collection deleted (MID-20261207-175)", "loc", "MID-20261207-175", "user_id", userID, "collection", c.Param("name"))
	return c.JSON(http.StatusOK, map[string]any{"status": true})
}

func (h *Handler) listItems(c echo.Context) error {
	userID, closeRC, ok := h.requireUser(c, "CWB_IMGV_ITEMS")
	if !ok {
		return nil
	}
	defer closeRC()

	homeDir, err := ResolveHomeDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	items, err := ListItems(homeDir, userID, c.Param("name"))
	if err != nil {
		return writeStorageError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"status": true,
		"items":  items,
	})
}

func (h *Handler) analyze(c echo.Context) error {
	userID, closeRC, ok := h.requireUser(c, "CWB_IMGV_ANALYZE")
	if !ok {
		return nil
	}
	defer closeRC()

	collection := c.Param("name")
	homeDir, err := ResolveHomeDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}

	model := strings.TrimSpace(c.FormValue("model"))
	language := strings.TrimSpace(c.FormValue("language"))
	imageURL := strings.TrimSpace(c.FormValue("image_url"))

	allowedModels, err := LoadVisionModels(h.ConfigPath)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	modelAllowed := false
	for _, m := range allowedModels {
		if m == model {
			modelAllowed = true
			break
		}
	}
	if !modelAllowed {
		return c.JSON(http.StatusBadRequest, map[string]any{
			"status": false,
			"error":  "Select a configured vision model (MID-20261207-231)",
		})
	}

	var imageBytes []byte
	var ext, sourceType string
	if fh, fileErr := c.FormFile("image"); fileErr == nil && fh != nil {
		f, openErr := fh.Open()
		if openErr != nil {
			return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error": "Failed to read uploaded image (MID-20261207-240)"})
		}
		defer f.Close()
		data, readErr := io.ReadAll(io.LimitReader(f, MaxImageBytes+1))
		if readErr != nil {
			return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error": "Failed to read uploaded image (MID-20261207-245)"})
		}
		if len(data) == 0 {
			return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error": "Uploaded image is empty (MID-20261207-248)"})
		}
		if len(data) > MaxImageBytes {
			return c.JSON(http.StatusRequestEntityTooLarge, map[string]any{"status": false, "error": "Uploaded image exceeds size limit (MID-20261207-251)"})
		}
		imageBytes = data
		ext = inferExtension(fh.Header.Get("Content-Type"), fh.Filename)
		sourceType = "upload"
	} else if imageURL != "" {
		data, fetchedExt, fetchErr := FetchImageURL(c.Request().Context(), imageURL)
		if fetchErr != nil {
			return c.JSON(http.StatusBadRequest, map[string]any{"status": false, "error": fetchErr.Error()})
		}
		imageBytes = data
		ext = fetchedExt
		sourceType = "url"
	} else {
		return c.JSON(http.StatusBadRequest, map[string]any{
			"status": false,
			"error":  "Upload an image file or provide an image_url (MID-20261207-266)",
		})
	}

	result, err := AnalyzeImage(c.Request().Context(), model, language, userID, imageBytes, h.Logger)
	if err != nil {
		h.Logger.Error("image viewer analysis failed (MID-20261207-273)", "loc", "MID-20261207-273", "model", model, "err", err)
		return c.JSON(http.StatusBadGateway, map[string]any{"status": false, "error": err.Error()})
	}

	rec, err := SaveItem(homeDir, userID, collection, ext, model, language, sourceType, imageURL, imageBytes, result)
	if err != nil {
		return writeStorageError(c, err)
	}
	h.Logger.Info("image viewer item saved (MID-20261207-281)", "loc", "MID-20261207-281", "user_id", userID, "collection", collection, "item_id", rec.ID, "model", model)
	return c.JSON(http.StatusCreated, map[string]any{
		"status": true,
		"item":   rec,
	})
}

func (h *Handler) getItemImage(c echo.Context) error {
	userID, closeRC, ok := h.requireUser(c, "CWB_IMGV_IMG")
	if !ok {
		return nil
	}
	defer closeRC()

	homeDir, err := ResolveHomeDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	imgPath, err := GetItemImagePath(homeDir, userID, c.Param("name"), c.Param("itemId"))
	if err != nil {
		return writeStorageError(c, err)
	}
	return c.File(imgPath)
}

func (h *Handler) deleteItem(c echo.Context) error {
	userID, closeRC, ok := h.requireUser(c, "CWB_IMGV_DELITEM")
	if !ok {
		return nil
	}
	defer closeRC()

	homeDir, err := ResolveHomeDir()
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]any{"status": false, "error": err.Error()})
	}
	if err := DeleteItem(homeDir, userID, c.Param("name"), c.Param("itemId")); err != nil {
		return writeStorageError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]any{"status": true})
}
