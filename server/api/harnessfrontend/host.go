// Package harnessfrontend makes ChenWeb a front end to external agent
// harnesses, the way an IDE is a front end to Claude Code. The harness owns
// the system prompt, agent loop, tools, memory and conversation history;
// ChenWeb forwards the user's messages and decisions and relays what the
// harness streams back. It stores nothing about the conversation.
//
// Each harness runs behind a private gateway that speaks harness front-end
// protocol v1 (see gateways/claude-code). A Host is a client for one gateway.
package harnessfrontend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/chendingplano/deepdoc/server/api/harnessaccounts"
)

// Host is a protocol-v1 client for one harness gateway.
type Host struct {
	name        string
	baseURL     string
	secret      string
	client      *http.Client
	adminClient *http.Client
	walled      *walledFlag
	account     *harnessaccounts.Account // request-scoped Gemini host only
}

func NewHost(name, rawURL, secret string, client *http.Client) *Host {
	if client == nil {
		// No overall timeout: a turn streams for as long as the harness works.
		client = &http.Client{}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // Credentials must never reach an environment-configured HTTP proxy.
	return &Host{name: name, baseURL: strings.TrimRight(strings.TrimSpace(rawURL), "/"), secret: secret, client: client, adminClient: &http.Client{Transport: transport},
		walled: &walledFlag{}}
}

func (h *Host) Name() string { return h.name }

// TurnRequest is one user message for a new or existing harness session.
type TurnRequest struct {
	SessionID      string `json:"sessionId,omitempty"`
	Message        string `json:"message"`
	PermissionMode string `json:"permissionMode,omitempty"`
	// Model is a value from the harness's own model list; empty keeps the
	// harness's default (or the session's current model).
	Model string `json:"model,omitempty"`
	// Cwd is the folder the session works in (its workspace); empty keeps the gateway's default.
	Cwd string `json:"cwd,omitempty"`
	// Instructions is SemOS's guidance, added to the harness's own system prompt.
	Instructions string `json:"instructions,omitempty"`
	// Account is whose subscription or API key the session uses; nil for an assistant with no
	// account choice. It holds a secret and goes to the gateway only.
	Account *harnessaccounts.Account `json:"account,omitempty"`
	// Image is one picture sent with the message (openspec send-page-and-page-actions);
	// only gateways for agents that take pictures accept it.
	Image *TurnImage `json:"image,omitempty"`
}

// TurnImage is a JPEG or PNG picture, base64-encoded, at most MaxTurnImageBase64 characters.
type TurnImage struct {
	MediaType string `json:"mediaType"`
	Data      string `json:"data"`
}

// MaxTurnImageBase64 caps a turn's picture (base64 characters, about 2.25 MB of image).
const MaxTurnImageBase64 = 3 * 1024 * 1024

// inFolder adds the session folder to a gateway path; an empty folder keeps the default.
func inFolder(path, cwd string) string {
	if cwd == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + "cwd=" + url.QueryEscape(cwd)
}

// Decision answers a permission request. UpdatedInput carries changed tool
// input, such as the answers to a question the harness asked.
type Decision struct {
	Behavior     string          `json:"behavior"`
	UpdatedInput json.RawMessage `json:"updatedInput,omitempty"`
	Message      string          `json:"message,omitempty"`
}

// Response is a gateway reply relayed as is.
type Response struct {
	Status int
	Body   []byte
}

func (h *Host) do(ctx context.Context, method, path string, body any) (*http.Response, error) {
	if h == nil || h.baseURL == "" || h.secret == "" {
		return nil, errors.New("harness gateway is not configured")
	}
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, h.baseURL+path, reader)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+h.secret)
	if wall := wallFrom(ctx); wall != "" {
		request.Header.Set(WallHeader, wall)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	return h.client.Do(request)
}

// maxReplyBytes bounds non-streaming replies; session history can be large.
const maxReplyBytes = 32 << 20

func (h *Host) relay(ctx context.Context, method, path string, body any) (Response, error) {
	response, err := h.do(ctx, method, path, body)
	if err != nil {
		return Response{}, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxReplyBytes+1))
	if err != nil {
		return Response{}, err
	}
	if len(data) > maxReplyBytes {
		return Response{}, fmt.Errorf("harness %s reply is too large", h.name)
	}
	return Response{Status: response.StatusCode, Body: data}, nil
}

// Health reads the gateway's liveness reply, which names its workspace folder and says whether it
// runs sessions walled off.
func (h *Host) Health(ctx context.Context) (Response, error) {
	return h.relay(ctx, http.MethodGet, "/health", nil)
}

// Models lists the models the harness offers, as its own model picker does.
func (h *Host) Models(ctx context.Context) (Response, error) {
	return h.relay(ctx, http.MethodGet, "/v1/models", nil)
}

func (h *Host) Skills(ctx context.Context) (Response, error) {
	return h.relay(ctx, http.MethodGet, "/v1/skills", nil)
}

// Usage asks the gateway how much of the account's subscription is used.
func (h *Host) Usage(ctx context.Context, account *harnessaccounts.Account) (Response, error) {
	return h.relay(ctx, http.MethodPost, "/v1/usage", map[string]any{"account": account})
}

// AccountCall asks the gateway something about an account: "/v1/login/start" starts the
// assistant's own sign-in, "/v1/login/state" asks how far it got.
func (h *Host) AccountCall(ctx context.Context, path string, account *harnessaccounts.Account) (Response, error) {
	return h.AccountCallWith(ctx, path, account, nil)
}

