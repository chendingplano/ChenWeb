package harnessfrontend

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

// Walled-off sessions (openspec walled-off-sessions). On a Linux server with [walled_sessions]
// enabled, a session in a server workspace runs in a container on a gateway started walled. The
// relay sends the session's folder list with every call for such a workspace, and only then lets
// users who are not administrators in.

// WallHeader carries a walled session's folder list to the gateway, as base64url JSON.
const WallHeader = "X-SemOS-Wall"

// WorkspaceSession is a resolved workspace: the folder a session works in, SemOS's guidance,
// whether it is a server workspace, and its folder list when the session is walled (nil otherwise).
type WorkspaceSession struct {
	Cwd          string
	Instructions string
	Server       bool
	Wall         any
}

type wallKey struct{}

// WithWall makes every gateway call made with the returned context carry the folder list. A nil
// wall leaves the context as it is.
func WithWall(ctx context.Context, wall any) (context.Context, error) {
	if wall == nil {
		return ctx, nil
	}
	encoded, err := json.Marshal(wall)
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, wallKey{}, base64.RawURLEncoding.EncodeToString(encoded)), nil
}

func wallFrom(ctx context.Context) string {
	value, _ := ctx.Value(wallKey{}).(string)
	return value
}

// walledTTL is how long a gateway's walled flag from /health is trusted.
const walledTTL = 30 * time.Second

type walledFlag struct {
	mu      sync.Mutex
	value   bool
	expires time.Time
}

// Walled reports whether the gateway runs sessions walled off, as its /health says. The answer is
// kept for walledTTL; an unreachable gateway counts as not walled.
func (h *Host) Walled(ctx context.Context) bool {
	h.walled.mu.Lock()
	defer h.walled.mu.Unlock()
	if time.Now().Before(h.walled.expires) {
		return h.walled.value
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	value := false
	if response, err := h.Health(probe); err == nil && response.Status == http.StatusOK {
		var health struct {
			Walled bool `json:"walled"`
		}
		value = json.Unmarshal(response.Body, &health) == nil && health.Walled
	}
	h.walled.value, h.walled.expires = value, time.Now().Add(walledTTL)
	return value
}

// StopWalls tells every walled gateway that access to these folders was removed, so it stops each
// container holding one of them, or a folder inside or around one. It returns at once; a gateway
// that cannot be told is logged and the change it follows stands.
func (r *Registry) StopWalls(paths []string, logger ApiTypes.JimoLogger) {
	for _, host := range r.hosts {
		go func(host *Host) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			if !host.Walled(ctx) {
				return
			}
			response, err := host.relay(ctx, http.MethodPost, "/v1/walls/stop", map[string]any{"paths": paths})
			if err != nil || response.Status != http.StatusOK {
				status := 0
				if err == nil {
					status = response.Status
				}
				logger.Error("walled sessions not stopped after an access change", "loc", "MID-20261202-00", "harness", host.Name(),
					"paths", strings.Join(paths, ", "), "status", status, "error", err)
				return
			}
			logger.Info("walled sessions stopped after an access change", "harness", host.Name(), "paths", strings.Join(paths, ", "), "reply", string(response.Body))
		}(host)
	}
}

// WithWalled tells the relay whether walled sessions are switched on in SemOS.
func (h *Handler) WithWalled(on func() bool) *Handler {
	h.walledOn = on
	return h
}

func (h *Handler) walledSessions() bool { return h.walledOn != nil && h.walledOn() }

// gateRefusal is the message a user who is not an administrator gets when an assistant is not
// walled off for them. reasonCode lets the page say it in the user's language; loc names the check
// that refused.
func gateRefusal(c echo.Context, rc ApiTypes.RequestContext, host *Host, reason, reasonCode, loc string) {
	rc.GetLogger().Warn("harness route refused for a user who is not an administrator", "loc", loc, "harness", host.Name(), "reason", reason,
		"user", rc.IsAuthenticated().UserId)
	_ = c.JSON(http.StatusForbidden, map[string]string{"code": "assistant_not_available", "reason": reasonCode, "loc": loc,
		"error": "This assistant is not yet available to you: " + reason + " (" + loc + ")"})
}
