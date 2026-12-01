package harnessfrontend

import (
	"context"
	"net/http"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessaccounts"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/labstack/echo/v4"
)

// What the relay needs from the spending service (openspec assistant-spending-limits). The
// service lives in package harnessspending, which imports this package; the relay therefore
// knows it only through this interface.

// SpendRecord is one finished turn: who ran it, on which account, and what it used.
type SpendRecord struct {
	User, Assistant, Model, SessionID, Status string
	AccountMode, CredentialKind               string // "system" | "own"; "subscription" | "api_key" for an own account
	Input, Output, CacheRead, CacheWrite      int64
	ReportedCostUSD                           float64 // what the assistant said the turn cost; 0 when it did not say
}

// SpendStop is a turn that must not start because a spending limit is reached. Message is shown
// to the user as it is.
type SpendStop struct {
	Code    string
	Message string
}

// SpendGuard checks a turn before it starts and records it when it ends.
type SpendGuard interface {
	// Check returns a stop when a limit that applies to the account mode is reached.
	Check(ctx context.Context, user, accountMode string) (*SpendStop, error)
	// Record stores a finished turn.
	Record(ctx context.Context, record SpendRecord)
}

// WithSpending makes every turn check the user's spending limits before it starts and record its
// cost when it ends.
func (h *Handler) WithSpending(g SpendGuard) *Handler {
	h.spending = g
	return h
}

// spendTurn is what the relay knows about a turn it will record when it ends.
type spendTurn struct {
	user, assistant, mode, kind string
}

// checkSpending refuses a turn whose spending limit is reached, with 429. A failing check never
// blocks a turn: it is logged and the turn goes on. It reports whether the turn may start.
func (h *Handler) checkSpending(c echo.Context, logger ApiTypes.JimoLogger, user, mode string) bool {
	if h.spending == nil || mode == "" {
		return true
	}
	stop, err := h.spending.Check(c.Request().Context(), user, mode)
	if err != nil {
		logger.Error("spending check failed; the turn goes on", "loc", "MID-20261201-60", "error", err.Error())
		return true
	}
	if stop == nil {
		return true
	}
	_ = c.JSON(http.StatusTooManyRequests, map[string]string{"code": stop.Code, "error": stop.Message})
	return false
}

// turnReadLimit is the longest ChenWeb keeps reading one turn's stream after its browser has left.
const turnReadLimit = 4 * time.Hour

// accountMode is the mode of the account a turn runs on; "" when the assistant has no account choice.
func accountMode(a *harnessaccounts.Account) string {
	if a == nil {
		return ""
	}
	return a.Mode
}

// spendTurnOf says what to record when a turn ends; nil when nothing is recorded.
func (h *Handler) spendTurnOf(user, assistant string, a *harnessaccounts.Account) *spendTurn {
	if h.spending == nil || a == nil {
		return nil
	}
	kind := ""
	if a.Mode != harnessaccounts.ModeSystem {
		kind = a.Kind
	}
	return &spendTurn{user: user, assistant: assistant, mode: a.Mode, kind: kind}
}
