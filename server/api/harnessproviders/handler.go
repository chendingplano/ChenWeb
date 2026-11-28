package harnessproviders

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

type Handler struct {
	store    Repository
	registry *harnessfrontend.Registry
	locks    map[string]*sync.Mutex
}

func NewHandler(store Repository, registry *harnessfrontend.Registry) *Handler {
	locks := map[string]*sync.Mutex{}
	for _, h := range []string{"claude-code", "codex", "pi", "deepseek-harness"} {
		locks[h] = &sync.Mutex{}
	}
	return &Handler{store: store, registry: registry, locks: locks}
}
func RegisterRoutes(group *echo.Group, h *Handler) {
	group.GET("/:harness", h.List)
	group.PUT("/:harness", h.Replace)
	group.PUT("/:harness/:provider/plans/:plan/key", h.Key)
	group.DELETE("/:harness/:provider/plans/:plan/key", h.Key)
	group.POST("/:harness/:provider/check", h.Check)
}
func readBody(c echo.Context, value any, max int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, max))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("extra body content")
	}
	return nil
}
func (h *Handler) authorize(c echo.Context, loc string) (func(), bool) {
	rc, ok := harnessfrontend.AdminOnly(c, loc)
	if !ok {
		return nil, false
	}
	if !supported(c.Param("harness")) {
		_ = c.JSON(404, map[string]string{"error": "unknown harness"})
		rc.Close()
		return nil, false
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	c.Set("provider-admin-user", rc.IsAuthenticated().UserId)
	c.Set("provider-admin-logger", rc.GetLogger())
	return rc.Close, true
}
func (h *Handler) call(ctx context.Context, harness, method, path string, body any, check bool) (harnessfrontend.Response, error) {
	host, ok := h.registry.Get(harness)
	if !ok {
		return harnessfrontend.Response{}, errors.New("gateway unavailable")
	}
	duration := 8 * time.Second
	if check {
		duration = 210 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	return host.ProviderAdmin(ctx, method, path, body)
}
func (h *Handler) loadRemote(ctx context.Context, harness string) (View, error) {
	response, err := h.call(ctx, harness, http.MethodGet, "", nil, false)
	if err != nil || response.Status != 200 {
		return View{}, errors.New("gateway provider administration unavailable")
	}
	var view View
	if json.Unmarshal(response.Body, &view) != nil {
		return View{}, errors.New("invalid gateway provider response")
	}
	if view.Providers == nil {
		view.Providers = []Provider{}
	}
	view.Available = true
	if view.Sync.Status == "" {
		view.Sync.Status = "ok"
	}
	view.Source = "harness"
	if managed(harness) {
		view.Source = "database"
	}
	return view, nil
}
func overlay(providers, remote []Provider) []Provider {
	out := definitions(providers)
	for i := range out {
		for _, p := range remote {
			if p.ID != out[i].ID {
				continue
			}
			for j := range out[i].Plans {
				for _, plan := range p.Plans {
					if plan.ID == out[i].Plans[j].ID {
						out[i].Plans[j].KeySet = plan.KeySet
						out[i].Plans[j].KeySetAt = plan.KeySetAt
						out[i].Plans[j].Active = plan.Active
					}
				}
			}
		}
	}
	return out
}
func mergeInitial(seeded, remote []Provider) []Provider {
	out := definitions(remote)
	seen := map[string]bool{}
	for _, p := range out {
		seen[p.ID] = true
	}
	for _, p := range seeded {
		if !seen[p.ID] {
			out = append(out, p)
		}
	}
	return out
}

// syncLocked imports once, then pushes the database source of truth. A persisted
// initialized bit prevents removed providers from being resurrected on reconnect.
func (h *Handler) syncLocked(ctx context.Context, harness string) (View, error) {
	remote, remoteErr := h.loadRemote(ctx, harness)
	if !managed(harness) {
		if remoteErr != nil {
			return View{Providers: []Provider{}, Source: "harness", ReadOnly: true, Error: remoteErr.Error()}, nil
		}
		return remote, nil
	}
	doc, err := h.store.Load(ctx, harness)
	if err != nil {
		return View{}, err
	}
	view := View{Providers: definitions(doc.Providers), API: wire(harness), Source: "database", Sync: doc.Sync, CheckAvailable: remote.CheckAvailable}
	if remoteErr != nil {
		view.ReadOnly = true
		view.Error = remoteErr.Error()
		view.Sync = SyncStatus{Status: "pending", Error: view.Error}
		_ = h.store.SetSync(ctx, harness, view.Sync)
		return view, nil
	}
	if !doc.Initialized {
		imported := mergeInitial(doc.Providers, remote.Providers)
		if err := validateDefinitions(harness, imported); err != nil {
			view.ReadOnly = true
			view.Error = "Gateway definitions need correction before import"
			return view, nil
		}
		if err := h.store.Save(ctx, harness, imported, "gateway-import"); err != nil {
			return View{}, err
		}
		doc.Providers = imported
	}
	// A credential may be changed through another gateway sharing the key file.
	// Its server-owned check binding is authoritative over a stale database badge.
	invalidated := false
	for i, p := range doc.Providers {
		for _, r := range remote.Providers {
			if r.ID == p.ID && fingerprint(p) == fingerprint(r) && (p.Enabled || p.LastCheck != nil) && !r.Enabled && (r.LastCheck == nil || !r.LastCheck.Passed) {
				doc.Providers[i].Enabled = false
				doc.Providers[i].LastCheck = nil
				invalidated = true
			}
		}
	}
	if invalidated {
		if err := h.store.Save(ctx, harness, doc.Providers, "gateway-check-invalidation"); err != nil {
			return View{}, err
		}
	}
	response, pushErr := h.call(ctx, harness, http.MethodPut, "", gatewayTable(doc.Providers), false)
	view.Providers = overlay(doc.Providers, remote.Providers)
	view.Available = true
	if pushErr != nil {
		view.Available = false
		view.ReadOnly = true
		view.Error = "Gateway is unavailable; saved definitions will retry on reconnect"
		view.Sync = SyncStatus{Status: "pending", Error: view.Error}
	} else if response.Status != 200 {
		view.Sync = SyncStatus{Status: "failed", Error: "Gateway rejected saved definitions; check the provider definitions or run its live check"}
	} else {
		view.Sync = SyncStatus{Status: "ok"}
	}
	_ = h.store.SetSync(ctx, harness, view.Sync)
	return view, nil
}
func (h *Handler) List(c echo.Context) error {
	close, ok := h.authorize(c, "20261128-281")
	if !ok {
		return nil
	}
	defer close()
	harness := c.Param("harness")
	h.locks[harness].Lock()
	defer h.locks[harness].Unlock()
	view, err := h.syncLocked(c.Request().Context(), harness)
	if err != nil {
		return c.JSON(503, map[string]string{"error": "Provider database is unavailable"})
	}
	return c.JSON(200, view)
}
func (h *Handler) Replace(c echo.Context) error {
	close, ok := h.authorize(c, "20261128-282")
	if !ok {
		return nil
	}
	defer close()
	var body Table
	if readBody(c, &body, 256*1024) != nil || body.Providers == nil {
		return c.JSON(400, map[string]string{"error": "Invalid provider definitions"})
	}
	harness := c.Param("harness")
	h.locks[harness].Lock()
	defer h.locks[harness].Unlock()
	view, err := h.syncLocked(c.Request().Context(), harness)
	if err != nil {
		return c.JSON(503, map[string]string{"error": "Provider database is unavailable"})
	}
	if !view.Available || view.ReadOnly {
		return c.JSON(503, map[string]string{"error": "Gateway provider definitions are read-only or unavailable"})
	}
	if !managed(harness) {
		response, err := h.call(c.Request().Context(), harness, http.MethodPut, "", body, false)
		if err != nil {
			return c.JSON(502, map[string]string{"error": "Gateway update failed"})
		}
		if response.Status != 200 {
			return c.JSON(response.Status, map[string]string{"error": "Gateway rejected the provider definitions"})
		}
	} else {
		if err := validateDefinitions(harness, body.Providers); err != nil {
			return c.JSON(400, map[string]string{"error": err.Error()})
		}
		edited, err := prepareEdit(view.Providers, body.Providers)
		if err != nil {
			return c.JSON(409, map[string]string{"error": err.Error()})
		}
		if err := h.store.Save(c.Request().Context(), harness, edited, c.Get("provider-admin-user").(string)); err != nil {
			return c.JSON(500, map[string]string{"error": "Could not save provider definitions"})
		}
	}
	h.audit(c, "definitions updated")
	updated, err := h.syncLocked(c.Request().Context(), harness)
	if err != nil {
		return c.JSON(500, map[string]string{"error": "Could not reload provider definitions"})
	}
	return c.JSON(200, updated)
}
func (h *Handler) audit(c echo.Context, kind string) {
	// No request bodies, key values, remote error bodies or check output in audit logs.
	logger := loggerutil.CreateDefaultLogger("20261128-284")
	logger.Info("harness provider administration", "user", c.Get("provider-admin-user"), "harness", c.Param("harness"), "provider", c.Param("provider"), "kind", kind)
}
func providerAt(providers []Provider, id string) int {
	for i, p := range providers {
		if p.ID == id {
			return i
		}
	}
	return -1
}
func (h *Handler) invalidate(ctx context.Context, harness string, providers []Provider, index int, user string) error {
	providers[index].Enabled = false
	providers[index].LastCheck = nil
	if err := h.store.Save(ctx, harness, providers, user); err != nil {
		return err
	}
	r, err := h.call(ctx, harness, http.MethodPut, "", gatewayTable(providers), false)
	if err != nil || r.Status != 200 {
		return errors.New("gateway could not accept invalidation")
	}
	return nil
}
func (h *Handler) Key(c echo.Context) error {
	close, ok := h.authorize(c, "20261128-285")
	if !ok {
		return nil
	}
	defer close()
	provider, plan := c.Param("provider"), c.Param("plan")
	if !idPattern.MatchString(provider) || !idPattern.MatchString(plan) {
		return c.JSON(400, map[string]string{"error": "Invalid provider plan"})
	}
	var body struct {
		Key string `json:"key"`
	}
	if c.Request().Method == http.MethodPut {
		if readBody(c, &body, 16*1024) != nil || len(body.Key) == 0 || len(body.Key) > 4096 || strings.IndexFunc(body.Key, func(r rune) bool { return r <= 32 || r == 127 }) >= 0 {
			return c.JSON(400, map[string]string{"error": "Invalid key"})
		}
	}
	harness := c.Param("harness")
	h.locks[harness].Lock()
	defer h.locks[harness].Unlock()
	view, err := h.syncLocked(c.Request().Context(), harness)
	if err != nil || !view.Available || view.ReadOnly {
		return c.JSON(503, map[string]string{"error": "Gateway is read-only or unavailable"})
	}
	index := providerAt(view.Providers, provider)
	if index < 0 {
		return c.JSON(404, map[string]string{"error": "Provider not found"})
	}
	found := false
	for _, p := range view.Providers[index].Plans {
		found = found || p.ID == plan
	}
	if !found {
		return c.JSON(404, map[string]string{"error": "Plan not found"})
	}
	if managed(harness) {
		if err := h.invalidate(c.Request().Context(), harness, view.Providers, index, c.Get("provider-admin-user").(string)); err != nil {
			return c.JSON(502, map[string]string{"error": "Could not mark provider unchecked"})
		}
	}
	var payload any
	if c.Request().Method == http.MethodPut {
		payload = body
	}
	response, err := h.call(c.Request().Context(), harness, c.Request().Method, "/"+provider+"/plans/"+plan+"/key", payload, false)
	body.Key = ""
	payload = nil
	h.audit(c, "plan key changed")
	if err != nil || response.Status != 200 {
		return c.JSON(502, map[string]string{"error": "Gateway key update failed"})
	}
	var safe struct {
		KeySet   bool   `json:"keySet"`
		KeySetAt string `json:"keySetAt,omitempty"`
	}
	if json.Unmarshal(response.Body, &safe) != nil {
		return c.JSON(502, map[string]string{"error": "Gateway key update failed"})
	}
	if _, err := time.Parse(time.RFC3339Nano, safe.KeySetAt); err != nil {
		safe.KeySetAt = ""
	}
	return c.JSON(200, safe)
}
func (h *Handler) Check(c echo.Context) error {
	close, ok := h.authorize(c, "20261128-286")
	if !ok {
		return nil
	}
	defer close()
	provider := c.Param("provider")
	if !idPattern.MatchString(provider) {
		return c.JSON(400, map[string]string{"error": "Invalid provider"})
	}
	harness := c.Param("harness")
	h.locks[harness].Lock()
	defer h.locks[harness].Unlock()
	view, err := h.syncLocked(c.Request().Context(), harness)
	if err != nil || !view.Available || view.ReadOnly {
		return c.JSON(503, map[string]string{"error": "Gateway is read-only or unavailable"})
	}
	if !view.CheckAvailable {
		return c.JSON(503, map[string]string{"error": "Restart this gateway to load live-check support"})
	}
	index := providerAt(view.Providers, provider)
	if index < 0 {
		return c.JSON(404, map[string]string{"error": "Provider not found"})
	}
	if managed(harness) {
		if err := h.invalidate(c.Request().Context(), harness, view.Providers, index, c.Get("provider-admin-user").(string)); err != nil {
			return c.JSON(502, map[string]string{"error": "Could not prepare provider check"})
		}
	}
	response, err := h.call(c.Request().Context(), harness, http.MethodPost, "/"+provider+"/check", struct{}{}, true)
	result := CheckResult{Date: time.Now().UTC().Format(time.RFC3339), ModelIDs: []string{}, Error: "Gateway check failed"}
	if err == nil && response.Status == 200 {
		result = CheckResult{}
		if json.Unmarshal(response.Body, &result) != nil {
			result.Passed = false
			result.Error = "Invalid gateway check result"
		}
	}
	if managed(harness) {
		view.Providers[index].Enabled = false
		view.Providers[index].LastCheck = &result
		if err := h.store.Save(c.Request().Context(), harness, view.Providers, c.Get("provider-admin-user").(string)); err != nil {
			return c.JSON(500, map[string]string{"error": "Could not save check result"})
		}
	}
	h.audit(c, "provider checked")
	return c.JSON(200, result)
}

// Run retries imports/pushes after gateway reconnection. No credentials pass
// through this loop; each harness has its own operation lock.
func (h *Handler) Run(ctx context.Context) {
	timer := time.NewTicker(30 * time.Second)
	defer timer.Stop()
	for {
		for _, name := range []string{"claude-code", "codex"} {
			h.locks[name].Lock()
			_, _ = h.syncLocked(ctx, name)
			h.locks[name].Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