// AccountCallWith is AccountCall with more fields in the body, such as the sign-in code.
func (h *Host) AccountCallWith(ctx context.Context, path string, account *harnessaccounts.Account, extra map[string]any) (Response, error) {
	body := map[string]any{"account": account}
	for name, value := range extra {
		body[name] = value
	}
	return h.relay(ctx, http.MethodPost, path, body)
}

func (h *Host) ListSessions(ctx context.Context, limit, offset int) (Response, error) {
	return h.ListSessionsIn(ctx, "", limit, offset)
}

// ListSessionsIn lists the sessions of one folder ("" = the gateway's default folder).
func (h *Host) ListSessionsIn(ctx context.Context, cwd string, limit, offset int) (Response, error) {
	return h.relay(ctx, http.MethodGet, inFolder(fmt.Sprintf("/v1/sessions?limit=%d&offset=%d", limit, offset), cwd), nil)
}

func (h *Host) SessionMessages(ctx context.Context, sessionID string, limit, offset int) (Response, error) {
	return h.SessionMessagesIn(ctx, "", sessionID, limit, offset)
}

// SessionMessagesIn reads a session's history in its folder.
func (h *Host) SessionMessagesIn(ctx context.Context, cwd, sessionID string, limit, offset int) (Response, error) {
	return h.relay(ctx, http.MethodGet, inFolder(fmt.Sprintf("/v1/sessions/%s/messages?limit=%d&offset=%d", url.PathEscape(sessionID), limit, offset), cwd), nil)
}

func (h *Host) Interrupt(ctx context.Context, cwd, sessionID string) (Response, error) {
	return h.relay(ctx, http.MethodPost, inFolder("/v1/sessions/"+url.PathEscape(sessionID)+"/interrupt", cwd), nil)
}

func (h *Host) Decide(ctx context.Context, cwd, sessionID, requestID string, decision Decision) (Response, error) {
	return h.relay(ctx, http.MethodPost, inFolder("/v1/sessions/"+url.PathEscape(sessionID)+"/permissions/"+url.PathEscape(requestID), cwd), decision)
}

// PageActionAnswer is how a page action went in the browser; the agent's tool call returns Message.
type PageActionAnswer struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func (h *Host) AnswerPageAction(ctx context.Context, cwd, sessionID, requestID string, answer PageActionAnswer) (Response, error) {
	return h.relay(ctx, http.MethodPost, inFolder("/v1/sessions/"+url.PathEscape(sessionID)+"/page-actions/"+url.PathEscape(requestID), cwd), answer)
}

// Events follows the current or last turn of a session after event number
// after (-1 for all): a client that lost its stream attaches again here. The
// caller reads NDJSON events from the returned body until it ends.
func (h *Host) Events(ctx context.Context, cwd, sessionID string, after int) (io.ReadCloser, Response, error) {
	response, err := h.do(ctx, http.MethodGet, inFolder(fmt.Sprintf("/v1/sessions/%s/events?after=%d", url.PathEscape(sessionID), after), cwd), nil)
	if err != nil {
		return nil, Response{}, err
	}
	if response.StatusCode != http.StatusOK {
		defer response.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
		return nil, Response{Status: response.StatusCode, Body: data}, nil
	}
	return response.Body, Response{Status: http.StatusOK}, nil
}

// Turn starts a turn. On success the caller reads NDJSON events from the
// returned body until it ends; cancelling ctx interrupts the turn.
func (h *Host) Turn(ctx context.Context, turn TurnRequest) (io.ReadCloser, Response, error) {
	response, err := h.do(ctx, http.MethodPost, "/v1/turns", turn)
	if err != nil {
		return nil, Response{}, err
	}
	if response.StatusCode != http.StatusOK {
		defer response.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(response.Body, 64*1024))
		return nil, Response{Status: response.StatusCode, Body: data}, nil
	}
	return response.Body, Response{Status: http.StatusOK}, nil
}

// Registry holds the configured harness gateways by name.
type Registry struct{ hosts map[string]*Host }

func NewRegistry() *Registry { return &Registry{hosts: make(map[string]*Host)} }

func (r *Registry) Add(host *Host) error {
	if host == nil || host.name == "" {
		return errors.New("harness host needs a name")
	}
	if _, exists := r.hosts[host.name]; exists {
		return fmt.Errorf("harness %q is already registered", host.name)
	}
	r.hosts[host.name] = host
	return nil
}

func (r *Registry) Get(name string) (*Host, bool) {
	host, ok := r.hosts[name]
	return host, ok
}

func (r *Registry) Names() []string {
	names := make([]string, 0, len(r.hosts))
	for name := range r.hosts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ProviderAdmin forwards the provider contract. The path suffix is constructed
// only from validated provider/plan IDs by the admin handler. Credentials are
// never sent through model-usage capture or an HTTP proxy.
func (h *Host) ProviderAdmin(ctx context.Context, method, suffix string, body any) (Response, error) {
	u, err := url.Parse(h.baseURL)
	if err != nil || (u.Hostname() != "localhost" && !net.ParseIP(u.Hostname()).IsLoopback()) {
		return Response{}, errors.New("provider administration requires a loopback gateway")
	}
	safe := *h
	safe.client = h.adminClient
	return safe.relay(ctx, method, "/v1/providers"+suffix, body)
}
