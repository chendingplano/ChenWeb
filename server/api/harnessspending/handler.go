package harnessspending

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

// Handler serves a user's own spending and limits, and the administrator's page.
type Handler struct {
	Service *Service
	// Users lists the identities, for names on the administrator page; may be nil.
	Users func(logger ApiTypes.JimoLogger) ([]*ApiTypes.UserInfo, error)
}

// RegisterRoutes adds the user routes (any signed-in user, for themselves only) and the
// administrator routes.
func RegisterRoutes(user, admin *echo.Group, h *Handler) {
	user.GET("", h.mine)
	user.PUT("/own-limits", h.setOwn)
	admin.GET("", h.adminList)
	admin.PUT("/default", h.setDefault)
	admin.PUT("/users/:id", h.setOverride)
}

func fail(c echo.Context, status int, message string) error {
	return c.JSON(status, map[string]string{"error": message})
}

// readOwnLimit reads {"assistant": "...", "five_hour_usd": number|null, "weekly_usd": number|null}.
func readOwnLimit(c echo.Context) (string, Limit, error) {
	var req struct {
		Assistant   string   `json:"assistant"`
		FiveHourUSD *float64 `json:"five_hour_usd"`
		WeeklyUSD   *float64 `json:"weekly_usd"`
	}
	dec := json.NewDecoder(io.LimitReader(c.Request().Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return "", Limit{}, errors.New("send {\"assistant\": string, \"five_hour_usd\": number or null, \"weekly_usd\": number or null} (MID-20261217-47)")
	}
	return strings.TrimSpace(req.Assistant), Limit{FiveHourUSD: req.FiveHourUSD, WeeklyUSD: req.WeeklyUSD}, nil
}

// readLimit reads {"five_hour_usd": number|null, "weekly_usd": number|null}.
func readLimit(c echo.Context) (Limit, error) {
	var l Limit
	dec := json.NewDecoder(io.LimitReader(c.Request().Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return Limit{}, errors.New("send {\"five_hour_usd\": number or null, \"weekly_usd\": number or null} (MID-20261201-43)")
	}
	return l, nil
}

func (h *Handler) mine(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261201-720")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return fail(c, http.StatusUnauthorized, "authentication required (MID-20261201-53)")
	}
	spending, err := h.Service.SpendingOf(c.Request().Context(), user.UserId)
	if err != nil {
		rc.GetLogger().Error("assistant spending read failed", "loc", "MID-20261201-57", "user", user.UserId, "error", err.Error())
		return fail(c, http.StatusInternalServerError, "your spending could not be read (MID-20261201-58)")
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, spending)
}

func (h *Handler) setOwn(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261201-721")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return fail(c, http.StatusUnauthorized, "authentication required (MID-20261201-69)")
	}
	assistant, limit, err := readOwnLimit(c)
	if err != nil {
		return fail(c, http.StatusBadRequest, err.Error())
	}
	if err := h.Service.SetOwnLimit(c.Request().Context(), user.UserId, assistant, limit); err != nil {
		if errors.Is(err, ErrUnknownAssistant) {
			return fail(c, http.StatusBadRequest, err.Error()+" (MID-20261217-92)")
		}
		if errors.Is(err, ErrBadLimit) {
			return fail(c, http.StatusBadRequest, err.Error()+" (MID-20261201-77)")
		}
		rc.GetLogger().Error("own spending limit not saved", "loc", "MID-20261201-79", "user", user.UserId, "assistant", assistant, "error", err.Error())
		return fail(c, http.StatusInternalServerError, "your limits could not be saved (MID-20261201-80)")
	}
	rc.GetLogger().Info("own spending limit set", "user", user.UserId, "assistant", assistant, "five_hour", limit.FiveHourUSD, "weekly", limit.WeeklyUSD)
	return h.mine(c)
}

func (h *Handler) names(logger ApiTypes.JimoLogger) func(string) (string, string) {
	if h.Users == nil {
		return nil
	}
	users, err := h.Users(logger)
	if err != nil {
		logger.Warn("user names unavailable for the spending page", "loc", "MID-20261201-92", "error", err.Error())
		return nil
	}
	byID := make(map[string]*ApiTypes.UserInfo, len(users))
	for _, u := range users {
		byID[u.UserId] = u
	}
	return func(id string) (string, string) {
		u := byID[id]
		if u == nil {
			return "", ""
		}
		name := strings.TrimSpace(u.FirstName + " " + u.LastName)
		if name == "" {
			name = u.UserName
		}
		return name, u.Email
	}
}

func (h *Handler) adminList(c echo.Context) error {
	rc, ok := harnessfrontend.AdminOnly(c, "20261201-722")
	if !ok {
		return nil
	}
	defer rc.Close()
	view, err := h.Service.Admin(c.Request().Context(), h.names(rc.GetLogger()))
	if err != nil {
		rc.GetLogger().Error("assistant spending page failed", "loc", "MID-20261201-20", "error", err.Error())
		return fail(c, http.StatusInternalServerError, "the spending list could not be read (MID-20261201-21)")
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, view)
}

func (h *Handler) adminWrite(c echo.Context, loc string, save func(admin string, l Limit) error, what string, target string) error {
	rc, ok := harnessfrontend.AdminOnly(c, loc)
	if !ok {
		return nil
	}
	defer rc.Close()
	limit, err := readLimit(c)
	if err != nil {
		return fail(c, http.StatusBadRequest, err.Error())
	}
	admin := rc.IsAuthenticated().UserId
	if err := save(admin, limit); err != nil {
		if errors.Is(err, ErrBadLimit) {
			return fail(c, http.StatusBadRequest, err.Error()+" (MID-20261201-40)")
		}
		rc.GetLogger().Error("spending limit not saved", "loc", "MID-20261201-42", "admin", admin, "what", what, "target", target, "error", err.Error())
		return fail(c, http.StatusInternalServerError, "the limit could not be saved (MID-20261201-43)")
	}
	rc.GetLogger().Info("spending limit changed", "admin", admin, "what", what, "target", target, "five_hour", limit.FiveHourUSD, "weekly", limit.WeeklyUSD)
	return h.adminList(c)
}

func (h *Handler) setDefault(c echo.Context) error {
	return h.adminWrite(c, "20261201-723", func(admin string, l Limit) error {
		return h.Service.SetDefault(c.Request().Context(), l, admin)
	}, "default", "")
}

func (h *Handler) setOverride(c echo.Context) error {
	id := strings.TrimSpace(c.Param("id"))
	if id == "" || len(id) > 128 {
		return fail(c, http.StatusBadRequest, "name the user (MID-20261201-58)")
	}
	return h.adminWrite(c, "20261201-724", func(admin string, l Limit) error {
		return h.Service.SetSharedOverride(c.Request().Context(), id, l, admin)
	}, "override", id)
}
