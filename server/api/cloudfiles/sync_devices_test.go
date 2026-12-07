package cloudfiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/chendingplano/shared/go/api/ApiTypes"
	"github.com/chendingplano/shared/go/api/loggerutil"
	"github.com/labstack/echo/v4"
)

const testVerifier = "verifier-0123456789-abcdefghijklmnopqrstuvwxyz"

func testChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// approveCode approves a driver for the caller and returns the code from the redirect.
func approveCode(t *testing.T, f *syncFixture, c Caller) string {
	t.Helper()
	approval, err := f.s.ApproveDevice(context.Background(), c, 53682, "st-1", testChallenge(testVerifier))
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	u, perr := url.Parse(approval.Redirect)
	if perr != nil || approval.Code != "" || u.Host != "127.0.0.1:53682" || u.Path != "/callback" || u.Query().Get("state") != "st-1" {
		t.Fatalf("approval = %+v", approval)
	}
	return u.Query().Get("code")
}

func TestDeviceSignIn(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	code := approveCode(t, f, alice)
	nd, err := f.s.ExchangeCode(ctx, code, testVerifier, " Laptop ", "darwin")
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	if !strings.HasPrefix(nd.Key, "sfk_") || len(nd.Key) < 4+43 || nd.Device.Name != "Laptop" || nd.Device.UserID != alice.UserID {
		t.Fatalf("new device = %+v", nd)
	}
	// Only the hash is kept, for the key and for the code.
	for _, d := range f.sync.devices {
		if strings.Contains(d.KeyHash, nd.Key) || d.KeyHash != hashSecret(nd.Key) {
			t.Fatalf("stored key hash %q", d.KeyHash)
		}
	}
	if _, found := f.sync.codes[code]; found {
		t.Fatal("code stored in the clear")
	}
	list, _ := f.s.Devices(ctx, alice)
	if len(list) != 1 || list[0].ID != nd.Device.ID {
		t.Fatalf("devices = %+v", list)
	}
	// The same code a second time.
	if _, err := f.s.ExchangeCode(ctx, code, testVerifier, "Laptop", "darwin"); err == nil || err.Code != "code_refused" {
		t.Fatalf("reuse: %v", err)
	}
	events, _ := f.sync.UserEvents(ctx, alice.UserID, 0, 10)
	kinds := map[string]bool{}
	for _, e := range events {
		kinds[e.Kind] = true
	}
	if !kinds[EventSignIn] {
		t.Fatalf("history = %+v", events)
	}
}

func TestDeviceCodeRefusals(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	// Expired.
	code := approveCode(t, f, alice)
	f.clock = f.clock.Add(codeTTL + time.Second)
	if _, err := f.s.ExchangeCode(ctx, code, testVerifier, "PC", ""); err == nil || err.Code != "code_refused" {
		t.Fatalf("expired: %v", err)
	}
	// Wrong verifier, and the code is used up by it.
	code = approveCode(t, f, alice)
	wrong := strings.Repeat("x", 43)
	if _, err := f.s.ExchangeCode(ctx, code, wrong, "PC", ""); err == nil || err.Code != "code_refused" {
		t.Fatalf("wrong verifier: %v", err)
	}
	if _, err := f.s.ExchangeCode(ctx, code, testVerifier, "PC", ""); err == nil || err.Code != "code_refused" {
		t.Fatalf("after wrong verifier: %v", err)
	}
	// Bad input.
	if _, err := f.s.ApproveDevice(ctx, alice, 80, "s", testChallenge(testVerifier)); err == nil || err.Code != "device_port_invalid" {
		t.Fatalf("port: %v", err)
	}
	if _, err := f.s.ApproveDevice(ctx, alice, 5000, "s", "short"); err == nil || err.Code != "device_challenge_invalid" {
		t.Fatalf("challenge: %v", err)
	}
	if _, err := f.s.ApproveDevice(ctx, alice, 5000, "a&b", testChallenge(testVerifier)); err == nil || err.Code != "device_state_invalid" {
		t.Fatalf("state: %v", err)
	}
	if _, err := f.s.ExchangeCode(ctx, "x", testVerifier, "", ""); err == nil || err.Code != "device_name_invalid" {
		t.Fatalf("name: %v", err)
	}
	if len(f.sync.devices) != 0 {
		t.Fatalf("devices made: %+v", f.sync.devices)
	}
	refused := 0
	for _, e := range f.sync.events {
		if e.Kind == EventRefused {
			refused++
		}
	}
	if refused < 3 {
		t.Fatalf("refusals recorded: %d", refused)
	}
}

