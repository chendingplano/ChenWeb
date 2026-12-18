package harnessfrontend

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/harnessaccounts"
	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/EchoFactory"
	"github.com/labstack/echo/v4"
)

var (
	sessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	modelPattern     = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]{1,128}$`)
	permissionModes  = []string{"default", "acceptEdits", "plan", "auto"}
	// eventTypes are the protocol-v1 turn events relayed to the browser.
	eventTypes = []string{"session", "text", "tool_use", "tool_result", "permission_request", "page_action", "status", "result", "error"}
)

// maxEventBytes bounds one event line; a tool_use can carry a whole file.
const maxEventBytes = 16 << 20

type Handler struct {
	registry   *Registry
	turnEnd    func(harness, sessionID, model string, ws WorkspaceSession)
	workspaces WorkspaceResolver
	tracker    TurnTracker
	accounts   *harnessaccounts.Service
	spending   SpendGuard
	walledOn         func() bool
	prodOn           func() bool
	pictureHarnesses func() []string
}

// WithProduction tells the handler whether this server is a production deployment.
// Production systems automatically reject any vibe-coding / code-modification attempt.
func (h *Handler) WithProduction(fn func() bool) *Handler {
	h.prodOn = fn
	return h
}

func (h *Handler) productionMode() bool {
	return h.prodOn != nil && h.prodOn()
}

// WithPictureHarnesses supplies the configured list of harnesses that accept
// a picture attachment with a turn.
func (h *Handler) WithPictureHarnesses(fn func() []string) *Handler {
	h.pictureHarnesses = fn
	return h
}

func (h *Handler) harnessesTakingPictures() []string {
	if h.pictureHarnesses == nil {
		return []string{"claude-code"}
	}
	return h.pictureHarnesses()
}

// WithAccounts makes every turn run on the account its user chose for the assistant, or refuses
// the turn when that account is missing (openspec assistant-accounts).
func (h *Handler) WithAccounts(s *harnessaccounts.Service) *Handler {
	h.accounts = s
	return h
}

// turnAccount resolves the account for a turn; nil means the assistant has no account choice.
// On a refusal it has written the response.
func (h *Handler) turnAccount(c echo.Context, rc ApiTypes.RequestContext, assistant string) (*harnessaccounts.Account, bool) {
	if h.accounts == nil {
		return nil, true
	}
	account, err := h.accounts.Resolve(c.Request().Context(), rc.IsAuthenticated().UserId, assistant)
	if err == nil {
		return account, true
	}
	status := http.StatusInternalServerError
	body := map[string]string{"error": "the account for this turn could not be found (MID-20261201-62)"}
	var refusal *harnessaccounts.Refusal
	if errors.As(err, &refusal) {
		status, body = refusal.HTTPStatus(), map[string]string{"code": refusal.Code, "error": refusal.Message}
	}
	rc.GetLogger().Warn("harness turn refused: no usable account", "loc", "MID-20261201-67", "harness", assistant, "status", status, "error", err.Error())
	_ = c.JSON(status, body)
	return nil, false
}

// WorkspaceResolver turns a workspace ID into the folder a session works in, SemOS's guidance for
// it and, for a walled session, its folder list, after checking that the workspace is the user's
// (openspec chat-workspaces, walled-off-sessions). A refusal is an error that marshals to JSON and
// has an HTTPStatus method.
type WorkspaceResolver interface {
	ResolveWorkspace(ctx context.Context, user *ApiTypes.UserInfo, workspaceID int64) (WorkspaceSession, error)
}

// WithWorkspaces lets the browser name a workspace with workspace_id on every call.
func (h *Handler) WithWorkspaces(r WorkspaceResolver) *Handler {
	h.workspaces = r
	if t, ok := r.(TurnTracker); ok {
		h.tracker = t
	}
	return h
}

// workspaceFolder resolves a workspace ID; 0 keeps the gateway's default folder. A user who is not
// an administrator must name one of their server workspaces (openspec walled-off-sessions). On a
// refusal it has written the response.
func (h *Handler) workspaceFolder(c echo.Context, rc ApiTypes.RequestContext, host *Host, id int64, vibeCoding bool) (WorkspaceSession, bool) {
	admin := isAdmin(rc.IsAuthenticated())
	if vibeCoding {
		if h.productionMode() {
			gateRefusal(c, rc, host, "code modification is disabled on production systems", "production_code_modify_rejected", "MID-20261217-09")
			return WorkspaceSession{}, false
		}
		if !admin {
			gateRefusal(c, rc, host, "you are not authorized to modify code", "code_modify_unauthorized", "MID-20261217-13")
			return WorkspaceSession{}, false
		}
		return WorkspaceSession{}, true
	}
	if id == 0 || h.workspaces == nil {
		if !admin {
			gateRefusal(c, rc, host, "choose one of your workspaces under Work in", "workspace_needed", "MID-20261202-96")
			return WorkspaceSession{}, false
		}
		return WorkspaceSession{}, true
	}
	session, err := h.workspaces.ResolveWorkspace(c.Request().Context(), rc.IsAuthenticated(), id)
	if err != nil {
		status := http.StatusBadRequest
		if withStatus, ok := err.(interface{ HTTPStatus() int }); ok {
			status = withStatus.HTTPStatus()
		}
		rc.GetLogger().Warn("harness workspace refused", "workspace_id", id, "status", status, "error", err.Error())
		_ = c.JSON(status, err)
		return WorkspaceSession{}, false
	}
	if !admin && (!session.Server || session.Wall == nil) {
		gateRefusal(c, rc, host, "a host workspace is for its administrator only", "host_workspace", "MID-20261202-12")
		return WorkspaceSession{}, false
	}
	return session, true
}

// inWorkspace is the context for the gateway calls of a session: it carries the folder list of a
// walled session. On a failure it has written the response.
func inWorkspace(c echo.Context, rc ApiTypes.RequestContext, ctx context.Context, session WorkspaceSession) (context.Context, bool) {
	ctx, err := WithWall(ctx, session.Wall)
	if err != nil {
		rc.GetLogger().Error("walled session folder list not encoded", "loc", "MID-20261202-23", "error", err)
		_ = c.JSON(http.StatusInternalServerError, map[string]string{"error": "the session's folder list could not be prepared (MID-20261202-24)"})
		return nil, false
	}
	return ctx, true
}

// queryWorkspace resolves the workspace_id query parameter and returns the session's folder with
// the context for its gateway calls. On a refusal it has written the response.
func (h *Handler) queryWorkspace(c echo.Context, rc ApiTypes.RequestContext, host *Host) (string, context.Context, bool) {
	session, ctx, ok := h.queryWorkspaceSession(c, rc, host)
	return session.Cwd, ctx, ok
}

// queryWorkspaceSession is queryWorkspace with the whole resolved workspace.
func (h *Handler) queryWorkspaceSession(c echo.Context, rc ApiTypes.RequestContext, host *Host) (WorkspaceSession, context.Context, bool) {
	raw := c.QueryParam("workspace_id")
	id := int64(0)
	if raw != "" {
		var err error
		id, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || id <= 0 {
			rc.GetLogger().Warn("harness request rejected", "loc", "MID-20261130-45", "reason", "workspace_id is not a number", "workspace_id", raw)
			_ = c.JSON(http.StatusBadRequest, map[string]string{"error": "workspace_id must be a workspace number (MID-20261130-46)"})
			return WorkspaceSession{}, nil, false
		}
	}
	session, ok := h.workspaceFolder(c, rc, host, id, false)
	if !ok {
		return WorkspaceSession{}, nil, false
	}
	ctx, ok := inWorkspace(c, rc, c.Request().Context(), session)
	return session, ctx, ok
}

func NewHandler(registry *Registry) *Handler { return &Handler{registry: registry} }

// WithTurnEnd sets a function called after each turn stream ends, however it
// ends, with the harness, the session ID and the model the turn ran on. It must
// not block: the session index uses it to bring the finished session up to date.
func (h *Handler) WithTurnEnd(fn func(harness, sessionID, model string, ws WorkspaceSession)) *Handler {
	h.turnEnd = fn
	return h
}

// RegisterRoutes adds the front-end routes. They are admin-only, since a harness such as Claude
// Code has shell and file access as the server's OS user, unless sessions are walled off (see
// host).
func RegisterRoutes(group *echo.Group, h *Handler) {
	group.GET("", h.ListHarnesses)
	group.GET("/:harness/models", h.Models)
	group.GET("/:harness/skills", h.Skills)
	group.GET("/:harness/usage", h.Usage)
	group.POST("/:harness/account/login", h.StartLogin)
	group.GET("/:harness/account/login", h.LoginState)
	group.POST("/:harness/account/login/code", h.SubmitLoginCode)
	group.GET("/:harness/sessions", h.ListSessions)
	group.GET("/:harness/sessions/:sessionId/messages", h.SessionMessages)
	group.POST("/:harness/turns", h.Turn)
	group.GET("/:harness/sessions/:sessionId/events", h.Events)
	group.POST("/:harness/sessions/:sessionId/interrupt", h.Interrupt)
	group.POST("/:harness/sessions/:sessionId/permissions/:requestId", h.Decide)
	group.POST("/:harness/sessions/:sessionId/page-actions/:requestId", h.AnswerPageAction)
}

// AdminOnly authorizes an administrator for routes that sit beside the harness
// front-end routes (they expose the same conversations). On failure it has
// already written the response.
func AdminOnly(c echo.Context, loc string) (ApiTypes.RequestContext, bool) {
	return adminOnly(c, loc)
}

func isAdmin(user *ApiTypes.UserInfo) bool {
	admin := user.Admin || user.IsOwner
	for _, role := range user.Roles {
		role = strings.ToLower(strings.TrimSpace(role))
		admin = admin || role == "admin" || role == "root"
	}
	return admin
}

func adminOnly(c echo.Context, loc string) (ApiTypes.RequestContext, bool) {
	rc := EchoFactory.NewFromEcho(c, loc)
	user := rc.IsAuthenticated()
	if user == nil {
		_ = c.JSON(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		rc.Close()
		return rc, false
	}
	if !isAdmin(user) {
		_ = c.JSON(http.StatusForbidden, map[string]string{"error": "admin access required"})
		rc.Close()
		return rc, false
	}
	return rc, true
}

// adminHost authorizes an administrator and resolves the :harness parameter. On failure it has
// already written the response.
func (h *Handler) adminHost(c echo.Context, loc string) (ApiTypes.RequestContext, *Host, bool) {
	rc, ok := adminOnly(c, loc)
	if !ok {
		return nil, nil, false
	}
	host, found := h.registry.Get(c.Param("harness"))
	if !found {
		_ = c.JSON(http.StatusNotFound, map[string]string{"error": "harness not configured"})
		rc.Close()
		return nil, nil, false
	}
	return rc, host, true
}

// host authorizes the caller and resolves the :harness parameter. An administrator may use every
// route. Another user passes only when walled sessions are on in SemOS and the harness's gateway
// runs walled (openspec walled-off-sessions); a route that works in a folder then also needs one of
// the user's server workspaces (workspaceFolder). On failure it has already written the response.
func (h *Handler) host(c echo.Context, loc string) (ApiTypes.RequestContext, *Host, bool) {
	rc := EchoFactory.NewFromEcho(c, loc)
	user := rc.IsAuthenticated()
	if user == nil {
		_ = c.JSON(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		rc.Close()
		return nil, nil, false
	}
	admin := isAdmin(user)
	if !admin && !h.walledSessions() {
		_ = c.JSON(http.StatusForbidden, map[string]string{"error": "admin access required"})
		rc.Close()
		return nil, nil, false
	}
	host, found := h.registry.Get(c.Param("harness"))
	if !found {
		_ = c.JSON(http.StatusNotFound, map[string]string{"error": "harness not configured"})
		rc.Close()
		return nil, nil, false
	}
	if !admin && !host.Walled(c.Request().Context()) {
		gateRefusal(c, rc, host, "its sessions are not walled off on this server yet", "gateway_not_walled", "MID-20261202-60")
		rc.Close()
		return nil, nil, false
	}
	// Partition Gemini routes, including
	// session history and reconnects, by authenticated user and credential.
	if host.Name() == "gemini" {
		scoped := *host
		scoped.baseURL += fmt.Sprintf("/%x", sha256.Sum256([]byte(user.UserId)))
		if !strings.Contains(c.Path(), "/account/login") {
			account, ok := h.turnAccount(c, rc, host.Name())
			if !ok || account == nil {
				rc.Close()
				return nil, nil, false
			}
			scoped.baseURL += "/" + account.Fingerprint()
			scoped.account = account
		}
		host = &scoped
	}
	return rc, host, true
}

// ListHarnesses names the configured harnesses; a user who is not an administrator sees only those
// whose sessions are walled off, and only when walled sessions are on.
func (h *Handler) ListHarnesses(c echo.Context) error {
	rc := EchoFactory.NewFromEcho(c, "20261020-611")
	defer rc.Close()
	user := rc.IsAuthenticated()
	if user == nil {
		return c.JSON(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
	}
	prod := h.productionMode()
	if isAdmin(user) {
		return c.JSON(http.StatusOK, map[string]any{
			"harnesses":              h.registry.Names(),
			"is_production":          prod,
			"is_admin":               true,
			"can_vibe_code":          !prod,
			"harness_takes_pictures": h.harnessesTakingPictures(),
		})
	}
	if !h.walledSessions() {
		return c.JSON(http.StatusForbidden, map[string]string{"error": "admin access required"})
	}
	names := []string{}
	for _, name := range h.registry.Names() {
		if host, _ := h.registry.Get(name); host.Walled(c.Request().Context()) {
			names = append(names, name)
		}
	}
	return c.JSON(http.StatusOK, map[string]any{
		"harnesses":              names,
		"is_production":          prod,
		"is_admin":               false,
		"can_vibe_code":          false,
		"harness_takes_pictures": h.harnessesTakingPictures(),
	})
}

func pageParams(c echo.Context, defaultLimit int) (int, int) {
	limit, err := strconv.Atoi(c.QueryParam("limit"))
	if err != nil || limit <= 0 {
		limit = defaultLimit
	}
	offset, err := strconv.Atoi(c.QueryParam("offset"))
	if err != nil || offset < 0 {
		offset = 0
	}
	return limit, offset
}

func (h *Handler) passThrough(c echo.Context, rc ApiTypes.RequestContext, host *Host, action string, response Response, err error) error {
	if err != nil {
		rc.GetLogger().Error("harness gateway request failed", "harness", host.Name(), "action", action, "error", err)
		return c.JSON(http.StatusBadGateway, map[string]string{"error": "harness unavailable"})
	}
	return c.JSONBlob(response.Status, response.Body)
}

// Models relays the harness's own model list. Each harness decides which
// models it offers: Claude Code lists Anthropic models for the signed-in
// account.
func (h *Handler) Models(c echo.Context) error {
	rc, host, ok := h.host(c, "20261020-618")
	if !ok {
		return nil
	}
	defer rc.Close()
	if host.account != nil {
		response, err := host.AccountCall(c.Request().Context(), "/v1/models", host.account)
		return h.passThrough(c, rc, host, "models", response, err)
	}
	response, err := host.Models(c.Request().Context())
	return h.passThrough(c, rc, host, "models", response, err)
}

// Skills lists the skills of the gateway's default folder; administrators only.
func (h *Handler) Skills(c echo.Context) error {
	rc, host, ok := h.adminHost(c, "20261125-472")
	if !ok {
		return nil
	}
	defer rc.Close()
	response, err := host.Skills(c.Request().Context())
	return h.passThrough(c, rc, host, "skills", response, err)
}

// Usage shows how much of the caller's own subscription is used, as the assistant reports it.
// Only a subscription has plan limits; for an API key, and for an assistant with no account
// choice, the answer is that no meter applies and the gateway is not asked.
func (h *Handler) Usage(c echo.Context) error {
	rc, host, ok := h.host(c, "20261201-471")
	if !ok {
		return nil
	}
	defer rc.Close()
	account := host.account
	if account == nil {
		account, ok = h.turnAccount(c, rc, host.Name())
	}
	if !ok {
		return nil
	}
	if account == nil || account.Kind != harnessaccounts.KindSubscription {
		return c.JSON(http.StatusOK, map[string]any{"available": false, "windows": []any{}, "reason": "no_plan_limits"})
	}
	response, err := host.Usage(c.Request().Context(), account)
	return h.passThrough(c, rc, host, "usage", response, err)
}

// StartLogin starts the assistant's own sign-in for the caller's subscription (Codex: a web
// address and a one-time code). The caller's account for the assistant must be their own.
func (h *Handler) StartLogin(c echo.Context) error {
	return h.login(c, "/v1/login/start", "20261201-512")
}

// LoginState says how far the caller's sign-in got.
func (h *Handler) LoginState(c echo.Context) error {
	return h.login(c, "/v1/login/state", "20261201-513")
}

// SubmitLoginCode passes the code the user got at the sign-in address to the waiting sign-in
// (Claude Code: `claude auth login` asks for it).
func (h *Handler) SubmitLoginCode(c echo.Context) error {
	return h.login(c, "/v1/login/code", "20261201-514")
}

func (h *Handler) login(c echo.Context, path, loc string) error {
	rc, host, ok := h.host(c, loc)
	if !ok {
		return nil
	}
	defer rc.Close()
	if h.accounts == nil || !h.accounts.Has(host.Name()) {
		return c.JSON(http.StatusNotFound, map[string]string{"error": "this assistant has no sign-in of its own (MID-20261201-79)"})
	}
	account, err := h.accounts.EnsureSignInKey(c.Request().Context(), rc.IsAuthenticated().UserId, host.Name())
	if err != nil {
		status, message := http.StatusInternalServerError, "the sign-in could not be prepared (MID-20261201-83)"
		if errors.Is(err, harnessaccounts.ErrNoKey) {
			status, message = http.StatusServiceUnavailable, err.Error()+" (MID-20261201-85)"
		}
		rc.GetLogger().Error("assistant sign-in not prepared", "loc", "MID-20261201-87", "harness", host.Name(), "error", err.Error())
		return c.JSON(status, map[string]string{"error": message})
	}
	extra := map[string]any{}
	if path == "/v1/login/code" {
		var body struct {
			Code string `json:"code"`
		}
		if err := json.NewDecoder(io.LimitReader(c.Request().Body, 8192)).Decode(&body); err != nil || strings.TrimSpace(body.Code) == "" {
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "send the code from the sign-in page as {\"code\": \"...\"} (MID-20261201-96)"})
		}
		extra["code"] = strings.TrimSpace(body.Code)
	}
	rc.GetLogger().Info("assistant sign-in call", "harness", host.Name(), "path", path)
	response, err := host.AccountCallWith(c.Request().Context(), path, account, extra)
	return h.passThrough(c, rc, host, "login", response, err)
}

func (h *Handler) ListSessions(c echo.Context) error {
	rc, host, ok := h.host(c, "20261020-612")
	if !ok {
		return nil
	}
	defer rc.Close()
	cwd, ctx, ok := h.queryWorkspace(c, rc, host)
	if !ok {
		return nil
	}
	limit, offset := pageParams(c, 50)
	response, err := host.ListSessionsIn(ctx, cwd, limit, offset)
	return h.passThrough(c, rc, host, "list_sessions", response, err)
}

func (h *Handler) SessionMessages(c echo.Context) error {
	rc, host, ok := h.host(c, "20261020-613")
	if !ok {
		return nil
	}
	defer rc.Close()
	sessionID := c.Param("sessionId")
	if !sessionIDPattern.MatchString(sessionID) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid session id"})
	}
	cwd, ctx, ok := h.queryWorkspace(c, rc, host)
	if !ok {
		return nil
	}
	limit, offset := pageParams(c, 200)
	response, err := host.SessionMessagesIn(ctx, cwd, sessionID, limit, offset)
	return h.passThrough(c, rc, host, "session_messages", response, err)
}

func (h *Handler) Interrupt(c echo.Context) error {
	rc, host, ok := h.host(c, "20261020-614")
	if !ok {
		return nil
	}
	defer rc.Close()
	sessionID := c.Param("sessionId")
	if !sessionIDPattern.MatchString(sessionID) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid session id"})
	}
	cwd, ctx, ok := h.queryWorkspace(c, rc, host)
	if !ok {
		return nil
	}
	rc.GetLogger().Info("harness turn interrupt requested", "harness", host.Name(), "session_id", sessionID)
	response, err := host.Interrupt(ctx, cwd, sessionID)
	return h.passThrough(c, rc, host, "interrupt", response, err)
}

func (h *Handler) Decide(c echo.Context) error {
	rc, host, ok := h.host(c, "20261020-615")
	if !ok {
		return nil
	}
	defer rc.Close()
	sessionID, requestID := c.Param("sessionId"), c.Param("requestId")
	if !sessionIDPattern.MatchString(sessionID) || !requestIDPattern.MatchString(requestID) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid permission request"})
	}
	var body struct {
		Behavior     string          `json:"behavior"`
		UpdatedInput json.RawMessage `json:"updated_input"`
		Message      string          `json:"message"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 64*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || (body.Behavior != "allow" && body.Behavior != "deny") || len(body.Message) > 2000 {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid permission decision"})
	}
	if len(body.UpdatedInput) > 0 && !json.Valid(body.UpdatedInput) {
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid permission decision"})
	}
	rc.GetLogger().Info("harness permission decided", "harness", host.Name(), "session_id", sessionID, "request_id", requestID, "behavior", body.Behavior)
	cwd, ctx, ok := h.queryWorkspace(c, rc, host)
	if !ok {
		return nil
	}
	response, err := host.Decide(ctx, cwd, sessionID, requestID, Decision{Behavior: body.Behavior, UpdatedInput: body.UpdatedInput, Message: body.Message})
	return h.passThrough(c, rc, host, "decide", response, err)
}

