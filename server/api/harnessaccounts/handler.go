package harnessaccounts

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// Handler serves a user's own account settings. Any signed-in user may use it, for their own
// settings only: the user is always the caller.
type Handler struct{ Service *Service }

func NewHandler(s *Service) *Handler { return &Handler{Service: s} }

func RegisterRoutes(group *echo.Group, h *Handler) {
	group.GET("", h.List)
	group.PUT("/:assistant/mode", h.SetMode)
	group.PUT("/:assistant/credentials/:kind", h.SetCredential)
	group.DELETE("/:assistant/credentials/:kind", h.DeleteCredential)
}

func fail(c echo.Context, status int, message string) error {
	return c.JSON(status, map[string]string{"error": message})
}

func (h *Handler) problem(c echo.Context, err error, loc string) error {
	switch {
	case errors.Is(err, ErrUnknownAssistant):
		return fail(c, http.StatusNotFound, err.Error()+" (MID-20261201-32)")
	case errors.Is(err, ErrBadMode), errors.Is(err, ErrBadKind), errors.Is(err, ErrBadValue):
		return fail(c, http.StatusBadRequest, err.Error()+" (MID-20261201-34)")
	case errors.Is(err, ErrNoKey):
		return fail(c, http.StatusServiceUnavailable, err.Error()+" (MID-20261201-36)")
	}
	return fail(c, http.StatusInternalServerError, "the account settings could not be saved (MID-20261201-38)")
}

func (h *Handler) List(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261201-231")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return fail(c, http.StatusUnauthorized, "authentication required (MID-20261201-46)")
	}
	views, err := h.Service.List(c.Request().Context(), user.UserId)
	if err != nil {
		rc.GetLogger().Error("assistant accounts list failed", "loc", "MID-20261201-50", "error", err)
		return fail(c, http.StatusInternalServerError, "the account settings could not be read (MID-20261201-51)")
	}
	return c.JSON(http.StatusOK, map[string]any{"accounts": views, "can_store": len(h.Service.Key) > 0})
}

func (h *Handler) SetMode(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261201-238")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return fail(c, http.StatusUnauthorized, "authentication required (MID-20261201-61)")
	}
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4096)).Decode(&body); err != nil {
		return fail(c, http.StatusBadRequest, "the request body is not valid JSON (MID-20261201-67)")
	}
	if err := h.Service.SetMode(c.Request().Context(), user.UserId, c.Param("assistant"), body.Mode); err != nil {
		return h.problem(c, err, "MID-20261201-70")
	}
	rc.GetLogger().Info("assistant account mode set", "assistant", c.Param("assistant"), "mode", body.Mode)
	return c.JSON(http.StatusOK, map[string]string{"mode": body.Mode})
}

func (h *Handler) SetCredential(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261201-247")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return fail(c, http.StatusUnauthorized, "authentication required (MID-20261201-81)")
	}
	var body struct {
		Value string `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 16*1024)).Decode(&body); err != nil {
		return fail(c, http.StatusBadRequest, "the request body is not valid JSON (MID-20261201-87)")
	}
	if err := h.Service.SetCredential(c.Request().Context(), user.UserId, c.Param("assistant"), c.Param("kind"), body.Value); err != nil {
		return h.problem(c, err, "MID-20261201-90")
	}
	// The value is never logged.
	rc.GetLogger().Info("assistant credential set", "assistant", c.Param("assistant"), "kind", c.Param("kind"))
	return c.NoContent(http.StatusNoContent)
}

func (h *Handler) DeleteCredential(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261201-256")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return fail(c, http.StatusUnauthorized, "authentication required (MID-20261201-02)")
	}
	if !h.Service.Has(c.Param("assistant")) {
		return h.problem(c, ErrUnknownAssistant, "MID-20261201-05")
	}
	if _, err := h.Service.Store.DeleteCredential(c.Request().Context(), user.UserId, c.Param("assistant"), c.Param("kind")); err != nil {
		return fail(c, http.StatusInternalServerError, "the credential could not be removed (MID-20261201-08)")
	}
	rc.GetLogger().Info("assistant credential removed", "assistant", c.Param("assistant"), "kind", c.Param("kind"))
	return c.NoContent(http.StatusNoContent)
}