func TestDeviceRemoveOthers(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	nd, err := f.s.ExchangeCode(ctx, approveCode(t, f, alice), testVerifier, "Laptop", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.s.RemoveDevice(ctx, bob, nd.Device.ID); err == nil || err.Status != http.StatusNotFound {
		t.Fatalf("bob removes alice's device: %v", err)
	}
	if _, err := f.s.DeviceForKey(ctx, nd.Key); err != nil {
		t.Fatalf("device gone after refused removal: %v", err)
	}
}

// deviceServer serves the sync routes and the browser's device routes, with users read from a map.
func deviceServer(t *testing.T, f *syncFixture, users map[string]*ApiTypes.UserInfo) *echo.Echo {
	t.Helper()
	h := &SyncHandler{Service: f.s, Logger: loggerutil.CreateDefaultLogger("20261207-901"),
		Users: func(id string) (*ApiTypes.UserInfo, error) {
			if u, ok := users[id]; ok {
				return u, nil
			}
			return nil, errNoDB
		},
		ValidRoles: func() []string { return []string{"engineer", "admin"} }}
	e := echo.New()
	RegisterSyncRoutes(e.Group("/sync"), h)
	return e
}

func doJSON(e *echo.Echo, method, target, key string, body any) (int, map[string]any) {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestDeviceHTTP(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	user := &ApiTypes.UserInfo{UserId: bob.UserID, Roles: []string{"engineer"}, UserStatus: "active"}
	e := deviceServer(t, f, map[string]*ApiTypes.UserInfo{bob.UserID: user})

	code, body := doJSON(e, http.MethodPost, "/sync/token", "", map[string]string{
		"code": approveCode(t, f, bob), "verifier": testVerifier, "device_name": "Desk", "os": "linux"})
	if code != 200 {
		t.Fatalf("token: %d %v", code, body)
	}
	key := body["key"].(string)

	if code, _ = doJSON(e, http.MethodGet, "/sync/changes?cursor=0", key, nil); code != 200 {
		t.Fatalf("changes with key: %d", code)
	}
	// The key in the URL does not count.
	if code, _ = doJSON(e, http.MethodGet, "/sync/changes?cursor=0&key="+key, "", nil); code != 401 {
		t.Fatalf("no header: %d", code)
	}
	code, body = doJSON(e, http.MethodGet, "/sync/changes", "sfk_"+strings.Repeat("A", 43), nil)
	if code != 401 || body["code"] != "device_key_refused" {
		t.Fatalf("unknown key: %d %v", code, body)
	}
	for _, ev := range f.sync.events {
		if strings.Contains(ev.Reason, key) {
			t.Fatal("key in history")
		}
	}

	// Roles are read on every request.
	var seen Caller
	h := &SyncHandler{Service: f.s, Logger: loggerutil.CreateDefaultLogger("20261207-902"),
		Users:      func(string) (*ApiTypes.UserInfo, error) { return user, nil },
		ValidRoles: func() []string { return []string{"engineer"} }}
	e2 := echo.New()
	e2.GET("/who", func(c echo.Context) error {
		caller, _, ok := h.DeviceAuth(c)
		if ok {
			seen = caller
		}
		return nil
	})
	doJSON(e2, http.MethodGet, "/who", key, nil)
	if len(seen.Roles) != 1 {
		t.Fatalf("roles = %v", seen.Roles)
	}
	user.Roles = nil
	doJSON(e2, http.MethodGet, "/who", key, nil)
	if len(seen.Roles) != 0 {
		t.Fatalf("roles after removal = %v", seen.Roles)
	}
	user.UserStatus = "inactive"
	if code, _ = doJSON(e, http.MethodGet, "/sync/changes", key, nil); code != 401 {
		t.Fatalf("inactive user: %d", code)
	}
	user.UserStatus = "active"

	// Removing the device ends its key and tells its stream.
	notices, stop := f.s.Hub.Subscribe()
	defer stop()
	list, _ := f.s.Devices(ctx, bob)
	if err := f.s.RemoveDevice(ctx, bob, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if code, _ = doJSON(e, http.MethodGet, "/sync/changes", key, nil); code != 401 {
		t.Fatalf("removed device: %d", code)
	}
	select {
	case n := <-notices:
		if n.Kind != NoticeDeviceRemoved || n.DeviceID != list[0].ID {
			t.Fatalf("notice = %+v", n)
		}
	case <-time.After(time.Second):
		t.Fatal("no notice")
	}
}

func TestDeviceLastSeen(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	nd, err := f.s.ExchangeCode(ctx, approveCode(t, f, alice), testVerifier, "Laptop", "")
	if err != nil {
		t.Fatal(err)
	}
	first := nd.Device.LastSeenAt
	f.clock = f.clock.Add(10 * time.Second)
	d, _ := f.s.DeviceForKey(ctx, nd.Key)
	if !d.LastSeenAt.Equal(first) {
		t.Fatal("touched within a minute")
	}
	f.clock = f.clock.Add(2 * time.Minute)
	d, _ = f.s.DeviceForKey(ctx, nd.Key)
	if !d.LastSeenAt.Equal(f.clock) || !f.sync.devices[d.ID].LastSeenAt.Equal(f.clock) {
		t.Fatalf("last seen = %v", d.LastSeenAt)
	}
}

// Code mode: no port and no state; the page shows the code, which works only with the verifier
// of the challenge it was made for, once, within 5 minutes.
func TestDeviceSignInCodeMode(t *testing.T) {
	f := newSyncFixture(t)
	ctx := context.Background()
	approval, err := f.s.ApproveDevice(ctx, alice, 0, "", testChallenge(testVerifier))
	if err != nil {
		t.Fatalf("approve in code mode: %v", err)
	}
	if approval.Redirect != "" || approval.Code == "" {
		t.Fatalf("approval = %+v", approval)
	}
	if _, err := f.s.ExchangeCode(ctx, approval.Code, "another-verifier-0123456789-abcdefghijklmnop", "Linux box", "linux"); err == nil || err.Code != "code_refused" {
		t.Fatalf("wrong verifier: %v", err)
	}
	// A wrong verifier uses the code up.
	if _, err := f.s.ExchangeCode(ctx, approval.Code, testVerifier, "Linux box", "linux"); err == nil || err.Code != "code_refused" {
		t.Fatalf("code reused after a wrong verifier: %v", err)
	}
	approval, err = f.s.ApproveDevice(ctx, alice, 0, "", testChallenge(testVerifier))
	if err != nil {
		t.Fatalf("approve again: %v", err)
	}
	nd, err := f.s.ExchangeCode(ctx, approval.Code, testVerifier, "Linux box", "linux")
	if err != nil || nd.Device.UserID != alice.UserID {
		t.Fatalf("exchange: %+v %v", nd, err)
	}
	if _, err := f.s.ExchangeCode(ctx, approval.Code, testVerifier, "Linux box", "linux"); err == nil || err.Code != "code_refused" {
		t.Fatalf("second use: %v", err)
	}
	// Expired.
	approval, _ = f.s.ApproveDevice(ctx, alice, 0, "", testChallenge(testVerifier))
	f.clock = f.clock.Add(codeTTL + time.Second)
	if _, err := f.s.ExchangeCode(ctx, approval.Code, testVerifier, "Linux box", "linux"); err == nil || err.Code != "code_refused" {
		t.Fatalf("expired: %v", err)
	}
	// A port without a state, or a state without a port, is not code mode.
	if _, err := f.s.ApproveDevice(ctx, alice, 0, "st", testChallenge(testVerifier)); err == nil || err.Code != "device_port_invalid" {
		t.Fatalf("state without port: %v", err)
	}
	if _, err := f.s.ApproveDevice(ctx, alice, 5000, "", testChallenge(testVerifier)); err == nil || err.Code != "device_state_invalid" {
		t.Fatalf("port without state: %v", err)
	}
}