// AnswerPageAction passes the browser's answer to a page action back to the
// gateway, where the agent's tool call is waiting (openspec send-page-and-page-actions).
func (h *Handler) AnswerPageAction(c echo.Context) error {
	rc, host, ok := h.host(c, "20261216-617")
	if !ok {
		return nil
	}
	defer rc.Close()
	logger := rc.GetLogger()
	sessionID, requestID := c.Param("sessionId"), c.Param("requestId")
	if !sessionIDPattern.MatchString(sessionID) || !requestIDPattern.MatchString(requestID) {
		logger.Warn("page action answer has a bad session or request id", "loc", "MID-20261216-04", "session_id", sessionID, "request_id", requestID)
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid page action request (MID-20261216-04)"})
	}
	var body struct {
		OK      *bool  `json:"ok"`
		Message string `json:"message"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || body.OK == nil || len(body.Message) > 2000 {
		logger.Warn("page action answer is not { ok, message }", "loc", "MID-20261216-14", "session_id", sessionID, "request_id", requestID, "error", err)
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid page action answer: expected { ok, message } (MID-20261216-14)"})
	}
	logger.Info("page action answered", "loc", "MID-20261216-16", "harness", host.Name(), "session_id", sessionID, "request_id", requestID, "ok", *body.OK)
	cwd, ctx, ok := h.queryWorkspace(c, rc, host)
	if !ok {
		return nil
	}
	response, err := host.AnswerPageAction(ctx, cwd, sessionID, requestID, PageActionAnswer{OK: *body.OK, Message: body.Message})
	return h.passThrough(c, rc, host, "page action", response, err)
}

// Turn sends one message and relays the harness's events as SSE. When the
// browser disconnects, the gateway request is cancelled and the harness
// interrupts the turn.
func (h *Handler) Turn(c echo.Context) error {
	rc, host, ok := h.host(c, "20261020-616")
	if !ok {
		return nil
	}
	defer rc.Close()
	logger := rc.GetLogger()
	var body struct {
		SessionID      string `json:"session_id"`
		Message        string `json:"message"`
		PermissionMode string `json:"permission_mode"`
		Model          string `json:"model"`
		WorkspaceID    int64  `json:"workspace_id"`
		VibeCoding     bool   `json:"vibe_coding"`
		Image          *struct {
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		} `json:"image"`
	}
	// Room for one picture (MaxTurnImageBase64) plus the message.
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, MaxTurnImageBase64+512*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		return rejectTurn(c, logger, "MID-20261128-10", "request body is not valid JSON or has an unknown field", "error", err)
	}
	if strings.TrimSpace(body.Message) == "" || len(body.Message) > 100_000 {
		return rejectTurn(c, logger, "MID-20261128-13", "message is empty or longer than 100000 characters", "message_length", len(body.Message))
	}
	if body.SessionID != "" && !sessionIDPattern.MatchString(body.SessionID) {
		return rejectTurn(c, logger, "MID-20261128-16", "session_id is not a UUID", "session_id", body.SessionID)
	}
	if body.PermissionMode != "" && !slices.Contains(permissionModes, body.PermissionMode) {
		return rejectTurn(c, logger, "MID-20261128-19", "permission_mode is not an allowed mode", "permission_mode", body.PermissionMode)
	}
	if body.Model != "" && !modelPattern.MatchString(body.Model) {
		return rejectTurn(c, logger, "MID-20261128-22", "model contains characters that are not allowed", "model", body.Model)
	}
	var image *TurnImage
	if body.Image != nil {
		if body.Image.MediaType != "image/jpeg" && body.Image.MediaType != "image/png" {
			return rejectTurn(c, logger, "MID-20261216-67", "image media_type is not image/jpeg or image/png", "media_type", body.Image.MediaType)
		}
		if body.Image.Data == "" || len(body.Image.Data) > MaxTurnImageBase64 {
			return rejectTurn(c, logger, "MID-20261216-70", "image data is empty or larger than 3 MB", "data_length", len(body.Image.Data))
		}
		if _, err := base64.StdEncoding.DecodeString(body.Image.Data); err != nil {
			return rejectTurn(c, logger, "MID-20261216-73", "image data is not base64", "error", err)
		}
		image = &TurnImage{MediaType: body.Image.MediaType, Data: body.Image.Data}
		logger.Info("harness turn carries a picture", "loc", "MID-20261216-76", "harness", host.Name(), "media_type", image.MediaType, "data_length", len(image.Data))
	}
	session, ok := h.workspaceFolder(c, rc, host, body.WorkspaceID, body.VibeCoding)
	if !ok {
		return nil
	}
	account := host.account
	if account == nil {
		account, ok = h.turnAccount(c, rc, host.Name())
	}
	if !ok {
		return nil
	}
	if !h.checkSpending(c, logger, rc.IsAuthenticated().UserId, host.Name(), account) {
		return nil
	}
	// The gateway's stream outlives a browser that leaves: ChenWeb keeps reading it to the end so that
	// the finished turn is recorded (openspec assistant-spending-limits). A turn nobody can stop is
	// not left running forever: the stream is cut after turnReadLimit.
	ctx, cancelTurn := context.WithTimeout(context.WithoutCancel(c.Request().Context()), turnReadLimit)
	defer cancelTurn()
	ctx, ok = inWorkspace(c, rc, ctx, session)
	if !ok {
		return nil
	}
	stream, refused, err := host.Turn(ctx, TurnRequest{SessionID: body.SessionID, Message: body.Message, PermissionMode: body.PermissionMode,
		Model: body.Model, Cwd: session.Cwd, Instructions: session.Instructions, Account: account, Image: image})
	if err != nil {
		logger.Error("harness turn start failed", "harness", host.Name(), "session_id", body.SessionID, "error", err)
		return c.JSON(http.StatusBadGateway, map[string]string{"error": "harness unavailable"})
	}
	if stream == nil {
		return c.JSONBlob(refused.Status, refused.Body)
	}
	defer stream.Close()
	logger.Info("harness turn started", "harness", host.Name(), "session_id", body.SessionID, "model", body.Model, "workspace_id", body.WorkspaceID)
	var track TrackedTurn = noTurn{}
	if h.tracker != nil {
		track = h.tracker.StartTurn(ctx, rc.IsAuthenticated(), host.Name(), session.Cwd)
		track.SetSession(body.SessionID)
	}
	defer track.End()
	return h.relay(c, logger, host, stream, body.SessionID, 0, h.spendTurnOf(rc.IsAuthenticated().UserId, host.Name(), account), session, track)
}

// Events follows the current or last turn of a session again, after the event
// with the SSE id "after" (-1 for all). A browser whose stream broke, because
// ChenWeb restarted or the connection dropped, attaches here; the turn itself
// kept running on the gateway.
func (h *Handler) Events(c echo.Context) error {
	rc, host, ok := h.host(c, "20261128-701")
	if !ok {
		return nil
	}
	defer rc.Close()
	logger := rc.GetLogger()
	sessionID := c.Param("sessionId")
	if !sessionIDPattern.MatchString(sessionID) {
		logger.Warn("harness events request rejected", "loc", "MID-20261128-77", "reason", "session id is not a UUID", "session_id", sessionID)
		return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid session id (MID-20261128-78)"})
	}
	after := -1
	if raw := c.QueryParam("after"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < -1 {
			logger.Warn("harness events request rejected", "loc", "MID-20261128-84", "reason", "after is not an event number", "after", raw)
			return c.JSON(http.StatusBadRequest, map[string]string{"error": "after must be an event number or -1 (MID-20261128-85)"})
		}
		after = n
	}
	session, ctx, ok := h.queryWorkspaceSession(c, rc, host)
	if !ok {
		return nil
	}
	stream, refused, err := host.Events(ctx, session.Cwd, sessionID, after)
	if err != nil {
		logger.Error("harness events start failed", "loc", "MID-20261128-95", "harness", host.Name(), "session_id", sessionID, "error", err)
		return c.JSON(http.StatusBadGateway, map[string]string{"error": "harness unavailable (MID-20261128-96)"})
	}
	if stream == nil {
		return c.JSONBlob(refused.Status, refused.Body)
	}
	defer stream.Close()
	logger.Info("harness turn re-attached", "harness", host.Name(), "session_id", sessionID, "after", after)
	// A re-attached stream shows a turn the Turn request is still reading and tracking.
	return h.relay(c, logger, host, stream, sessionID, after+1, nil, session, noTurn{})
}

// relay writes a gateway's NDJSON events to the browser as SSE. Each event
// carries its number in the turn as the SSE id (first is the number of the
// first line), so a browser that loses the stream can attach again after the
// last id it saw. Events of types this version does not know are skipped but
// still counted.
func (h *Handler) relay(c echo.Context, logger ApiTypes.JimoLogger, host *Host, stream io.Reader, sessionID string, first int, spend *spendTurn, ws WorkspaceSession, track TrackedTurn) error {
	c.Response().Header().Set(echo.HeaderContentType, "text/event-stream; charset=utf-8")
	c.Response().Header().Set(echo.HeaderCacheControl, "no-store")
	c.Response().Header().Set("X-Accel-Buffering", "no")
	c.Response().WriteHeader(http.StatusOK)
	ctx := c.Request().Context()
	scanner := bufio.NewScanner(stream)
	scanner.Buffer(make([]byte, 64*1024), maxEventBytes)
	number := first
	status := "ended"
	var turnSession, turnModel string
	gone := false // the browser left; keep reading only to record the turn
	if h.turnEnd != nil {
		defer func() {
			if turnSession == "" {
				turnSession = sessionID
			}
			if turnSession != "" {
				h.turnEnd(host.Name(), turnSession, turnModel, ws)
			}
		}()
	}
	for scanner.Scan() {
		line := scanner.Bytes()
		eventNumber := number
		number++
		var event struct {
			Type      string          `json:"type"`
			SessionID string          `json:"sessionId"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			Status    string          `json:"status"`
			Model     string          `json:"model"`
			CostUSD   float64         `json:"costUsd"`
			Usage     struct {
				Input      int64 `json:"inputTokens"`
				Output     int64 `json:"outputTokens"`
				CacheRead  int64 `json:"cacheReadTokens"`
				CacheWrite int64 `json:"cacheWriteTokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(line, &event); err != nil || !slices.Contains(eventTypes, event.Type) {
			// Newer gateways may add event types; skip what this version does not know.
			continue
		}
		if event.Type == "session" {
			turnSession, turnModel = event.SessionID, event.Model
			track.SetSession(event.SessionID)
		}
		if event.Type == "tool_use" {
			if paths := writtenPaths(event.Name, event.Input, ws.Cwd); len(paths) > 0 {
				track.Wrote(paths)
			}
		}
		if event.Type == "result" {
			if turnSession == "" {
				turnSession = event.SessionID
			}
			status = event.Status
			logger.Info("harness turn finished", "harness", host.Name(), "session_id", event.SessionID, "status", event.Status)
			if spend != nil && h.spending != nil {
				h.spending.Record(context.WithoutCancel(ctx), SpendRecord{User: spend.user, Assistant: spend.assistant, Model: turnModel, SessionID: turnSession, Status: event.Status,
					AccountMode: spend.mode, CredentialKind: spend.kind, Input: event.Usage.Input, Output: event.Usage.Output,
					CacheRead: event.Usage.CacheRead, CacheWrite: event.Usage.CacheWrite, ReportedCostUSD: event.CostUSD})
			}
		}
		if gone {
			continue
		}
		if _, err := fmt.Fprintf(c.Response(), "id: %d\nevent: %s\ndata: %s\n\n", eventNumber, event.Type, line); err != nil {
			logger.Info("harness turn client disconnected", "harness", host.Name(), "session_id", sessionID)
			if spend == nil || h.spending == nil {
				return nil
			}
			gone = true // keep reading the gateway's stream until the turn's result
			continue
		}
		c.Response().Flush()
	}
	if err := scanner.Err(); err != nil && ctx.Err() == nil {
		logger.Warn("harness turn stream failed", "harness", host.Name(), "session_id", sessionID, "status", status, "error", err)
		_, _ = fmt.Fprintf(c.Response(), "event: error\ndata: %s\n\n", `{"type":"error","message":"The harness stream was interrupted."}`)
		c.Response().Flush()
	}
	return nil
}

// rejectTurn logs why a turn request was refused and answers 400. loc is the
// caller's LOC, so the message shown to the user points at the failing check.
func rejectTurn(c echo.Context, logger ApiTypes.JimoLogger, loc, reason string, attrs ...any) error {
	logger.Warn("harness turn request rejected", append([]any{"loc", loc, "reason", reason}, attrs...)...)
	return c.JSON(http.StatusBadRequest, map[string]string{"error": "invalid turn request (" + loc + ")"})
}
